// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/tohelm"
	"github.com/yp05327/teachart/pkg/xkube"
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
	for _, flag := range []string{"publish-all", "kube-version", "ingress", "ingress-http-port", "ingress-https-port"} {
		if cmd.Flags().Changed(flag) {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "WARNING: --%s has no effect for Compose to Helm conversion\n", flag)
		}
	}
	load := func(warnings io.Writer, consistency bool, overrides ...string) (*types.Project, error) {
		options, err := cli.NewProjectOptions(slices.Concat(paths, overrides),
			cli.WithWorkingDirectory(workingDir), cli.WithName(name),
			cli.WithOsEnv, cli.WithEnvFiles(), cli.WithDotEnv,
			cli.WithDefaultProfiles(), cli.WithDiscardEnvFile,
			cli.WithLoadOptions(interpolationWarnings(warnings)),
			cli.WithConsistency(consistency),
			cli.WithLoadOptions(func(o *loader.Options) {
				o.SkipResolveEnvironment = !consistency
				o.SkipResolveLabels = !consistency
			}),
		)
		if err != nil {
			return nil, err
		}
		return options.LoadProject(ctx)
	}
	project, missing, err := loadProject(load, cmd.ErrOrStderr())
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
	if err := result.Write(target, release.FileName, release.HistoryDirName); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), dir)
	return err
}

type loadFunc func(warnings io.Writer, consistency bool, overrides ...string) (*types.Project, error)

// loadProject also accepts composeOnlyDependsOn entries whose service was deleted, which the loader
// rejects even if they are optional. It returns the names of those services.
func loadProject(load loadFunc, warnings io.Writer) (*types.Project, []string, error) {
	var override string
	var missing []string
	if unchecked, err := probeProject(load); err == nil {
		override, missing = resetMissingWaits(unchecked)
	}
	if len(missing) == 0 {
		project, err := load(warnings, true)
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
	project, err := load(warnings, true, file.Name())
	return project, missing, err
}

// probeProject loads the project silently, without the consistency check and the env and label files,
// whose errors would otherwise hide the missing waits.
func probeProject(load loadFunc) (*types.Project, error) {
	logger := logrus.StandardLogger()
	formatter := logger.Formatter
	silent := &silentFormatter{}
	defer func() {
		logger.SetFormatter(formatter)
		for _, message := range silent.once {
			logger.Warning(message)
		}
	}()
	logger.SetFormatter(silent)
	return load(io.Discard, false)
}

// silentFormatter drops log entries, but keeps the warnings which the loader logs only once per
// process, as the next load does not repeat them.
type silentFormatter struct{ once []string }

func (f *silentFormatter) Format(entry *logrus.Entry) ([]byte, error) {
	if strings.Contains(entry.Message, "the attribute `version` is obsolete") {
		f.once = append(f.once, entry.Message)
	}
	return nil, nil
}

// resetMissingWaits also resets the missing dependencies of a service with an invalid x-kubernetes,
// so that the conversion reports that error.
func resetMissingWaits(project *types.Project) (override string, missing []string) {
	services := project.AllServices()
	var out strings.Builder
	out.WriteString("services:\n")
	for _, key := range slices.Sorted(maps.Keys(project.Services)) {
		service := project.Services[key]
		ext, err := xkube.DecodeService(key, service.Extensions)
		var resets strings.Builder
		for name := range service.DependsOn {
			if _, exists := services[name]; !exists && (err != nil || slices.Contains(ext.ComposeOnlyDependsOn, name)) {
				fmt.Fprintf(&resets, "      %q: !reset null\n", name)
				missing = append(missing, name)
			}
		}
		if resets.Len() > 0 {
			fmt.Fprintf(&out, "  %q:\n    depends_on:\n%s", key, resets.String())
		}
	}
	slices.Sort(missing)
	return out.String(), slices.Compact(missing)
}
