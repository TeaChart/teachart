// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"cmp"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
)

const rbacGroup = "rbac.authorization.k8s.io"

const (
	releaseNamespace = "{{ .Release.Namespace }}"
	// escapedReleaseNamespace is what builder.yaml makes of releaseNamespace.
	escapedReleaseNamespace = `namespace: '{{ "{{" }} .Release.Namespace }}'`
)

func isBinding(m object) bool {
	version, _ := m["apiVersion"].(string)
	return apiGroup(version) == rbacGroup && (m["kind"] == "RoleBinding" || m["kind"] == "ClusterRoleBinding")
}

// bindingYAML uses the release namespace for ServiceAccounts without one, which Kubernetes rejects.
func (b *builder) bindingYAML(m object) string {
	subjects, _ := m["subjects"].([]any)
	for _, item := range subjects {
		subject, ok := item.(object)
		if namespace, _ := subject["namespace"].(string); ok && subject["kind"] == "ServiceAccount" && namespace == "" {
			subject["namespace"] = releaseNamespace
		}
	}
	return strings.ReplaceAll(b.yaml(m), escapedReleaseNamespace, "namespace: {{ .Release.Namespace | quote }}")
}

// keepAccounts finds the hook ServiceAccounts, and the hook roles bound to them, that generated Jobs need.
// The Jobs are no hooks anymore, so Helm could delete these before the Jobs run, or create them too late.
func (b *builder) keepAccounts() {
	b.unhooked, b.replaced = map[int]bool{}, map[int]bool{}
	for _, u := range b.workloads {
		if u.ext.Hook == nil || !u.once() {
			continue
		}
		account := cmp.Or(u.ext.ServiceAccountName, "default")
		b.keepHookResource(u.ext.Hook, "", "ServiceAccount", account)
		for _, m := range b.top.Manifests {
			kind, _ := m["kind"].(string)
			if !isBinding(m) {
				continue
			}
			subjects, _ := m["subjects"].([]any)
			if !slices.ContainsFunc(subjects, func(item any) bool {
				subject, _ := item.(object)
				return subject["kind"] == "ServiceAccount" && subject["name"] == account
			}) {
				continue
			}
			meta, _ := m["metadata"].(object)
			name, _ := meta["name"].(string)
			b.keepHookResource(u.ext.Hook, rbacGroup, kind, name)
			role, _ := m["roleRef"].(object)
			roleKind, _ := role["kind"].(string)
			roleName, _ := role["name"].(string)
			b.keepHookResource(u.ext.Hook, rbacGroup, roleKind, roleName)
		}
	}
}

// keepHookResource makes the resource an ordinary one unless Helm creates it before ordinary resources
// and keeps it. Resources that have only other hooks are not needed by an install Job.
func (b *builder) keepHookResource(hook *xkube.Hook, group, kind, name string) {
	var install []int
	early, deleted := false, false
	for i, m := range b.top.Manifests {
		version, _ := m["apiVersion"].(string)
		meta, _ := m["metadata"].(object)
		if apiGroup(version) != group || m["kind"] != kind || meta["name"] != name {
			continue
		}
		hooks := manifestHooks(m)
		if len(hooks) == 0 || b.unhooked[i] {
			return
		}
		if hasInstallHook(m) {
			install = append(install, i)
			early = early || slices.Contains(hooks, "pre-install")
			deleted = deleted || slices.Contains(splitAnnotation(m, hookDeleteAnnotation), "hook-succeeded")
		}
	}
	if len(install) == 0 || early && !deleted {
		return
	}
	kept := install[max(0, slices.IndexFunc(install, func(i int) bool {
		return slices.ContainsFunc(manifestHooks(b.top.Manifests[i]), func(h string) bool { return slices.Contains(hook.Types, h) })
	}))]
	for _, i := range install {
		b.replaced[i] = i != kept
	}
	b.unhooked[kept] = true
	b.warn(convert.WarningNotice, "%s %s: removed its Helm hook, because Job %s is no longer a hook and needs it", kind, name, hook.Job)
}
