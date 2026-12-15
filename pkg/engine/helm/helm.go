// Copyright © 2024 TeaChart Authors

package helm

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/values"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	helm_engine "helm.sh/helm/v3/pkg/engine"
)

type Helm struct {
	engine          *helm_engine.Engine
	chart           *chart.Chart
	hasDependencies bool

	teachart *values.TeaChart
}

func New(chartDir string, teachart *values.TeaChart, strict bool, deps helmchart.Dependencies) (*Helm, error) {
	chart, err := deps.LoadTeaChart(chartDir)
	if err != nil {
		return nil, err
	}
	teachart.Metadata = chart.Metadata

	return &Helm{
		engine: &helm_engine.Engine{
			Strict: strict,
		},
		chart:           chart,
		hasDependencies: len(chart.Dependencies()) > 0,
		teachart:        teachart,
	}, nil
}

func (h *Helm) getRenderValues(userValues map[string]interface{}) (chartutil.Values, error) {
	if err := chartutil.ProcessDependenciesWithMerge(h.chart, userValues); err != nil {
		return nil, err
	}
	top := map[string]interface{}{}
	values, err := chartutil.CoalesceValues(h.chart, userValues)
	if err != nil {
		return top, err
	}

	if err := chartutil.ValidateAgainstSchema(h.chart, values); err != nil {
		errFmt := "values don't meet the specifications of the schema(s) in the following chart(s):\n%s"
		return top, fmt.Errorf(errFmt, err.Error())
	}
	top["Values"] = values
	return top, nil
}

func (h *Helm) save(files map[string]string) error {
	type destination struct {
		source string
		path   string
	}
	outputs := make(map[string]destination, len(files))
	for fileName, content := range files {
		if len(content) == 0 {
			continue
		}

		path := h.getSavePath(fileName)
		if strings.EqualFold(path, release.Path(h.teachart.TempDir)) {
			return fmt.Errorf("template %s conflicts with the release record", fileName)
		}
		key := path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if other, ok := outputs[key]; ok {
			return fmt.Errorf("templates %q and %q both write to %q", other.source, fileName, path)
		}
		outputs[key] = destination{source: fileName, path: path}
	}
	for key, output := range outputs {
		for dir := filepath.Dir(key); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if other, ok := outputs[dir]; ok {
				return fmt.Errorf("templates %q and %q require %q as both a file and a directory", other.source, output.source, other.path)
			}
		}
	}
	for _, output := range outputs {
		path := output.path
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		perm := fs.FileMode(0644)
		if filepath.Ext(path) == ".sh" {
			perm = 0755
		}
		if err := os.WriteFile(path, []byte(files[output.source]), perm); err != nil {
			return err
		}
	}
	return nil
}

func (h *Helm) GetConfigPaths(files map[string]string) []string {
	paths := make([]string, 0, len(files))
	var children []string
	prefix := h.chart.Name() + "/charts/"
	for fileName, data := range files {
		if len(data) == 0 {
			continue
		}
		path := h.getSavePath(fileName)
		ext := filepath.Ext(path)
		if ext == ".yaml" || ext == ".yml" {
			if strings.HasPrefix(fileName, prefix) {
				children = append(children, path)
			} else {
				paths = append(paths, path)
			}
		}
	}
	if h.hasDependencies {
		slices.Sort(paths)
		slices.Sort(children)
	}
	return append(paths, children...)
}

func (h *Helm) getSavePath(fileName string) string {
	rel := strings.TrimPrefix(fileName, h.chart.Name()+"/")
	dir := h.teachart.TempDir
	for strings.HasPrefix(rel, "charts/") {
		name, rest, _ := strings.Cut(strings.TrimPrefix(rel, "charts/"), "/")
		dir = filepath.Join(dir, "charts", name)
		rel = rest
	}
	return filepath.Join(dir, strings.TrimPrefix(rel, "templates/"))
}
