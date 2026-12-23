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
	"unicode/utf8"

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

type knownTLSSecret struct {
	tlsSecret
	service  string
	manifest bool
}

// readTLSSecrets reads the Secrets that Ingresses use. Edited files of the proxy change those in the manifests.
func (b *builder) readTLSSecrets() error {
	manifests, known := map[string]object{}, map[string]knownTLSSecret{}
	for _, m := range b.top.Manifests {
		if meta, ok := m["metadata"].(object); ok && m["kind"] == "Secret" {
			name, _ := meta["name"].(string)
			manifests[name] = m
		}
	}
	for _, key := range slices.Sorted(maps.Keys(b.project.Services)) {
		ext, err := xkube.DecodeService(key, b.project.Services[key].Extensions)
		if err != nil {
			return err
		}
		for _, saved := range ext.TLSSecrets {
			manifest := manifests[saved.Name]
			if manifest != nil && !saved.Manifest {
				return fmt.Errorf("services.%s: TLS Secret %s and the Secret of the same name in x-kubernetes.manifests are different resources, for example from different namespaces; a chart cannot contain both", key, saved.Name)
			}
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
			if first, ok := known[saved.Name]; ok {
				// Compose files merged by hand can have several proxies with the same Secret.
				if first.service != key && first.manifest == saved.Manifest && first.kind == secret.kind && maps.EqualFunc(first.data, secret.data, bytes.Equal) {
					continue
				}
				return fmt.Errorf("services.%s: tlsSecrets has another Secret named %s, for example from a different namespace; a chart cannot contain both", key, saved.Name)
			}
			known[saved.Name] = knownTLSSecret{tlsSecret: secret, service: key, manifest: saved.Manifest}
			switch {
			case manifest != nil:
				updateManifest(manifest, slices.Collect(maps.Keys(saved.Data)), secret.data)
			case len(secret.data) > 0:
				b.tlsSecrets = append(b.tlsSecrets, secret)
			}
		}
	}
	b.preservedTLSSecrets()
	return nil
}

// updateManifest sets the given keys of a Secret and removes those without content.
func updateManifest(m object, keys []string, content map[string][]byte) {
	var secret core.Secret
	_ = decodeManifest(m, &secret)
	data, _ := m["data"].(object)
	text, _ := m["stringData"].(object)
	for _, key := range keys {
		value, found := content[key]
		current, isText := secret.StringData[key]
		if !isText {
			current = string(secret.Data[key])
		}
		if found && current == string(value) {
			continue
		}
		delete(data, key)
		if found && isText && utf8.Valid(value) {
			text[key] = string(value)
			continue
		}
		delete(text, key)
		if !found {
			continue
		}
		if data == nil {
			data = object{}
			m["data"] = data
		}
		data[key] = base64.StdEncoding.EncodeToString(value)
	}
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
