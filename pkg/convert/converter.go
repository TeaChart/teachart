// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
)

const (
	hookAnnotation  = "helm.sh/hook"
	hookPreInstall  = "pre-install"
	hookPostInstall = "post-install"
	testsDirMarker  = "/templates/tests/"

	conditionCompleted = "service_completed_successfully"
	defaultNetwork     = "default"
	defaultNamespace   = "default"
)

type skipGroup struct {
	noun   string
	suffix string
	hint   string
}

type workload struct {
	claimVolumes   map[string]string
	sharedVolumes  map[volumeKey]string
	splitVolumes   map[string]bool
	fsGroupVolumes map[string]bool
	claimSubPaths  map[string][]string
	nonRoot        bool
	workloadID     string
	podID          string
	podName        string
	primaryService string
	kind           string
	name           string
	namespace      string
	ordinal        int
	stateful       *appsv1.StatefulSet
	rawSpec        map[string]any
	split          bool
	podLabels      map[string]string
	replicas       *int32
	pod            corev1.PodSpec
	isJob          bool
	preInstall     bool
	cronJob        *cronJob

	// mainServices are in the order of pod.Containers.
	mainServices []string
	allServices  []string
}

type serviceInput struct {
	service corev1.Service
	object  object
	matched []*workload
}

type converter struct {
	opts Options

	workloads  []*workload
	cronJobs   []*cronJob
	k8sService []serviceInput
	manifests  []object
	claims     map[string]corev1.PersistentVolumeClaimSpec
	onPodIP    map[string][]func(string)
	// configMaps and secrets are keyed by namespace/name.
	configMaps map[string]corev1.ConfigMap
	secrets    map[string]corev1.Secret
	// resourceNamespaces are keyed by configMapKey and secretKey.
	resourceNamespaces map[string]map[string]bool
	ingresses          []networkingv1.Ingress
	// ingressSecrets are keyed by namespace/name and include hooks.
	ingressSecrets map[string]ingressSecret
	// references are keyed by claimOwner, or by configMapKey and secretKey after a namespace.
	references map[string]object

	services          map[string]*types.ServiceConfig
	volumes           types.Volumes
	configs           types.Configs
	secretsC          types.Secrets
	files             map[string]File
	directoryOwners   map[string]fileSource
	reservedVolumes   map[string]string
	volumeNames       map[string]string
	serviceIdentities map[string]ServiceIdentity
	secretEnv         map[string]map[string]bool
	networkProbes     map[string]bool
	startupChecks     map[string]bool
	probeService      string
	ingressService    string
	subPathVolumes    map[string][]string

	skipped  map[skipGroup][]string
	warnings []Warning

	warnedSymlinks bool
}

func newConverter(opts Options) *converter {
	c := &converter{
		opts:               opts,
		claims:             map[string]corev1.PersistentVolumeClaimSpec{},
		onPodIP:            map[string][]func(string){},
		configMaps:         map[string]corev1.ConfigMap{},
		secrets:            map[string]corev1.Secret{},
		resourceNamespaces: map[string]map[string]bool{},
		ingressSecrets:     map[string]ingressSecret{},
		references:         map[string]object{},
		services:           map[string]*types.ServiceConfig{},
		volumes:            types.Volumes{},
		configs:            types.Configs{},
		secretsC:           types.Secrets{},
		files:              map[string]File{},
		directoryOwners:    map[string]fileSource{},
		reservedVolumes:    map[string]string{},
		volumeNames:        map[string]string{},
		serviceIdentities:  map[string]ServiceIdentity{},
		secretEnv:          map[string]map[string]bool{},
		networkProbes:      map[string]bool{},
		startupChecks:      map[string]bool{},
		subPathVolumes:     map[string][]string{},
		skipped:            map[skipGroup][]string{},
	}
	for _, name := range sortedKeys(opts.PreviousVolumeOwners) {
		owner := opts.PreviousVolumeOwners[name]
		c.reservedVolumes[name] = owner
		c.volumeNames[owner] = name
	}
	for name, subPaths := range opts.PreviousSubPathVolumes {
		c.subPathVolumes[name] = slices.Clone(subPaths)
	}
	return c
}

func (c *converter) warn(kind WarningKind, format string, args ...any) {
	c.warnings = append(c.warnings, Warning{Kind: kind, Message: fmt.Sprintf(format, args...)})
}

func (c *converter) skipResource(noun, suffix, name string) {
	group := skipGroup{noun: noun, suffix: suffix}
	c.skipped[group] = append(c.skipped[group], name)
}

func (c *converter) reportSkipped() {
	groups := make([]skipGroup, 0, len(c.skipped))
	for group := range c.skipped {
		groups = append(groups, group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].noun != groups[j].noun {
			return groups[i].noun < groups[j].noun
		}
		if groups[i].suffix != groups[j].suffix {
			return groups[i].suffix < groups[j].suffix
		}
		return groups[i].hint < groups[j].hint
	})
	for _, group := range groups {
		names := append([]string(nil), c.skipped[group]...)
		sort.Strings(names)
		c.warn(WarningSkip, "skipped %d %s resource(s)%s: %s%s", len(names), group.noun, group.suffix, strings.Join(names, ", "), group.hint)
	}
}

// hookKind returns the noun used to report a skipped hook resource, or "" when
// the object is not a skipped hook.
func hookKind(obj object) (noun string, preInstall bool) {
	source := filepath.ToSlash(obj.source)
	hooks := splitHooks(obj.meta.Annotations[hookAnnotation])
	for _, hook := range hooks {
		if strings.HasPrefix(hook, "test") {
			return "test hook", false
		}
	}
	if strings.Contains(source, testsDirMarker) {
		return "test hook", false
	}
	if len(hooks) == 0 {
		return "", false
	}
	if obj.kind == "Job" {
		for _, hook := range hooks {
			if hook == hookPreInstall {
				return "", true
			}
		}
		for _, hook := range hooks {
			if hook == hookPostInstall {
				return "", false
			}
		}
	}
	return strings.Join(hooks, ",") + " hook", false
}

func splitHooks(annotation string) []string {
	var hooks []string
	for _, hook := range strings.Split(annotation, ",") {
		if hook = strings.TrimSpace(hook); hook != "" {
			hooks = append(hooks, hook)
		}
	}
	return hooks
}

func (c *converter) collect(obj object) error {
	noun, preInstall := hookKind(obj)
	if noun != "" {
		c.skipResource(noun, "", obj.displayName())
		c.manifests = append(c.manifests, obj)
		if hooks := splitHooks(obj.meta.Annotations[hookAnnotation]); obj.kind == "Secret" && c.opts.Ingress &&
			(slices.Contains(hooks, hookPreInstall) || slices.Contains(hooks, hookPostInstall)) {
			var secret corev1.Secret
			if err := obj.decode(&secret); err != nil {
				return err
			}
			c.collectTLSSecret(secret, true)
		}
		return nil
	}

	var w *workload
	switch obj.kind {
	case "ConfigMap":
		var cm corev1.ConfigMap
		if err := obj.decode(&cm); err != nil {
			return err
		}
		namespace := c.objectNamespace(obj)
		c.configMaps[namespace+"/"+cm.Name] = cm
		c.addNamespace(configMapKey(cm.Name), namespace)
		c.references[namespace+"/"+configMapKey(cm.Name)] = obj
	case "Secret":
		var secret corev1.Secret
		if err := obj.decode(&secret); err != nil {
			return err
		}
		namespace := c.objectNamespace(obj)
		c.secrets[namespace+"/"+secret.Name] = secret
		c.addNamespace(secretKey(secret.Name), namespace)
		c.collectTLSSecret(secret, false)
		c.references[namespace+"/"+secretKey(secret.Name)] = obj
	case "Service":
		var svc corev1.Service
		if err := obj.decode(&svc); err != nil {
			return err
		}
		if svc.Spec.Type == corev1.ServiceTypeExternalName {
			c.skipResource("ExternalName Service", "", svc.Name)
			c.manifests = append(c.manifests, obj)
			return nil
		}
		c.k8sService = append(c.k8sService, serviceInput{service: svc, object: obj})
	case "PersistentVolumeClaim":
		var pvc corev1.PersistentVolumeClaim
		if err := obj.decode(&pvc); err != nil {
			return err
		}
		owner := c.reservePVC(pvc.Namespace, pvc.Name)
		c.claims[owner] = pvc.Spec
		c.references[owner] = obj
	case "Deployment":
		var d appsv1.Deployment
		if err := obj.decode(&d); err != nil {
			return err
		}
		w = &workload{podLabels: d.Spec.Template.Labels, replicas: d.Spec.Replicas, pod: d.Spec.Template.Spec}
	case "ReplicaSet":
		var rs appsv1.ReplicaSet
		if err := obj.decode(&rs); err != nil {
			return err
		}
		w = &workload{podLabels: rs.Spec.Template.Labels, replicas: rs.Spec.Replicas, pod: rs.Spec.Template.Spec}
	case "StatefulSet":
		var sts appsv1.StatefulSet
		if err := obj.decode(&sts); err != nil {
			return err
		}
		w = &workload{podLabels: sts.Spec.Template.Labels, replicas: sts.Spec.Replicas, pod: sts.Spec.Template.Spec, stateful: &sts}
	case "DaemonSet":
		var ds appsv1.DaemonSet
		if err := obj.decode(&ds); err != nil {
			return err
		}
		one := int32(1)
		c.warn(WarningNotice, "DaemonSet %s is converted to a single replica", ds.Name)
		w = &workload{podLabels: ds.Spec.Template.Labels, replicas: &one, pod: ds.Spec.Template.Spec}
	case "Job":
		var job batchv1.Job
		if err := obj.decode(&job); err != nil {
			return err
		}
		w = &workload{podLabels: job.Spec.Template.Labels, pod: job.Spec.Template.Spec, isJob: true, preInstall: preInstall}
	case "CronJob":
		return c.collectCronJob(obj)
	case "Pod":
		var pod corev1.Pod
		if err := obj.decode(&pod); err != nil {
			return err
		}
		w = &workload{podLabels: pod.Labels, pod: pod.Spec}
	case "Ingress":
		return c.collectIngress(obj)
	default:
		c.skipResource(obj.kind, "", obj.displayName())
		c.manifests = append(c.manifests, obj)
	}
	if w != nil {
		for _, volume := range w.pod.Volumes {
			if pvc := volume.PersistentVolumeClaim; pvc != nil {
				c.reservePVC(obj.meta.Namespace, pvc.ClaimName)
			}
		}
		w.kind, w.name = obj.kind, obj.meta.Name
		w.namespace = c.objectNamespace(obj)
		w.workloadID = w.namespace + "/" + w.kind + "/" + w.name
		w.rawSpec, _ = obj.raw["spec"].(map[string]any)
		c.workloads = append(c.workloads, w)
	}
	return nil
}

func (c *converter) namespace() string {
	if c.opts.Namespace == "" {
		return defaultNamespace
	}
	return c.opts.Namespace
}

func (c *converter) objectNamespace(obj object) string {
	if obj.meta.Namespace == "" {
		return c.namespace()
	}
	return obj.meta.Namespace
}

func (c *converter) project() *types.Project {
	services := types.Services{}
	for name, svc := range c.services {
		services[name] = *svc
	}
	project := &types.Project{
		Name:       c.opts.ProjectName,
		Services:   services,
		Extensions: c.projectExtensions(),
	}
	if len(c.onPodIP) > 0 {
		project.Networks = types.Networks{defaultNetwork: {Ipam: types.IPAMConfig{Config: []*types.IPAMPool{{Subnet: podSubnet}}}}}
	}
	if len(c.volumes) > 0 {
		project.Volumes = c.volumes
	}
	if len(c.configs) > 0 {
		project.Configs = c.configs
	}
	if len(c.secretsC) > 0 {
		project.Secrets = c.secretsC
	}
	return project
}

func (c *converter) sortedFiles() []File {
	files := make([]File, 0, len(c.files))
	for _, path := range sortedKeys(c.files) {
		files = append(files, c.files[path])
	}
	return files
}

func (c *converter) addPreInstallDependencies() {
	var preInstallServices []string
	excluded := map[string]bool{c.probeService: true}
	for _, job := range c.cronJobs {
		for _, name := range job.workload.allServices {
			excluded[name] = true
		}
	}
	for _, w := range c.workloads {
		if !w.preInstall {
			continue
		}
		preInstallServices = append(preInstallServices, w.mainServices...)
		for _, name := range w.allServices {
			excluded[name] = true
		}
	}
	for _, name := range sortedKeys(c.services) {
		if excluded[name] {
			continue
		}
		for _, job := range preInstallServices {
			c.addDependency(c.services[name], job)
		}
	}
}
func (c *converter) addDependency(svc *types.ServiceConfig, dependency string) {
	addConditionalDependency(svc, dependency, conditionCompleted)
}

func addConditionalDependency(svc *types.ServiceConfig, dependency, condition string) {
	if svc.DependsOn == nil {
		svc.DependsOn = types.DependsOnConfig{}
	}
	svc.DependsOn[dependency] = types.ServiceDependency{Condition: condition, Required: true}
}

func (c *converter) freeServiceName(base string) string {
	name := base
	for i := 1; c.services[name] != nil; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}
