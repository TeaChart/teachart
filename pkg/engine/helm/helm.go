// Copyright © 2024 TeaChart Authors

package helm

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/sirupsen/logrus"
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

func foldedPath(path string) string {
	return strings.Map(func(r rune) rune {
		key := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			key = min(key, next)
		}
		return key
	}, path)
}

func (h *Helm) Outputs(files map[string]string) ([]release.File, error) {
	type template struct {
		source   string
		chartDir string
	}
	outputs := make(map[string]template, len(files))
	folded := make(map[string]template)
	conflict := func(path, chartDir string) (template, bool) {
		if other, ok := outputs[path]; ok || !h.hasDependencies {
			return other, ok
		}
		other, ok := folded[foldedPath(path)]
		return other, ok && other.chartDir != chartDir
	}
	for fileName, content := range files {
		if len(content) == 0 {
			continue
		}

		chartDir, path := h.saveDestination(fileName)
		if strings.EqualFold(path, release.Path(h.teachart.TempDir)) {
			return nil, fmt.Errorf("template %s conflicts with the release record", fileName)
		}
		if h.isHistoryPath(path) {
			return nil, fmt.Errorf("template %s conflicts with the release history", fileName)
		}
		if other, ok := conflict(path, chartDir); ok {
			return nil, fmt.Errorf("templates %q and %q both write to %q", other.source, fileName, path)
		}
		output := template{source: fileName, chartDir: chartDir}
		outputs[path] = output
		if h.hasDependencies {
			folded[foldedPath(path)] = output
		}
	}
	for path, output := range outputs {
		for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if other, ok := conflict(dir, output.chartDir); ok {
				return nil, fmt.Errorf("templates %q and %q require %q as both a file and a directory", other.source, output.source, dir)
			}
		}
	}
	result := make([]release.File, 0, len(outputs))
	for path, output := range outputs {
		rel, err := filepath.Rel(h.teachart.TempDir, path)
		if err != nil {
			return nil, err
		}
		file := release.File{Path: filepath.ToSlash(rel), Content: []byte(files[output.source]), Mode: 0644}
		if filepath.Ext(path) == ".sh" {
			file.Mode = 0755
		}
		if err := file.CheckPath(); err != nil {
			return nil, fmt.Errorf("template %s: %w", output.source, err)
		}
		result = append(result, file)
	}
	slices.SortFunc(result, func(a, b release.File) int { return cmp.Compare(a.Path, b.Path) })
	return result, nil
}

func (h *Helm) isHistoryPath(path string) bool {
	history := release.HistoryPath(h.teachart.TempDir)
	for dir := path; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if strings.EqualFold(dir, history) {
			return true
		}
	}
	return false
}

// WriteFiles writes regular files in place, so that containers which mount a single file see the change.
func WriteFiles(tempDir string, files []release.File) error {
	for _, file := range files {
		if err := file.CheckPath(); err != nil {
			return err
		}
		if !file.Mode.IsRegular() {
			return fmt.Errorf("cannot write %q: not a regular file", file.Path)
		}
	}
	for _, file := range files {
		path := filepath.Join(tempDir, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		existing, statErr := os.Stat(path)
		if err := os.WriteFile(path, file.Content, file.Mode.Perm()); err != nil {
			return err
		}
		if statErr != nil {
			continue
		}
		// Only the owner may change the mode, but others may be able to write the file.
		if err := syncExecutable(path, existing.Mode().Perm(), file.Mode.Perm()); err != nil {
			logrus.Warnf("cannot make %s executable: %s", path, err)
		}
	}
	return nil
}

func syncExecutable(path string, current, want fs.FileMode) error {
	if current&0100 == want&0100 {
		return nil
	}
	if want&0100 == 0 {
		// Mounts without Unix modes report every file as executable and may refuse to change that.
		_ = os.Chmod(path, current&^0111)
		return nil
	}
	// Only who may read the file may execute it, which keeps the user's umask.
	return os.Chmod(path, current|current&0444>>2&want)
}

func (h *Helm) GetConfigPaths(files map[string]string) []string {
	paths := make([]string, 0, len(files))
	var children []string
	prefix := h.chart.Name() + "/charts/"
	for fileName, data := range files {
		if len(data) == 0 {
			continue
		}
		_, path := h.saveDestination(fileName)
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

func (h *Helm) saveDestination(fileName string) (chartDir, path string) {
	rel := strings.TrimPrefix(fileName, h.chart.Name()+"/")
	dir := h.teachart.TempDir
	for strings.HasPrefix(rel, "charts/") {
		name, rest, _ := strings.Cut(strings.TrimPrefix(rel, "charts/"), "/")
		dir = filepath.Join(dir, "charts", name)
		rel = rest
	}
	return dir, filepath.Join(dir, strings.TrimPrefix(rel, "templates/"))
}
