// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	core "k8s.io/api/core/v1"
	networking "k8s.io/api/networking/v1"
)

type tlsSecret struct {
	name, kind string
	data       map[string][]byte
	// preserved Secrets are part of the manifests.
	preserved bool
}

// readTLSSecrets reads the Secrets that Ingresses use. Those in the manifests take precedence.
func (b *builder) readTLSSecrets() error {
	b.preservedTLSSecrets()
	known := map[string]bool{}
	for _, m := range b.top.Manifests {
		if meta, ok := m["metadata"].(object); ok && m["kind"] == "Secret" {
			name, _ := meta["name"].(string)
			known[name] = true
		}
	}
	for _, key := range slices.Sorted(maps.Keys(b.project.Services)) {
		ext, err := xkube.DecodeService(key, b.project.Services[key].Extensions)
		if err != nil {
			return err
		}
		for _, saved := range ext.TLSSecrets {
			if known[saved.Name] {
				continue
			}
			known[saved.Name] = true
			b.preserved[saved.Name] = true
			secret := tlsSecret{name: saved.Name, kind: cmp.Or(saved.Type, string(core.SecretTypeTLS)), data: map[string][]byte{}}
			for _, item := range slices.Sorted(maps.Keys(saved.Data)) {
				source := saved.Data[item]
				cfg, ok := b.project.Secrets[source]
				if !ok || cfg.File == "" && cfg.Content == "" {
					b.warn(convert.WarningSkip, "%s: skipped key %s of TLS Secret %s, Compose secret %s has no file or content", key, item, saved.Name, source)
					continue
				}
				secret.data[item] = []byte(cfg.Content)
				if cfg.File != "" {
					if secret.data[item], err = readFile(b.source(cfg.File)); err != nil {
						return fmt.Errorf("services.%s: TLS Secret %s: %w", key, saved.Name, err)
					}
				}
			}
			if len(secret.data) > 0 {
				b.tlsSecrets = append(b.tlsSecrets, secret)
			}
		}
	}
	return nil
}

// preservedTLSSecrets finds the Secrets in the manifests that an Ingress names, except those of hooks,
// which Helm can delete while workloads still need them.
func (b *builder) preservedTLSSecrets() {
	used := map[string]bool{}
	for _, m := range b.top.Manifests {
		var ingress networking.Ingress
		if m["kind"] != "Ingress" || !decodeManifest(m, &ingress) {
			continue
		}
		for _, entry := range ingress.Spec.TLS {
			used[entry.SecretName] = true
		}
	}
	for _, m := range b.top.Manifests {
		var secret core.Secret
		if m["kind"] != "Secret" || !decodeManifest(m, &secret) || !used[secret.Name] || secret.Annotations["helm.sh/hook"] != "" {
			continue
		}
		data := map[string][]byte{}
		maps.Copy(data, secret.Data)
		for key, value := range secret.StringData {
			data[key] = []byte(value)
		}
		b.tlsSecrets = append(b.tlsSecrets, tlsSecret{name: secret.Name, data: data, preserved: true})
	}
}

func decodeManifest(m object, target any) bool {
	data, err := json.Marshal(m)
	return err == nil && json.Unmarshal(data, target) == nil
}

func (b *builder) addTLSSecrets() {
	for i, secret := range b.tlsSecrets {
		if secret.preserved {
			continue
		}
		data := object{}
		for key, content := range secret.data {
			data[key] = base64.StdEncoding.EncodeToString(content)
		}
		file := fmt.Sprintf("templates/tls-secret.%d.yaml", i)
		b.registerResource("v1", "Secret", secret.name, file)
		b.addFile(file, b.yaml(object{
			"apiVersion": "v1", "kind": "Secret", "metadata": object{"name": secret.name}, "type": secret.kind, "data": data,
		}))
	}
}

// tlsSecretItems finds a TLS Secret that contains all files, so that the chart does not repeat its key.
func (b *builder) tlsSecretItems(files map[string]mountedFile, dir bool) (string, []object) {
	for _, secret := range b.tlsSecrets {
		var items []object
		for _, file := range slices.Sorted(maps.Keys(files)) {
			for _, key := range slices.Sorted(maps.Keys(secret.data)) {
				if bytes.Equal(secret.data[key], files[file].data) {
					target := file
					if !dir {
						target = "file-0"
					}
					items = append(items, object{"key": key, "path": target, "mode": fileMode(file, files[file].mode)})
					break
				}
			}
		}
		if len(items) == len(files) {
			return secret.name, items
		}
	}
	return "", nil
}
