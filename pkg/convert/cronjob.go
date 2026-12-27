// Copyright © 2024 TeaChart Authors

package convert

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Hosts may lack a time zone database.

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/robfig/cron/v3"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
)

const (
	schedulerImage      = "docker:29.10.2-cli"
	schedulerSocket     = "/var/run/docker.sock"
	schedulerProjectDir = "/teachart/project"
	schedulerVolumesDir = "/teachart/volumes"
	// schedulerStopMargin must exceed stop_margin in schedulerScript.
	schedulerStopMargin = 30 * time.Second

	defaultBackoffLimit           = 6
	defaultTerminationGracePeriod = 30

	// cronStar is the bit that the cron parser sets for fields without a restriction.
	cronStar = 1 << 63
)

// The table of UTC offsets has fixed bounds, so that the output does not depend on the conversion date.
var (
	zoneTableStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	zoneTableEnd   = time.Date(2050, 1, 1, 0, 0, 0, 0, time.UTC)
)

type cronJob struct {
	spec     batchv1.CronJobSpec
	schedule *cron.SpecSchedule
	location *time.Location
	workload *workload
}

func configMapKey(name string) string { return "ConfigMap/" + name }

func secretKey(name string) string { return "Secret/" + name }

func (c *converter) collectCronJob(obj object) error {
	var resource batchv1.CronJob
	if err := obj.decode(&resource); err != nil {
		return err
	}
	c.manifests = append(c.manifests, obj)

	job := &cronJob{spec: resource.Spec}
	template := job.spec.JobTemplate.Spec.Template
	job.workload = &workload{
		kind: obj.kind, name: resource.Name, namespace: c.objectNamespace(obj),
		pod: template.Spec, isJob: true, cronJob: job,
	}
	applyAccountAlias(&job.workload.pod)
	job.workload.workloadID = job.workload.namespace + "/" + obj.kind + "/" + resource.Name
	job.workload.podID = job.workload.workloadID
	c.cronJobs = append(c.cronJobs, job)

	var err error
	if job.schedule, err = parseSchedule(job.spec.Schedule); err != nil {
		c.warn(WarningSkip, "skipped CronJob %s: schedule %q is not supported: %v", resource.Name, job.spec.Schedule, err)
	} else if job.location, err = parseTimeZone(job.spec.TimeZone); err != nil {
		c.warn(WarningSkip, "skipped CronJob %s: timeZone %q is not supported: %v", resource.Name, *job.spec.TimeZone, err)
	}
	return nil
}

func (job *cronJob) supported() bool { return job.schedule != nil && job.location != nil }

func (job *cronJob) profile() string { return "cronjob-" + job.workload.podName }

func parseSchedule(expression string) (*cron.SpecSchedule, error) {
	if strings.Contains(expression, "TZ") {
		return nil, errors.New("the time zone must be set in timeZone")
	}
	schedule, err := cron.ParseStandard(expression)
	if err != nil {
		return nil, err
	}
	spec, ok := schedule.(*cron.SpecSchedule)
	if !ok {
		return nil, errors.New("@every has no fixed times")
	}
	return spec, nil
}

// parseTimeZone applies the rules of the Kubernetes API server.
func parseTimeZone(name *string) (*time.Location, error) {
	switch {
	case name == nil:
		return time.UTC, nil
	case *name == "":
		return nil, errors.New("it must not be empty")
	case strings.EqualFold(*name, "Local"):
		return nil, errors.New("it must be an explicit time zone")
	}
	return time.LoadLocation(*name)
}

func fieldValues(bits uint64) string {
	var values []string
	for value := range 60 {
		if bits&(1<<value) != 0 {
			values = append(values, strconv.Itoa(value))
		}
	}
	return strings.Join(values, " ")
}

// zoneOffsets lists "<unix time>:<UTC offset in seconds>" for every change of the offset. It does not use
// Time.ZoneBounds, whose end can lie before the given time in the last days of a leap year.
func zoneOffsets(location *time.Location) string {
	offsetAt := func(unix int64) int {
		_, offset := time.Unix(unix, 0).In(location).Zone()
		return offset
	}
	const day = 24 * 60 * 60
	start := zoneTableStart.Unix()
	offset := offsetAt(start)
	offsets := []string{fmt.Sprintf("%d:%d", start, offset)}
	for ; start < zoneTableEnd.Unix(); start += day {
		if offsetAt(start+day) == offset {
			continue
		}
		change := start + int64(sort.Search(day, func(i int) bool { return offsetAt(start+int64(i)) != offset }))
		offset = offsetAt(change)
		offsets = append(offsets, fmt.Sprintf("%d:%d", change, offset))
	}
	return strings.Join(offsets, " ")
}

// convertIsolated runs last, so that other workloads keep their service and volume names.
func (c *converter) convertIsolated() error {
	var supported []*cronJob
	for _, job := range c.cronJobs {
		if !job.supported() {
			continue
		}
		if err := c.convertWorkload(job.workload); err != nil {
			return err
		}
		supported = append(supported, job)
	}
	for _, job := range supported {
		c.isolate(job.workload, job.profile())
	}
	for _, job := range supported {
		c.addScheduler(job)
	}
	if err := c.convertUpgradeJobs(); err != nil {
		return err
	}
	c.restoreInstallJobs()
	return nil
}

func (c *converter) isolatedWorkloads() []*workload {
	workloads := slices.Clone(c.upgradeJobs)
	for _, job := range c.cronJobs {
		workloads = append(workloads, job.workload)
	}
	return workloads
}

func (c *converter) addScheduler(job *cronJob) {
	w, spec := job.workload, job.spec.JobTemplate.Spec
	base := w.name + "-scheduler"
	name := c.freeServiceName(base)
	if name != base {
		c.warn(WarningNotice, "CronJob %s: its scheduler service is named %s because %s is already used", w.name, name, base)
	}
	c.warn(WarningNotice, "CronJob %s: service %s mounts the Docker socket, which gives it root-equivalent access to the host", w.name, name)
	if value := spec.Completions; value != nil && *value > 1 {
		c.warn(WarningSkip, "skipped completions %d of CronJob %s: each run starts the task once", *value, w.name)
	}
	if value := spec.Parallelism; value != nil && *value > 1 {
		c.warn(WarningSkip, "skipped parallelism %d of CronJob %s: each run starts the task once", *value, w.name)
	}

	grace := int64(defaultTerminationGracePeriod)
	if w.pod.TerminationGracePeriodSeconds != nil {
		grace = max(*w.pod.TerminationGracePeriodSeconds, 0)
	}
	perRun, persistent := c.taskVolumes(w)
	env := types.MappingWithEquals{}
	for key, value := range job.environment(grace, perRun) {
		env[key] = &value
	}
	// TODO: once Compose jobs are stable and Docker Engine needs no manually enabled extension for them,
	// run CronJobs with them and drop the Docker socket mount.
	scheduler := &types.ServiceConfig{
		Name:            name,
		Image:           schedulerImage,
		Init:            new(true),
		Restart:         restartAlways,
		Entrypoint:      types.ShellCommand{"sh", "-c"},
		Command:         types.ShellCommand{schedulerScript},
		Environment:     env,
		StopGracePeriod: new(types.Duration(time.Duration(grace)*time.Second + schedulerStopMargin)),
		Volumes: []types.ServiceVolumeConfig{
			{Type: types.VolumeTypeBind, Source: schedulerSocket, Target: schedulerSocket, Bind: &types.ServiceVolumeBind{CreateHostPath: true}},
			{Type: types.VolumeTypeBind, Source: ".", Target: schedulerProjectDir, ReadOnly: true, Bind: &types.ServiceVolumeBind{CreateHostPath: true}},
		},
		Extensions: types.Extensions{kubeKey: map[string]any{"composeOnly": true}},
	}
	if isTrue(job.spec.Suspend) || isTrue(spec.Suspend) || isZero(spec.Completions) || isZero(spec.Parallelism) {
		setReplicas(scheduler, 0)
	}
	for _, volume := range persistent {
		// Compose creates and removes only volumes of enabled services. The script reads the real names from these mounts.
		scheduler.Volumes = append(scheduler.Volumes, types.ServiceVolumeConfig{
			Type:     types.VolumeTypeVolume,
			Source:   volume,
			Target:   schedulerVolumesDir + "/" + volume,
			ReadOnly: true,
			Volume:   &types.ServiceVolumeVolume{NoCopy: true},
		})
	}
	c.services[name] = scheduler
}

func isTrue(value *bool) bool { return value != nil && *value }

func isZero(value *int32) bool { return value != nil && *value == 0 }

func (c *converter) taskVolumes(w *workload) (perRun, persistent []string) {
	shared := map[string]bool{}
	for _, name := range w.sharedVolumes {
		shared[name] = true
	}
	for _, service := range w.allServices {
		for _, volume := range c.services[service].Volumes {
			switch {
			case volume.Type != types.VolumeTypeVolume || volume.Source == "":
			case shared[volume.Source]:
				perRun = append(perRun, volume.Source)
			default:
				persistent = append(persistent, volume.Source)
			}
		}
	}
	slices.Sort(perRun)
	slices.Sort(persistent)
	return slices.Compact(perRun), slices.Compact(persistent)
}

func (job *cronJob) environment(grace int64, perRun []string) map[string]string {
	w, spec := job.workload, job.spec.JobTemplate.Spec
	// A volume permissions helper follows the services of the containers.
	before := slices.Clone(w.allServices[len(w.pod.InitContainers)+len(w.pod.Containers):])
	var sidecars []string
	for i, ctr := range w.pod.InitContainers {
		before = append(before, w.allServices[i])
		if isNativeSidecar(ctr) {
			sidecars = append(sidecars, w.allServices[i])
		}
	}
	dayMatch := "any"
	if (job.schedule.Dom|job.schedule.Dow)&cronStar != 0 {
		dayMatch = "all"
	}
	policy := job.spec.ConcurrencyPolicy
	if policy == "" {
		policy = batchv1.AllowConcurrent
	}
	backoffLimit := int32(defaultBackoffLimit)
	if spec.BackoffLimit != nil {
		backoffLimit = *spec.BackoffLimit
	}
	deadline := ""
	if spec.ActiveDeadlineSeconds != nil {
		deadline = strconv.FormatInt(*spec.ActiveDeadlineSeconds, 10)
	}
	return map[string]string{
		"CRONJOB":                 w.name,
		"SCHEDULE":                job.spec.Schedule,
		"TIME_ZONE":               job.location.String(),
		"ZONE_OFFSETS":            zoneOffsets(job.location),
		"MINUTES":                 fieldValues(job.schedule.Minute),
		"HOURS":                   fieldValues(job.schedule.Hour),
		"DAYS":                    fieldValues(job.schedule.Dom),
		"MONTHS":                  fieldValues(job.schedule.Month),
		"WEEKDAYS":                fieldValues(job.schedule.Dow),
		"DAY_MATCH":               dayMatch,
		"CONCURRENCY_POLICY":      string(policy),
		"BACKOFF_LIMIT":           strconv.Itoa(int(backoffLimit)),
		"ACTIVE_DEADLINE_SECONDS": deadline,
		"GRACE_PERIOD_SECONDS":    strconv.FormatInt(grace, 10),
		"TASK_PROFILE":            job.profile(),
		"INIT_SERVICES":           strings.Join(before, " "),
		"SIDECAR_SERVICES":        strings.Join(sidecars, " "),
		"MAIN_SERVICES":           strings.Join(w.mainServices, " "),
		"RUN_VOLUMES":             strings.Join(perRun, " "),
	}
}

func (c *converter) statefulSetClaim(namespace, claim string) (*workload, *corev1.PersistentVolumeClaim) {
	for _, w := range c.workloads {
		if w.stateful == nil || w.namespace != namespace {
			continue
		}
		for i := range w.stateful.Spec.VolumeClaimTemplates {
			template := &w.stateful.Spec.VolumeClaimTemplates[i]
			if claim == fmt.Sprintf("%s-%s-%d", template.Name, w.stateful.Name, w.ordinal) {
				return w, template
			}
		}
	}
	return nil, nil
}

// statefulSetVolume returns "" for other claims. whole reports that the StatefulSet itself mounts the
// whole volume instead of its subPath.
func (c *converter) statefulSetVolume(namespace, claim string) (name string, whole bool) {
	w, template := c.statefulSetClaim(namespace, claim)
	if w == nil {
		return "", false
	}
	name = c.claimTemplateVolume(w, template.Name)
	c.volumes[name] = claimVolume(template.Spec)
	whole = c.isWholeVolume(name) && slices.ContainsFunc(slices.Concat(w.pod.InitContainers, w.pod.Containers), func(ctr corev1.Container) bool {
		return slices.ContainsFunc(ctr.VolumeMounts, func(mount corev1.VolumeMount) bool {
			return mount.Name == template.Name && hasSubPath(mount)
		})
	})
	return name, whole
}

// keepReferences preserves what CronJobs and preserved Jobs refer to, except hook resources, which are
// already preserved, and claims that the conversion back to Helm generates from mounted volumes.
func (c *converter) keepReferences(mounted map[string]bool) {
	kept := map[string][]object{}
	keep := func(key string) {
		obj, ok := c.references[key]
		if !ok {
			return
		}
		name := obj.kind + "/" + obj.meta.Name
		if !slices.ContainsFunc(kept[name], func(other object) bool {
			return c.objectNamespace(other) == c.objectNamespace(obj) || sameContent(other, obj)
		}) {
			kept[name] = append(kept[name], obj)
			c.manifests = append(c.manifests, obj)
		}
	}
	for _, w := range slices.Concat(c.isolatedWorkloads(), c.restoredJobs()) {
		// An install Job may need the ordinary resource even if a hook resource matches one of its other hooks.
		ordinary := func(key string) bool { return w.restored || len(c.hookCandidates(w, key)) == 0 }
		for _, ref := range podReferences(w.pod) {
			if ordinary(ref.key) {
				keep(w.namespace + "/" + ref.key)
			}
		}
		for _, volume := range w.pod.Volumes {
			if volume.PersistentVolumeClaim == nil {
				continue
			}
			claim := volume.PersistentVolumeClaim.ClaimName
			if owner, _ := c.statefulSetClaim(w.namespace, claim); owner != nil {
				continue
			}
			owner := claimOwner(w.namespace, claim)
			// Compose does not create the volume if no service mounts it, as for a skipped CronJob.
			name := c.reserveVolume(claim, owner)
			c.recordClaimName(name, claim)
			if !mounted[name] && ordinary("PersistentVolumeClaim/"+claim) {
				keep(owner)
			}
		}
	}
	for _, resources := range c.hookResources {
		for _, r := range resources {
			name := c.volumeNames[claimOwner(r.source.namespace, r.source.name)]
			if _, used := c.volumes[name]; used && r.source.kind == "PersistentVolumeClaim" {
				c.recordClaimName(name, r.source.name)
			}
		}
	}

	proxied := map[string]bool{}
	for _, ingress := range c.proxiedIngresses() {
		for _, entry := range ingress.Spec.TLS {
			proxied[entry.SecretName], proxied[ingress.Namespace+"/"+entry.SecretName] = true, true
		}
	}
	// The proxy does not save the Secrets of other Ingresses, which must not end up with that of another namespace.
	for _, obj := range slices.Clone(c.manifests) {
		var ingress networkingv1.Ingress
		if obj.kind != "Ingress" || obj.decode(&ingress) != nil {
			continue
		}
		for _, entry := range ingress.Spec.TLS {
			taken := len(kept["Secret/"+entry.SecretName]) > 0 || proxied[entry.SecretName]
			if namespace := c.objectNamespace(obj); taken && !proxied[namespace+"/"+entry.SecretName] {
				keep(namespace + "/" + secretKey(entry.SecretName))
			}
		}
	}
	for id, secret := range c.ingressSecrets {
		secret.saved = secret.saved || slices.ContainsFunc(kept["Secret/"+secret.Name], func(obj object) bool {
			var other corev1.Secret
			return obj.decode(&other) == nil && sameSecretData(secret.Secret, other)
		})
		c.ingressSecrets[id] = secret
	}
}

// sameContent is false for PVCs, because equal claims of different namespaces hold different data.
func sameContent(a, b object) bool {
	if a.kind != b.kind || !maps.Equal(a.meta.Labels, b.meta.Labels) || !maps.Equal(a.meta.Annotations, b.meta.Annotations) {
		return false
	}
	switch a.kind {
	case "ConfigMap":
		var x, y corev1.ConfigMap
		return a.decode(&x) == nil && b.decode(&y) == nil && isTrue(x.Immutable) == isTrue(y.Immutable) &&
			maps.EqualFunc(configMapData(x), configMapData(y), bytes.Equal)
	case "Secret":
		var x, y corev1.Secret
		return a.decode(&x) == nil && b.decode(&y) == nil && isTrue(x.Immutable) == isTrue(y.Immutable) && sameSecretData(x, y)
	}
	return false
}

func sameSecretData(a, b corev1.Secret) bool {
	return cmp.Or(a.Type, corev1.SecretTypeOpaque) == cmp.Or(b.Type, corev1.SecretTypeOpaque) && maps.EqualFunc(secretData(a), secretData(b), bytes.Equal)
}

// mountedVolumes returns the volumes of the services that are converted back to Helm.
func (c *converter) mountedVolumes() map[string]bool {
	excluded := map[string]bool{}
	for _, w := range c.restoredJobs() {
		for _, name := range w.allServices {
			excluded[name] = true
		}
	}
	mounted := map[string]bool{}
	for name, svc := range c.services {
		if excluded[name] || svc.Extensions[kubeKey].(map[string]any)["composeOnly"] == true {
			continue
		}
		for _, volume := range svc.Volumes {
			mounted[volume.Source] = true
		}
	}
	return mounted
}

// recordClaimName lets the conversion back to Helm find claims that would share a name.
func (c *converter) recordClaimName(volume, claim string) {
	config := c.volumes[volume]
	ext, _ := config.Extensions[kubeKey].(map[string]any)
	if ext = maps.Clone(ext); ext == nil {
		ext = map[string]any{}
	}
	ext["claimName"] = claim
	config.Extensions = types.Extensions{kubeKey: ext}
	c.volumes[volume] = config
}

type podReference struct {
	key string
	// optional means that the pod starts without the resource.
	optional bool
}

func podReferences(pod corev1.PodSpec) []podReference {
	var refs []podReference
	add := func(key string, optional bool) { refs = append(refs, podReference{key, optional}) }
	for _, secret := range pod.ImagePullSecrets {
		add(secretKey(secret.Name), true)
	}
	for _, ctr := range slices.Concat(pod.InitContainers, pod.Containers) {
		for _, from := range ctr.EnvFrom {
			if ref := from.ConfigMapRef; ref != nil {
				add(configMapKey(ref.Name), isTrue(ref.Optional))
			}
			if ref := from.SecretRef; ref != nil {
				add(secretKey(ref.Name), isTrue(ref.Optional))
			}
		}
		for _, env := range ctr.Env {
			if env.ValueFrom == nil {
				continue
			}
			if ref := env.ValueFrom.ConfigMapKeyRef; ref != nil {
				add(configMapKey(ref.Name), isTrue(ref.Optional))
			}
			if ref := env.ValueFrom.SecretKeyRef; ref != nil {
				add(secretKey(ref.Name), isTrue(ref.Optional))
			}
		}
	}
	for _, volume := range pod.Volumes {
		if source := volume.ConfigMap; source != nil {
			add(configMapKey(source.Name), isTrue(source.Optional))
		}
		if source := volume.Secret; source != nil {
			add(secretKey(source.SecretName), isTrue(source.Optional))
		}
		if volume.Projected == nil {
			continue
		}
		for _, source := range volume.Projected.Sources {
			if ref := source.ConfigMap; ref != nil {
				add(configMapKey(ref.Name), isTrue(ref.Optional))
			}
			if ref := source.Secret; ref != nil {
				add(secretKey(ref.Name), isTrue(ref.Optional))
			}
		}
	}
	return refs
}
