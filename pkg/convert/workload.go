// Copyright © 2024 TeaChart Authors

package convert

import (
	"cmp"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/distribution/reference"
	appsv1 "k8s.io/api/apps/v1"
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

const podSubnet = "10.213.0.0/16"

func needsIdentity(ctr corev1.Container) bool {
	for _, env := range ctr.Env {
		if src := env.ValueFrom; src != nil && src.FieldRef != nil {
			switch src.FieldRef.FieldPath {
			case "metadata.name", "status.podIP":
				return true
			}
		}
	}
	return false
}

// applyAccountAlias resolves the deprecated field serviceAccount like the Kubernetes API server.
func applyAccountAlias(pod *corev1.PodSpec) {
	pod.ServiceAccountName = cmp.Or(pod.ServiceAccountName, pod.DeprecatedServiceAccount)
}

func isNativeSidecar(init corev1.Container) bool {
	return init.RestartPolicy != nil && *init.RestartPolicy == corev1.ContainerRestartPolicyAlways
}

// runsSidecar excludes CronJobs, whose scheduler script starts and stops the sidecars.
func (w *workload) runsSidecar(n serviceName) bool {
	return n.init && w.cronJob == nil && isNativeSidecar(n.container)
}

func (c *converter) convertWorkloads() error {
	workloads := c.workloads
	c.workloads = nil
	for _, w := range workloads {
		count := 1
		identity := w.stateful != nil || slices.ContainsFunc(w.pod.Containers, needsIdentity) || slices.ContainsFunc(w.pod.InitContainers, needsIdentity)
		if w.replicas != nil && *w.replicas > 1 && identity {
			count = int(*w.replicas)
		}
		if w.stateful != nil && count > 10 {
			c.warn(WarningNotice, "StatefulSet %s will start all %d replicas in Compose, which may use substantial CPU and memory", w.name, count)
		}
		var previous *workload
		for i := range count {
			pod := *w
			pod.podID = w.workloadID
			if count > 1 {
				pod.podID += "/" + strconv.Itoa(i)
				pod.split = true
				pod.ordinal = i
				pod.name = fmt.Sprintf("%s-%d", w.name, i)
				pod.replicas = new(int32(1))
			}
			if err := c.convertWorkload(&pod); err != nil {
				return err
			}
			if previous != nil && w.stateful != nil && w.stateful.Spec.PodManagementPolicy != appsv1.ParallelPodManagement {
				c.orderPods(&pod, previous)
			}
			c.workloads = append(c.workloads, &pod)
			previous = &pod
		}
	}
	for _, w := range c.workloads {
		if w.nonRoot && len(w.sharedVolumes)+len(w.fsGroupVolumes) > 0 || len(w.claimSubPaths) > 0 {
			c.addVolumePermissions(w)
		}
	}
	if err := c.assignPodIPs(); err != nil {
		return err
	}
	c.markSidecarHealthchecks()
	c.waitForHealthyWorkloads()
	c.addProbeTools()
	c.excludeRestoredJobs()
	if err := c.convertIsolated(); err != nil {
		return err
	}
	c.markHooks()
	return nil
}

// markSidecarHealthchecks must run after assignPodIPs, which rebuilds the extensions of some services.
func (c *converter) markSidecarHealthchecks() {
	for _, w := range c.workloads {
		for i, ctr := range w.pod.InitContainers {
			if svc := c.services[w.allServices[i]]; isNativeSidecar(ctr) && svc.HealthCheck != nil {
				svc.Extensions[kubeKey].(map[string]any)["composeOnlyHealthcheck"] = true
			}
		}
	}
}

// waitForHealthyWorkloads avoids failed attempts of init containers that need another workload.
// Only workloads without init containers are awaited, which rules out cycles.
func (c *converter) waitForHealthyWorkloads() {
	var healthy []string
	for _, w := range c.workloads {
		if len(w.pod.InitContainers) > 0 || restartPolicy(w) != restartAlways || w.replicas != nil && *w.replicas == 0 {
			continue
		}
		for _, name := range w.mainServices {
			if c.services[name].HealthCheck != nil {
				healthy = append(healthy, name)
			}
		}
	}
	if len(healthy) == 0 {
		return
	}
	slices.Sort(healthy)
	for _, w := range c.workloads {
		if len(w.pod.InitContainers) == 0 || w.preInstall {
			continue
		}
		svc := c.services[w.allServices[0]]
		if svc.DependsOn == nil {
			svc.DependsOn = types.DependsOnConfig{}
		}
		for _, name := range healthy {
			// Optional, so that a service that becomes healthy only after this workload does not fail the project.
			svc.DependsOn[name] = types.ServiceDependency{Condition: types.ServiceConditionHealthy, Required: false}
		}
		svc.Extensions[kubeKey].(map[string]any)["composeOnlyDependsOn"] = healthy
	}
}

func (c *converter) assignPodIPs() error {
	// Allocate from the high end to leave room for Docker's dynamic addresses.
	ip := netip.MustParseAddr("10.213.255.254")
	gateway := netip.MustParsePrefix(podSubnet).Addr().Next()
	for _, name := range sortedKeys(c.onPodIP) {
		if ip.Compare(gateway) <= 0 {
			return fmt.Errorf("no free pod IP addresses in %s", podSubnet)
		}
		serviceNetwork(c.services[name]).Ipv4Address = ip.String()
		for _, resolve := range c.onPodIP[name] {
			resolve(ip.String())
		}
		ip = ip.Prev()
	}
	return nil
}

func (c *converter) orderPods(pod, previous *workload) {
	for _, name := range pod.allServices {
		svc := c.services[name]
		if svc.DependsOn == nil {
			svc.DependsOn = types.DependsOnConfig{}
		}
		for _, dependency := range previous.mainServices {
			condition := "service_started"
			if c.services[dependency].HealthCheck != nil {
				condition = "service_healthy"
			}
			svc.DependsOn[dependency] = types.ServiceDependency{Condition: condition, Required: true}
		}
	}
}

type serviceName struct {
	name      string
	container corev1.Container
	init      bool
	index     int
}

func serviceNames(w *workload, base string) []serviceName {
	var names []serviceName
	for i, ctr := range w.pod.InitContainers {
		names = append(names, serviceName{name: base + "-init-" + ctr.Name, container: ctr, init: true, index: i})
	}
	for i, ctr := range w.pod.Containers {
		name := base
		if len(w.pod.Containers) > 1 {
			name = base + "-" + ctr.Name
		}
		names = append(names, serviceName{name: name, container: ctr, index: i})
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
	w.podName = w.name
	names := serviceNames(w, w.name)
	if c.taken(names) {
		renamed := w.name + "-" + strings.ToLower(w.kind)
		for i := 1; w.upgradeOnly() && c.taken(serviceNames(w, renamed)); i++ {
			renamed = fmt.Sprintf("%s-%s-%d", w.name, strings.ToLower(w.kind), i)
		}
		w.podName = renamed
		names = serviceNames(w, renamed)
		if c.taken(names) {
			return fmt.Errorf("%s %q: service name %q is already used by another workload", w.kind, w.name, renamed)
		}
		c.warn(WarningNotice, "%s %s has the same name as another workload; its service is named %s", w.kind, w.name, renamed)
	}

	if w.stateful != nil {
		w.podName = fmt.Sprintf("%s-%d", w.stateful.Name, w.ordinal)
	}
	// Compose cannot bind one address to multiple services. The first regular container owns the pod IP.
	if len(w.pod.Containers) > 0 {
		w.primaryService = names[len(w.pod.InitContainers)].name
	} else if len(names) > 0 {
		w.primaryService = names[0].name
	}
	w.sharedVolumes = map[volumeKey]string{}
	w.fsGroupVolumes = map[string]bool{}
	w.nonRoot = needsVolumePermissions(w.pod)
	w.splitVolumes = splitEmptyDirs(w.pod)
	w.claimSubPaths = map[string][]string{}
	mounts := w.countVolumeMounts()
	if w.stateful != nil {
		w.claimVolumes = map[string]string{}
		for _, claim := range w.stateful.Spec.VolumeClaimTemplates {
			if !w.split && mounts[volumeKey{name: claim.Name}] == 0 {
				continue
			}
			name := c.claimTemplateVolume(w, claim.Name)
			w.claimVolumes[claim.Name] = name
			c.volumes[name] = claimVolume(claim.Spec)
		}
		c.warnClaimSubPaths(w)
	}
	var initServices []string
	initConditions := map[string]string{}
	for _, n := range names {
		svc, err := c.buildService(w, n, mounts)
		if err != nil {
			return err
		}
		switch {
		case n.init:
			initConditions[n.name] = conditionCompleted
			svc.Restart = restartOnFailure
			if w.pod.RestartPolicy == corev1.RestartPolicyNever {
				svc.Restart = restartNever
			}
			if w.runsSidecar(n) {
				initConditions[n.name] = types.ServiceConditionStarted
				if c.startupChecks[n.name] {
					initConditions[n.name] = types.ServiceConditionHealthy
				}
				svc.Restart = restartAlways
				applyReplicas(svc, w)
				if w.isJob {
					c.warn(WarningNotice, "service %s is a sidecar of Job %s and keeps running after the Job finishes; stop it manually", n.name, w.name)
				}
			} else if isZero(w.replicas) {
				setReplicas(svc, 0)
			}
			if len(initServices) > 0 {
				previous := initServices[len(initServices)-1]
				addConditionalDependency(svc, previous, initConditions[previous])
			}
			initServices = append(initServices, n.name)
		default:
			if w.split && w.stateful != nil {
				svc.Hostname = w.name
				if headless := w.stateful.Spec.ServiceName; headless != "" {
					addAliases(svc, w.name+"."+headless, w.namespace)
				}
			}
			svc.Restart = restartPolicy(w)
			for _, init := range initServices {
				addConditionalDependency(svc, init, initConditions[init])
			}
			applyReplicas(svc, w)
			w.mainServices = append(w.mainServices, n.name)
		}
		w.allServices = append(w.allServices, n.name)
		c.services[n.name] = svc
		identity := ServiceIdentity{Workload: w.workloadID, Container: n.container.Name, Init: n.init}
		if w.split {
			identity.Ordinal = intPtr(w.ordinal)
		}
		c.serviceIdentities[n.name] = identity
	}
	return nil
}

func applyReplicas(svc *types.ServiceConfig, w *workload) {
	if w.replicas != nil {
		setReplicas(svc, int(*w.replicas))
	}
}

func setReplicas(svc *types.ServiceConfig, count int) {
	if svc.Deploy == nil {
		svc.Deploy = &types.DeployConfig{}
	}
	svc.Deploy.Replicas = &count
	if count == 0 {
		// With only deploy.replicas 0, "up" of some Compose versions (seen in v5.3.1) fails for lack of a container.
		// Remove this once the oldest supported Compose accepts deploy.replicas 0 alone.
		svc.SetScale(0)
	}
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

func (c *converter) buildService(w *workload, n serviceName, mounts map[volumeKey]int) (*types.ServiceConfig, error) {
	ctr := n.container
	if _, err := reference.ParseNormalizedNamed(ctr.Image); err != nil {
		return nil, fmt.Errorf("service %s: invalid image %q: %w", n.name, ctr.Image, err)
	}
	svc := &types.ServiceConfig{
		Name:       n.name,
		Image:      ctr.Image,
		WorkingDir: ctr.WorkingDir,
	}
	inherited := c.resolveEnvFrom(w, svc.Name, ctr.EnvFrom)
	resolve := func(ip string) {
		env, literals := c.environment(w, svc.Name, ctr.Env, inherited, ip)
		svc.Environment = env
		svc.Extensions = w.serviceExtensions(n, inherited, literals)
		svc.Entrypoint = expandCommand(ctr.Command, svc.Environment)
		svc.Command = expandCommand(ctr.Args, svc.Environment)
	}
	if !w.isolated() && slices.ContainsFunc(ctr.Env, func(env corev1.EnvVar) bool {
		return env.ValueFrom != nil && env.ValueFrom.FieldRef != nil && env.ValueFrom.FieldRef.FieldPath == "status.podIP"
	}) {
		// Dependent values need the final address, assigned in sorted service order.
		c.onPodIP[w.primaryService] = append(c.onPodIP[w.primaryService], resolve)
	} else {
		resolve("")
	}
	c.applySecurity(svc, w, ctr)
	c.applyResources(svc, ctr)
	switch {
	case !w.isolated():
		c.applyHealthCheck(svc, w, n)
	case w.upgradeOnly():
		c.applyUpgradeJobProbes(svc, w, n)
	case ctr.LivenessProbe != nil:
		c.warn(WarningNotice, "livenessProbe of service %s has no effect: Compose does not restart unhealthy tasks of a CronJob", svc.Name)
	}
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
		if ctx.ReadOnlyRootFilesystem != nil && *ctx.ReadOnlyRootFilesystem {
			svc.ReadOnly = true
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
	if podCtx := w.pod.SecurityContext; podCtx != nil {
		for _, group := range podCtx.SupplementalGroups {
			addGroup(svc, group)
		}
	}
}

func addGroup(svc *types.ServiceConfig, gid int64) {
	group := strconv.FormatInt(gid, 10)
	if _, primary, _ := strings.Cut(svc.User, ":"); primary != group && !slices.Contains(svc.GroupAdd, group) {
		svc.GroupAdd = append(svc.GroupAdd, group)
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
		res.NanoCPUs = types.NanoCPUs(float32(cpu.MilliValue()) / 1000)
	}
	if memory, ok := list[corev1.ResourceMemory]; ok {
		res.MemoryBytes = types.UnitBytes(memory.Value())
	}
	if res.NanoCPUs == 0 && res.MemoryBytes == 0 {
		return nil
	}
	return &res
}

func (c *converter) applyHealthCheck(svc *types.ServiceConfig, w *workload, n serviceName) {
	ctr := n.container
	if w.runsSidecar(n) && ctr.StartupProbe != nil && c.applyProbe(svc, w.pod, ctr, ctr.StartupProbe, "startupProbe") {
		c.startupChecks[svc.Name] = true
		return
	}
	if ctr.LivenessProbe != nil {
		c.applyProbe(svc, w.pod, ctr, ctr.LivenessProbe, "livenessProbe")
	}
}

// applyProbe reports whether the probe became the healthcheck. If not, it has added a warning.
func (c *converter) applyProbe(svc *types.ServiceConfig, pod corev1.PodSpec, ctr corev1.Container, probe *corev1.Probe, field string) bool {
	switch {
	case probe.Exec != nil:
		svc.HealthCheck = healthCheck(probe, append(types.HealthCheckTest{"CMD"}, probe.Exec.Command...))
		return true
	case probe.HTTPGet != nil || probe.TCPSocket != nil:
		return c.applyNetworkProbe(svc, pod, ctr, probe, field)
	default:
		kind := "unsupported"
		if probe.GRPC != nil {
			kind = "grpc"
		}
		c.warn(WarningSkip, "skipped %s %s of service %s: only exec, httpGet and tcpSocket probes are converted", kind, field, svc.Name)
		return false
	}
}

func healthCheck(probe *corev1.Probe, test types.HealthCheckTest) *types.HealthCheckConfig {
	check := &types.HealthCheckConfig{Test: test}
	check.Interval = durationPtr(defaultInt32(probe.PeriodSeconds, defaultProbePeriodSeconds))
	check.Timeout = durationPtr(defaultInt32(probe.TimeoutSeconds, defaultProbeTimeoutSeconds))
	retries := uint64(defaultInt32(probe.FailureThreshold, defaultProbeFailureThreshold))
	check.Retries = &retries
	if probe.InitialDelaySeconds > 0 {
		check.StartPeriod = durationPtr(probe.InitialDelaySeconds)
	}
	return check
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

func expandCommand(command []string, env types.MappingWithEquals) types.ShellCommand {
	var expanded types.ShellCommand
	for _, arg := range command {
		expanded = append(expanded, expandValue(arg, env))
	}
	return expanded
}

var envReference = regexp.MustCompile(`\$\$|\$\([^)]*\)`)

func expandValue(value string, env types.MappingWithEquals) string {
	return envReference.ReplaceAllStringFunc(value, func(match string) string {
		if match == "$$" {
			return "$"
		}
		if replacement := env[match[2:len(match)-1]]; replacement != nil {
			return *replacement
		}
		return match
	})
}

func (c *converter) markSecretEnv(service, variable string) {
	if c.secretEnv[service] == nil {
		c.secretEnv[service] = map[string]bool{}
	}
	c.secretEnv[service][variable] = true
}

func (c *converter) expandsSecretEnv(service, value string) bool {
	return slices.ContainsFunc(envReference.FindAllString(value, -1), func(match string) bool {
		return match != "$$" && c.secretEnv[service][match[2:len(match)-1]]
	})
}

func (c *converter) secretEnvNames() map[string][]string {
	names := make(map[string][]string, len(c.secretEnv))
	for service, variables := range c.secretEnv {
		names[service] = sortedKeys(variables)
	}
	return names
}

func (c *converter) resolveEnvFrom(w *workload, service string, sources []corev1.EnvFromSource) []corev1.EnvVar {
	var inherited []corev1.EnvVar
	index := map[string]int{}
	set := func(key, value string) {
		if i, ok := index[key]; ok {
			inherited[i].Value = value
			return
		}
		index[key] = len(inherited)
		inherited = append(inherited, corev1.EnvVar{Name: key, Value: value})
	}

	for _, from := range sources {
		switch {
		case from.ConfigMapRef != nil:
			cm, _, ok := c.findConfigMap(w, from.ConfigMapRef.Name)
			if !ok {
				c.warnMissingReference(service, "ConfigMap", w.namespace, from.ConfigMapRef.Name, from.ConfigMapRef.Optional)
				continue
			}
			for _, key := range sortedKeys(cm.Data) {
				set(from.Prefix+key, cm.Data[key])
			}
		case from.SecretRef != nil:
			secret, _, ok := c.findSecret(w, from.SecretRef.Name)
			if !ok {
				c.warnMissingReference(service, "Secret", w.namespace, from.SecretRef.Name, from.SecretRef.Optional)
				continue
			}
			data := secretData(secret)
			for _, key := range sortedKeys(data) {
				set(from.Prefix+key, string(data[key]))
				c.markSecretEnv(service, from.Prefix+key)
			}
		}
	}

	return inherited
}

func (c *converter) environment(w *workload, service string, explicit, inherited []corev1.EnvVar, ip string) (types.MappingWithEquals, map[int]string) {
	env := types.MappingWithEquals{}
	// A later env entry can overwrite a key reference with the same name.
	literals := map[int]string{}
	set := func(key, value string) { env[key] = &value }
	for _, variable := range inherited {
		set(variable.Name, variable.Value)
	}
	for i, variable := range explicit {
		source := variable.ValueFrom
		switch {
		case source == nil:
			if c.expandsSecretEnv(service, variable.Value) {
				c.markSecretEnv(service, variable.Name)
			}
			set(variable.Name, expandValue(variable.Value, env))
		case source.ConfigMapKeyRef != nil:
			ref := source.ConfigMapKeyRef
			cm, _, ok := c.findConfigMap(w, ref.Name)
			if !ok {
				c.warnMissingReference(service, "ConfigMap", w.namespace, ref.Name, ref.Optional)
				continue
			}
			value, ok := cm.Data[ref.Key]
			if !ok {
				c.warnMissingKey(service, variable.Name, "ConfigMap", ref.Name, ref.Key, ref.Optional)
				continue
			}
			literals[i] = value
			set(variable.Name, value)
		case source.SecretKeyRef != nil:
			ref := source.SecretKeyRef
			// The previous release may have had the value even if it is missing now.
			c.markSecretEnv(service, variable.Name)
			secret, _, ok := c.findSecret(w, ref.Name)
			if !ok {
				c.warnMissingReference(service, "Secret", w.namespace, ref.Name, ref.Optional)
				continue
			}
			value, ok := secretData(secret)[ref.Key]
			if !ok {
				c.warnMissingKey(service, variable.Name, "Secret", ref.Name, ref.Key, ref.Optional)
				continue
			}
			literals[i] = string(value)
			set(variable.Name, literals[i])
		case source.FieldRef != nil:
			switch field := source.FieldRef.FieldPath; field {
			case "metadata.name":
				set(variable.Name, w.podName)
			case "metadata.namespace":
				set(variable.Name, w.namespace)
			case "status.podIP":
				if w.cronJob != nil {
					c.warn(WarningSkip, "skipped environment variable %s of service %s: concurrent runs of a CronJob cannot share a fixed pod IP", variable.Name, service)
					continue
				}
				if w.upgradeOnly() {
					c.warn(WarningSkip, "skipped environment variable %s of service %s: a Job that runs only during an upgrade has no fixed pod IP", variable.Name, service)
					continue
				}
				set(variable.Name, ip)
			default:
				c.warn(WarningSkip, "skipped environment variable %s of service %s: fieldRef %s is not supported", variable.Name, service, field)
			}
		default:
			c.warn(WarningSkip, "skipped environment variable %s of service %s: resourceFieldRef is not supported", variable.Name, service)
		}
	}

	if len(env) == 0 {
		return nil, literals
	}
	return env, literals
}

func (c *converter) warnMissingReference(service, kind, namespace, name string, optional *bool) {
	if optional != nil && *optional {
		return
	}
	c.warn(WarningSkip, "skipped environment of service %s: %s %s is not part of the rendered manifests%s", service, kind, name, c.otherNamespaces(kind, namespace, name))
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
