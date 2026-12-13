// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/repo"
)

// Locate returns a local path (directory or .tgz) for local, repository and OCI sources.
// Remote charts are downloaded into Helm's repository cache only.
func Locate(ctx context.Context, s Source) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	switch s.Kind() {
	case SourceLocal:
		return filepath.Abs(s.Ref)
	case SourceRepo:
		return locateFromRepo(s.RepoURL, s.Ref, s.chartVersion(), s.Username, s.Password)
	case SourceOCI:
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
	registryClient, cleanup, err := newRegistryClient(ref, username, password)
	if err != nil {
		return "", describeFetchError(ref, version, err)
	}
	defer cleanup()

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
// logged in to a throwaway credentials file so no user configuration is modified.
func newRegistryClient(ref, username, password string) (*registry.Client, func(), error) {
	cleanup := func() {}
	if username == "" {
		client, err := registry.NewClient()
		return client, cleanup, err
	}

	dir, err := os.MkdirTemp("", "teachart-registry-")
	if err != nil {
		return nil, cleanup, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }

	client, err := registry.NewClient(registry.ClientOptCredentialsFile(filepath.Join(dir, "config.json")))
	if err != nil {
		return nil, cleanup, err
	}
	host := strings.SplitN(strings.TrimPrefix(ref, registry.OCIScheme+"://"), "/", 2)[0]
	if err := client.Login(host, registry.LoginOptBasicAuth(username, password)); err != nil {
		return nil, cleanup, err
	}
	return client, cleanup, nil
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
