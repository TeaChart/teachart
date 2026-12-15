// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"fmt"
	"io"
	"path"
	"runtime/debug"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/cli/values"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/releaseutil"
)

const (
	defaultNamespace = "default"
	notesFileName    = "NOTES.txt"
)

type RenderOptions struct {
	// ReleaseName is the compose project name.
	ReleaseName string
	// Namespace defaults to "default".
	Namespace string
	// KubeVersion overrides .Capabilities.KubeVersion; empty keeps Helm's default.
	KubeVersion string
	Values      values.Options
	// MergedValues replaces Values when the caller has already resolved the flags.
	MergedValues map[string]interface{}
}

type Manifest struct {
	// Name is the template path printed after "# Source: ", e.g. "mychart/templates/web.yaml".
	Name string
	// Content is a single YAML document.
	Content string
}

type Rendered struct {
	// Manifests are the regular manifests followed by the hooks, in `helm template` order.
	Manifests []Manifest
	// Notes is the rendered NOTES.txt of the root chart.
	Notes string
}

// Render gives the same result as `helm template <ReleaseName> <chart>`, without a cluster.
func Render(ch *chart.Chart, opts RenderOptions) (*Rendered, error) {
	if opts.ReleaseName == "" {
		return nil, fmt.Errorf("release name must not be empty")
	}
	if ch.Metadata.Type != "" && ch.Metadata.Type != "application" {
		return nil, fmt.Errorf("chart %q has type %q, only application charts can be rendered", ch.Name(), ch.Metadata.Type)
	}
	if err := checkDependencies(ch); err != nil {
		return nil, err
	}

	capabilities := chartutil.DefaultCapabilities.Copy()
	if opts.KubeVersion != "" {
		kubeVersion, err := chartutil.ParseKubeVersion(opts.KubeVersion)
		if err != nil {
			return nil, fmt.Errorf("invalid kube version %q: %w", opts.KubeVersion, err)
		}
		capabilities.KubeVersion = *kubeVersion
	} else {
		capabilities.KubeVersion = defaultKubeVersion()
	}
	if ch.Metadata.KubeVersion != "" && !chartutil.IsCompatibleRange(ch.Metadata.KubeVersion, capabilities.KubeVersion.String()) {
		return nil, fmt.Errorf("chart requires kubeVersion: %s which is incompatible with Kubernetes %s",
			ch.Metadata.KubeVersion, capabilities.KubeVersion.String())
	}

	userValues := opts.MergedValues
	if userValues == nil {
		var err error
		userValues, err = opts.Values.MergeValues(getter.All(cli.New()))
		if err != nil {
			return nil, err
		}
	}
	if err := chartutil.ProcessDependenciesWithMerge(ch, userValues); err != nil {
		return nil, err
	}

	namespace := opts.Namespace
	if namespace == "" {
		namespace = defaultNamespace
	}
	renderValues, err := chartutil.ToRenderValues(ch, userValues, chartutil.ReleaseOptions{
		Name:      opts.ReleaseName,
		Namespace: namespace,
		Revision:  1,
		IsInstall: true,
	}, capabilities)
	if err != nil {
		return nil, err
	}

	var renderEngine engine.Engine
	files, err := renderEngine.Render(ch, renderValues)
	if err != nil {
		return nil, err
	}

	notes := extractNotes(ch, files)
	hooks, manifests, err := releaseutil.SortManifests(files, capabilities.APIVersions, releaseutil.InstallOrder)
	if err != nil {
		return nil, err
	}

	rendered := &Rendered{Notes: notes}
	for _, m := range manifests {
		rendered.Manifests = append(rendered.Manifests, Manifest{Name: m.Name, Content: m.Content})
	}
	for _, hook := range hooks {
		rendered.Manifests = append(rendered.Manifests, Manifest{Name: hook.Path, Content: hook.Manifest})
	}
	return rendered, nil
}

func defaultKubeVersion() chartutil.KubeVersion {
	return kubeVersionFromBuildInfo(debug.ReadBuildInfo())
}

// Helm's linker flags use the original client-go version even with a module replacement.
func kubeVersionFromBuildInfo(info *debug.BuildInfo, ok bool) chartutil.KubeVersion {
	if !ok || info == nil {
		return chartutil.DefaultCapabilities.KubeVersion
	}
	for _, dep := range info.Deps {
		if dep.Path != "k8s.io/client-go" {
			continue
		}
		version, err := chartutil.ParseKubeVersion(dep.Version)
		if err != nil || version.Major != "0" {
			break
		}
		return chartutil.KubeVersion{Version: "v1." + version.Minor + ".0", Major: "1", Minor: version.Minor}
	}
	return chartutil.DefaultCapabilities.KubeVersion
}

func extractNotes(ch *chart.Chart, files map[string]string) string {
	rootNotes := path.Join(ch.Name(), "templates", notesFileName)
	notes := ""
	for name, content := range files {
		if !strings.HasSuffix(name, notesFileName) {
			continue
		}
		if name == rootNotes {
			notes = content
		}
		delete(files, name)
	}
	return notes
}

func checkDependencies(ch *chart.Chart) error {
	present := map[string]bool{}
	for _, sub := range ch.Dependencies() {
		present[sub.Name()] = true
	}
	var missing []string
	for _, dep := range ch.Metadata.Dependencies {
		if !present[dep.Name] {
			missing = append(missing, dep.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("found in Chart.yaml, but missing in charts/ directory: %s", strings.Join(missing, ", "))
	}
	return nil
}

// ManifestsYAML prints the manifests exactly like `helm template` prints them to stdout.
func (r *Rendered) ManifestsYAML() string {
	var out strings.Builder
	for _, m := range r.Manifests {
		writeManifest(&out, m)
	}
	return out.String()
}

func writeManifest(out io.Writer, m Manifest) {
	_, _ = fmt.Fprintf(out, "---\n# Source: %s\n%s\n", m.Name, m.Content)
}
