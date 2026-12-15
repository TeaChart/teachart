// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"sigs.k8s.io/yaml"
)

type ChartType string

const (
	TypeAuto     ChartType = "auto"
	TypeHelm     ChartType = "helm"
	TypeTeaChart ChartType = "teachart"
)

func ParseChartType(s string) (ChartType, error) {
	switch ChartType(s) {
	case TypeAuto, TypeHelm, TypeTeaChart:
		return ChartType(s), nil
	}
	return "", fmt.Errorf("invalid chart type %q, valid values are: %s, %s, %s", s, TypeAuto, TypeHelm, TypeTeaChart)
}

// DetectType reads the raw Chart.yaml because Helm's loader defaults a missing apiVersion to v1.
func DetectType(chartPath string) (ChartType, error) {
	info, err := os.Stat(chartPath)
	if err != nil {
		return "", fmt.Errorf("cannot detect chart type: %w", err)
	}

	var raw []byte
	if info.IsDir() {
		raw, err = os.ReadFile(filepath.Join(chartPath, "Chart.yaml"))
	} else {
		raw, err = readChartYAMLFromArchive(chartPath)
	}
	if err != nil {
		return "", fmt.Errorf("cannot detect chart type of %s: %w", chartPath, err)
	}

	kind, err := chartType(raw)
	if err != nil {
		return "", fmt.Errorf("cannot parse Chart.yaml of %s: %w", chartPath, err)
	}
	return kind, nil
}

func chartType(raw []byte) (ChartType, error) {
	var meta struct {
		APIVersion string `json:"apiVersion"`
	}
	if err := yaml.Unmarshal(raw, &meta); err != nil {
		return "", err
	}
	if meta.APIVersion != "" {
		return TypeHelm, nil
	}
	return TypeTeaChart, nil
}

func readChartYAMLFromArchive(archivePath string) ([]byte, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()

	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil, errors.New("no Chart.yaml found in archive")
		}
		if err != nil {
			return nil, err
		}
		name := path.Clean(strings.ReplaceAll(header.Name, "\\", "/"))
		if path.Base(name) == "Chart.yaml" && strings.Count(name, "/") == 1 {
			return io.ReadAll(reader)
		}
	}
}
