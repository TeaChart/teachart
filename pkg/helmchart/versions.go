// Copyright © 2026 TeaChart Authors

package helmchart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/yp05327/teachart/internal/query"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/repo"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

const maxRedirects = 10

// ErrAuth marks a source that refused the request for missing or wrong credentials.
var ErrAuth = errors.New("access denied, credentials may be missing or wrong")

var digestSuffix = regexp.MustCompile(`@[A-Za-z0-9+._-]+:[0-9a-fA-F]{32,}$`)

type ChartVersion struct {
	// Version is written as in the source and is valid for --version.
	Version    string
	Prerelease bool
}

// Versions lists all versions, prereleases included, newest first by semantic version. It ignores
// s.Version. An OCI repository without compliant tags gives an empty list.
func Versions(ctx context.Context, s Source, kind SourceKind) ([]ChartVersion, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}

	switch kind {
	case SourceLocal:
		return localVersions(ctx, s.Ref)
	case SourceRepo:
		return repoVersions(ctx, s)
	case SourceOCI:
		return ociVersions(ctx, s)
	default:
		return nil, fmt.Errorf("%s is not a local path, a Helm repository chart or an OCI reference", describeChart("%q", s.Ref))
	}
}

// PinnedReference reports whether an OCI reference contains a tag or digest.
func PinnedReference(ref string) bool {
	_, pinned := splitReference(ref)
	return pinned
}

func localVersions(ctx context.Context, path string) ([]ChartVersion, error) {
	versions, err := query.Await(ctx, func() ([]string, error) {
		ch, err := loader.Load(path)
		if err != nil {
			return nil, err
		}
		return []string{ch.Metadata.Version}, nil
	})
	if err != nil {
		var pathErr *os.PathError
		switch {
		case !query.HasBareCredentials(path):
			err = query.RedactError(err, "")
		case errors.As(err, &pathErr):
			err = pathErr.Err
		default:
			err = query.RedactError(err, path)
		}
		return nil, fmt.Errorf("cannot read the version of %s: %w", describeChart("chart %s", path), err)
	}
	return chartVersions(versions), nil
}

func describeChart(format, ref string) string {
	if query.HasBareCredentials(ref) {
		return "the given chart"
	}
	return fmt.Sprintf(format, query.PublicURL(ref))
}

func repoVersions(ctx context.Context, s Source) ([]ChartVersion, error) {
	shownChart := describeChart("chart %q", s.Ref)
	if !query.HasScheme(s.RepoURL) {
		// Any part of such a value can be a password.
		return nil, fmt.Errorf("cannot list versions of %s in the given Helm repository: the URL must start with a scheme such as \"https://\"", shownChart)
	}
	repoURL, err := url.Parse(s.RepoURL)
	if err != nil {
		// The parse error quotes the URL, which may contain a password.
		return nil, errors.New("invalid Helm repository URL" + query.EscapeHint(s.RepoURL))
	}
	username, password := s.Username, s.Password
	secrets := []string{password, username}
	if repoURL.User != nil {
		urlPassword, _ := repoURL.User.Password()
		secrets = append(secrets, urlPassword, repoURL.User.Username())
		if username == "" || password == "" {
			username, password = repoURL.User.Username(), urlPassword
		}
	}
	hint := query.EscapeHint(s.RepoURL)
	shownRepo := "the given Helm repository"
	if hint == "" {
		// The query can hold an access token.
		shownURL, _, _ := strings.Cut(query.PublicURL(s.RepoURL), "?")
		shownURL, _, _ = strings.Cut(shownURL, "#")
		shownRepo = "Helm repository " + shownURL
	}
	action := fmt.Sprintf("cannot list versions of %s in %s", shownChart, shownRepo)

	var index []byte
	if repoURL.Scheme == "http" || repoURL.Scheme == "https" {
		index, err = fetchIndex(ctx, repoURL, username, password)
	} else {
		index, err = query.Await(ctx, func() ([]byte, error) {
			return fetchIndexWithPlugin(s, repoURL.Scheme)
		})
	}
	if err != nil {
		return nil, queryError(ctx, action, err, s.RepoURL, secrets...)
	}

	indexFile, err := parseIndex(ctx, index)
	if err != nil {
		return nil, queryError(ctx, action, err, s.RepoURL, secrets...)
	}
	entries := indexFile.Entries[s.Ref]
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s not found in %s%s", shownChart, shownRepo, hint)
	}
	versions := make([]string, len(entries))
	for i, entry := range entries {
		versions[i] = entry.Version
	}
	return chartVersions(versions), nil
}

// fetchIndex replaces Helm's HTTP getter, which takes no context and keeps
// credentials on a redirect to another port of the same host.
func fetchIndex(ctx context.Context, repoURL *url.URL, username, password string) ([]byte, error) {
	target := *repoURL
	target.User = nil
	indexURL, err := repo.ResolveReferenceURL(target.String(), "index.yaml")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "teachart")
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}

	client := http.Client{CheckRedirect: dropCredentialsOffHost}
	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, urlErr.Err
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		shown := *req.URL
		shown.RawQuery = ""
		return nil, &errcode.ErrorResponse{Method: req.Method, URL: &shown, StatusCode: resp.StatusCode}
	}

	limit := int64(repo.MaxIndexGetSize)
	index, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(index)) > limit {
		return nil, fmt.Errorf("the repository index is larger than %d bytes", limit)
	}
	return index, nil
}

// dropCredentialsOffHost checks the whole chain because net/http restores the
// first request's headers on every hop.
func dropCredentialsOffHost(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	origin := via[0].URL
	leftHost := func(hop *http.Request) bool {
		upgraded := origin.Scheme == "http" && hop.URL.Scheme == "https"
		return !strings.EqualFold(origin.Host, hop.URL.Host) || (origin.Scheme != hop.URL.Scheme && !upgraded)
	}
	if leftHost(req) || slices.ContainsFunc(via, leftHost) {
		req.Header.Del("Authorization")
	}
	return nil
}

func fetchIndexWithPlugin(s Source, scheme string) ([]byte, error) {
	client, err := getter.All(cli.New()).ByScheme(scheme)
	if err != nil {
		return nil, err
	}
	indexURL, err := repo.ResolveReferenceURL(s.RepoURL, "index.yaml")
	if err != nil {
		return nil, err
	}
	index, err := client.Get(indexURL, getter.WithURL(s.RepoURL), getter.WithBasicAuth(s.Username, s.Password))
	if err != nil {
		return nil, err
	}
	return index.Bytes(), nil
}

// parseIndex goes through a temporary file because Helm only exports a loader for files.
func parseIndex(ctx context.Context, index []byte) (*repo.IndexFile, error) {
	dir, err := os.MkdirTemp("", "teachart-index-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "index.yaml")
	if err := os.WriteFile(path, index, 0o600); err != nil {
		return nil, err
	}
	return query.Await(ctx, func() (*repo.IndexFile, error) {
		return repo.LoadIndexFile(path)
	})
}

func ociVersions(ctx context.Context, s Source) ([]ChartVersion, error) {
	repository, _ := splitReference(s.Ref)
	if at := strings.LastIndex(repository, "@"); at >= 0 {
		return nil, fmt.Errorf("invalid OCI reference to %q: only a digest can follow \"@\", and credentials are not allowed", repository[at+1:])
	}

	tags, err := query.Await(ctx, func() ([]string, error) {
		client, err := newRegistryClient(repository, s.Username, s.Password)
		if err != nil {
			return nil, err
		}
		return client.Tags(repository)
	})
	if err != nil {
		action := fmt.Sprintf("cannot list versions of %q", s.Ref)
		return nil, queryError(ctx, action, err, "", s.Password, s.Username)
	}
	return chartVersions(tags), nil
}

// splitReference returns ref without scheme, tag and digest.
func splitReference(ref string) (repository string, pinned bool) {
	full := strings.TrimPrefix(ref, registry.OCIScheme+"://")
	repository = digestSuffix.ReplaceAllString(full, "")
	slash := strings.LastIndex(repository, "/")
	if colon := strings.LastIndex(repository, ":"); slash >= 0 && colon > slash {
		repository = repository[:colon]
	}
	return repository, repository != full
}

func chartVersions(sorted []string) []ChartVersion {
	versions := make([]ChartVersion, 0, len(sorted))
	for _, version := range slices.Compact(sorted) {
		parsed, err := semver.NewVersion(version)
		versions = append(versions, ChartVersion{
			Version:    version,
			Prerelease: err == nil && parsed.Prerelease() != "",
		})
	}
	return versions
}

// queryError matches only ctx errors and ErrAuth, as err can hold credentials. In secrets, list a
// password before its user name, which it may start with. See query.RedactError for rawURL.
func queryError(ctx context.Context, action string, err error, rawURL string, secrets ...string) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s: %w", action, query.RedactError(ctxErr, rawURL))
	}
	cause := redact(query.RedactError(err, rawURL).Error(), secrets)
	if isAuthError(err) {
		return fmt.Errorf("%s: %w: %s", action, ErrAuth, cause)
	}
	return fmt.Errorf("%s: %s", action, cause)
}

func isAuthError(err error) bool {
	if errors.Is(err, auth.ErrBasicCredentialNotFound) {
		return true
	}
	var response *errcode.ErrorResponse
	if !errors.As(err, &response) {
		return false
	}
	return response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden ||
		slices.ContainsFunc(response.Errors, func(e errcode.Error) bool {
			return e.Code == errcode.ErrorCodeUnauthorized || e.Code == errcode.ErrorCodeDenied
		})
}

func redact(text string, secrets []string) string {
	var pairs []string
	for _, secret := range secrets {
		if secret != "" {
			pairs = append(pairs, secret, "***", url.QueryEscape(secret), "***", url.PathEscape(secret), "***")
		}
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
