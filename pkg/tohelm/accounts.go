// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/convert"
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

func resourceKey(m object) string {
	version, _ := m["apiVersion"].(string)
	meta, _ := m["metadata"].(object)
	return fmt.Sprint(apiGroup(version), "/", m["kind"], "/", meta["name"])
}

// keepAccounts makes the hook ServiceAccounts of generated Jobs and their hook roles ordinary resources if
// Helm could otherwise delete them before the Jobs run, or create them too late.
func (b *builder) keepAccounts() {
	b.unhooked = map[int]bool{}
	for _, u := range b.workloads {
		if u.ext.Hook == nil || !u.once() {
			continue
		}
		account := cmp.Or(u.ext.ServiceAccountName, "default")
		needed := map[string]bool{"/ServiceAccount/" + account: true}
		for _, m := range b.top.Manifests {
			subjects, _ := m["subjects"].([]any)
			if isBinding(m) && slices.ContainsFunc(subjects, func(item any) bool {
				subject, _ := item.(object)
				return subject["kind"] == "ServiceAccount" && subject["name"] == account
			}) {
				role, _ := m["roleRef"].(object)
				needed[resourceKey(m)] = true
				needed[fmt.Sprint(rbacGroup, "/", role["kind"], "/", role["name"])] = true
			}
		}
		var missing []int
		copies, movable := map[string]int{}, true
		for i, m := range b.top.Manifests {
			key := resourceKey(m)
			if !needed[key] {
				continue
			}
			copies[key]++
			movable = movable && copies[key] == 1 && onlyInstallAndUpgrade(m)
			if hasInstallHook(m) && !lastingAccount(m) {
				missing = append(missing, i)
			}
		}
		if len(missing) > 0 && !movable {
			b.warn(convert.WarningNotice, "Job %s is no longer a hook, but its ServiceAccount %s or a role of it still is and may be missing when the Job starts", u.name, account)
			continue
		}
		for _, i := range missing {
			b.unhooked[i] = true
			b.warn(convert.WarningNotice, "%s: removed its Helm hook, because Job %s is no longer a hook and needs it", strings.TrimPrefix(resourceKey(b.top.Manifests[i]), "/"), u.name)
		}
	}
}

func onlyInstallAndUpgrade(m object) bool {
	return !slices.ContainsFunc(manifestHooks(m), func(hook string) bool {
		return !slices.Contains([]string{"pre-install", "post-install", "pre-upgrade", "post-upgrade"}, hook)
	})
}

// lastingAccount reports whether Helm creates the resource before ordinary ones and keeps it during the install.
func lastingAccount(m object) bool {
	hooks := manifestHooks(m)
	return slices.Contains(hooks, "pre-install") && !slices.Contains(hooks, "post-install") &&
		!slices.Contains(splitAnnotation(m, hookDeleteAnnotation), "hook-succeeded")
}
