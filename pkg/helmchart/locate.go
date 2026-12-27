// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yp05327/teachart/internal/query"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/repo"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

const plainHTTPTimeout = 10 * time.Second

// Locate returns a local path (directory or .tgz) for local, repository and OCI sources.
// It follows kind even if s.Ref is also an existing local path.
// Remote charts are downloaded into Helm's repository cache only.
func Locate(ctx context.Context, s Source, kind SourceKind) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	switch kind {
	case SourceLocal:
		return filepath.Abs(s.Ref)
	case SourceRepo:
		return locateFromRepo(s.RepoURL, s.Ref, s.chartVersion(), s.Username, s.Password)
	case SourceOCI:
		// Validate ignores an address that is also a local path, but here it is downloaded.
		if err := checkOCICredentials(s.Ref); err != nil {
			return "", err
		}
		return locateFromOCI(s.Ref, s.chartVersion(), s.Username, s.Password)
	default:
		return "", fmt.Errorf("%q is not a local path, a Helm repository chart or an OCI reference", s.Ref)
	}
}

func locateFromRepo(repoURL, name, version, username, password string) (string, error) {
	settings := cli.New()

	chartURL, err := repo.FindChartInAuthAndTLSAndPassRepoURL(repoURL, username, password, name, version,
		"", "", "", false, false, getter.All(settings))
	if err != nil {
		return "", describeRepoError(name, version, repoURL, "", "find the chart in", err)
	}

	if !sameHost(repoURL, chartURL) {
		username, password = "", ""
	}
	located, err := download(chartURL, version, username, password, nil)
	if err != nil {
		return "", describeRepoError(name, version, repoURL, chartURL, "download the chart listed in", err)
	}
	return located, nil
}

func describeRepoError(name, version, repoURL, chartURL, action string, err error) error {
	shown := "the given chart"
	if public, ok := publicName(name); ok {
		shown = fmt.Sprintf("chart %q", public)
	}

	text := err.Error()
	if isOrdinaryName(name) {
		text = strings.ReplaceAll(text, strconv.Quote(name), "")
	}
	// Helm's text quotes URLs in forms that cannot be redacted reliably, or only a part of them, such
	// as a token that was taken for the scheme.
	if strings.ContainsAny(text+repoURL+chartURL, "@?#") {
		repository := "the given Helm repository"
		if address, ok := publicAddress(repoURL); ok {
			repository = "Helm repository " + address
		}
		err = &hiddenError{fmt.Sprintf("cannot %s %s. The details are hidden, because they may contain credentials", action, repository), err}
	}
	return describeFetchError(shown, version, err)
}

// hiddenError keeps the text of cause from being printed, but not from being matched.
type hiddenError struct {
	text  string
	cause error
}

func (e *hiddenError) Error() string { return e.text }

func (e *hiddenError) Is(target error) bool { return errors.Is(e.cause, target) }

// isOrdinaryName reports whether name cannot be an address with credentials.
func isOrdinaryName(name string) bool {
	return !strings.Contains(name, "://") && !query.HasBareCredentials(name) && !strings.ContainsAny(name, "?#") &&
		(!strings.Contains(name, "@") || !strings.ContainsAny(name, `/\`))
}

// publicName is like publicAddress for a chart name, which usually is no address.
func publicName(name string) (public string, ok bool) {
	if isOrdinaryName(name) {
		return name, true
	}
	return publicAddress(name)
}

// publicAddress returns rawURL without user info, query and fragment. ok is false if it does not
// parse, or if its password may have been taken for another part.
func publicAddress(rawURL string) (address string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || !query.HasScheme(rawURL) {
		return "", false
	}
	_, rest, _ := strings.Cut(rawURL, "://")
	if i := strings.IndexAny(rest, "/?#"); i >= 0 && strings.Contains(rest[i:], "@") {
		return "", false
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String(), true
}

func locateFromOCI(ref, version, username, password string) (string, error) {
	registryClient, err := newRegistryClient(ref, username, password)
	if err != nil {
		return "", describeFetchError(describeChart("chart %q", ref), version, err)
	}

	located, err := download(ref, version, username, password, registryClient)
	if err != nil {
		return "", describeFetchError(describeChart("chart %q", ref), version, explainWithheldCredentials(err))
	}
	return located, nil
}

func download(ref, version, username, password string, registryClient *registry.Client) (string, error) {
	settings := cli.New()
	chartDownloader := downloader.ChartDownloader{
		Out:              io.Discard,
		Verify:           downloader.VerifyNever,
		Getters:          getter.All(settings),
		Options:          []getter.Option{getter.WithBasicAuth(username, password)},
		RepositoryConfig: settings.RepositoryConfig,
		RepositoryCache:  settings.RepositoryCache,
		RegistryClient:   registryClient,
	}
	if registryClient != nil {
		chartDownloader.Options = append(chartDownloader.Options, getter.WithRegistryClient(registryClient))
	}

	if err := os.MkdirAll(settings.RepositoryCache, 0o755); err != nil {
		return "", err
	}
	filename, _, err := chartDownloader.DownloadTo(ref, version, settings.RepositoryCache)
	if err != nil {
		return "", err
	}
	return filepath.Abs(filename)
}

// newRegistryClient offers explicit credentials only to the host of ref and stores nothing. Other hosts
// use saved logins. It may contact the registry to detect plain HTTP.
func newRegistryClient(ref, username, password string) (*registry.Client, error) {
	host := ociHost(ref)
	var options []registry.ClientOption
	if username != "" {
		options = append(options, registry.ClientOptBasicAuthForHost(host, username, password))
	}
	if usesPlainHTTP(host) {
		options = append(options, registry.ClientOptPlainHTTP())
	}
	return registry.NewClient(options...)
}

// usesPlainHTTP is needed because ORAS sends no credentials after Helm's own fallback to HTTP.
func usesPlainHTTP(host string) bool {
	if !allowsPlainHTTP(host) {
		return false
	}
	client := http.Client{
		Timeout:       plainHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Head("https://" + host + "/v2/")
	if err != nil {
		return errors.Is(err, http.ErrSchemeMismatch)
	}
	_ = resp.Body.Close()
	return false
}

// allowsPlainHTTP keeps an attacker from getting credentials by answering for a TLS registry over HTTP.
// It does not resolve names, because a spoofed DNS answer could contain a private address.
func allowsPlainHTTP(host string) bool {
	name, port, err := net.SplitHostPort(host)
	if err != nil || port == "443" {
		return false
	}
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(name)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func explainWithheldCredentials(err error) error {
	var response *errcode.ErrorResponse
	if !isAuthError(err) || !errors.As(err, &response) || response.URL.Scheme != "http" || allowsPlainHTTP(response.URL.Host) {
		return err
	}
	return fmt.Errorf("%w. Credentials are only sent over HTTPS or to localhost and private IP addresses", err)
}

func ociHost(ref string) string {
	return strings.SplitN(strings.TrimPrefix(ref, registry.OCIScheme+"://"), "/", 2)[0]
}

func sameHost(a, b string) bool {
	urlA, errA := url.Parse(a)
	urlB, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return urlA.Scheme == urlB.Scheme && urlA.Host == urlB.Host
}

func describeFetchError(shownChart, version string, err error) error {
	if version == "" {
		version = "latest"
	}
	return fmt.Errorf("cannot fetch %s (version %q): %w", shownChart, version, err)
}
