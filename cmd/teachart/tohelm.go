// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/engine"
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
	renderer, err := engine.NewRenderEngine(chart.path, tea, true)
	if err != nil {
		return nil, hintIfForced(chart, err)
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
	project, err := options.LoadProject(ctx)
	if err != nil {
		return err
	}
	result, err := tohelm.Convert(project, renderDir)
	if err != nil {
		return err
	}
	warnings := &convert.Result{Warnings: result.Warnings}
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
	if err := prepareOutputDir(dir, input, opts.force); err != nil {
		return err
	}
	if err := result.Write(dir); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), dir)
	return err
}
