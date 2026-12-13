// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/pflag"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
	"helm.sh/helm/v3/pkg/cli/values"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
)

type helmOptions struct {
	chartType   string
	namespace   string
	kubeVersion string
	publishAll  bool
	strict      bool
}

func addHelmFlags(f *pflag.FlagSet, h *helmOptions) {
	f.StringVar(&h.chartType, "chart-type", string(helmchart.TypeAuto), "chart type: auto, helm or teachart. auto detects the type from Chart.yaml")
	f.StringVar(&h.namespace, "namespace", "default", "namespace of the Helm release, used by standard Helm charts")
	f.StringVar(&h.kubeVersion, "kube-version", "", "Kubernetes version used for .Capabilities.KubeVersion, used by standard Helm charts")
	f.BoolVar(&h.publishAll, "publish-all", false, "also publish ClusterIP services to the host as port:targetPort, used by standard Helm charts")
	f.BoolVar(&h.strict, "strict", false, "fail if any resource or field of a standard Helm chart is skipped")
}

type resolvedChart struct {
	path      string
	chartType helmchart.ChartType
	source    helmchart.Source
	// forced is true when --chart-type was set to helm or teachart.
	forced bool
}

func resolveChart(ctx context.Context, global *options.GlobalOptions, chart *options.ChartOptions, h *helmOptions, args []string, usage string) (*resolvedChart, error) {
	wantedType, err := helmchart.ParseChartType(h.chartType)
	if err != nil {
		return nil, err
	}

	ref := chart.Dir
	if ref == "" {
		if len(args) == 0 {
			return nil, fmt.Errorf("should provide a repo name or a dir path to the teachart repo\n\nUsage:%s", usage)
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
	if err := source.Validate(); err != nil {
		return nil, err
	}

	var path string
	switch {
	case source.Kind() == helmchart.SourceGit && chart.Dir != "":
		path = chart.Dir
	case source.Kind() == helmchart.SourceGit:
		path, err = checkoutGitChart(ctx, global, chart, ref)
	default:
		path, err = helmchart.Locate(ctx, source)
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
		chartType: chartType,
		source:    source,
		forced:    wantedType != helmchart.TypeAuto,
	}, nil
}

func checkoutGitChart(ctx context.Context, global *options.GlobalOptions, chart *options.ChartOptions, name string) (string, error) {
	repoPath := filepath.Join(global.GetInstallDir(), app.DefaultRepoDir)
	manager := repo.NewManager(repoPath, app.DefaultRemoteName)
	if err := manager.Init(); err != nil {
		return "", err
	}
	authMethod, err := chart.GetAuthMethod()
	if err != nil {
		return "", err
	}
	if err := manager.Checkout(ctx, name, authMethod, repo.CheckOutOptions{
		Version: chart.Version,
		Commit:  chart.Commit,
		Debug:   global.Debug,
	}); err != nil {
		return "", fmt.Errorf("Repo checkout failed: %w", err)
	}
	return filepath.Join(repoPath, name), nil
}

func wrongChartTypeError(forced helmchart.ChartType, err error) error {
	return fmt.Errorf("%w; the chart type may be wrong (forced --chart-type %s), try --chart-type auto", err, forced)
}

func renderHelmChart(chart *resolvedChart, global *options.GlobalOptions, h *helmOptions, valueOpts values.Options) (*helmchart.Rendered, error) {
	loaded, err := helmchart.Load(chart.path, chart.source)
	if err != nil {
		return nil, hintIfForced(chart, err)
	}
	rendered, err := helmchart.Render(loaded, helmchart.RenderOptions{
		ReleaseName: global.GetProjectName(),
		Namespace:   h.namespace,
		KubeVersion: h.kubeVersion,
		Values:      valueOpts,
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
	for _, manifest := range rendered.Manifests {
		documents, err := decodeDocuments(manifest.Content)
		if err != nil {
			return wrongChartTypeError(chart.chartType, fmt.Errorf("%s: %w", manifest.Name, err))
		}
		for _, document := range documents {
			if !hasAPIVersionAndKind(document) {
				return wrongChartTypeError(chart.chartType,
					fmt.Errorf("%s: rendered content is not Kubernetes manifests", manifest.Name))
			}
		}
	}
	return nil
}

func convertHelmChart(chart *resolvedChart, global *options.GlobalOptions, h *helmOptions, valueOpts values.Options) (*helmchart.Rendered, *convert.Result, error) {
	rendered, err := renderHelmChart(chart, global, h, valueOpts)
	if err != nil {
		return nil, nil, err
	}
	inputs := make([]convert.Input, 0, len(rendered.Manifests))
	for _, manifest := range rendered.Manifests {
		inputs = append(inputs, convert.Input{Name: manifest.Name, Content: manifest.Content})
	}
	result, err := convert.Convert(inputs, convert.Options{
		ProjectName: global.GetProjectName(),
		Namespace:   h.namespace,
		PublishAll:  h.publishAll,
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
		fmt.Fprintf(w, "WARNING: %s\n", warning.Message)
	}
}

// checkTeachartOutput rejects rendered files that hold Kubernetes manifests.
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
		documents, err := decodeDocuments(files[name])
		if err != nil {
			continue
		}
		for _, document := range documents {
			if hasAPIVersionAndKind(document) {
				return wrongChartTypeError(helmchart.TypeTeaChart,
					fmt.Errorf("%s: rendered content is Kubernetes manifests", name))
			}
		}
	}
	return nil
}

func decodeDocuments(content string) ([]map[string]any, error) {
	decoder := k8syaml.NewYAMLToJSONDecoder(strings.NewReader(content))
	var documents []map[string]any
	for {
		var document map[string]any
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return documents, nil
		}
		if err != nil {
			return nil, err
		}
		if len(document) > 0 {
			documents = append(documents, document)
		}
	}
}

func hasAPIVersionAndKind(document map[string]any) bool {
	apiVersion, _ := document["apiVersion"].(string)
	kind, _ := document["kind"].(string)
	return apiVersion != "" && kind != ""
}
