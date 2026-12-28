package convert

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

const kubeKey = "x-kubernetes"

func cleanManifest(raw map[string]any) map[string]any {
	obj := maps.Clone(raw)
	if meta, ok := obj["metadata"].(map[string]any); ok {
		if timestamp, exists := meta["creationTimestamp"]; exists && timestamp == nil {
			meta = maps.Clone(meta)
			delete(meta, "creationTimestamp")
			obj["metadata"] = meta
		}
	}
	// Nested status maps can enable CRD subresources even when empty.
	if status, ok := obj["status"].(map[string]any); ok && len(status) == 0 {
		delete(obj, "status")
	}
	return obj
}

func (c *converter) projectExtensions() types.Extensions {
	ext := map[string]any{}
	if c.recordClaims() || len(c.manifests) > 0 || slices.ContainsFunc(c.workloads, func(w *workload) bool {
		return w.stateful != nil && len(w.stateful.Spec.VolumeClaimTemplates) > 0
	}) {
		ext["namespace"] = c.namespace()
	}
	if len(c.manifests) > 0 {
		slices.SortStableFunc(c.manifests, func(a, b object) int {
			return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.meta.Namespace, b.meta.Namespace), cmp.Compare(a.meta.Name, b.meta.Name))
		})
		var manifests []any
		for _, obj := range c.manifests {
			manifest := cleanManifest(obj.raw)
			// The chart must also install into other namespaces, so that of the release is left out.
			if meta, ok := manifest["metadata"]; ok {
				manifest["metadata"] = c.withoutReleaseNamespace(meta)
			}
			if subjects, ok := manifest["subjects"].([]any); ok && (obj.kind == "RoleBinding" || obj.kind == "ClusterRoleBinding") {
				subjects = slices.Clone(subjects)
				for i, item := range subjects {
					if subject, ok := item.(map[string]any); ok && subject["kind"] == "ServiceAccount" {
						subjects[i] = c.withoutReleaseNamespace(subject)
					}
				}
				manifest["subjects"] = subjects
			}
			manifests = append(manifests, manifest)
		}
		ext["manifests"] = manifests
	}
	if len(c.k8sService) > 0 {
		slices.SortStableFunc(c.k8sService, func(a, b serviceInput) int {
			return cmp.Or(cmp.Compare(a.service.Name, b.service.Name), cmp.Compare(a.service.Namespace, b.service.Namespace))
		})
		var services []any
		for _, svc := range c.k8sService {
			if len(svc.matched) == 0 {
				continue
			}
			services = append(services, serviceMetadata(svc.service, svc.matched))
		}
		if len(services) > 0 {
			ext["services"] = services
		}
	}
	if len(ext) == 0 {
		return nil
	}
	return types.Extensions{kubeKey: ext}
}

func (c *converter) withoutReleaseNamespace(raw any) any {
	m, ok := raw.(map[string]any)
	if !ok || m["namespace"] != c.namespace() {
		return raw
	}
	m = maps.Clone(m)
	delete(m, "namespace")
	return m
}

func serviceMetadata(svc corev1.Service, matched []*workload) map[string]any {
	names := []string{}
	for _, w := range matched {
		names = append(names, w.mainServices...)
	}
	slices.Sort(names)
	ports := []any{}
	ordered := slices.Clone(svc.Spec.Ports)
	slices.SortStableFunc(ordered, func(a, b corev1.ServicePort) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Protocol, b.Protocol), cmp.Compare(a.Name, b.Name))
	})
	for _, p := range ordered {
		port := map[string]any{"port": int(p.Port)}
		if p.Name != "" {
			port["name"] = p.Name
		}
		if p.TargetPort.StrVal != "" {
			port["targetPort"] = p.TargetPort.StrVal
		} else if p.TargetPort.IntVal != 0 {
			port["targetPort"] = int(p.TargetPort.IntVal)
		}
		if p.NodePort != 0 {
			port["nodePort"] = int(p.NodePort)
		}
		if p.Protocol != "" {
			port["protocol"] = string(p.Protocol)
		}
		ports = append(ports, port)
	}
	m := map[string]any{"name": svc.Name, "selector": names, "ports": ports}
	if svc.Spec.Type != "" {
		m["type"] = string(svc.Spec.Type)
	}
	if svc.Spec.ClusterIP == headlessClusterIP {
		m["headless"] = true
	}
	if svc.Spec.PublishNotReadyAddresses {
		m["publishNotReadyAddresses"] = true
	}
	return m
}

var variableReference = regexp.MustCompile(`\$\([^)]+\)`)

func preserveExpressions(ctr corev1.Container) bool {
	for _, env := range ctr.Env {
		if src := env.ValueFrom; src != nil && (src.FieldRef != nil || src.ResourceFieldRef != nil) {
			return true
		}
		if variableReference.MatchString(env.Value) {
			return true
		}
	}
	return slices.ContainsFunc(ctr.Command, variableReference.MatchString) || slices.ContainsFunc(ctr.Args, variableReference.MatchString)
}

func containerMetadata(ctr corev1.Container, raw map[string]any, inherited []corev1.EnvVar, literals map[int]string) map[string]any {
	ports := make([]any, 0, len(ctr.Ports))
	for _, p := range ctr.Ports {
		port := map[string]any{"containerPort": int(p.ContainerPort)}
		if p.Name != "" {
			port["name"] = p.Name
		}
		if p.Protocol != "" {
			port["protocol"] = string(p.Protocol)
		}
		ports = append(ports, port)
	}
	m := map[string]any{"ports": ports}
	if len(ctr.EnvFrom) > 0 {
		envFrom := make([]any, 0, len(inherited))
		for _, v := range inherited {
			envFrom = append(envFrom, map[string]any{"name": v.Name, "value": v.Value})
		}
		m["envFrom"] = envFrom
	}
	if !preserveExpressions(ctr) {
		return m
	}
	for _, key := range []string{"command", "args"} {
		if list, ok := raw[key].([]any); ok {
			m[key] = list
		}
	}
	if original, ok := raw["env"].([]any); ok {
		env := make([]any, 0, len(original))
		for i, item := range original {
			v := ctr.Env[i]
			if src := v.ValueFrom; src != nil && (src.ConfigMapKeyRef != nil || src.SecretKeyRef != nil) {
				value, resolved := literals[i]
				if !resolved {
					continue
				}
				// Kubernetes expands dollars in plain env values after the round trip.
				item = map[string]any{"name": v.Name, "value": strings.ReplaceAll(value, "$", "$$")}
			}
			env = append(env, item)
		}
		m["env"] = env
	}
	return m
}

func (w *workload) serviceExtensions(n serviceName, inherited []corev1.EnvVar, literals map[int]string) types.Extensions {
	ext := map[string]any{}
	if w.pod.ServiceAccountName != "" {
		ext["serviceAccountName"] = w.pod.ServiceAccountName
	}
	if security := podSecurityMetadata(w.pod.SecurityContext); len(security) > 0 {
		ext["podSecurityContext"] = security
	}
	if dirs := w.fileDirectories(n.container); len(dirs) > 0 {
		ext["fileDirectories"] = dirs
	}
	if w.stateful != nil && !n.init {
		ext["statefulSet"] = w.statefulMetadata()
	}
	spec := w.rawSpec
	if w.kind != "Pod" {
		template, _ := spec["template"].(map[string]any)
		spec, _ = template["spec"].(map[string]any)
	}
	key := "containers"
	if n.init {
		key = "initContainers"
	}
	containers, _ := spec[key].([]any)
	var raw map[string]any
	if n.index < len(containers) {
		raw, _ = containers[n.index].(map[string]any)
	}
	container := containerMetadata(n.container, raw, inherited, literals)
	sidecar := w.runsSidecar(n)
	if sidecar {
		container["sidecar"] = true
	}
	if !n.init {
		container["pod"] = w.podID
		container["index"] = n.index
		if n.index == 0 {
			container["primary"] = true
		}
	}
	ext["container"] = container
	for _, key := range []string{"livenessProbe", "readinessProbe", "startupProbe"} {
		probe, _ := raw[key].(map[string]any)
		if probe["httpGet"] != nil || probe["tcpSocket"] != nil || probe["grpc"] != nil || sidecar && probe["exec"] != nil {
			ext[key] = probe
		}
	}
	return types.Extensions{kubeKey: ext}
}

// fileDirectories describes whole ConfigMap and Secret mounts, whose kind and modes Compose cannot express.
func (w *workload) fileDirectories(ctr corev1.Container) []any {
	volumes := map[string]corev1.Volume{}
	for _, volume := range w.pod.Volumes {
		volumes[volume.Name] = volume
	}
	mounts := slices.Clone(ctr.VolumeMounts)
	slices.SortStableFunc(mounts, func(a, b corev1.VolumeMount) int {
		return strings.Compare(path.Clean(a.MountPath), path.Clean(b.MountPath))
	})
	var dirs []any
	for _, mount := range mounts {
		volume := volumes[mount.Name]
		if !isFileDirectory(volume, mount) {
			continue
		}
		dir := map[string]any{"path": path.Clean(mount.MountPath)}
		var items []corev1.KeyToPath
		var mode *int32
		if source := volume.Secret; source != nil {
			dir["secret"] = true
			items, mode = source.Items, source.DefaultMode
		} else {
			items, mode = volume.ConfigMap.Items, volume.ConfigMap.DefaultMode
		}
		if mode != nil {
			dir["defaultMode"] = int(*mode)
		}
		modes := map[string]any{}
		for _, item := range items {
			if item.Mode != nil {
				modes[path.Clean(item.Path)] = int(*item.Mode)
			}
		}
		if len(modes) > 0 {
			dir["modes"] = modes
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

func podSecurityMetadata(ctx *corev1.PodSecurityContext) map[string]any {
	m := map[string]any{}
	if ctx == nil {
		return m
	}
	if ctx.FSGroup != nil {
		m["fsGroup"] = *ctx.FSGroup
	}
	if ctx.FSGroupChangePolicy != nil {
		m["fsGroupChangePolicy"] = string(*ctx.FSGroupChangePolicy)
	}
	if len(ctx.SupplementalGroups) > 0 {
		m["supplementalGroups"] = ctx.SupplementalGroups
	}
	return m
}

func (w *workload) statefulMetadata() map[string]any {
	spec := w.stateful.Spec
	replicas := 1
	if spec.Replicas != nil {
		replicas = int(*spec.Replicas)
	}
	m := map[string]any{"name": w.stateful.Name, "ordinal": w.ordinal, "replicas": replicas}
	if spec.ServiceName != "" {
		m["serviceName"] = spec.ServiceName
	}
	if spec.PodManagementPolicy != "" {
		m["podManagementPolicy"] = string(spec.PodManagementPolicy)
	}
	raw, _ := w.rawSpec["volumeClaimTemplates"].([]any)
	var claims []any
	for _, item := range raw {
		claim, _ := item.(map[string]any)
		pvc := map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": claim["metadata"], "spec": claim["spec"]}
		claims = append(claims, cleanManifest(pvc))
	}
	if len(claims) > 0 {
		m["volumeClaimTemplates"] = claims
	}
	volumes := map[string]string{}
	for claim, name := range w.claimVolumes {
		if name != fmt.Sprintf("%s-%s-%d", claim, w.stateful.Name, w.ordinal) {
			volumes[claim] = name
		}
	}
	if len(volumes) > 0 {
		m["volumes"] = volumes
	}
	return m
}

func claimVolume(spec corev1.PersistentVolumeClaimSpec) types.VolumeConfig {
	ext := map[string]any{}
	if len(spec.AccessModes) > 0 {
		var modes []string
		for _, mode := range spec.AccessModes {
			modes = append(modes, string(mode))
		}
		ext["accessModes"] = modes
	}
	if size, ok := spec.Resources.Requests[corev1.ResourceStorage]; ok {
		ext["size"] = size.String()
	}
	if spec.StorageClassName != nil {
		ext["storageClassName"] = *spec.StorageClassName
	}
	return types.VolumeConfig{Extensions: types.Extensions{kubeKey: ext}}
}
