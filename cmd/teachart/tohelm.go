// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/tohelm"
	"gopkg.in/yaml.v3"
)

func composeInput(opts *convertOptions, args []string) string {
	if opts.URL != "" || opts.helm.chartType != string(helmchart.TypeAuto) {
		return ""
	}
	ref := opts.Dir
	if ref == "" && len(args) > 0 {
		ref = args[0]
	}
	if ref == "" || strings.HasPrefix(ref, "oci://") {
		return ""
	}
	info, err := os.Stat(ref)
	if err != nil || !info.IsDir() {
		switch strings.ToLower(filepath.Ext(ref)) {
		case ".yaml", ".yml":
			return ref
		}
		return ""
	}
	if _, err := os.Stat(filepath.Join(ref, "Chart.yaml")); !os.IsNotExist(err) {
		return ""
	}
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		file := filepath.Join(ref, name)
		if info, err := os.Stat(file); err == nil && !info.IsDir() {
			return file
		}
	}
	return ""
}

func (opts *convertOptions) renderCompose(chart *resolvedChart, dir string) ([]string, error) {
	tea := opts.GetTeaChart()
	tea.TempDir = dir
	renderer, err := chart.teaChartEngine(tea, false)
	if err != nil {
		return nil, err
	}
	files, err := renderer.Render(opts.values, true)
	if err != nil {
		return nil, hintIfForced(chart, err)
	}
	if chart.forced {
		if err := checkTeachartOutput(files); err != nil {
			return nil, err
		}
	}
	return renderedConfigPaths(renderer, files)
}

func interpolationWarnings(w io.Writer) func(*loader.Options) {
	warned := map[string]bool{}
	replace := func(expr string, mapping template.Mapping, cfg *template.Config) (string, error) {
		value, applied, err := template.DefaultReplacementAppliedFunc(expr, mapping, cfg)
		if err == nil && !applied {
			name := strings.Trim(expr, "${}")
			if !warned[name] {
				_, _ = fmt.Fprintf(w, "WARNING: %s is not set, defaulting to a blank string\n", name)
				warned[name] = true
			}
		}
		return value, err
	}
	return func(o *loader.Options) {
		if o.Interpolate == nil {
			return
		}
		o.Interpolate.Substitute = func(s string, mapping template.Mapping) (string, error) {
			return template.SubstituteWithOptions(s, mapping, template.WithoutLogging, template.WithReplacementFunction(replace))
		}
	}
}

func runToHelm(ctx context.Context, cmd *cobra.Command, opts *convertOptions, input string, chart *resolvedChart) error {
	input, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	paths := []string{input}
	workingDir := filepath.Dir(input)
	if opts.ProjectDir != "" {
		workingDir = opts.ProjectDir
	}
	name := opts.ProjectName
	var renderDir string
	if chart != nil {
		renderDir, err = os.MkdirTemp("", "teachart-convert-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(renderDir) }()
		paths, err = opts.renderCompose(chart, renderDir)
		if err != nil {
			return err
		}
		workingDir = opts.GetProjectDir()
		name = opts.GetProjectName()
	} else {
		data, err := os.ReadFile(input)
		if err != nil {
			return err
		}
		var doc map[string]yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("%s is not a Compose file: %w", input, err)
		}
		if _, ok := doc["services"]; !ok {
			return fmt.Errorf("%s is not a Compose file: missing services", input)
		}
	}
	for _, flag := range []string{"publish-all", "kube-version"} {
		if cmd.Flags().Changed(flag) {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "WARNING: --%s has no effect for Compose to Helm conversion\n", flag)
		}
	}
	options, err := cli.NewProjectOptions(paths,
		cli.WithWorkingDirectory(workingDir), cli.WithName(name),
		cli.WithOsEnv, cli.WithEnvFiles(), cli.WithDotEnv,
		cli.WithDefaultProfiles(), cli.WithDiscardEnvFile,
		cli.WithLoadOptions(interpolationWarnings(cmd.ErrOrStderr())),
	)
	if err != nil {
		return err
	}
	project, missing, err := loadProject(ctx, options)
	if err != nil {
		return err
	}
	result, err := tohelm.Convert(project, renderDir)
	if err != nil {
		return err
	}
	warnings := &convert.Result{Warnings: result.Warnings}
	if len(missing) > 0 {
		warnings.Warnings = append(warnings.Warnings, convert.Warning{
			Kind:    convert.WarningNotice,
			Message: "ignored recorded startup order for missing services: " + strings.Join(missing, ", "),
		})
	}
	if err := checkStrict(opts.helm, warnings); err != nil {
		return err
	}
	printWarnings(cmd.ErrOrStderr(), warnings)
	output := opts.output
	if output == "" {
		output = project.Name + "-helm"
	}
	dir, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	target, err := checkOutputDir(dir, input, opts.force)
	if err != nil {
		return err
	}
	if err := result.Write(target); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), dir)
	return err
}

// loadProject also accepts composeOnlyDependsOn entries whose service was deleted, which the loader
// rejects even if they are optional. It returns the names of those services.
func loadProject(ctx context.Context, options *cli.ProjectOptions) (*types.Project, []string, error) {
	override, waits := resetUnknownWaits(options.ConfigPaths)
	if len(waits) == 0 {
		project, err := options.LoadProject(ctx)
		return project, nil, err
	}
	file, err := os.CreateTemp("", "teachart-*.yaml")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.WriteString(override)
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, nil, err
	}
	options.ConfigPaths = append(options.ConfigPaths, file.Name())
	project, err := options.LoadProject(ctx)
	if err != nil {
		return nil, nil, err
	}
	services := project.AllServices()
	missing := slices.DeleteFunc(waits, func(name string) bool {
		_, included := services[name]
		return included
	})
	return project, missing, nil
}

// resetUnknownWaits reads the files without the Compose loader, which would log its warnings twice.
// The loader reports unreadable files.
func resetUnknownWaits(paths []string) (override string, waits []string) {
	type service struct {
		DependsOn  yaml.Node `yaml:"depends_on"`
		Kubernetes struct {
			Recorded []string `yaml:"composeOnlyDependsOn"`
		} `yaml:"x-kubernetes"`
	}
	files := make([]map[string]service, len(paths))
	known := map[string]bool{}
	for i, name := range paths {
		data, err := os.ReadFile(name)
		if err != nil {
			return "", nil
		}
		var project struct{ Services map[string]service }
		if err := yaml.Unmarshal(data, &project); err != nil {
			return "", nil
		}
		files[i] = project.Services
		for key := range project.Services {
			known[key] = true
		}
	}
	resets := map[string]map[string]*yaml.Node{}
	for _, services := range files {
		for key, svc := range services {
			for _, name := range svc.Kubernetes.Recorded {
				if known[name] || !slices.ContainsFunc(svc.DependsOn.Content, func(n *yaml.Node) bool { return n.Value == name }) {
					continue
				}
				if resets[key] == nil {
					resets[key] = map[string]*yaml.Node{}
				}
				resets[key][name] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!reset", Value: "null"}
				waits = append(waits, name)
			}
		}
	}
	services := map[string]any{}
	for key, dependsOn := range resets {
		services[key] = map[string]any{"depends_on": dependsOn}
	}
	data, err := yaml.Marshal(map[string]any{"services": services})
	if err != nil {
		return "", nil
	}
	slices.Sort(waits)
	return string(data), slices.Compact(waits)
}
