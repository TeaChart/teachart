// Copyright © 2024 TeaChart Authors

// Package convert turns rendered Kubernetes manifests into a docker compose project.
package convert

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"gopkg.in/yaml.v3"
)

const (
	composeFileName = "compose.yaml"
	filesDirName    = "files"
)

// Input is one rendered template; Content may hold several YAML documents.
type Input struct {
	Name    string
	Content string
}

type Options struct {
	ProjectName string
	// Namespace is used for Service DNS aliases; empty means "default".
	Namespace string
	// PublishAll also publishes ClusterIP Services as port:targetPort.
	PublishAll bool
	// PreviousVolumeOwners maps Compose volume names to owner keys from the previous release.
	PreviousVolumeOwners map[string]string
}

type WarningKind int

const (
	// WarningSkip means a resource or field was dropped; it counts for --strict.
	WarningSkip WarningKind = iota
	WarningNotice
	WarningConflict
)

type Warning struct {
	Kind    WarningKind
	Message string
}

type File struct {
	// Path is relative to the output directory and uses forward slashes.
	Path    string
	Content []byte
	Mode    os.FileMode
}

type ServiceIdentity struct {
	// Workload is namespace/kind/name. Ordinal is nil unless the workload was expanded.
	Workload  string
	Ordinal   *int
	Container string
	Init      bool
}

type Result struct {
	Project  *types.Project
	Files    []File
	Warnings []Warning
	// VolumeOwners retains previous names even when their volumes are absent from Project.
	VolumeOwners      map[string]string
	ServiceIdentities map[string]ServiceIdentity
}

// Convert maps all documents of inputs to a compose project and validates it
// with the compose loader.
func Convert(inputs []Input, opts Options) (*Result, error) {
	objects, err := parseInputs(inputs)
	if err != nil {
		return nil, err
	}

	c := newConverter(opts)
	for _, obj := range objects {
		if err := c.collect(obj); err != nil {
			return nil, err
		}
	}
	if err := c.convertWorkloads(); err != nil {
		return nil, err
	}
	c.applyServices()
	c.addPreInstallDependencies()
	c.reportPortConflicts()
	c.reportSkipped()

	result := &Result{
		Project:           c.project(),
		Files:             c.sortedFiles(),
		Warnings:          c.warnings,
		VolumeOwners:      c.volumeOwners(),
		ServiceIdentities: c.serviceIdentities,
	}
	content, err := result.MarshalYAML()
	if err != nil {
		return nil, err
	}
	if err := validate(content); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Result) Skipped() []Warning {
	var skipped []Warning
	for _, w := range r.Warnings {
		if w.Kind == WarningSkip {
			skipped = append(skipped, w)
		}
	}
	return skipped
}

// MarshalYAML renders compose.yaml with sorted keys. Dollar signs are escaped
// so that compose does not interpolate resolved values when loading the file.
func (r *Result) MarshalYAML() ([]byte, error) {
	raw, err := r.Project.MarshalYAML()
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	escapeDollars(&doc)

	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(&doc); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func escapeDollars(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" {
		node.Value = strings.ReplaceAll(node.Value, "$", "$$")
	}
	for i, child := range node.Content {
		// Compose interpolates values only. CRD schemas can contain literal keys such as $ref.
		if node.Kind == yaml.MappingNode && i%2 == 0 {
			continue
		}
		escapeDollars(child)
	}
}

// Write writes compose.yaml and the auxiliary files into dir, creating it if
// needed. Secret files get mode 0600 where the platform supports it.
func (r *Result) Write(dir string) error {
	content, err := r.MarshalYAML()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, composeFileName), content, 0o644); err != nil {
		return err
	}
	for _, file := range r.Files {
		target := filepath.Join(dir, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := writeFile(target, file.Content, file.Mode); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(path string, content []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, content, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func validate(content []byte) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return err
	}
	details := types.ConfigDetails{
		WorkingDir:  workingDir,
		ConfigFiles: []types.ConfigFile{{Filename: composeFileName, Content: content}},
		Environment: types.Mapping{},
	}
	if _, err := loader.LoadWithContext(context.Background(), details); err != nil {
		return fmt.Errorf("generated compose project is invalid: %w", err)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
