// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/yp05327/teachart/internal/query"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/registry"
)

const maxDependencyDepth = 10

// GitFetcher returns a checkout that stays valid until cleanup is called. cleanup is nil on error.
type GitFetcher func(remote, version string) (dir string, cleanup func(), err error)

type Dependencies struct {
	Source   Source
	FetchGit GitFetcher
	teachart bool
}

// Load loads a chart and attaches declared dependencies that are missing from charts/,
// like `helm dependency build` but in memory: nothing is written next to the chart.
func Load(chartPath string, s Source) (*chart.Chart, error) {
	return Dependencies{Source: s}.load(chartPath)
}

func (d Dependencies) LoadTeaChart(chartPath string) (*chart.Chart, error) {
	d.teachart = true
	return d.load(chartPath)
}

func (d Dependencies) load(chartPath string) (*chart.Chart, error) {
	ch, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("cannot load chart %s: %w", chartPath, err)
	}

	baseDir := ""
	if info, err := os.Stat(chartPath); err == nil && info.IsDir() {
		baseDir = chartPath
	}
	if err := d.attachMissingDependencies(ch, baseDir, 0); err != nil {
		return nil, err
	}
	return ch, nil
}

func (d Dependencies) attachMissingDependencies(ch *chart.Chart, baseDir string, depth int) error {
	if depth > maxDependencyDepth {
		return fmt.Errorf("chart %q has dependencies nested deeper than %d levels", ch.Name(), maxDependencyDepth)
	}
	if d.teachart && depth > 0 {
		if err := checkTeaChart(ch); err != nil {
			return err
		}
	}

	var dirs map[*byte]string
	if d.teachart && baseDir != "" && len(ch.Dependencies()) > 0 {
		dirs = vendoredDirs(ch, baseDir)
	}
	present := map[string]*chart.Chart{}
	for _, sub := range ch.Dependencies() {
		present[sub.Name()] = sub
		if d.teachart {
			subDir := vendoredDir(sub, dirs)
			if err := d.attachMissingDependencies(sub, subDir, depth+1); err != nil {
				return fmt.Errorf("cannot resolve dependency %q of chart %q: %w", sub.Name(), ch.Name(), err)
			}
		}
	}

	for _, dep := range ch.Metadata.Dependencies {
		sub := present[dep.Name]
		if sub == nil {
			var err error
			sub, err = d.resolve(ch, dep, baseDir, depth)
			if err != nil {
				return fmt.Errorf("cannot resolve dependency %q of chart %q: %w", shownDependency(dep.Name), ch.Name(), err)
			}
			// Separate aliased checkouts can have the same chart version but different Git tags.
			if d.teachart && dep.Alias != "" {
				sub.Metadata.Name = dep.Alias
				dep.Name = dep.Alias
			}
			ch.AddDependency(sub)
		}
		// Helm matches aliases by chart version, even for Git tags and vendored charts.
		if d.teachart {
			dep.Version = sub.Metadata.Version
		}
	}
	return nil
}

func shownDependency(name string) string {
	if public, ok := publicName(name); ok {
		return public
	}
	return "[hidden]"
}

func vendoredDir(ch *chart.Chart, dirs map[*byte]string) string {
	for _, file := range ch.Raw {
		if file.Name == "Chart.yaml" && len(file.Data) > 0 {
			return dirs[&file.Data[0]]
		}
	}
	return ""
}

func vendoredDirs(ch *chart.Chart, baseDir string) map[*byte]string {
	// Helm shares each unpacked file's byte slice with its parent. Identical metadata can come from different directories.
	dirs := make(map[*byte]string)
	for _, file := range ch.Raw {
		rel, ok := strings.CutPrefix(file.Name, "charts/")
		if !ok {
			continue
		}
		dir, name, _ := strings.Cut(rel, "/")
		if name == "Chart.yaml" && len(file.Data) > 0 {
			dirs[&file.Data[0]] = filepath.Join(baseDir, "charts", dir)
		}
	}
	return dirs
}

func (d Dependencies) resolve(ch *chart.Chart, dep *chart.Dependency, baseDir string, depth int) (*chart.Chart, error) {
	sub, dir, cleanup, err := d.fetchDependency(dep, lockedVersion(ch, dep), baseDir)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return nil, err
	}
	if d.teachart && sub.Name() != dep.Name {
		return nil, fmt.Errorf("fetched chart name %q does not match declared name %q", sub.Name(), dep.Name)
	}
	return sub, d.attachMissingDependencies(sub, dir, depth+1)
}

func checkTeaChart(sub *chart.Chart) error {
	var metadata *chart.File
	for _, file := range sub.Raw {
		if file.Name != "Chart.yaml" {
			continue
		}
		if metadata != nil {
			return fmt.Errorf("duplicate Chart.yaml entries in chart %q", sub.Name())
		}
		metadata = file
	}
	if metadata == nil {
		return fmt.Errorf("missing Chart.yaml in chart %q", sub.Name())
	}
	kind, err := chartType(metadata.Data)
	if err != nil {
		return err
	}
	if kind == TypeHelm {
		return fmt.Errorf("%q is a standard Helm chart, teachart charts can only depend on teachart charts", sub.Name())
	}
	return nil
}

func lockedVersion(ch *chart.Chart, dep *chart.Dependency) string {
	if ch.Lock == nil || strings.HasPrefix(strings.TrimSpace(dep.Repository), "git+") {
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

// fetchDependency can return a cleanup together with an error.
func (d Dependencies) fetchDependency(dep *chart.Dependency, version, baseDir string) (sub *chart.Chart, dir string, cleanup func(), err error) {
	repository := strings.TrimSpace(dep.Repository)
	s := d.Source
	scheme, err := repositoryScheme(repository, d.teachart, d.FetchGit != nil)
	if err != nil {
		return nil, "", nil, err
	}

	switch scheme {
	case "git+https", "git+ssh", "git+file":
		dir, cleanup, err = d.FetchGit(strings.TrimPrefix(repository, "git+"), version)
		if err != nil {
			return nil, "", cleanup, err
		}
		sub, err = loader.Load(dir)
		return sub, dir, cleanup, err
	case "file":
		if baseDir == "" {
			return nil, "", nil, fmt.Errorf("local dependency %q cannot be resolved without a chart directory", repository)
		}
		dir = filepath.Join(baseDir, filepath.FromSlash(strings.TrimPrefix(repository, "file://")))
		sub, err = loader.Load(dir)
		return sub, dir, nil, err
	case "oci":
		sub, err = fetchRemoteDependency(func() (string, error) {
			ref := strings.TrimSuffix(repository, "/") + "/" + dep.Name
			username, password := credentialsForHost(repository, s)
			return locateFromOCI(ref, version, username, password)
		})
	default:
		sub, err = fetchRemoteDependency(func() (string, error) {
			username, password := credentialsForHost(repository, s)
			return locateFromRepo(repository, dep.Name, version, username, password)
		})
	}
	return sub, "", nil, err
}

func repositoryScheme(repository string, teachart, allowGit bool) (string, error) {
	if repository == "" {
		return "", fmt.Errorf("not found in charts/ and no repository is declared")
	}
	scheme, _, hasScheme := strings.Cut(repository, "://")
	if hasScheme && strings.EqualFold(scheme, registry.OCIScheme) && strings.Contains(repository, "@") {
		return "", fmt.Errorf("invalid dependency URL, use command flags for credentials")
	}
	if hasScheme {
		switch scheme {
		case "file":
			return scheme, nil
		case "http", "https", "oci":
			if teachart {
				u, err := url.Parse(repository)
				if err != nil || u.User != nil {
					return "", fmt.Errorf("invalid dependency URL, use command flags for credentials")
				}
			}
			return scheme, nil
		case "git+https", "git+ssh", "git+file":
			if allowGit {
				return scheme, nil
			}
		}
	}
	shown := scheme
	// A leading @ marks a Helm repository alias such as @stable.
	if !query.HasScheme(repository) && strings.LastIndex(repository, "@") > 0 {
		shown = "[hidden]"
	}
	if teachart {
		return "", fmt.Errorf("repository %q is not supported, use file://, http(s)://, oci://, git+https://, git+ssh:// or git+file://", shown)
	}
	return "", fmt.Errorf("repository %q is not supported, use file://, http(s):// or oci://", shown)
}

func fetchRemoteDependency(locate func() (string, error)) (*chart.Chart, error) {
	located, err := locate()
	if err != nil {
		return nil, err
	}
	return loader.Load(located)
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
