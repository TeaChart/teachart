// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
)

const (
	hookAnnotation       = "helm.sh/hook"
	hookWeightAnnotation = "helm.sh/hook-weight"
	hookDeleteAnnotation = "helm.sh/hook-delete-policy"
)

// splitAnnotation returns the sorted values of a list in an annotation of m.
func splitAnnotation(m object, name string) []string {
	meta, _ := m["metadata"].(object)
	annotations, _ := meta["annotations"].(object)
	value, _ := annotations[name].(string)
	var list []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.ToLower(strings.TrimSpace(item)); item != "" {
			list = append(list, item)
		}
	}
	slices.Sort(list)
	return slices.Compact(list)
}

func manifestHooks(m object) []string { return splitAnnotation(m, hookAnnotation) }

func hasInstallHook(m object) bool {
	return slices.ContainsFunc(manifestHooks(m), func(hook string) bool { return strings.HasSuffix(hook, "-install") })
}

func (b *builder) readHooks() {
	b.hookClaims, b.ordinaryClaims, b.hookJobs = map[string][]object{}, map[string]bool{}, map[string]bool{}
	for _, m := range b.top.Manifests {
		if len(manifestHooks(m)) == 0 {
			continue
		}
		meta, _ := m["metadata"].(object)
		name, _ := meta["name"].(string)
		switch m["kind"] {
		case "PersistentVolumeClaim":
			b.hookClaims[name] = append(b.hookClaims[name], m)
		case "Job":
			b.hookJobs[name] = true
		}
	}
}

// renameHookedJobs renames generated Jobs that share their name with a hook Job. Helm would delete them
// before it runs the hook, and then fail to update the hook Job to the generated one.
func (b *builder) renameHookedJobs(names map[string]string) {
	for _, key := range slices.Sorted(maps.Keys(b.units)) {
		u := b.units[key]
		if u.key != key || !u.once() || u.nested || !b.hookJobs[u.name] {
			continue
		}
		base := u.name + "-install"
		name := dns(base)
		for i := 2; names[name] != "" || b.hookJobs[name]; i++ {
			name = dns(fmt.Sprintf("%s-%d", base, i))
		}
		b.warn(convert.WarningNotice, "renamed Job %s to %s, a hook Job has the same name", u.name, name)
		names[name] = names[u.name]
		u.name = name
	}
}

// usesHookClaim reports whether the manifests contain the claim of the volume.
func (b *builder) usesHookClaim(u *unit, key, name string, v xkube.Volume) (bool, error) {
	claims := b.hookClaims[name]
	if len(claims) == 0 {
		return false, nil
	}
	if v.ClaimName != name {
		return false, fmt.Errorf("volume %s and a hook in the manifests both map to PVC %s; if they are the same claim, set claimName to %s in x-kubernetes of the volume", key, name, name)
	}
	// The volume has the spec of an ordinary claim, which the original chart contained next to the hook.
	if v.Size != "" || len(v.AccessModes) > 0 {
		return false, nil
	}
	if slices.ContainsFunc(claims, func(m object) bool { return !lastingClaim(m) }) {
		b.ordinaryClaims[name] = true
		b.warn(convert.WarningNotice, "PVC %s: removed its Helm hook, because %s needs the claim outside of that hook", name, u.key)
	}
	return true, nil
}

// lastingClaim reports whether Helm creates the hook claim before ordinary resources and then keeps it.
// Every other hook replaces the claim, or creates it too late.
func lastingClaim(m object) bool {
	return slices.Equal(manifestHooks(m), []string{"pre-install"}) &&
		!slices.Contains(splitAnnotation(m, hookDeleteAnnotation), "hook-succeeded")
}

// restoredManifests returns the manifests for the chart. Of the hook claims that must be ordinary ones,
// it keeps one per name, preferably that of an install hook.
func (b *builder) restoredManifests() []object {
	b.keepAccounts()
	kept := map[string]object{}
	for name := range b.ordinaryClaims {
		claims := b.hookClaims[name]
		kept[name] = claims[max(0, slices.IndexFunc(claims, hasInstallHook))]
	}
	var manifests []object
	for i, m := range b.top.Manifests {
		if b.replaced[i] {
			continue
		}
		meta, _ := m["metadata"].(object)
		name, _ := meta["name"].(string)
		if m["kind"] == "PersistentVolumeClaim" && b.ordinaryClaims[name] && len(manifestHooks(m)) > 0 {
			if hooks := manifestHooks(kept[name]); !slices.Equal(hooks, manifestHooks(m)) {
				continue
			}
			m = withoutHook(m)
		} else if b.unhooked[i] {
			m = withoutHook(m)
		}
		manifests = append(manifests, m)
	}
	return manifests
}

func withoutHook(m object) object {
	m = maps.Clone(m)
	meta := maps.Clone(m["metadata"].(object))
	annotations := maps.Clone(meta["annotations"].(object))
	for _, key := range []string{hookAnnotation, hookWeightAnnotation, hookDeleteAnnotation} {
		delete(annotations, key)
	}
	meta["annotations"] = annotations
	if len(annotations) == 0 {
		delete(meta, "annotations")
	}
	m["metadata"] = meta
	return m
}
