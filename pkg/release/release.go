// Copyright © 2024 TeaChart Authors

package release

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yp05327/teachart/pkg/helmchart"
)

const (
	FileName      = "teachart-release.json"
	SchemaVersion = 1
)

var ErrNotFound = errors.New("no teachart release found")

type Release struct {
	SchemaVersion     int                        `json:"schemaVersion"`
	Project           string                     `json:"project"`
	Revision          int                        `json:"revision"`
	InstalledAt       time.Time                  `json:"installedAt"`
	UpdatedAt         time.Time                  `json:"updatedAt"`
	Chart             Chart                      `json:"chart"`
	Helm              Helm                       `json:"helm"`
	Services          []string                   `json:"services"`
	ServiceIdentities map[string]ServiceIdentity `json:"serviceIdentities,omitempty"`
	VolumeOwners      map[string]string          `json:"volumeOwners,omitempty"`
	Values            map[string]interface{}     `json:"values"`
}

type ServiceIdentity struct {
	Workload  string `json:"workload"`
	Ordinal   *int   `json:"ordinal,omitempty"`
	Container string `json:"container"`
	Init      bool   `json:"init,omitempty"`
}

type Chart struct {
	Ref            string `json:"ref"`
	Dir            bool   `json:"dir"`
	Source         string `json:"source"`
	RepoURL        string `json:"repoURL"`
	ChartType      string `json:"chartType"`
	DetectedType   string `json:"detectedType"`
	Version        string `json:"version"`
	Commit         string `json:"commit"`
	ResolvedCommit string `json:"resolvedCommit"`
	Name           string `json:"name"`
	ChartVersion   string `json:"chartVersion"`
	AppVersion     string `json:"appVersion"`
}

type Helm struct {
	Namespace   string `json:"namespace"`
	KubeVersion string `json:"kubeVersion"`
	PublishAll  bool   `json:"publishAll"`
	Strict      bool   `json:"strict"`
}

func Path(tempDir string) string {
	return filepath.Join(tempDir, FileName)
}

func Read(tempDir string) (*Release, error) {
	path := Path(tempDir)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w in %s", ErrNotFound, tempDir)
	}
	if err != nil {
		return nil, err
	}
	var r Release
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&r); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, fmt.Errorf("decode %s: unexpected trailing data", path)
	}
	if r.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported schemaVersion %d in %s", r.SchemaVersion, path)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("invalid release in %s: %w", path, err)
	}
	if _, err := normalizeNumbers(r.Values); err != nil {
		return nil, fmt.Errorf("decode values in %s: %w", path, err)
	}
	return &r, nil
}

func (r *Release) validate() error {
	switch {
	case strings.TrimSpace(r.Project) == "":
		return errors.New("project is required")
	case r.Revision < 1:
		return errors.New("revision must be at least 1")
	case r.InstalledAt.IsZero():
		return errors.New("installedAt is required")
	case r.UpdatedAt.IsZero():
		return errors.New("updatedAt is required")
	case strings.TrimSpace(r.Chart.Ref) == "":
		return errors.New("chart.ref is required")
	case strings.TrimSpace(r.Chart.Name) == "":
		return errors.New("chart.name is required")
	case strings.TrimSpace(r.Chart.ChartVersion) == "":
		return errors.New("chart.chartVersion is required")
	}
	if _, err := helmchart.ParseChartType(r.Chart.ChartType); err != nil {
		return fmt.Errorf("chart.chartType: %w", err)
	}
	switch helmchart.ChartType(r.Chart.DetectedType) {
	case helmchart.TypeHelm, helmchart.TypeTeaChart:
	default:
		return errors.New("chart.detectedType must be helm or teachart")
	}
	switch r.Chart.Source {
	case "repo":
		u, err := url.Parse(r.Chart.RepoURL)
		if err != nil || u.Scheme == "" {
			return errors.New("chart.repoURL must be a URL with a scheme for repo sources")
		}
		if (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() == "" {
			return errors.New("chart.repoURL requires a hostname for HTTP and HTTPS")
		}
	case "git":
		if strings.TrimSpace(r.Chart.ResolvedCommit) == "" {
			return errors.New("chart.resolvedCommit is required for git sources")
		}
	case "local":
		if !filepath.IsAbs(r.Chart.Ref) {
			return errors.New("chart.ref must be an absolute path for local sources")
		}
	case "oci":
	default:
		return errors.New("chart.source must be git, local, repo or oci")
	}
	return nil
}

func normalizeNumbers(value any) (any, error) {
	switch v := value.(type) {
	case json.Number:
		if strings.ContainsAny(v.String(), ".eE") {
			return v.Float64()
		}
		return v.Int64()
	case map[string]any:
		for key, item := range v {
			normalized, err := normalizeNumbers(item)
			if err != nil {
				return nil, err
			}
			v[key] = normalized
		}
	case []any:
		for i, item := range v {
			normalized, err := normalizeNumbers(item)
			if err != nil {
				return nil, err
			}
			v[i] = normalized
		}
	}
	return value, nil
}

func encodeValue(value any) any {
	switch v := value.(type) {
	case float64:
		n := strconv.FormatFloat(v, 'g', -1, 64)
		if !strings.ContainsAny(n, ".eE") {
			n += ".0"
		}
		return json.Number(n)
	case map[string]any:
		return encodeValues(v)
	case []any:
		items := slices.Clone(v)
		for i, item := range v {
			items[i] = encodeValue(item)
		}
		return items
	default:
		return value
	}
}

func encodeValues(values map[string]any) map[string]any {
	encoded := maps.Clone(values)
	for key, value := range values {
		encoded[key] = encodeValue(value)
	}
	return encoded
}

func Write(tempDir string, r *Release) error {
	if r == nil {
		return errors.New("cannot write a nil release")
	}
	record := *r
	record.SchemaVersion = SchemaVersion
	record.Values = encodeValues(r.Values)
	if err := os.MkdirAll(tempDir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(tempDir, FileName+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err := json.NewEncoder(f).Encode(&record); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", Path(tempDir), err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), Path(tempDir))
}

func Remove(tempDir string) error {
	err := os.Remove(Path(tempDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func CleanDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to clean %s: expected a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != FileName {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func MergeValues(base, override map[string]interface{}) map[string]interface{} {
	merged := make(map[string]interface{}, len(base))
	mergeInto(merged, base)
	mergeInto(merged, override)
	return merged
}

func mergeInto(dst, src map[string]interface{}) {
	for key, value := range src {
		dst[key] = mergeValue(dst[key], value)
	}
}

func mergeValue(base, override interface{}) interface{} {
	switch v := override.(type) {
	case map[string]interface{}:
		m, _ := base.(map[string]interface{})
		if m == nil {
			m = make(map[string]interface{}, len(v))
		}
		mergeInto(m, v)
		return m
	case []interface{}:
		items := make([]interface{}, len(v))
		for i, item := range v {
			items[i] = mergeValue(nil, item)
		}
		return items
	default:
		return v
	}
}
