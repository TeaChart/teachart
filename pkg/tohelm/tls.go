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

// readTLSSecrets reads the Secrets that Ingresses use. Edited files of the proxy change those in the manifests.
func (b *builder) readTLSSecrets() error {
	manifests, known := map[string]object{}, map[string]tlsSecret{}
	for _, m := range b.top.Manifests {
		if meta, ok := m["metadata"].(object); ok && m["kind"] == "Secret" {
			name, _ := meta["name"].(string)
			// The proxy uses an ordinary Secret, or else that of an install hook.
			if previous := manifests[name]; previous == nil || len(manifestHooks(m)) == 0 || len(manifestHooks(previous)) > 0 && hasInstallHook(m) {
				manifests[name] = m
			}
		}
	}
	type entry struct {
		service string
		xkube.TLSSecret
	}
	var entries []entry
	for _, key := range slices.Sorted(maps.Keys(b.project.Services)) {
		ext, err := xkube.DecodeService(key, b.project.Services[key].Extensions)
		if err != nil {
			return err
		}
		for _, saved := range ext.TLSSecrets {
			entries = append(entries, entry{key, saved})
		}
	}
	// Entries that belong to a manifest come first, because their files can be newer than it.
	slices.SortStableFunc(entries, func(x, y entry) int {
		if x.Manifest == y.Manifest {
			return 0
		}
		if x.Manifest {
			return -1
		}
		return 1
	})
	namespaces := b.ingressSecretNamespaces()
	for _, saved := range entries {
		secret := tlsSecret{name: saved.Name, kind: cmp.Or(saved.Type, string(core.SecretTypeTLS)), data: map[string][]byte{}}
		manifest := manifests[saved.Name]
		if manifest != nil && !saved.Manifest && len(manifestHooks(manifest)) > 0 {
			// Helm allows an ordinary Secret next to the hook one, but not from another namespace.
			meta, _ := manifest["metadata"].(object)
			namespace, _ := meta["namespace"].(string)
			if slices.Equal(namespaces[saved.Name], []string{namespace}) {
				manifest = nil
			}
		}
		if manifest != nil && saved.Manifest {
			secret = manifestSecret(manifest)
		}
		for _, item := range slices.Sorted(maps.Keys(saved.Data)) {
			source := saved.Data[item]
			cfg, ok := b.project.Secrets[source]
			if !ok || cfg.File == "" && cfg.Content == "" {
				b.warn(convert.WarningSkip, "%s: skipped key %s of TLS Secret %s, Compose secret %s has no file or content", saved.service, item, saved.Name, source)
				delete(secret.data, item)
				continue
			}
			secret.data[item] = []byte(cfg.Content)
			if cfg.File != "" {
				content, err := readFile(b.source(cfg.File))
				if err != nil {
					return fmt.Errorf("services.%s: TLS Secret %s: %w", saved.service, saved.Name, err)
				}
				secret.data[item] = content
			}
		}
		same, exists := known[saved.Name]
		if !exists && manifest != nil && !saved.Manifest {
			same, exists = manifestSecret(manifest), true
		}
		if exists {
			if same.kind != secret.kind || !maps.EqualFunc(same.data, secret.data, bytes.Equal) {
				return fmt.Errorf("services.%s: TLS Secret %s differs from another Secret of the same name, for example from a different namespace or because only one of them was edited; a chart cannot contain both", saved.service, saved.Name)
			}
			continue
		}
		known[saved.Name] = secret
		b.preserved[saved.Name] = true
		switch {
		case manifest != nil:
			updateManifest(manifest, slices.Collect(maps.Keys(saved.Data)), secret.data)
		case len(secret.data) > 0:
			b.tlsSecrets = append(b.tlsSecrets, secret)
		}
	}
	b.preservedTLSSecrets(namespaces)
	return nil
}

func manifestSecret(m object) tlsSecret {
	var secret core.Secret
	_ = decodeManifest(m, &secret)
	data := map[string][]byte{}
	maps.Copy(data, secret.Data)
	for key, value := range secret.StringData {
		data[key] = []byte(value)
	}
	return tlsSecret{name: secret.Name, kind: cmp.Or(string(secret.Type), string(core.SecretTypeOpaque)), data: data, preserved: true}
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

// ingressSecretNamespaces returns the distinct namespaces of the Ingresses that name each Secret.
func (b *builder) ingressSecretNamespaces() map[string][]string {
	namespaces := map[string][]string{}
	for _, m := range b.top.Manifests {
		var ingress networking.Ingress
		if m["kind"] != "Ingress" || !decodeManifest(m, &ingress) {
			continue
		}
		for _, entry := range ingress.Spec.TLS {
			if !slices.Contains(namespaces[entry.SecretName], ingress.Namespace) {
				namespaces[entry.SecretName] = append(namespaces[entry.SecretName], ingress.Namespace)
			}
		}
	}
	return namespaces
}

// preservedTLSSecrets finds the Secrets in the manifests that an Ingress names, except those of hooks,
// which Helm can delete while workloads still need them.
func (b *builder) preservedTLSSecrets(used map[string][]string) {
	for _, m := range b.top.Manifests {
		var secret core.Secret
		if m["kind"] != "Secret" || !decodeManifest(m, &secret) || used[secret.Name] == nil || secret.Annotations["helm.sh/hook"] != "" {
			continue
		}
		b.tlsSecrets = append(b.tlsSecrets, manifestSecret(m))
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
