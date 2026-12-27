// Copyright © 2026 TeaChart Authors

package tohelm

import "strings"

const (
	releaseNamespace = "{{ .Release.Namespace }}"
	// escapedReleaseNamespace is what builder.yaml makes of releaseNamespace.
	escapedReleaseNamespace = `namespace: '{{ "{{" }} .Release.Namespace }}'`
)

func isBinding(m object) bool {
	version, _ := m["apiVersion"].(string)
	return apiGroup(version) == "rbac.authorization.k8s.io" && (m["kind"] == "RoleBinding" || m["kind"] == "ClusterRoleBinding")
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
