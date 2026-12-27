// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"cmp"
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

	hookPreInstall  = "pre-install"
	hookPostInstall = "post-install"
	hookSucceeded   = "hook-succeeded"

	defaultAccount = "default"
	accountRemedy  = "convert the original chart again with this version of teachart, or adjust the ServiceAccount yourself"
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
	b.preInstallClaims, b.installJobClaims = map[string]bool{}, map[string]bool{}
	for _, m := range b.top.Manifests {
		hooks := manifestHooks(m)
		if len(hooks) == 0 {
			continue
		}
		meta, _ := m["metadata"].(object)
		name, _ := meta["name"].(string)
		switch m["kind"] {
		case "PersistentVolumeClaim":
			b.hookClaims[name] = append(b.hookClaims[name], m)
		case "Job":
			b.hookJobs[name] = true
			if !slices.Contains(hooks, hookPreInstall) {
				continue
			}
			volumes, _ := jobPod(m)["volumes"].([]any)
			for _, item := range volumes {
				volume, _ := item.(object)
				source, _ := volume["persistentVolumeClaim"].(object)
				claim, _ := source["claimName"].(string)
				b.installJobClaims[claim] = true
			}
		}
	}
}

func jobPod(m object) object {
	spec, _ := m["spec"].(object)
	template, _ := spec["template"].(object)
	pod, _ := template["spec"].(object)
	return pod
}

// hookJobKey identifies a Job by its name and its hooks, as Jobs with different hooks can share a name.
// It leaves out hooks that Helm → Compose does not record. job may start with a namespace.
func hookJobKey(job string, hooks []string) string {
	recorded := slices.DeleteFunc(slices.Sorted(slices.Values(hooks)), func(hook string) bool {
		return !strings.HasSuffix(hook, "-install") && !strings.HasSuffix(hook, "-upgrade")
	})
	return job[strings.Index(job, "/")+1:] + " " + strings.Join(recorded, ",")
}

// noticeRestoredJobs expects the hookJobKeys of the services that stay out of the chart.
func (b *builder) noticeRestoredJobs(services map[string]bool) {
	for _, m := range b.top.Manifests {
		if m["kind"] != "Job" || !hasInstallHook(m) {
			continue
		}
		meta, _ := m["metadata"].(object)
		name, _ := meta["name"].(string)
		hooks := manifestHooks(m)
		if !services[hookJobKey(name, hooks)] {
			continue
		}
		account, _ := jobPod(m)["serviceAccountName"].(string)
		alias, _ := jobPod(m)["serviceAccount"].(string)
		account = cmp.Or(account, alias)
		if account != "" {
			account = " with ServiceAccount " + account
		}
		b.warn(convert.WarningNotice, "Job %s: restored as its original %s hook%s, changes to its services in the Compose project are not included",
			name, strings.Join(hooks, ","), account)
	}
}

func (b *builder) checkMergedAccounts(u *unit) {
	used := cmp.Or(u.ext.ServiceAccountName, defaultAccount)
	for _, c := range slices.Concat(u.init, u.sidecars) {
		if account := c.ext.ServiceAccountName; account != "" && account != used {
			b.warn(convert.WarningSkip, "%s: skipped serviceAccountName %s, the pod of %s uses ServiceAccount %s; %s", c.key, account, u.name, used, accountRemedy)
		}
	}
}

// checkJobAccount warns if the Job starts while its account or a binding of it does not exist. Bindings
// without an install hook never served an install Job.
func (b *builder) checkJobAccount(u *unit) {
	account := u.ext.ServiceAccountName
	if account == "" || account == defaultAccount {
		return
	}
	namespace, _, _ := strings.Cut(u.ext.Container.Pod, "/")
	versions := map[string][]object{}
	for _, m := range b.top.Manifests {
		meta, _ := m["metadata"].(object)
		name, _ := meta["name"].(string)
		switch {
		case m["kind"] == "ServiceAccount" && name == account:
			versions["ServiceAccount "+name] = append(versions["ServiceAccount "+name], m)
		case isBinding(m) && bindsAccount(m, account, namespace):
			resource := fmt.Sprintf("%s %s of ServiceAccount %s", m["kind"], name, account)
			versions[resource] = append(versions[resource], m)
		}
	}
	for _, resource := range slices.Sorted(maps.Keys(versions)) {
		found := versions[resource]
		if slices.ContainsFunc(found, availableToJobs) || isBinding(found[0]) && !slices.ContainsFunc(found, hasInstallHook) {
			continue
		}
		var hooks []string
		for _, m := range found {
			hooks = append(hooks, manifestHooks(m)...)
		}
		slices.Sort(hooks)
		b.warn(convert.WarningSkip, "%s: %s is available only during its %s hook, so the Job can fail or block the installation; %s",
			u.key, resource, strings.Join(slices.Compact(hooks), ","), accountRemedy)
	}
}

func bindsAccount(m object, account, namespace string) bool {
	subjects, _ := m["subjects"].([]any)
	return slices.ContainsFunc(subjects, func(item any) bool {
		subject, _ := item.(object)
		in, _ := subject["namespace"].(string)
		return subject["kind"] == "ServiceAccount" && subject["name"] == account && (in == "" || in == namespace)
	})
}

// availableToJobs reports whether the resource exists while Helm creates ordinary resources.
func availableToJobs(m object) bool {
	hooks := manifestHooks(m)
	return len(hooks) == 0 || slices.Contains(hooks, hookPreInstall) && !slices.Contains(hooks, hookPostInstall) &&
		!slices.Contains(splitAnnotation(m, hookDeleteAnnotation), hookSucceeded)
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
	switch {
	case !slices.ContainsFunc(claims, func(m object) bool { return !lastingClaim(m) }):
	case b.installJobClaims[name] && slices.ContainsFunc(claims, isPreInstall):
		b.preInstallClaims[name] = true
		b.warn(convert.WarningNotice, "PVC %s: kept only its pre-install hook, without the delete policy hook-succeeded, because %s needs the claim after that hook", name, u.key)
	default:
		b.ordinaryClaims[name] = true
		b.warn(convert.WarningNotice, "PVC %s: removed its Helm hook, because %s needs the claim outside of that hook", name, u.key)
	}
	return true, nil
}

func isPreInstall(m object) bool { return slices.Contains(manifestHooks(m), hookPreInstall) }

// lastingClaim reports whether Helm creates the hook claim before ordinary resources and then keeps it.
// Every other hook replaces the claim, or creates it too late.
func lastingClaim(m object) bool {
	return slices.Equal(manifestHooks(m), []string{hookPreInstall}) &&
		!slices.Contains(splitAnnotation(m, hookDeleteAnnotation), hookSucceeded)
}

// restoredManifests returns the manifests for the chart. Of the hook claims that must change, it keeps
// one per name: for an ordinary claim preferably that of an install hook.
func (b *builder) restoredManifests() []object {
	kept := map[string]object{}
	for name := range b.ordinaryClaims {
		claims := b.hookClaims[name]
		kept[name] = claims[max(0, slices.IndexFunc(claims, hasInstallHook))]
	}
	for name := range b.preInstallClaims {
		claims := b.hookClaims[name]
		kept[name] = claims[max(slices.IndexFunc(claims, lastingClaim), slices.IndexFunc(claims, isPreInstall))]
	}
	var manifests []object
	for _, m := range b.top.Manifests {
		meta, _ := m["metadata"].(object)
		name, _ := meta["name"].(string)
		if m["kind"] == "PersistentVolumeClaim" && kept[name] != nil && len(manifestHooks(m)) > 0 {
			annotations := meta["annotations"].(object)
			if hooks := manifestHooks(kept[name]); !slices.Equal(hooks, manifestHooks(m)) {
				continue
			}
			m, meta, annotations = maps.Clone(m), maps.Clone(meta), maps.Clone(annotations)
			if b.preInstallClaims[name] {
				keepPreInstall(m, annotations)
			} else {
				for _, key := range []string{hookAnnotation, hookWeightAnnotation, hookDeleteAnnotation} {
					delete(annotations, key)
				}
			}
			meta["annotations"] = annotations
			if len(annotations) == 0 {
				delete(meta, "annotations")
			}
			m["metadata"] = meta
		}
		manifests = append(manifests, m)
	}
	return manifests
}

func keepPreInstall(m, annotations object) {
	annotations[hookAnnotation] = hookPreInstall
	policies := splitAnnotation(m, hookDeleteAnnotation)
	if !slices.Contains(policies, hookSucceeded) {
		return
	}
	policies = slices.DeleteFunc(policies, func(policy string) bool { return policy == hookSucceeded })
	annotations[hookDeleteAnnotation] = strings.Join(policies, ",")
	if len(policies) == 0 {
		delete(annotations, hookDeleteAnnotation)
	}
}
