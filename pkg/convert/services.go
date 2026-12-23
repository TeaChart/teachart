// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
)

const headlessClusterIP = "None"

func (c *converter) applyServices() {
	for i := range c.k8sService {
		input := &c.k8sService[i]
		svc := input.service
		matched := c.matchWorkloads(svc)
		input.matched = matched
		if len(matched) == 0 {
			c.skipResource("Service", " whose selector matches no workload", svc.Name)
			c.manifests = append(c.manifests, input.object)
			continue
		}

		namespace := svc.Namespace
		if namespace == "" {
			namespace = c.namespace()
		}
		for _, w := range matched {
			for _, name := range w.mainServices {
				addAliases(c.services[name], svc.Name, namespace)
			}
		}
		if svc.Spec.ClusterIP == headlessClusterIP {
			continue
		}
		c.publishPorts(svc, matched)
	}
}

func (c *converter) matchWorkloads(svc corev1.Service) []*workload {
	if len(svc.Spec.Selector) == 0 {
		return nil
	}
	selector := labels.SelectorFromSet(svc.Spec.Selector)
	var matched []*workload
	for _, w := range c.workloads {
		if len(w.mainServices) > 0 && selector.Matches(labels.Set(w.podLabels)) {
			matched = append(matched, w)
		}
	}
	return matched
}

func addAliases(svc *types.ServiceConfig, name, namespace string) {
	network := serviceNetwork(svc)
	for _, alias := range []string{
		name,
		name + "." + namespace,
		name + "." + namespace + ".svc",
		name + "." + namespace + ".svc.cluster.local",
	} {
		if !contains(network.Aliases, alias) {
			network.Aliases = append(network.Aliases, alias)
		}
	}
}

func serviceNetwork(svc *types.ServiceConfig) *types.ServiceNetworkConfig {
	if svc.Networks == nil {
		svc.Networks = map[string]*types.ServiceNetworkConfig{}
	}
	network := svc.Networks[defaultNetwork]
	if network == nil {
		network = &types.ServiceNetworkConfig{}
		svc.Networks[defaultNetwork] = network
	}
	return network
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func (c *converter) publishPorts(svc corev1.Service, matched []*workload) {
	exposed := svc.Spec.Type == corev1.ServiceTypeNodePort || svc.Spec.Type == corev1.ServiceTypeLoadBalancer
	var differences []string

	for _, port := range svc.Spec.Ports {
		for i, w := range matched {
			// Only one ordinal can bind the Service's fixed host port.
			if w.stateful != nil && w.ordinal != 0 {
				continue
			}
			target, ok := c.resolveTargetPort(svc, port, w)
			if !ok {
				continue
			}
			if i == 0 && int(port.Port) != target {
				differences = append(differences, fmt.Sprintf("port %d -> targetPort %d", port.Port, target))
			}
			host := int(port.Port)
			switch {
			case exposed && port.NodePort != 0:
				host = int(port.NodePort)
			case !exposed && !c.opts.PublishAll:
				continue
			}
			protocol := strings.ToLower(string(port.Protocol))
			if protocol == "" {
				protocol = "tcp"
			}
			service := c.services[publishTarget(w, target, port.TargetPort.StrVal)]
			published := strconv.Itoa(host)
			if w.stateful == nil && (w.split || w.replicas != nil && *w.replicas > 1) {
				published = ""
			}
			addPort(service, types.ServicePortConfig{
				Mode:      "ingress",
				Target:    uint32(target),
				Published: published,
				Protocol:  protocol,
			})
		}
	}

	if len(differences) > 0 {
		c.warn(WarningNotice, "Service %s: %s; other containers must connect to the targetPort because compose aliases cannot remap ports", svc.Name, strings.Join(differences, ", "))
	}
}

// publishTarget picks the service of the workload whose container declares the
// target port, falling back to the first service of the workload.
func publishTarget(w *workload, target int, targetName string) string {
	for _, ctr := range w.pod.Containers {
		for _, p := range ctr.Ports {
			if int(p.ContainerPort) == target || (targetName != "" && p.Name == targetName) {
				return serviceOfContainer(w, ctr.Name)
			}
		}
	}
	return w.mainServices[0]
}

func serviceOfContainer(w *workload, container string) string {
	if len(w.pod.Containers) == 1 {
		return w.mainServices[0]
	}
	for _, name := range w.mainServices {
		if strings.HasSuffix(name, "-"+container) {
			return name
		}
	}
	return w.mainServices[0]
}

func targetPort(port corev1.ServicePort, w *workload) (int, bool) {
	target := port.TargetPort
	if target.StrVal == "" && target.IntVal == 0 {
		return int(port.Port), true
	}
	if target.StrVal == "" {
		return int(target.IntVal), true
	}
	if number, err := strconv.Atoi(target.StrVal); err == nil {
		return number, true
	}
	for _, ctr := range w.pod.Containers {
		for _, p := range ctr.Ports {
			if p.Name == target.StrVal {
				return int(p.ContainerPort), true
			}
		}
	}
	return 0, false
}

func (c *converter) resolveTargetPort(svc corev1.Service, port corev1.ServicePort, w *workload) (int, bool) {
	target, ok := targetPort(port, w)
	if !ok {
		c.warn(WarningSkip, "skipped port %d of Service %s: named targetPort %s is not declared by %s %s", port.Port, svc.Name, port.TargetPort.StrVal, w.kind, w.name)
	}
	return target, ok
}

func addPort(svc *types.ServiceConfig, port types.ServicePortConfig) {
	for _, existing := range svc.Ports {
		if existing.Published == port.Published && existing.Target == port.Target && existing.Protocol == port.Protocol {
			return
		}
	}
	svc.Ports = append(svc.Ports, port)
}

func (c *converter) reportPortConflicts() {
	type published struct {
		host     string
		protocol string
	}
	owners := map[published][]string{}
	entries := map[published]int{}
	for _, name := range sortedKeys(c.services) {
		svc := c.services[name]
		for _, port := range svc.Ports {
			if port.Published == "" {
				if svc.Deploy != nil && svc.Deploy.Replicas != nil && *svc.Deploy.Replicas == 1 {
					c.warn(WarningNotice, "replica %s uses a random host port. Run docker compose port --index 1 %s %d to find the host port", name, name, port.Target)
				} else {
					c.warn(WarningNotice, "service %s uses random host ports for its replicas. Run docker compose port --index <n> %s %d to find the host port", name, name, port.Target)
				}
				continue
			}
			key := published{host: port.Published, protocol: port.Protocol}
			entries[key]++
			if !contains(owners[key], name) {
				owners[key] = append(owners[key], name)
			}
		}
	}

	keys := make([]published, 0, len(owners))
	for key := range owners {
		if entries[key] > 1 {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].host != keys[j].host {
			a, errA := strconv.Atoi(keys[i].host)
			b, errB := strconv.Atoi(keys[j].host)
			if errA == nil && errB == nil {
				return a < b
			}
			return keys[i].host < keys[j].host
		}
		return keys[i].protocol < keys[j].protocol
	})
	for _, key := range keys {
		c.warn(WarningConflict, "host port %s/%s is published by several services: %s", key.host, key.protocol, strings.Join(owners[key], ", "))
	}
}
