// Copyright © 2024 TeaChart Authors

package cmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/pkg/errors"
	"github.com/spf13/pflag"
	"github.com/yp05327/teachart/internal/query"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/engine"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
	teaValues "github.com/yp05327/teachart/pkg/values"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/cli/values"
)

type helmOptions struct {
	// outputDir is where the project will be written, empty if it is only printed.
	outputDir string
	// linked skips the check for symlink support, which writes to outputDir or the system temp directory.
	linked bool
	// recordedSource is the source in the release record, empty unless upgrading.
	recordedSource         string
	previousVolumeOwners   map[string]string
	previousSubPathVolumes map[string][]string

	chartType   string
	namespace   string
	kubeVersion string
	publishAll  bool
	strict      bool

	ingress          bool
	ingressHTTPPort  int
	ingressHTTPSPort int
}

func addHelmFlags(f *pflag.FlagSet, h *helmOptions) {
	addChartTypeFlag(f, h)
	addHelmRenderFlags(f, h)
}

func addChartTypeFlag(f *pflag.FlagSet, h *helmOptions) {
	f.StringVar(&h.chartType, "chart-type", string(helmchart.TypeAuto), "chart type: auto, helm or teachart. auto detects the type from Chart.yaml")
}

func addHelmRenderFlags(f *pflag.FlagSet, h *helmOptions) {
	f.StringVar(&h.namespace, "namespace", "default", "namespace of the Helm release, used by standard Helm charts")
	f.StringVar(&h.kubeVersion, "kube-version", "", "Kubernetes version used for .Capabilities.KubeVersion, used by standard Helm charts")
	f.BoolVar(&h.publishAll, "publish-all", false, "also publish ClusterIP services to the host as port:targetPort, used by standard Helm charts")
	f.BoolVar(&h.strict, "strict", false, "fail if any resource or field of a standard Helm chart is skipped")
	f.BoolVar(&h.ingress, "ingress", false, "add a reverse proxy that serves the Ingress hosts and paths on this machine, used by standard Helm charts")
	f.IntVar(&h.ingressHTTPPort, "ingress-http-port", 80, "host port of the --ingress proxy for HTTP")
	f.IntVar(&h.ingressHTTPSPort, "ingress-https-port", 443, "host port of the --ingress proxy for HTTPS, only used if an Ingress has TLS hosts")
}

// checkIngress must run after the release record is applied, which may enable Ingress.
func (h *helmOptions) checkIngress(flags *pflag.FlagSet) error {
	for _, port := range []struct {
		flag  string
		value int
	}{{"ingress-http-port", h.ingressHTTPPort}, {"ingress-https-port", h.ingressHTTPSPort}} {
		if !h.ingress {
			if flags.Changed(port.flag) {
				return fmt.Errorf("--%s requires --ingress", port.flag)
			}
			continue
		}
		if port.value < 1 || port.value > 65535 {
			return fmt.Errorf("invalid --%s %d: expected a port from 1 to 65535", port.flag, port.value)
		}
	}
	return nil
}

type resolvedChart struct {
	metadata *chart.Metadata
	values   map[string]interface{}
	path     string
	// repoPath is the root of the Git repository that holds path, empty for other sources.
	repoPath  string
	chartType helmchart.ChartType
	source    helmchart.Source
	fetchGit  helmchart.GitFetcher
	kind      helmchart.SourceKind
	// forced is true when --chart-type was set to helm or teachart.
	forced bool
}

func (c *resolvedChart) teaChartEngine(tea *teaValues.TeaChart, strict bool) (engine.RenderEngine, error) {
	deps := helmchart.Dependencies{Source: c.source, FetchGit: c.fetchGit}
	renderEngine, err := engine.NewRenderEngine(c.path, tea, strict, deps)
	if err != nil {
		return nil, hintIfForced(c, errors.Wrap(err, "Create helm engine error"))
	}
	return renderEngine, nil
}

func gitFetcher(ctx context.Context, global *options.GlobalOptions, source repo.DependencySource) helmchart.GitFetcher {
	return func(remote, version string) (string, func(), error) {
		cache, err := global.DependencyCacheDir()
		if err != nil {
			return "", nil, err
		}
		if err := os.MkdirAll(cache, 0700); err != nil {
			return "", nil, err
		}
		return source.Fetch(ctx, cache, remote, version)
	}
}

// resolveKind trusts a recorded remote source, because a data directory may have the same name as the chart.
func resolveKind(source helmchart.Source, recorded string) (helmchart.SourceKind, error) {
	for _, kind := range []helmchart.SourceKind{helmchart.SourceRepo, helmchart.SourceOCI, helmchart.SourceGit} {
		if recorded == kind.String() {
			return kind, nil
		}
	}
	kind := source.Kind()
	if recorded != "" && kind.String() != recorded {
		return kind, fmt.Errorf("chart source changed: recorded %s, resolved %s", recorded, kind)
	}
	return kind, nil
}

func resolveChart(ctx context.Context, global *options.GlobalOptions, chart *options.ChartOptions, h *helmOptions, args []string, usage, checkoutFailedMsg string) (*resolvedChart, error) {
	wantedType, err := helmchart.ParseChartType(h.chartType)
	if err != nil {
		return nil, err
	}

	source, err := chartSource(chart, args, usage)
	if err != nil {
		return nil, err
	}

	kind, err := resolveKind(source, h.recordedSource)
	if err != nil {
		return nil, err
	}
	var path, repoPath string
	var gitSource repo.DependencySource
	switch {
	case kind == helmchart.SourceGit && chart.Dir != "":
		path, repoPath = chart.Dir, chart.Dir
	case kind == helmchart.SourceGit:
		var ref repo.ChartRef
		if ref, err = parseChartName(source.Ref); err != nil {
			return nil, err
		}
		source.Ref = ref.String()
		repoPath, gitSource, err = checkoutGitChart(ctx, global, chart, source.Ref, checkoutFailedMsg)
		path = filepath.Join(repoPath, filepath.FromSlash(ref.Dir))
	default:
		path, err = helmchart.Locate(ctx, source, kind)
	}
	if err != nil {
		return nil, err
	}

	chartType := wantedType
	if wantedType == helmchart.TypeAuto {
		chartType, err = helmchart.DetectType(path)
		if err != nil {
			return nil, err
		}
	}
	return &resolvedChart{
		path:      path,
		repoPath:  repoPath,
		chartType: chartType,
		source:    source,
		fetchGit:  gitFetcher(ctx, global, gitSource),
		kind:      kind,
		forced:    wantedType != helmchart.TypeAuto,
	}, nil
}

func chartSource(chart *options.ChartOptions, args []string, usage string) (helmchart.Source, error) {
	ref := chart.Dir
	if ref == "" {
		if len(args) == 0 {
			return helmchart.Source{}, fmt.Errorf("should provide a repo name or a dir path to the teachart repo\n\nUsage:%s", usage)
		}
		ref = args[0]
	}
	source := helmchart.Source{
		Ref:      ref,
		RepoURL:  chart.URL,
		Version:  chart.Version,
		Username: chart.UserName,
		Password: chart.Password,
	}
	return source, source.Validate()
}

func repoNotFoundError(manager *repo.Manager, name string) error {
	return withLegacyErr(manager, fmt.Errorf("repo `%s` does not exist. use `repo add` to add it first", name))
}

// parseChartName leaves URLs whole, which are not accepted as the name of a chart.
func parseChartName(name string) (repo.ChartRef, error) {
	if strings.Contains(name, "://") {
		return repo.ChartRef{Repo: name}, nil
	}
	return repo.ParseChartRef(name)
}

// checkRootChart fails only if the added repo has charts in subdirectories instead.
func checkRootChart(manager *repo.Manager, name string) error {
	charts, err := manager.SubChartRefs(name)
	if err != nil || len(charts) == 0 {
		return nil
	}
	return fmt.Errorf("repo `%s` has no chart in its root, use one of:\n%s", name, chartRefList(charts))
}

func chartRefList(charts []string) string {
	lines := make([]string, len(charts))
	for i, ref := range charts {
		lines[i] = "  " + printable(ref)
	}
	return strings.Join(lines, "\n")
}

func invalidRepoNameError(name string) error {
	if query.HasBareCredentials(name) {
		return fmt.Errorf("%w: the given chart is neither an existing path nor a valid repo name", repo.ErrInvalidName)
	}
	return fmt.Errorf("%w: %q", repo.ErrInvalidName, query.PublicURL(name))
}

// checkoutGitChart returns the root of the repository, even if name selects a chart below it.
func checkoutGitChart(ctx context.Context, global *options.GlobalOptions, chart *options.ChartOptions, name, failedMsg string) (path string, source repo.DependencySource, err error) {
	ref, err := parseChartName(name)
	if err != nil {
		return "", source, err
	}
	name = ref.Repo
	manager, err := newRepoManager(global)
	if err != nil {
		return "", source, err
	}
	authMethod, err := chart.GetAuthMethod()
	if err != nil {
		return "", source, err
	}
	err = manager.Checkout(ctx, name, authMethod, repo.CheckOutOptions{
		Version: chart.Version,
		Commit:  chart.Commit,
		Debug:   global.Debug,
		Dir:     ref.Dir,
	})
	if ref.Dir == "" {
		// Older versions may have a chart in the root, even if the default branch has none.
		missing := errors.Is(err, git.ErrTagNotFound)
		if err == nil {
			found, rootErr := manager.HasRootChart(name)
			missing = rootErr == nil && !found
		}
		if missing {
			if listErr := checkRootChart(manager, name); listErr != nil {
				return "", source, listErr
			}
		}
	}
	if err != nil {
		if errors.Is(err, repo.ErrRepoNotFound) {
			return "", source, repoNotFoundError(manager, name)
		}
		if errors.Is(err, repo.ErrInvalidName) {
			err = invalidRepoNameError(name)
		}
		return "", source, errors.Wrap(err, failedMsg)
	}
	path, err = manager.Path(name)
	if err != nil {
		return "", source, err
	}
	if authMethod != nil {
		remote, err := repo.NewClient(path, repo.NewClientOptions{}).GetRemote()
		if err != nil {
			return "", source, err
		}
		if urls := remote.Config().URLs; len(urls) > 0 {
			source = repo.DependencySource{Origin: urls[0], Auth: authMethod}
		}
	}
	return path, source, nil
}

func wrongChartTypeError(forced helmchart.ChartType, err error) error {
	return fmt.Errorf("%w; the chart type may be wrong (forced --chart-type %s), try --chart-type auto", err, forced)
}

func renderHelmChart(chart *resolvedChart, global *options.GlobalOptions, h *helmOptions, valueOpts values.Options) (*helmchart.Rendered, error) {
	loaded, err := helmchart.Load(chart.path, chart.source)
	if err != nil {
		return nil, hintIfForced(chart, err)
	}
	chart.metadata = loaded.Metadata
	rendered, err := helmchart.Render(loaded, helmchart.RenderOptions{
		ReleaseName:  global.GetProjectName(),
		Namespace:    h.namespace,
		KubeVersion:  h.kubeVersion,
		Values:       valueOpts,
		MergedValues: chart.values,
	})
	if err != nil {
		return nil, hintIfForced(chart, err)
	}
	return rendered, nil
}

func hintIfForced(chart *resolvedChart, err error) error {
	if chart.forced {
		return wrongChartTypeError(chart.chartType, err)
	}
	return err
}

func checkRenderedManifests(chart *resolvedChart, rendered *helmchart.Rendered) error {
	if !chart.forced {
		return nil
	}
	err := convert.CheckManifests(manifestInputs(rendered))
	var notManifests *convert.NotManifestsError
	if errors.As(err, &notManifests) {
		return wrongChartTypeError(chart.chartType,
			fmt.Errorf("%s: %s: rendered content is not Kubernetes manifests", notManifests.Source, notManifests.Reason))
	}
	return nil
}

func manifestInputs(rendered *helmchart.Rendered) []convert.Input {
	inputs := make([]convert.Input, 0, len(rendered.Manifests))
	for _, manifest := range rendered.Manifests {
		inputs = append(inputs, convert.Input{Name: manifest.Name, Content: manifest.Content})
	}
	return inputs
}
func convertHelmChart(chart *resolvedChart, global *options.GlobalOptions, h *helmOptions, valueOpts values.Options) (*helmchart.Rendered, *convert.Result, error) {
	rendered, err := renderHelmChart(chart, global, h, valueOpts)
	if err != nil {
		return nil, nil, err
	}
	result, err := convert.Convert(manifestInputs(rendered), convert.Options{
		ProjectName:            global.GetProjectName(),
		Namespace:              h.namespace,
		PublishAll:             h.publishAll,
		PreviousVolumeOwners:   h.previousVolumeOwners,
		PreviousSubPathVolumes: h.previousSubPathVolumes,
		NoSymlinks:             !h.linked && !convert.SymlinksSupported(cmp.Or(h.outputDir, os.TempDir())),
		Ingress:                h.ingress,
		IngressHTTPPort:        h.ingressHTTPPort,
		IngressHTTPSPort:       h.ingressHTTPSPort,
	})
	if err != nil {
		return nil, nil, err
	}
	if err := checkStrict(h, result); err != nil {
		return nil, nil, err
	}
	return rendered, result, nil
}

func checkStrict(h *helmOptions, result *convert.Result) error {
	if !h.strict {
		return nil
	}
	skipped := result.Skipped()
	if len(skipped) == 0 {
		return nil
	}
	var message strings.Builder
	fmt.Fprintf(&message, "--strict: %d kind(s) of resources or fields were skipped:", len(skipped))
	for _, warning := range skipped {
		message.WriteString("\n  - " + warning.Message)
	}
	return errors.New(message.String())
}

func printWarnings(w io.Writer, result *convert.Result) {
	for _, warning := range result.Warnings {
		_, _ = fmt.Fprintf(w, "WARNING: %s\n", warning.Message)
	}
}

func checkTeachartOutput(files map[string]string) error {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		ext := filepath.Ext(name)
		if (ext != ".yaml" && ext != ".yml") || strings.TrimSpace(files[name]) == "" {
			continue
		}
		if convert.ContainsManifest(convert.Input{Name: name, Content: files[name]}) {
			return wrongChartTypeError(helmchart.TypeTeaChart,
				fmt.Errorf("%s: rendered content is Kubernetes manifests", name))
		}
	}
	return nil
}
