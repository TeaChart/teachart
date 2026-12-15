// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/registry"
)

const maxDependencyDepth = 10

// Load loads a chart and attaches declared dependencies that are missing from charts/,
// like `helm dependency build` but in memory: nothing is written next to the chart.
func Load(chartPath string, s Source) (*chart.Chart, error) {
	ch, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("cannot load chart %s: %w", chartPath, err)
	}

	baseDir := ""
	if info, err := os.Stat(chartPath); err == nil && info.IsDir() {
		baseDir = chartPath
	}
	if err := attachMissingDependencies(ch, baseDir, s, 0); err != nil {
		return nil, err
	}
	return ch, nil
}

func attachMissingDependencies(ch *chart.Chart, baseDir string, s Source, depth int) error {
	if depth > maxDependencyDepth {
		return fmt.Errorf("chart %q has dependencies nested deeper than %d levels", ch.Name(), maxDependencyDepth)
	}

	present := map[string]bool{}
	for _, sub := range ch.Dependencies() {
		present[sub.Name()] = true
	}

	for _, dep := range ch.Metadata.Dependencies {
		if present[dep.Name] {
			continue
		}
		sub, subDir, err := fetchDependency(dep, lockedVersion(ch, dep), baseDir, s)
		if err != nil {
			return fmt.Errorf("cannot resolve dependency %q of chart %q: %w", dep.Name, ch.Name(), err)
		}
		if err := attachMissingDependencies(sub, subDir, s, depth+1); err != nil {
			return err
		}
		ch.AddDependency(sub)
	}
	return nil
}

func lockedVersion(ch *chart.Chart, dep *chart.Dependency) string {
	if ch.Lock == nil {
		return dep.Version
	}
	for _, locked := range ch.Lock.Dependencies {
		if locked.Name == dep.Name && locked.Repository == dep.Repository && satisfies(dep.Version, locked.Version) {
			return locked.Version
		}
	}
	return dep.Version
}

func satisfies(constraint, version string) bool {
	if version == "" {
		return false
	}
	if strings.TrimSpace(constraint) == "" {
		return true
	}
	c, err := semver.NewConstraint(constraint)
	if err != nil {
		return false
	}
	v, err := semver.NewVersion(version)
	if err != nil {
		return false
	}
	return c.Check(v)
}

func fetchDependency(dep *chart.Dependency, version, baseDir string, s Source) (*chart.Chart, string, error) {
	repository := strings.TrimSpace(dep.Repository)

	switch {
	case repository == "":
		return nil, "", fmt.Errorf("not found in charts/ and no repository is declared")
	case strings.HasPrefix(repository, "file://"):
		if baseDir == "" {
			return nil, "", fmt.Errorf("local dependency %q cannot be resolved without a chart directory", repository)
		}
		subPath := filepath.Join(baseDir, filepath.FromSlash(strings.TrimPrefix(repository, "file://")))
		sub, err := loader.Load(subPath)
		if err != nil {
			return nil, "", err
		}
		return sub, subPath, nil
	case registry.IsOCI(repository):
		return fetchRemoteDependency(func() (string, error) {
			ref := strings.TrimSuffix(repository, "/") + "/" + dep.Name
			username, password := credentialsForHost(repository, s)
			return locateFromOCI(ref, version, username, password)
		})
	case strings.HasPrefix(repository, "http://") || strings.HasPrefix(repository, "https://"):
		return fetchRemoteDependency(func() (string, error) {
			username, password := credentialsForHost(repository, s)
			return locateFromRepo(repository, dep.Name, version, username, password)
		})
	default:
		return nil, "", fmt.Errorf("repository %q is not supported, use file://, http(s):// or oci://", repository)
	}
}

func fetchRemoteDependency(locate func() (string, error)) (*chart.Chart, string, error) {
	located, err := locate()
	if err != nil {
		return nil, "", err
	}
	sub, err := loader.Load(located)
	if err != nil {
		return nil, "", err
	}
	return sub, "", nil
}

// credentialsForHost only hands the user's credentials to the host they were given for.
func credentialsForHost(repository string, s Source) (string, string) {
	if s.Username == "" {
		return "", ""
	}
	target := s.RepoURL
	if registry.IsOCI(s.Ref) {
		target = s.Ref
	}
	if sameAuthority(repository, target) {
		return s.Username, s.Password
	}
	return "", ""
}

func sameAuthority(a, b string) bool {
	urlA, errA := url.Parse(a)
	urlB, errB := url.Parse(b)
	if errA != nil || errB != nil || urlA.Host == "" {
		return false
	}
	return urlA.Host == urlB.Host
}
