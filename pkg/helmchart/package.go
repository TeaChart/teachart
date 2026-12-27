// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
)

// Package archives the TeaChart chart in chartDir into destination and returns the archive's absolute path.
func Package(chartDir, destination string) (string, error) {
	info, err := os.Stat(chartDir)
	if err != nil {
		return "", fmt.Errorf("cannot package chart: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cannot package chart: %s is not a directory", chartDir)
	}
	ch, err := loader.LoadDir(chartDir)
	if err != nil {
		return "", fmt.Errorf("cannot load chart %s: %w", chartDir, err)
	}
	if err := checkPackage(ch, "package"); err != nil {
		return "", err
	}

	destination, err = filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return "", fmt.Errorf("cannot create destination directory: %w", err)
	}
	target := filepath.Join(destination, fmt.Sprintf("%s-%s.tgz", ch.Name(), ch.Metadata.Version))
	if err := writePackage(target, ch); err != nil {
		return "", fmt.Errorf("cannot write package %s: %w", target, err)
	}
	return target, nil
}

// checkPackage reports errors for action, which is also the Helm command to use for a standard Helm chart.
func checkPackage(ch *chart.Chart, action string) error {
	// Helm only rejects backslashes on Windows, but reads them as path separators in archives everywhere.
	if strings.Contains(ch.Name(), `\`) {
		return fmt.Errorf("chart name %q is invalid", ch.Name())
	}
	for _, file := range ch.Raw {
		// Helm rejects archives with root entries starting with "..", even if they are not parent references.
		if strings.Contains(file.Name, `\`) || strings.HasPrefix(file.Name, "..") {
			return fmt.Errorf("file name %q in chart %q is invalid", file.Name, ch.Name())
		}
		if file.Name != "Chart.yaml" {
			continue
		}
		kind, err := chartType(file.Data)
		if err != nil {
			return fmt.Errorf("cannot parse Chart.yaml of chart %q: %w", ch.Name(), err)
		}
		if kind == TypeHelm {
			return fmt.Errorf("%q is a standard Helm chart, use `helm %s` instead", ch.Name(), action)
		}
	}
	// A package used as a dependency is already one level below its parent.
	if limit := maxDependencyDepth - 1; vendoredLevels(ch) > limit {
		return fmt.Errorf("charts/ can contain at most %d levels of nested charts, so the package can be used as a dependency", limit)
	}
	return checkPackageDependencies(ch, action)
}

func vendoredLevels(ch *chart.Chart) int {
	levels := 0
	for _, sub := range ch.Dependencies() {
		levels = max(levels, 1+vendoredLevels(sub))
	}
	return levels
}

func checkPackageDependencies(ch *chart.Chart, action string) error {
	present := map[string]bool{}
	for _, sub := range ch.Dependencies() {
		present[sub.Name()] = true
		err := checkTeaChart(sub)
		if err == nil {
			err = checkPackageDependencies(sub, action)
		}
		if err != nil {
			return fmt.Errorf("cannot %s dependency %q of chart %q: %w", action, sub.Name(), ch.Name(), err)
		}
	}
	for _, dep := range ch.Metadata.Dependencies {
		if present[dep.Name] {
			continue
		}
		scheme, err := repositoryScheme(strings.TrimSpace(dep.Repository), true, true)
		if err == nil && scheme == "file" {
			err = fmt.Errorf("local dependencies cannot be resolved from a package, put the chart in charts/ first")
		}
		if err != nil {
			return fmt.Errorf("cannot %s dependency %q of chart %q: %w", action, dep.Name, ch.Name(), err)
		}
	}
	return nil
}

func writePackage(target string, ch *chart.Chart) (err error) {
	file, err := os.CreateTemp(filepath.Dir(target), ".teachart-package-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}()

	if err := writeChartFiles(file, ch); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	// Helm's archive loader rejects some file and chart names that LoadDir accepts.
	if _, err := loader.LoadFile(file.Name()); err != nil {
		return fmt.Errorf("packaged chart cannot be loaded: %w", err)
	}
	// CreateTemp makes the file private, but a web server must be able to read the package.
	if err := os.Chmod(file.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(file.Name(), target)
}

func writeChartFiles(w io.Writer, ch *chart.Chart) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	now := time.Now()
	for _, file := range ch.Raw {
		header := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     ch.Name() + "/" + file.Name,
			Mode:     0o644,
			Size:     int64(len(file.Data)),
			ModTime:  now,
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if _, err := tw.Write(file.Data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
