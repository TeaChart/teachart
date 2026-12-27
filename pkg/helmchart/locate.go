// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/repo"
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
		return "", describeFetchError(name, version, err)
	}

	if !sameHost(repoURL, chartURL) {
		username, password = "", ""
	}
	located, err := download(chartURL, version, username, password, nil)
	if err != nil {
		return "", describeFetchError(name, version, err)
	}
	return located, nil
}

func locateFromOCI(ref, version, username, password string) (string, error) {
	registryClient, err := newRegistryClient(ref, username, password)
	if err != nil {
		return "", describeFetchError(ref, version, err)
	}

	located, err := download(ref, version, username, password, registryClient)
	if err != nil {
		return "", describeFetchError(ref, version, err)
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

// newRegistryClient reads Helm and Docker saved credentials. Explicit credentials are
// kept in memory and offered only to the registry host of ref; nothing is stored.
// It may contact the registry to find out whether it only supports plain HTTP.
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
// An HTTP answer on the default HTTPS port is not trusted, as it may be an attack to get the credentials.
func usesPlainHTTP(host string) bool {
	_, port, err := net.SplitHostPort(host)
	if err != nil || port == "443" {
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

func describeFetchError(name, version string, err error) error {
	if version == "" {
		version = "latest"
	}
	return fmt.Errorf("cannot fetch chart %q (version %q): %w", name, version, err)
}
