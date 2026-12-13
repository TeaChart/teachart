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
		decoder := k8syaml.NewYAMLToJSONDecoder(strings.NewReader(input.Content))
		for {
			var raw map[string]any
			err := decoder.Decode(&raw)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("%s: cannot parse document: %w: %s", input.Name, err, notManifestsHint)
			}
			if len(raw) == 0 {
				continue
			}
			parsed, err := expandDocument(input.Name, raw)
			if err != nil {
				return nil, err
			}
			objects = append(objects, parsed...)
		}
	}
	return objects, nil
}

func expandDocument(source string, raw map[string]any) ([]object, error) {
	apiVersion, _ := raw["apiVersion"].(string)
	kind, _ := raw["kind"].(string)
	if apiVersion == "" || kind == "" {
		return nil, fmt.Errorf("%s: document has no apiVersion or kind: %s", source, notManifestsHint)
	}

	if kind == "List" {
		items, _ := raw["items"].([]any)
		var objects []object
		for _, item := range items {
			itemRaw, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s: List item is not an object: %s", source, notManifestsHint)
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
