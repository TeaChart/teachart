// Copyright © 2024 TeaChart Authors

package tohelm

import (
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
		switch field {
		case "image", "pull_policy", "restart", "scale", "entrypoint", "command", "environment", "env_file",
			"working_dir", "user", "privileged", "cap_add", "cap_drop", "ports", "expose", "healthcheck",
			"volumes", "configs", "secrets", "depends_on", "read_only", "deploy.replicas",
			"deploy.resources.limits.cpus", "deploy.resources.limits.memory",
			"deploy.resources.reservations.cpus", "deploy.resources.reservations.memory":
			continue
		case "networks":
			if conf, ok := u.svc.Networks["default"]; ok && len(u.svc.Networks) == 1 && conf == nil {
				continue
			}
		case "deploy", "deploy.resources", "deploy.resources.limits", "deploy.resources.reservations":
			nested, _ := fields[key].(object)
			b.checkFields(u, field+".", nested)
			continue
		}
		b.warn(convert.WarningSkip, "%s: skipped %s", u.key, field)
	}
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
	if h != nil && !h.Disable && len(h.Test) > 1 {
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

func (b *builder) container(u *unit) {
	c := object{"name": u.name}
	s := u.svc
	if len(s.Entrypoint) > 0 {
		c["command"] = []string(s.Entrypoint)
	}
	if len(s.Command) > 0 {
		c["args"] = []string(s.Command)
	}
	if s.WorkingDir != "" {
		c["workingDir"] = slash(s.WorkingDir)
	}
	if sec := b.security(u); len(sec) > 0 {
		c["securityContext"] = sec
	}
	if len(u.ports) > 0 {
		c["ports"] = u.ports
	}
	if u.used == 0 {
		b.probes(u, c)
	}
	b.Files[u.file()] += fmt.Sprintf(`{{ define "teachart.container.%s" -}}
{{- $v := index .Values.services %q -}}
{{- $image := $v.image.repository -}}
{{- with (toString $v.image.tag) }}{{ $image = printf "%%s:%%s" $image . }}{{ end -}}
%simage: {{ $image | quote }}
imagePullPolicy: {{ $v.image.pullPolicy }}
resources: {{- toYaml $v.resources | nindent 2 }}
{{- with $v.env }}
env:
  {{- range $name, $value := . }}
  - name: {{ $name | quote }}
    value: {{ $value | quote }}
  {{- end }}
{{- end }}
{{- end }}
`, u.name, u.key, b.yaml(c))
}

func (b *builder) workload(u *unit) error {
	pod := &podVolumes{owner: u, claims: map[string]string{}}
	var containers strings.Builder
	for i, c := range slices.Concat(u.init, []*unit{u}, u.sidecars) {
		if c == u {
			containers.WriteString("      containers:\n")
		} else if i == 0 {
			containers.WriteString("      initContainers:\n")
		}
		if c.used <= 1 || b.Files[c.file()] == "" {
			b.container(c)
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
		spec["serviceName"] = s.ServiceName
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
	out.WriteString("    spec:\n")
	if len(podSpec) > 0 {
		out.WriteString(indent(6, b.yaml(podSpec)))
	}
	out.WriteString(containers.String())
	b.Files[u.file()] += out.String()
	return nil
}
