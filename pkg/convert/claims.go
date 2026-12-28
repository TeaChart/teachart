// Copyright © 2026 TeaChart Authors

package convert

import (
	"fmt"
	"maps"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
)

// ManifestClaims returns the names of the PVCs in the pod of a Job, CronJob or Pod.
func ManifestClaims(manifest map[string]any) []string {
	pod, _ := manifest["spec"].(map[string]any)
	switch manifest["kind"] {
	case "Pod":
	case "CronJob":
		job, _ := pod["jobTemplate"].(map[string]any)
		pod, _ = job["spec"].(map[string]any)
		fallthrough
	case "Job":
		template, _ := pod["template"].(map[string]any)
		pod, _ = template["spec"].(map[string]any)
	default:
		return nil
	}
	var claims []string
	volumes, _ := pod["volumes"].([]any)
	for _, item := range volumes {
		volume, _ := item.(map[string]any)
		source, _ := volume["persistentVolumeClaim"].(map[string]any)
		if claim, _ := source["claimName"].(string); claim != "" {
			claims = append(claims, claim)
		}
	}
	return claims
}

func (c *converter) extendVolume(volume, key string, value any) {
	config := c.volumes[volume]
	ext, _ := config.Extensions[kubeKey].(map[string]any)
	if ext = maps.Clone(ext); ext == nil {
		ext = map[string]any{}
	}
	ext[key] = value
	config.Extensions = types.Extensions{kubeKey: ext}
	c.volumes[volume] = config
}

// recordClaimNames keeps the names of claims that manifests refer to, except those that a StatefulSet creates.
func (c *converter) recordClaimNames() {
	record := func(namespace, claim string) {
		name := c.volumeNames[claimOwner(namespace, claim)]
		if _, used := c.volumes[name]; used {
			c.extendVolume(name, "claimName", claim)
		}
	}
	for _, resources := range c.hookResources {
		for _, r := range resources {
			if r.source.kind == "PersistentVolumeClaim" {
				record(r.source.namespace, r.source.name)
			}
		}
	}
	for _, obj := range c.manifests {
		for _, claim := range ManifestClaims(obj.raw) {
			if owner, _ := c.statefulSetClaim(c.objectNamespace(obj), claim); owner == nil {
				record(c.objectNamespace(obj), claim)
			}
		}
	}
}

// recordClaims reports whether any volume comes from a PVC.
func (c *converter) recordClaims() bool {
	found := false
	for name := range c.volumes {
		if namespace, claim, ok := strings.Cut(c.reservedVolumes[name], claimOwner("", "")); ok {
			c.extendVolume(name, "claim", map[string]any{"namespace": namespace, "name": claim})
			found = true
		}
	}
	return found
}

// claimsConflict reports whether the conversion back to Helm would reject the claims. It must apply the same
// rules as checkClaims in pkg/tohelm.
func (c *converter) claimsConflict(mounted map[string]bool) bool {
	owners, names := map[string]map[string]bool{}, map[string]map[string]bool{}
	used, templates := map[string]bool{}, map[string]bool{}
	add := func(index map[string]map[string]bool, key, value string) {
		if index[key] == nil {
			index[key] = map[string]bool{}
		}
		index[key][value] = true
	}
	for _, obj := range c.manifests {
		if obj.kind == "PersistentVolumeClaim" {
			owner := claimOwner(c.objectNamespace(obj), obj.meta.Name)
			add(owners, obj.meta.Name, owner)
			add(names, owner, obj.meta.Name)
		}
		for _, claim := range ManifestClaims(obj.raw) {
			owner := claimOwner(c.objectNamespace(obj), claim)
			used[claim] = true
			add(owners, claim, owner)
			add(names, owner, claim)
		}
	}
	for _, w := range c.workloads {
		if w.stateful == nil {
			continue
		}
		for _, volume := range w.claimVolumes {
			templates[volume] = true
		}
		setName := ResourceName(w.stateful.Name)
		for _, template := range w.stateful.Spec.VolumeClaimTemplates {
			for ordinal := range max(w.statefulReplicas(), w.ordinal+1) {
				name := fmt.Sprintf("%s-%s-%d", template.Name, setName, ordinal)
				owner := claimOwner(w.namespace, fmt.Sprintf("%s-%s-%d", template.Name, w.stateful.Name, ordinal))
				used[name] = true
				add(owners, name, owner)
				if setName == w.stateful.Name {
					add(names, owner, name)
				}
			}
		}
	}
	for volume, config := range c.volumes {
		ext, _ := config.Extensions[kubeKey].(map[string]any)
		if !mounted[volume] || templates[volume] || ext["emptyDir"] == true {
			continue
		}
		owner := c.reservedVolumes[volume]
		name, fixed := ext["claimName"].(string)
		if !fixed {
			name = ResourceName(volume)
		}
		used[name] = true
		add(owners, name, owner)
		if _, claim, _ := strings.Cut(owner, claimOwner("", "")); !fixed && claim != volume {
			for other := range names[owner] {
				if other != name {
					return true
				}
			}
		}
	}
	for name := range used {
		if len(owners[name]) > 1 {
			return true
		}
	}
	return false
}
