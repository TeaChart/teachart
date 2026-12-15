// Copyright © 2024 TeaChart Authors

package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
)

const notManifestsHint = "rendered content is not Kubernetes manifests; maybe wrong --chart-type?"

type NotManifestsError struct {
	Source string
	Reason string
	Err    error
}

func (e *NotManifestsError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v: %s", e.Source, e.Reason, e.Err, notManifestsHint)
	}
	return fmt.Sprintf("%s: %s: %s", e.Source, e.Reason, notManifestsHint)
}

func (e *NotManifestsError) Unwrap() error { return e.Err }

var ErrNoDocuments = errors.New("no YAML documents")

// CheckManifests returns a *NotManifestsError when an input is not made of
// Kubernetes manifests, and ErrNoDocuments when there is nothing to check.
func CheckManifests(inputs []Input) error {
	objects, err := parseInputs(inputs)
	if err != nil {
		return err
	}
	if len(objects) == 0 {
		return ErrNoDocuments
	}
	return nil
}

type object struct {
	source string
	kind   string
	meta   metav1.ObjectMeta
	raw    map[string]any
}

func (o object) decode(out any) error {
	data, err := json.Marshal(o.raw)
	if err != nil {
		return fmt.Errorf("%s: %w", o.source, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: invalid %s %q: %w", o.source, o.kind, o.meta.Name, err)
	}
	return nil
}

func (o object) displayName() string {
	if o.meta.Name == "" {
		return "(unnamed)"
	}
	return o.meta.Name
}

func parseInputs(inputs []Input) ([]object, error) {
	var objects []object
	for _, input := range inputs {
		err := forEachDocument(input, func(raw map[string]any) error {
			parsed, err := expandDocument(input.Name, raw)
			if err != nil {
				return err
			}
			objects = append(objects, parsed...)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return objects, nil
}

func forEachDocument(input Input, visit func(raw map[string]any) error) error {
	decoder := k8syaml.NewYAMLToJSONDecoder(strings.NewReader(input.Content))
	for {
		var raw map[string]any
		err := decoder.Decode(&raw)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return &NotManifestsError{Source: input.Name, Reason: "cannot parse document", Err: err}
		}
		if len(raw) == 0 {
			continue
		}
		if err := visit(raw); err != nil {
			return err
		}
	}
}

var errStopWalking = errors.New("stop")

// ContainsManifest reports whether any document of the input has a top-level
// apiVersion and kind. Documents after a parse error are not inspected.
func ContainsManifest(input Input) bool {
	err := forEachDocument(input, func(raw map[string]any) error {
		apiVersion, _ := raw["apiVersion"].(string)
		kind, _ := raw["kind"].(string)
		if apiVersion != "" && kind != "" {
			return errStopWalking
		}
		return nil
	})
	return errors.Is(err, errStopWalking)
}

func expandDocument(source string, raw map[string]any) ([]object, error) {
	apiVersion, _ := raw["apiVersion"].(string)
	kind, _ := raw["kind"].(string)
	if apiVersion == "" || kind == "" {
		return nil, &NotManifestsError{Source: source, Reason: "document has no apiVersion or kind"}
	}

	if kind == "List" {
		items, _ := raw["items"].([]any)
		var objects []object
		for _, item := range items {
			itemRaw, ok := item.(map[string]any)
			if !ok {
				return nil, &NotManifestsError{Source: source, Reason: "List item is not an object"}
			}
			parsed, err := expandDocument(source, itemRaw)
			if err != nil {
				return nil, err
			}
			objects = append(objects, parsed...)
		}
		return objects, nil
	}

	obj := object{source: source, kind: kind, raw: raw}
	var header struct {
		Metadata metav1.ObjectMeta `json:"metadata"`
	}
	if err := obj.decode(&header); err != nil {
		return nil, err
	}
	obj.meta = header.Metadata
	return []object{obj}, nil
}
