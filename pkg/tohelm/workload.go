// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/yp05327/teachart/pkg/convert"
	"k8s.io/apimachinery/pkg/api/resource"
)

const helpers = `{{- define "teachart.name" -}}{{ . | quote }}{{- end }}
{{- define "teachart.labels" -}}
app.kubernetes.io/name: {{ include "teachart.name" . }}
{{- end }}
`

func indent(n int, s string) string {
	spaces := strings.Repeat(" ", n)
	return spaces + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n"+spaces) + "\n"
}

func (b *builder) skipped(u *unit) {
	raw, err := json.Marshal(u.svc)
	if err != nil {
		b.err = err
		return
	}
	var fields object
	if err := json.Unmarshal(raw, &fields); err != nil {
		b.err = err
		return
	}
	b.checkFields(u, "", fields)
}

func (b *builder) checkFields(u *unit, prefix string, fields object) {
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		field := prefix + key
		// Unset structs such as deploy.placement are serialized as empty objects.
		if nested, ok := fields[key].(object); ok && len(nested) == 0 && prefix != "" {
			continue
		}
		switch field {
		case "image", "pull_policy", "restart", "scale", "entrypoint", "command", "environment", "env_file",
			"working_dir", "user", "privileged", "cap_add", "cap_drop", "expose", "read_only", "deploy.replicas",
			"healthcheck.test", "healthcheck.timeout", "healthcheck.interval", "healthcheck.retries", "healthcheck.start_period", "healthcheck.disable",
			"deploy.resources.limits.cpus", "deploy.resources.limits.memory",
			"deploy.resources.reservations.cpus", "deploy.resources.reservations.memory":
			continue
		case "group_add":
			for _, group := range u.svc.GroupAdd {
				if !u.keepsGroup(group) {
					b.warn(convert.WarningSkip, "%s: skipped group_add %s", u.key, group)
				}
			}
			continue
		case "networks":
			if conf, ok := u.svc.Networks["default"]; ok && len(u.svc.Networks) == 1 && conf == nil {
				continue
			}
		case "healthcheck", "deploy", "deploy.resources", "deploy.resources.limits", "deploy.resources.reservations":
			nested, _ := fields[key].(object)
			b.checkFields(u, field+".", nested)
			continue
		case "configs", "secrets", "ports", "volumes":
			list, _ := fields[key].([]any)
			for i, item := range list {
				entry, _ := item.(object)
				if field != "ports" {
					target, _ := entry["target"].(string)
					if field != "volumes" {
						source, _ := entry["source"].(string)
						target = fileTarget(source, target, field == "secrets")
					}
					if slices.ContainsFunc(u.ext.ExcludeVolumes, func(v string) bool { return slash(v) == slash(target) }) {
						continue
					}
				}
				b.checkReference(u, field, fmt.Sprintf("%s[%d]", field, i), entry)
			}
			continue
		case "depends_on":
			for _, name := range slices.Sorted(maps.Keys(u.svc.DependsOn)) {
				dep := u.svc.DependsOn[name]
				if dep.Restart {
					b.warn(convert.WarningSkip, "%s: skipped depends_on.%s.restart", u.key, name)
				}
				if !dep.Required {
					b.warn(convert.WarningSkip, "%s: skipped depends_on.%s.required", u.key, name)
				}
			}
			continue
		}
		b.warn(convert.WarningSkip, "%s: skipped %s", u.key, field)
	}
}

func (u *unit) keepsGroup(group string) bool {
	ctx := u.ext.PodSecurityContext
	gid, err := strconv.ParseInt(group, 10, 64)
	return err == nil && ctx != nil && (ctx.FSGroup != nil && *ctx.FSGroup == gid || slices.Contains(ctx.SupplementalGroups, gid))
}

func (b *builder) checkReference(u *unit, kind, path string, entry object) {
	for _, key := range slices.Sorted(maps.Keys(entry)) {
		switch kind + "." + key {
		case "configs.source", "configs.target", "configs.mode", "secrets.source", "secrets.target", "secrets.mode",
			"ports.target", "ports.published", "ports.name", "ports.protocol",
			"volumes.type", "volumes.source", "volumes.target", "volumes.read_only", "volume.subpath":
			continue
		case "ports.mode":
			if entry[key] == "ingress" {
				continue
			}
		case "volumes.bind", "volumes.volume":
			nested, _ := entry[key].(object)
			target, _ := entry["target"].(string)
			if u.listedDirectory(slash(target)) != nil {
				delete(nested, "create_host_path")
			}
			source, _ := entry["source"].(string)
			if ctx := u.ext.PodSecurityContext; b.volumes[source].EmptyDir || ctx != nil && ctx.FSGroup != nil || nested["subpath"] != nil {
				// Kubernetes never copies image contents into these volumes.
				delete(nested, "nocopy")
			}
			b.checkReference(u, key, path+"."+key, nested)
			continue
		}
		b.warn(convert.WarningSkip, "%s: skipped %s.%s", u.key, path, key)
	}
}

func verbatimEnv(e object) bool {
	value, _ := e["value"].(string)
	from, _ := e["valueFrom"].(object)
	return strings.Contains(value, "$") || from["fieldRef"] != nil || from["resourceFieldRef"] != nil
}

func (u *unit) lastEnv() map[string]int {
	entries := u.ext.Container.Env
	last := make(map[string]int, len(entries))
	for i, e := range entries {
		last[e["name"].(string)] = i
	}
	return last
}

func serviceValues(u *unit) object {
	svc := u.svc
	repo, tag := strings.TrimSuffix(svc.Image, ":"), ""
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") && !strings.Contains(repo, "@") {
		repo, tag = repo[:i], repo[i+1:]
	}
	policy := "IfNotPresent"
	switch svc.PullPolicy {
	case "always":
		policy = "Always"
	case "never":
		policy = "Never"
	}
	env := map[string]string{}
	for k, v := range svc.Environment {
		if v != nil {
			env[k] = *v
		}
	}
	last := u.lastEnv()
	for _, v := range u.ext.Container.EnvFrom {
		_, shadowed := last[v.Name]
		if _, ok := env[v.Name]; !ok && !shadowed {
			env[v.Name] = v.Value
		}
	}
	for name, i := range last {
		e := u.ext.Container.Env[i]
		if verbatimEnv(e) {
			delete(env, name)
		} else if _, ok := env[name]; !ok && e["valueFrom"] == nil {
			env[name], _ = e["value"].(string)
		}
	}
	maps.Copy(env, u.ext.Environment)
	replicas := svc.GetScale()
	if s := u.ext.StatefulSet; s != nil {
		replicas = s.Replicas
	}
	resources := object{}
	if svc.Deploy != nil {
		r := svc.Deploy.Resources
		for key, res := range map[string]*types.Resource{"limits": r.Limits, "requests": r.Reservations} {
			if res == nil {
				continue
			}
			quantities := object{}
			if res.NanoCPUs != 0 {
				quantities["cpu"] = strconv.FormatFloat(float64(res.NanoCPUs), 'f', -1, 32)
			}
			if res.MemoryBytes != 0 {
				quantities["memory"] = resource.NewQuantity(int64(res.MemoryBytes), resource.BinarySI).String()
			}
			resources[key] = quantities
		}
	}
	return object{
		"image": object{"repository": repo, "tag": tag, "pullPolicy": policy},
		"env":   env, "replicas": replicas, "resources": resources,
		"service": object{"type": "ClusterIP", "ports": []object{}},
	}
}

func (b *builder) security(u *unit) object {
	s := u.svc
	security := object{}
	if s.Privileged {
		security["privileged"] = true
	}
	if s.ReadOnly {
		security["readOnlyRootFilesystem"] = true
	}
	if s.User != "" {
		uid, gid, _ := strings.Cut(s.User, ":")
		for i, id := range []string{uid, gid} {
			if id == "" {
				continue
			}
			if id == "root" {
				id = "0"
			}
			n, err := strconv.ParseUint(id, 10, 32)
			if err != nil {
				b.warn(convert.WarningSkip, "%s: skipped non-numeric user or group %s", u.key, id)
				continue
			}
			security[[]string{"runAsUser", "runAsGroup"}[i]] = n
		}
	}
	caps := object{}
	for key, list := range map[string][]string{"add": s.CapAdd, "drop": s.CapDrop} {
		var names []string
		for _, c := range list {
			names = append(names, strings.TrimPrefix(strings.ToUpper(c), "CAP_"))
		}
		if len(names) > 0 {
			caps[key] = names
		}
	}
	if len(caps) > 0 {
		security["capabilities"] = caps
	}
	return security
}

func (b *builder) probes(u *unit, c object) {
	h := u.svc.HealthCheck
	if u.ext.ComposeOnlyHealthcheck {
		if h != nil && !h.Disable && u.ext.LivenessProbe == nil && (!u.native() || u.ext.StartupProbe == nil) {
			b.warn(convert.WarningSkip, "%s: skipped healthcheck, it works only in Compose and x-kubernetes has no livenessProbe", u.key)
		}
	} else if h != nil && !h.Disable && len(h.Test) > 1 {
		cmd := []string(h.Test[1:])
		if h.Test[0] == "CMD-SHELL" {
			cmd = []string{"/bin/sh", "-c", strings.Join(cmd, " ")}
		}
		p := object{"exec": object{"command": cmd}}
		for key, d := range map[string]*types.Duration{"timeoutSeconds": h.Timeout, "periodSeconds": h.Interval, "initialDelaySeconds": h.StartPeriod} {
			if d != nil && *d > 0 {
				p[key] = max(1, int(time.Duration(*d)/time.Second))
			}
		}
		if h.Retries != nil && *h.Retries > 0 {
			p["failureThreshold"] = *h.Retries
		}
		c["livenessProbe"], c["readinessProbe"] = p, p
	}
	if u.ext.LivenessProbe != nil {
		c["livenessProbe"] = u.ext.LivenessProbe
	}
	if u.ext.ReadinessProbe != nil {
		c["readinessProbe"] = u.ext.ReadinessProbe
	}
	if u.ext.StartupProbe != nil {
		c["startupProbe"] = u.ext.StartupProbe
	}
}

func (b *builder) inheritedEnv(workload, u *unit, last map[string]int) string {
	pair := sha256.Sum256([]byte(workload.name + "\x00" + u.name))
	suffix := fmt.Sprintf("-inherited-env-%x", pair[:6])
	prefix := workload.name + "-" + u.name
	name := strings.TrimRight(prefix[:min(len(prefix), 63-len(suffix))], "-") + suffix
	for i := 2; b.preserved[name]; i++ {
		name = dns(fmt.Sprintf("%s-%d", name, i))
	}
	var secret strings.Builder
	fmt.Fprintf(&secret, "---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: %s\nstringData:\n", name)
	for _, v := range u.ext.Container.EnvFrom {
		if _, shadowed := last[v.Name]; shadowed {
			secret.WriteString(indent(2, b.yaml(map[string]string{v.Name: v.Value})))
		} else {
			fmt.Fprintf(&secret, "  %q: {{ index .Values.services %q \"env\" %q | quote }}\n", v.Name, u.key, v.Name)
		}
	}
	u.inheritedFile = name + ".secret.yaml"
	file := "templates/" + u.inheritedFile
	b.registerResource("v1", "Secret", name, file)
	b.addFile(file, secret.String())
	return name
}

// Earlier definitions can feed later expressions. Only the last occurrence
// of each name represents the effective value editable in values.yaml.
func (b *builder) environment(u *unit, last map[string]int) string {
	var entries, keys strings.Builder
	for _, v := range u.ext.Container.EnvFrom {
		fmt.Fprintf(&keys, " %q", v.Name)
	}
	for i, e := range u.ext.Container.Env {
		name := e["name"].(string)
		if last[name] != i {
			entries.WriteString(indent(2, b.yaml([]object{e})))
			continue
		}
		fmt.Fprintf(&keys, " %q", name)
		fmt.Fprintf(&entries, `  {{- if hasKey $v.env %q }}
  - name: {{ %q | quote }}
    value: {{ index $v.env %q | toString | replace "$" "$$" | quote }}
`, name, name, name)
		if verbatimEnv(e) {
			entries.WriteString("  {{- else }}\n")
			entries.WriteString(indent(2, b.yaml([]object{e})))
		}
		entries.WriteString("  {{- end }}\n")
	}
	return fmt.Sprintf(`{{- $extra := omit $v.env%s }}
{{- if or $extra %t }}
env:
%s  {{- range $name, $value := $extra }}
  - name: {{ $name | quote }}
    value: {{ $value | toString | replace "$" "$$" | quote }}
  {{- end }}
{{- end }}`, keys.String(), entries.Len() > 0, entries.String())
}

func (b *builder) container(workload, u *unit) {
	c := object{"name": u.name}
	last := u.lastEnv()
	if len(u.ext.Container.EnvFrom) > 0 {
		c["envFrom"] = []object{{"secretRef": object{"name": b.inheritedEnv(workload, u, last)}}}
	}
	s := u.svc
	if u.ext.Container.Command != nil {
		c["command"] = u.ext.Container.Command
	} else if len(s.Entrypoint) > 0 {
		c["command"] = []string(s.Entrypoint)
	}
	if u.ext.Container.Args != nil {
		c["args"] = u.ext.Container.Args
	} else if len(s.Command) > 0 {
		c["args"] = []string(s.Command)
	}
	if s.WorkingDir != "" {
		c["workingDir"] = slash(s.WorkingDir)
	}
	if sec := b.security(u); len(sec) > 0 {
		c["securityContext"] = sec
	}
	if u.native() && u.nested {
		c["restartPolicy"] = "Always"
	}
	if u.used == 0 || u.native() {
		if len(u.ext.Container.Ports) > 0 {
			c["ports"] = u.ext.Container.Ports
		} else if u.ext.Container.Ports == nil && len(u.ports) > 0 {
			c["ports"] = u.ports
		}
		b.probes(u, c)
	}
	b.Files[u.file()] += fmt.Sprintf(`{{ define "teachart.container.%s" -}}
{{- $v := index .Values.services %q -}}
{{- $image := $v.image.repository -}}
{{- with (toString $v.image.tag) }}{{ $image = printf "%%s:%%s" $image . }}{{ end -}}
%simage: {{ $image | quote }}
imagePullPolicy: {{ $v.image.pullPolicy }}
resources: {{- toYaml $v.resources | nindent 2 }}
%s
{{- end }}
`, u.name, u.key, b.yaml(c), b.environment(u, last))
}

func (b *builder) workload(u *unit) error {
	b.checkMergedAccounts(u)
	if u.once() {
		b.checkJobAccount(u)
	}
	pod := newPodVolumes(u)
	var containers, inherited strings.Builder
	for i, c := range slices.Concat(u.init, []*unit{u}, u.sidecars) {
		if c == u {
			containers.WriteString("      containers:\n")
		} else if i == 0 {
			containers.WriteString("      initContainers:\n")
		}
		if c.used <= 1 || b.Files[c.file()] == "" {
			b.container(u, c)
		}
		if c.inheritedFile != "" {
			fmt.Fprintf(&inherited, ` (include (print $.Template.BasePath "/%s") .)`, c.inheritedFile)
		}
		mounts, err := b.mounts(pod, c)
		if err != nil {
			return err
		}
		fmt.Fprintf(&containers, "        - {{ include \"teachart.container.%s\" . | nindent 10 }}\n", c.name)
		if len(mounts) > 0 {
			containers.WriteString(indent(10, b.yaml(object{"volumeMounts": mounts})))
		}
	}
	version, kind := "apps/v1", "Deployment"
	spec, podSpec := object{}, object{}
	if len(pod.list) > 0 {
		podSpec["volumes"] = pod.list
	}
	if u.ext.ServiceAccountName != "" {
		podSpec["serviceAccountName"] = u.ext.ServiceAccountName
	}
	if u.ext.PodSecurityContext != nil {
		podSpec["securityContext"] = u.ext.PodSecurityContext
	}
	switch {
	case u.once():
		version, kind = "batch/v1", "Job"
		podSpec["restartPolicy"] = "OnFailure"
		if u.svc.Restart == "no" {
			podSpec["restartPolicy"] = "Never"
		}
	case u.ext.StatefulSet != nil:
		kind = "StatefulSet"
		s := u.ext.StatefulSet
		if err := b.checkStatefulSetClaims(u); err != nil {
			return err
		}
		if s.ServiceName != "" {
			spec["serviceName"] = s.ServiceName
		}
		if s.PodManagementPolicy != "" {
			spec["podManagementPolicy"] = s.PodManagementPolicy
		}
		if len(s.VolumeClaimTemplates) > 0 {
			spec["volumeClaimTemplates"] = s.VolumeClaimTemplates
		}
	case len(pod.claims) > 0:
		spec["strategy"] = object{"type": "Recreate"}
	}
	var out strings.Builder
	fmt.Fprintf(&out, `---
apiVersion: %s
kind: %s
metadata:
  name: {{ include "teachart.name" %q }}
spec:
`, version, kind, u.name)
	if !u.once() {
		fmt.Fprintf(&out, `  replicas: {{ (index .Values.services %q).replicas }}
  selector:
    matchLabels: {{- include "teachart.labels" %q | nindent 6 }}
`, u.key, u.name)
	}
	if len(spec) > 0 {
		out.WriteString(indent(2, b.yaml(spec)))
	}
	fmt.Fprintf(&out, "  template:\n    metadata:\n      labels: {{- include \"teachart.labels\" %q | nindent 8 }}\n", u.name)
	if len(u.labels) > 0 {
		out.WriteString(indent(8, b.yaml(u.labels)))
	}
	if kind != "Job" && inherited.Len() > 0 {
		fmt.Fprintf(&out, "      annotations:\n        checksum/inherited-env: {{ list%s | toJson | sha256sum | quote }}\n", inherited.String())
	}
	out.WriteString("    spec:\n")
	if len(podSpec) > 0 {
		out.WriteString(indent(6, b.yaml(podSpec)))
	}
	out.WriteString(containers.String())
	b.registerResource(version, kind, u.name, u.file())
	b.Files[u.file()] += out.String()
	return nil
}
