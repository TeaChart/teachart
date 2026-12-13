// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/distribution/reference"
	corev1 "k8s.io/api/core/v1"
)

const (
	restartNever     = "no"
	restartAlways    = "always"
	restartOnFailure = "on-failure"

	defaultProbePeriodSeconds    = 10
	defaultProbeTimeoutSeconds   = 1
	defaultProbeFailureThreshold = 3
)

func (c *converter) convertWorkloads() error {
	for _, w := range c.workloads {
		if err := c.convertWorkload(w); err != nil {
			return err
		}
	}
	return nil
}

type serviceName struct {
	name      string
	container corev1.Container
	init      bool
}

func serviceNames(w *workload, base string) []serviceName {
	var names []serviceName
	for _, ctr := range w.pod.InitContainers {
		names = append(names, serviceName{name: base + "-init-" + ctr.Name, container: ctr, init: true})
	}
	for _, ctr := range w.pod.Containers {
		name := base
		if len(w.pod.Containers) > 1 {
			name = base + "-" + ctr.Name
		}
		names = append(names, serviceName{name: name, container: ctr})
	}
	return names
}

func (c *converter) taken(names []serviceName) bool {
	for _, n := range names {
		if _, exists := c.services[n.name]; exists {
			return true
		}
	}
	return false
}

func (c *converter) convertWorkload(w *workload) error {
	names := serviceNames(w, w.name)
	if c.taken(names) {
		renamed := w.name + "-" + strings.ToLower(w.kind)
		names = serviceNames(w, renamed)
		if c.taken(names) {
			return fmt.Errorf("%s %q: service name %q is already used by another workload", w.kind, w.name, renamed)
		}
		c.warn(WarningNotice, "%s %s has the same name as another workload; its service is named %s", w.kind, w.name, renamed)
	}

	if w.kind == "StatefulSet" && w.replicas != nil && *w.replicas > 1 {
		c.warn(WarningNotice, "StatefulSet %s has %d replicas; only 1 replica is started", w.name, *w.replicas)
		one := int32(1)
		w.replicas = &one
	}

	mounts := countVolumeMounts(w.pod)
	var initServices []string
	for _, n := range names {
		svc, err := c.buildService(w, n, mounts)
		if err != nil {
			return err
		}
		switch {
		case n.init:
			svc.Restart = restartNever
			if len(initServices) > 0 {
				c.addDependency(svc, initServices[len(initServices)-1])
			}
			initServices = append(initServices, n.name)
		default:
			svc.Restart = restartPolicy(w)
			for _, init := range initServices {
				c.addDependency(svc, init)
			}
			if w.replicas != nil {
				if svc.Deploy == nil {
					svc.Deploy = &types.DeployConfig{}
				}
				svc.Deploy.Replicas = intPtr(int(*w.replicas))
			}
			w.mainServices = append(w.mainServices, n.name)
		}
		w.allServices = append(w.allServices, n.name)
		c.services[n.name] = svc
	}
	return nil
}

func restartPolicy(w *workload) string {
	if w.isJob {
		return restartNever
	}
	switch w.pod.RestartPolicy {
	case corev1.RestartPolicyOnFailure:
		return restartOnFailure
	case corev1.RestartPolicyNever:
		return restartNever
	default:
		return restartAlways
	}
}

func intPtr(v int) *int {
	return &v
}

func (c *converter) buildService(w *workload, n serviceName, mounts map[string]int) (*types.ServiceConfig, error) {
	ctr := n.container
	if _, err := reference.ParseNormalizedNamed(ctr.Image); err != nil {
		return nil, fmt.Errorf("service %s: invalid image %q: %w", n.name, ctr.Image, err)
	}
	svc := &types.ServiceConfig{
		Name:       n.name,
		Image:      ctr.Image,
		WorkingDir: ctr.WorkingDir,
	}
	if len(ctr.Command) > 0 {
		svc.Entrypoint = types.ShellCommand(ctr.Command)
	}
	if len(ctr.Args) > 0 {
		svc.Command = types.ShellCommand(ctr.Args)
	}
	svc.Environment = c.environment(n.name, ctr)
	c.applySecurity(svc, w, ctr)
	c.applyResources(svc, ctr)
	c.applyLivenessProbe(svc, ctr)
	if err := c.applyVolumes(svc, w, ctr, mounts); err != nil {
		return nil, err
	}
	return svc, nil
}

func (c *converter) applySecurity(svc *types.ServiceConfig, w *workload, ctr corev1.Container) {
	var uid, gid *int64
	if podCtx := w.pod.SecurityContext; podCtx != nil {
		uid, gid = podCtx.RunAsUser, podCtx.RunAsGroup
	}
	if ctx := ctr.SecurityContext; ctx != nil {
		if ctx.RunAsUser != nil {
			uid = ctx.RunAsUser
		}
		if ctx.RunAsGroup != nil {
			gid = ctx.RunAsGroup
		}
		if ctx.Privileged != nil && *ctx.Privileged {
			svc.Privileged = true
		}
		if caps := ctx.Capabilities; caps != nil {
			for _, capability := range caps.Add {
				svc.CapAdd = append(svc.CapAdd, string(capability))
			}
			for _, capability := range caps.Drop {
				svc.CapDrop = append(svc.CapDrop, string(capability))
			}
		}
	}
	switch {
	case uid != nil && gid != nil:
		svc.User = fmt.Sprintf("%d:%d", *uid, *gid)
	case uid != nil:
		svc.User = strconv.FormatInt(*uid, 10)
	case gid != nil:
		c.warn(WarningSkip, "skipped runAsGroup of service %s: runAsUser is not set", svc.Name)
	}
}

func (c *converter) applyResources(svc *types.ServiceConfig, ctr corev1.Container) {
	limits := resourceFrom(ctr.Resources.Limits)
	reservations := resourceFrom(ctr.Resources.Requests)
	if limits == nil && reservations == nil {
		return
	}
	if svc.Deploy == nil {
		svc.Deploy = &types.DeployConfig{}
	}
	svc.Deploy.Resources = types.Resources{Limits: limits, Reservations: reservations}
}

func resourceFrom(list corev1.ResourceList) *types.Resource {
	var res types.Resource
	if cpu, ok := list[corev1.ResourceCPU]; ok {
		res.NanoCPUs = strconv.FormatFloat(float64(cpu.MilliValue())/1000, 'f', -1, 64)
	}
	if memory, ok := list[corev1.ResourceMemory]; ok {
		res.MemoryBytes = types.UnitBytes(memory.Value())
	}
	if res.NanoCPUs == "" && res.MemoryBytes == 0 {
		return nil
	}
	return &res
}

func (c *converter) applyLivenessProbe(svc *types.ServiceConfig, ctr corev1.Container) {
	probe := ctr.LivenessProbe
	if probe == nil {
		return
	}
	if probe.Exec == nil {
		kind := "unsupported"
		switch {
		case probe.HTTPGet != nil:
			kind = "httpGet"
		case probe.TCPSocket != nil:
			kind = "tcpSocket"
		}
		c.warn(WarningSkip, "skipped %s livenessProbe of service %s: only exec probes are converted", kind, svc.Name)
		return
	}
	check := &types.HealthCheckConfig{Test: append(types.HealthCheckTest{"CMD"}, probe.Exec.Command...)}
	check.Interval = durationPtr(defaultInt32(probe.PeriodSeconds, defaultProbePeriodSeconds))
	check.Timeout = durationPtr(defaultInt32(probe.TimeoutSeconds, defaultProbeTimeoutSeconds))
	retries := uint64(defaultInt32(probe.FailureThreshold, defaultProbeFailureThreshold))
	check.Retries = &retries
	if probe.InitialDelaySeconds > 0 {
		check.StartPeriod = durationPtr(probe.InitialDelaySeconds)
	}
	svc.HealthCheck = check
}

func defaultInt32(value, fallback int32) int32 {
	if value > 0 {
		return value
	}
	return fallback
}

func durationPtr(seconds int32) *types.Duration {
	d := types.Duration(time.Duration(seconds) * time.Second)
	return &d
}

func (c *converter) environment(service string, ctr corev1.Container) types.MappingWithEquals {
	env := types.MappingWithEquals{}
	set := func(key, value string) {
		v := value
		env[key] = &v
	}

	for _, from := range ctr.EnvFrom {
		switch {
		case from.ConfigMapRef != nil:
			cm, ok := c.configMaps[from.ConfigMapRef.Name]
			if !ok {
				c.warnMissingReference(service, "ConfigMap", from.ConfigMapRef.Name, from.ConfigMapRef.Optional)
				continue
			}
			for _, key := range sortedKeys(cm.Data) {
				set(from.Prefix+key, cm.Data[key])
			}
		case from.SecretRef != nil:
			secret, ok := c.secrets[from.SecretRef.Name]
			if !ok {
				c.warnMissingReference(service, "Secret", from.SecretRef.Name, from.SecretRef.Optional)
				continue
			}
			data := secretData(secret)
			for _, key := range sortedKeys(data) {
				set(from.Prefix+key, string(data[key]))
			}
		}
	}

	for _, variable := range ctr.Env {
		source := variable.ValueFrom
		switch {
		case source == nil:
			set(variable.Name, variable.Value)
		case source.ConfigMapKeyRef != nil:
			ref := source.ConfigMapKeyRef
			cm, ok := c.configMaps[ref.Name]
			if !ok {
				c.warnMissingReference(service, "ConfigMap", ref.Name, ref.Optional)
				continue
			}
			value, ok := cm.Data[ref.Key]
			if !ok {
				c.warnMissingKey(service, variable.Name, "ConfigMap", ref.Name, ref.Key, ref.Optional)
				continue
			}
			set(variable.Name, value)
		case source.SecretKeyRef != nil:
			ref := source.SecretKeyRef
			secret, ok := c.secrets[ref.Name]
			if !ok {
				c.warnMissingReference(service, "Secret", ref.Name, ref.Optional)
				continue
			}
			value, ok := secretData(secret)[ref.Key]
			if !ok {
				c.warnMissingKey(service, variable.Name, "Secret", ref.Name, ref.Key, ref.Optional)
				continue
			}
			set(variable.Name, string(value))
		default:
			c.warn(WarningSkip, "skipped environment variable %s of service %s: fieldRef and resourceFieldRef are not supported", variable.Name, service)
		}
	}

	if len(env) == 0 {
		return nil
	}
	return env
}

func (c *converter) warnMissingReference(service, kind, name string, optional *bool) {
	if optional != nil && *optional {
		return
	}
	c.warn(WarningSkip, "skipped environment of service %s: %s %s is not part of the rendered manifests", service, kind, name)
}

func (c *converter) warnMissingKey(service, variable, kind, name, key string, optional *bool) {
	if optional != nil && *optional {
		return
	}
	c.warn(WarningSkip, "skipped environment variable %s of service %s: key %s not found in %s %s", variable, service, key, kind, name)
}

func secretData(secret corev1.Secret) map[string][]byte {
	data := map[string][]byte{}
	for key, value := range secret.Data {
		data[key] = value
	}
	for key, value := range secret.StringData {
		data[key] = []byte(value)
	}
	return data
}
