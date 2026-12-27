// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
)

func composePorts(u *unit) ([]xkube.Port, error) {
	ports := []xkube.Port{}
	add := func(p xkube.Port) {
		if p.Protocol == "" {
			p.Protocol = "TCP"
		}
		for i, prev := range ports {
			if prev.Port == p.Port && prev.Protocol == p.Protocol {
				if p.Name != "" {
					ports[i].Name = p.Name
				}
				if p.TargetPort != nil {
					ports[i].TargetPort = p.TargetPort
				}
				if p.NodePort != 0 {
					ports[i].NodePort = p.NodePort
				}
				return
			}
		}
		ports = append(ports, p)
	}
	for _, port := range u.svc.Ports {
		p := xkube.Port{Name: port.Name, Port: int(port.Target), Protocol: strings.ToUpper(port.Protocol)}
		if n, err := strconv.Atoi(port.Published); err == nil && n >= 30000 && n <= 32767 {
			p.NodePort = n
		}
		add(p)
	}
	for _, item := range u.svc.Expose {
		numbers, protocol, _ := strings.Cut(item, "/")
		start, end, ranged := strings.Cut(numbers, "-")
		lo, err := strconv.Atoi(start)
		hi := lo
		if err == nil && ranged {
			hi, err = strconv.Atoi(end)
		}
		if err != nil || lo < 1 || hi < lo || hi > 65535 {
			return nil, fmt.Errorf("services.%s.expose: invalid port %s", u.key, item)
		}
		for n := lo; n <= hi; n++ {
			add(xkube.Port{Port: n, Protocol: strings.ToUpper(protocol)})
		}
	}
	for _, p := range u.ext.Ports {
		add(p)
	}
	return ports, nil
}

func (u *unit) containerPort(p xkube.Port) {
	if u.ext.Container.Ports != nil {
		return
	}
	protocol := p.Protocol
	if protocol == "" {
		protocol = "TCP"
	}
	n := p.Port
	name, named := p.TargetPort.(string)
	if target, ok := p.TargetPort.(int64); ok {
		n = int(target)
	}
	if named {
		for _, sidecar := range u.companions() {
			for _, port := range sidecar.ext.Container.Ports {
				if port.Name == name {
					return
				}
			}
		}
		for _, exposed := range u.svc.Ports {
			if exposed.Name == name || len(u.svc.Ports) == 1 {
				n = int(exposed.Target)
				break
			}
		}
		if len(u.svc.Expose) == 1 && len(u.svc.Ports) == 0 {
			if target, err := strconv.Atoi(strings.Split(u.svc.Expose[0], "/")[0]); err == nil {
				n = target
			}
		}
	} else {
		name = p.Name
	}
	for _, prev := range u.ports {
		if name != "" && prev["name"] == name {
			return
		}
		if prev["containerPort"] == n && prev["protocol"] == protocol {
			if name != "" {
				prev["name"] = name
			}
			return
		}
	}
	port := object{"containerPort": n, "protocol": protocol}
	if name != "" {
		port["name"] = name
	}
	u.ports = append(u.ports, port)
}

func targetNumber(p xkube.Port) int64 {
	if target, ok := p.TargetPort.(int64); ok {
		return target
	}
	return int64(p.Port)
}

func (u *unit) ownsTarget(p xkube.Port) bool {
	name, named := p.TargetPort.(string)
	number := targetNumber(p)
	protocol := cmp.Or(p.Protocol, "TCP")
	for _, port := range u.ext.Container.Ports {
		if protocol != cmp.Or(string(port.Protocol), "TCP") {
			continue
		}
		if named && port.Name == name || !named && int64(port.ContainerPort) == number {
			return true
		}
	}
	return false
}

func (u *unit) serves(port xkube.Port) bool {
	if u.ownsTarget(port) {
		return true
	}
	for _, sidecar := range u.companions() {
		if sidecar.ownsTarget(port) {
			return true
		}
	}
	return false
}

func (u *unit) hasPrimary() bool {
	return u.ext.Container.Primary || slices.ContainsFunc(u.sidecars, func(c *unit) bool { return c.ext.Container.Primary })
}

func (u *unit) publishes(p xkube.Port) bool {
	for _, published := range u.svc.Ports {
		if int64(published.Target) == targetNumber(p) && cmp.Or(strings.ToUpper(published.Protocol), "TCP") == cmp.Or(p.Protocol, "TCP") {
			return true
		}
	}
	return false
}

func (b *builder) selectEndpoints(selected []*unit, service xkube.Service) map[*unit]bool {
	endpoints := map[*unit]bool{}
	var legacy []*unit
	for _, u := range selected {
		if u.ext.Container.Pod != "" || len(service.Ports) == 0 {
			endpoints[u] = true
		} else {
			legacy = append(legacy, u)
		}
	}
	if len(legacy) == 0 {
		return endpoints
	}
	selected = legacy
	for _, p := range service.Ports {
		match := func(accept func(*unit) bool) bool {
			found := false
			for _, u := range selected {
				if accept(u) {
					endpoints[u] = true
					found = true
					u.containerPort(p)
				}
			}
			return found
		}
		if match(func(u *unit) bool { return u.serves(p) }) {
			continue
		}
		_, named := p.TargetPort.(string)
		if !named && match((*unit).hasPrimary) {
			continue
		}
		// Older projects have no primary marker. Published ports and the pod IP
		// can still identify the first regular container in those projects.
		if match(func(u *unit) bool { return u.ext.Container.Ports == nil || !named && u.publishes(p) }) || named {
			continue
		}
		if match(func(u *unit) bool {
			network := u.svc.Networks["default"]
			return network != nil && network.Ipv4Address != ""
		}) {
			continue
		}
		endpoints[selected[0]] = true
		if len(selected) > 1 {
			b.warn(convert.WarningNotice, "Service %s: no primary container recorded for target port %d, using %s", service.Name, targetNumber(p), selected[0].key)
		}
	}
	return endpoints
}

func (b *builder) addServices() error {
	manifestServices := map[string]bool{}
	hookServices := map[string]bool{}
	for _, m := range b.top.Manifests {
		version, _ := m["apiVersion"].(string)
		if m["kind"] == "Service" && apiGroup(version) == "" {
			meta, _ := m["metadata"].(object)
			name, _ := meta["name"].(string)
			if len(manifestHooks(m)) > 0 {
				hookServices[name] = true
			} else {
				manifestServices[name] = true
			}
		}
	}
	for _, u := range b.workloads {
		for _, sidecar := range u.companions() {
			ports, err := composePorts(sidecar)
			if err != nil {
				return err
			}
			for _, p := range ports {
				sidecar.containerPort(p)
			}
		}
		ports, err := composePorts(u)
		if err != nil {
			return err
		}
		for _, p := range ports {
			u.containerPort(p)
		}
		if b.top.Services != nil || manifestServices[u.name] || hookServices[u.name] {
			continue
		}
		if len(ports) == 0 {
			b.warn(convert.WarningNotice, "%s: no ports or expose, no Service generated", u.key)
			continue
		}
		s := xkube.Service{Name: u.name, Type: "ClusterIP", Ports: ports}
		for _, p := range ports {
			if p.NodePort != 0 {
				s.Type = "NodePort"
			}
		}
		b.service(u.key, s, map[string]string{"app.kubernetes.io/name": u.name}, u.file())
	}
	assigned := map[string]bool{}
	for i, s := range b.top.Services {
		if manifestServices[s.Name] {
			continue
		}
		var selected []*unit
		for _, key := range s.Selector {
			u := b.units[key]
			if u == nil || u.used > 0 {
				b.warn(convert.WarningNotice, "Service %s: ignored selector for missing service %s", s.Name, key)
				continue
			}
			if !slices.Contains(selected, u) {
				selected = append(selected, u)
			}
		}
		if len(selected) == 0 && len(s.Selector) > 0 {
			continue
		}
		key := s.Name
		selector := map[string]string{}
		if len(selected) > 0 {
			label := "teachart.io/" + dns(s.Name)
			selector[label] = "true"
			endpoints := b.selectEndpoints(selected, s)
			var owner *unit
			for _, u := range selected {
				if !endpoints[u] {
					continue
				}
				if owner == nil {
					owner = u
				}
				u.labels[label] = "true"
			}
			if owner != nil && !assigned[owner.key] {
				key = owner.key
			}
		}
		if assigned[key] {
			key = fmt.Sprintf("%s-service-%d", s.Name, i)
		}
		assigned[key] = true
		if b.services[key] == nil {
			b.services[key] = object{}
		}
		file := fmt.Sprintf("templates/service.%d.yaml", i)
		b.addFile(file, "")
		b.service(key, s, selector, file)
	}
	return nil
}

func (b *builder) service(key string, s xkube.Service, selector map[string]string, file string) {
	if s.Type == "" {
		s.Type = "ClusterIP"
	}
	for i, p := range s.Ports {
		if p.Name == "" && len(s.Ports) > 1 {
			protocol := strings.ToLower(p.Protocol)
			if protocol == "" {
				protocol = "tcp"
			}
			s.Ports[i].Name = fmt.Sprintf("%s-%d", protocol, p.Port)
		}
	}
	b.services[key]["service"] = object{"type": s.Type, "ports": s.Ports}
	spec := object{}
	if len(selector) > 0 {
		spec["selector"] = selector
	}
	if s.Headless {
		spec["clusterIP"] = "None"
	}
	if s.PublishNotReadyAddresses {
		spec["publishNotReadyAddresses"] = true
	}
	out := fmt.Sprintf(`---
apiVersion: v1
kind: Service
metadata:
  name: %q
spec:
  {{- $service := (index .Values.services %q).service }}
  {{- $ports := deepCopy $service.ports }}
  {{- if not (has $service.type (list "NodePort" "LoadBalancer")) }}
    {{- range $ports }}{{ $_ := unset . "nodePort" }}{{ end }}
  {{- end }}
  type: {{ $service.type }}
  ports: {{- toYaml $ports | nindent 4 }}
`, s.Name, key)
	if len(spec) > 0 {
		out += indent(2, b.yaml(spec))
	}
	b.registerResource("v1", "Service", s.Name, file)
	b.Files[file] += out
	fmt.Fprintf(&b.notes, "Service %s\n", s.Name)
	if len(s.Ports) > 0 {
		fmt.Fprintf(&b.notes, "  kubectl -n {{ .Release.Namespace }} port-forward service/%s %d:%d\n", s.Name, s.Ports[0].Port, s.Ports[0].Port)
	}
}
