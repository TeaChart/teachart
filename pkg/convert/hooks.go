// Copyright © 2026 TeaChart Authors

package convert

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
)

const (
	// UpgradeProfile is the Compose profile of Jobs that run only during an upgrade.
	UpgradeProfile = "helm-upgrade"

	hookPreInstall  = "pre-install"
	hookPostInstall = "post-install"
	HookPreUpgrade  = "pre-upgrade"
	HookPostUpgrade = "post-upgrade"

	hookAnnotation       = "helm.sh/hook"
	hookWeightAnnotation = "helm.sh/hook-weight"
	testsDirMarker       = "/templates/tests/"

	defaultServiceAccount = "default"
)

var supportedHooks = []string{hookPreInstall, hookPostInstall, HookPreUpgrade, HookPostUpgrade}

type UpgradeJob struct {
	// Job is namespace/name, which Jobs with different hooks can share.
	Job    string
	Types  []string
	Weight int
	// Services are the Compose services of the main containers.
	Services []string
	// Install means that the Job also has an install hook, so "docker compose up" runs it.
	Install bool
}

type jobHook struct {
	types  []string
	weight int
}

func (h *jobHook) install() bool { return slices.ContainsFunc(h.types, isInstallHook) }

func (h *jobHook) upgrade() bool { return slices.ContainsFunc(h.types, isUpgradeHook) }

func isInstallHook(hook string) bool { return strings.HasSuffix(hook, "-install") }

func isUpgradeHook(hook string) bool { return strings.HasSuffix(hook, "-upgrade") }

// hookResource is a ConfigMap, Secret or PVC that only hook Jobs can use.
type hookResource struct {
	source    fileSource
	noun      string
	types     []string
	configMap corev1.ConfigMap
	secret    corev1.Secret
	// content is what decides whether two resources differ.
	content any
	used    bool
}

func splitHooks(annotation string) []string {
	var hooks []string
	for _, hook := range strings.Split(annotation, ",") {
		if hook = strings.ToLower(strings.TrimSpace(hook)); hook != "" {
			hooks = append(hooks, hook)
		}
	}
	return hooks
}

// hookKind returns the noun used to report a hook resource that is not converted, or "", and the
// supported hooks of the object.
func hookKind(obj object) (noun string, supported []string) {
	if strings.Contains(filepath.ToSlash(obj.source), testsDirMarker) {
		return "test hook", nil
	}
	hooks := splitHooks(obj.meta.Annotations[hookAnnotation])
	for _, hook := range supportedHooks {
		if slices.Contains(hooks, hook) {
			supported = append(supported, hook)
		}
	}
	switch {
	case len(hooks) == 0 || obj.kind == "Job" && len(supported) > 0:
		return "", supported
	case slices.ContainsFunc(hooks, func(hook string) bool { return strings.HasPrefix(hook, "test") }):
		return "test hook", supported
	}
	return strings.Join(hooks, ",") + " hook", supported
}

func (c *converter) newJobHook(obj object, supported []string) *jobHook {
	if len(supported) == 0 {
		return nil
	}
	ignored := slices.DeleteFunc(splitHooks(obj.meta.Annotations[hookAnnotation]), func(hook string) bool {
		return slices.Contains(supported, hook)
	})
	if len(ignored) > 0 {
		c.warn(WarningNotice, "Job %s runs only for its %s hook, not for %s", obj.meta.Name, strings.Join(supported, ","), strings.Join(ignored, ","))
	}
	hook := &jobHook{types: supported}
	if weight, err := strconv.Atoi(obj.meta.Annotations[hookWeightAnnotation]); err == nil {
		hook.weight = weight
	}
	return hook
}

// addHookResource reports whether hook Jobs can use the object.
func (c *converter) addHookResource(obj object, noun string, supported []string) (bool, error) {
	if len(supported) == 0 {
		return false, nil
	}
	namespace := c.objectNamespace(obj)
	r := &hookResource{
		source: fileSource{kind: obj.kind, namespace: namespace, name: obj.meta.Name, hooks: strings.Join(supported, "-")},
		noun:   noun,
		types:  supported,
	}
	switch obj.kind {
	case "ConfigMap":
		if err := obj.decode(&r.configMap); err != nil {
			return false, err
		}
		r.content = configMapData(r.configMap)
	case "Secret":
		if err := obj.decode(&r.secret); err != nil {
			return false, err
		}
		r.content = secretData(r.secret)
	case "PersistentVolumeClaim":
		var pvc corev1.PersistentVolumeClaim
		if err := obj.decode(&pvc); err != nil {
			return false, err
		}
		r.content = pvc.Spec
	default:
		return false, nil
	}
	key := namespace + "/" + obj.kind + "/" + obj.meta.Name
	c.hookResources[key] = append(c.hookResources[key], r)
	return true, nil
}

// hookCandidates returns the hook resources that the workload can use, best first, or nothing if it
// uses the ordinary resource. key is that of c.references without the namespace.
func (c *converter) hookCandidates(w *workload, key string) []*hookResource {
	key = w.namespace + "/" + key
	resources := c.hookResources[key]
	if w.hook == nil || len(resources) == 0 {
		return nil
	}
	filter := func(matches func(string) bool) []*hookResource {
		var found []*hookResource
		for _, r := range resources {
			if slices.ContainsFunc(r.types, matches) {
				found = append(found, r)
			}
		}
		return found
	}
	candidates := filter(func(hook string) bool { return slices.Contains(w.hook.types, hook) })
	if len(candidates) == 0 {
		if _, ordinary := c.references[key]; ordinary {
			return nil
		}
		// Resources of an earlier hook of the same operation still exist when the Job runs.
		candidates = filter(func(hook string) bool {
			return w.hook.install() && isInstallHook(hook) || w.hook.upgrade() && isUpgradeHook(hook)
		})
	}
	if len(candidates) == 0 {
		candidates = slices.Clone(resources)
	}
	slices.SortStableFunc(candidates, func(a, b *hookResource) int {
		upgrades := func(r *hookResource) int {
			if slices.ContainsFunc(r.types, isUpgradeHook) {
				return 0
			}
			return 1
		}
		return cmp.Compare(upgrades(a), upgrades(b))
	})
	return candidates
}

// useHookResource returns nil if the workload uses the ordinary resource.
func (c *converter) useHookResource(w *workload, key string) *hookResource {
	candidates := c.hookCandidates(w, key)
	if len(candidates) == 0 {
		return nil
	}
	chosen := candidates[0]
	for _, r := range candidates {
		if equality.Semantic.DeepEqual(r.content, chosen.content) {
			r.used = true
			continue
		}
		warning := Warning{WarningSkip, fmt.Sprintf("skipped %s %s with hook %s for Job %s: its content differs from the one with hook %s, which is used",
			r.source.kind, r.source.name, strings.Join(r.types, ","), w.name, strings.Join(chosen.types, ","))}
		if !slices.Contains(c.warnings, warning) {
			c.warnings = append(c.warnings, warning)
		}
	}
	return chosen
}

func (c *converter) findConfigMap(w *workload, name string) (corev1.ConfigMap, fileSource, bool) {
	if r := c.useHookResource(w, configMapKey(name)); r != nil {
		return r.configMap, r.source, true
	}
	cm, ok := c.configMaps[w.namespace+"/"+name]
	return cm, fileSource{kind: "ConfigMap", namespace: w.namespace, name: name}, ok
}

func (c *converter) findSecret(w *workload, name string) (corev1.Secret, fileSource, bool) {
	if r := c.useHookResource(w, secretKey(name)); r != nil {
		return r.secret, r.source, true
	}
	secret, ok := c.secrets[w.namespace+"/"+name]
	return secret, fileSource{kind: "Secret", namespace: w.namespace, name: name}, ok
}

func (c *converter) skipUnusedHookResources() {
	for _, resources := range c.hookResources {
		for _, r := range resources {
			if !r.used {
				c.skipResource(r.noun, "", r.source.name)
			}
		}
	}
}

func (w *workload) upgradeOnly() bool { return w.hook != nil && !w.hook.install() }

// isolated workloads have their own profile and no connection to the services of other workloads.
func (w *workload) isolated() bool { return w.cronJob != nil || w.upgradeOnly() }

// restoreInstallJobs keeps the manifests of either all install Jobs or none, because the order of their
// weights holds only among hooks. It also keeps the references of all preserved Jobs.
func (c *converter) restoreInstallJobs() {
	jobs := c.restorableJobs()
	if len(jobs) == 0 {
		c.keepReferences(c.mountedVolumes())
		return
	}
	manifests, volumes, secrets := slices.Clone(c.manifests), maps.Clone(c.volumes), maps.Clone(c.ingressSecrets)
	reserved, names := maps.Clone(c.reservedVolumes), maps.Clone(c.volumeNames)
	for _, w := range jobs {
		w.restored = true
		c.manifests = append(c.manifests, w.manifest)
	}
	mounted := c.mountedVolumes()
	c.keepReferences(mounted)
	if c.claimsConflict(mounted) || c.manifestsConflict() {
		c.manifests, c.volumes, c.ingressSecrets, c.reservedVolumes, c.volumeNames = manifests, volumes, secrets, reserved, names
		for _, w := range jobs {
			w.restored = false
		}
		c.keepReferences(c.mountedVolumes())
		return
	}
	for _, w := range jobs {
		for _, name := range w.allServices {
			c.services[name].Extensions[kubeKey].(map[string]any)["composeOnly"] = true
		}
	}
}

// claimsConflict reports whether the conversion back to Helm would reject two claims of the same name, or
// a restored Job because of a claim of another namespace. Clashes with Jobs that have neither an install
// nor an upgrade hook are left to that conversion.
func (c *converter) claimsConflict(mounted map[string]bool) bool {
	for _, w := range c.restoredJobs() {
		for _, volume := range w.pod.Volumes {
			claim := volume.PersistentVolumeClaim
			if claim != nil && slices.ContainsFunc(c.manifests, func(obj object) bool {
				return obj.kind == "PersistentVolumeClaim" && obj.meta.Name == claim.ClaimName && c.objectNamespace(obj) != w.namespace
			}) {
				return true
			}
		}
	}
	claimNames, templates := map[string]string{}, map[string]bool{}
	for name, volume := range c.volumes {
		ext, _ := volume.Extensions[kubeKey].(map[string]any)
		claim, _ := ext["claimName"].(string)
		if claim == "" {
			continue
		}
		if claimNames[claim] != "" {
			return true
		}
		claimNames[claim] = name
	}
	for _, w := range c.workloads {
		if w.stateful == nil {
			continue
		}
		for _, name := range w.claimVolumes {
			templates[name] = true
		}
		for _, template := range w.stateful.Spec.VolumeClaimTemplates {
			for ordinal := range max(w.statefulReplicas(), w.ordinal+1) {
				if claimNames[fmt.Sprintf("%s-%s-%d", template.Name, w.stateful.Name, ordinal)] != "" {
					return true
				}
			}
		}
	}
	for name, volume := range c.volumes {
		ext, _ := volume.Extensions[kubeKey].(map[string]any)
		if !mounted[name] || templates[name] || ext["emptyDir"] == true || ext["claimName"] != nil {
			continue
		}
		if claimNames[ResourceName(name)] != "" {
			return true
		}
	}
	return false
}

// manifestsConflict reports whether restored Jobs bring in a resource that a chart, which has only one
// namespace, cannot contain next to one of another namespace.
func (c *converter) manifestsConflict() bool {
	objects := slices.Clone(c.manifests)
	restoredServices := map[string]bool{}
	for _, input := range c.k8sService {
		objects = append(objects, input.object)
		if matched := c.matchWorkloads(input.service); len(matched) > 0 && allRestored(matched) {
			restoredServices[input.service.Name] = true
		}
	}
	namespaces := map[string]string{}
	for _, obj := range objects {
		if obj.kind == "Service" && !restoredServices[obj.meta.Name] {
			continue
		}
		version, _ := obj.raw["apiVersion"].(string)
		group, _, grouped := strings.Cut(version, "/")
		if !grouped {
			group = ""
		}
		key, namespace := group+"/"+obj.kind+"/"+obj.meta.Name, c.objectNamespace(obj)
		if other, exists := namespaces[key]; exists && other != namespace {
			return true
		}
		namespaces[key] = namespace
	}
	return c.proxySecretsConflict()
}

// proxySecretsConflict compares the Secrets that the proxy saves with those in the manifests.
func (c *converter) proxySecretsConflict() bool {
	for _, ingress := range c.proxiedIngresses() {
		for _, entry := range ingress.Spec.TLS {
			secret, found := c.ingressSecrets[ingress.Namespace+"/"+entry.SecretName]
			if !found || secret.saved {
				continue
			}
			if slices.ContainsFunc(c.manifests, func(obj object) bool {
				var other corev1.Secret
				return obj.kind == "Secret" && obj.meta.Name == entry.SecretName && len(splitHooks(obj.meta.Annotations[hookAnnotation])) == 0 &&
					obj.decode(&other) == nil && !sameSecretData(secret.Secret, other)
			}) {
				return true
			}
		}
	}
	return false
}

func allRestored(workloads []*workload) bool {
	return !slices.ContainsFunc(workloads, func(w *workload) bool { return !w.restored })
}

func (w *workload) statefulReplicas() int {
	if replicas := w.stateful.Spec.Replicas; replicas != nil {
		return int(*replicas)
	}
	return 1
}

// restorableJobs returns all install Jobs, or nothing if none names an account or Helm could not run one of them.
func (c *converter) restorableJobs() []*workload {
	var jobs []*workload
	for _, w := range c.workloads {
		if w.hook != nil {
			jobs = append(jobs, w)
		}
	}
	if !slices.ContainsFunc(jobs, func(w *workload) bool {
		return cmp.Or(w.pod.ServiceAccountName, defaultServiceAccount) != defaultServiceAccount
	}) {
		return nil
	}
	late := c.lateResources()
	if slices.ContainsFunc(jobs, func(w *workload) bool {
		return w.namespace != c.namespace() || w.preInstall && slices.ContainsFunc(w.requirements(), func(key string) bool { return late[key] })
	}) {
		return nil
	}
	return jobs
}

// lateResources returns the resources, as namespace/kind/name, that Helm does not create before pre-install Jobs.
// These include absent claims of applications, which the conversion back to Helm generates as ordinary ones.
func (c *converter) lateResources() map[string]bool {
	late := map[string]bool{}
	exists := func(key string) bool { _, found := late[key]; return found }
	for _, obj := range slices.Concat(c.manifests, slices.Collect(maps.Values(c.references))) {
		key := c.objectNamespace(obj) + "/" + obj.kind + "/" + obj.meta.Name
		early := slices.Contains(splitHooks(obj.meta.Annotations[hookAnnotation]), hookPreInstall)
		previous, found := late[key]
		late[key] = !early && (previous || !found)
	}
	for _, w := range c.workloads {
		if w.hook == nil {
			for _, claim := range w.mountedClaims() {
				if key := claimOwner(w.namespace, claim); !exists(key) {
					late[key] = true
				}
			}
		}
		if w.stateful == nil {
			continue
		}
		for _, template := range w.stateful.Spec.VolumeClaimTemplates {
			for ordinal := range w.statefulReplicas() {
				key := claimOwner(w.namespace, fmt.Sprintf("%s-%s-%d", template.Name, w.stateful.Name, ordinal))
				if !exists(key) {
					late[key] = true
				}
			}
		}
	}
	return late
}

func (w *workload) mountedClaims() []string {
	var claims []string
	for _, volume := range w.pod.Volumes {
		if volume.PersistentVolumeClaim != nil && slices.ContainsFunc(slices.Concat(w.pod.InitContainers, w.pod.Containers), func(ctr corev1.Container) bool {
			return slices.ContainsFunc(ctr.VolumeMounts, func(mount corev1.VolumeMount) bool { return mount.Name == volume.Name })
		}) {
			claims = append(claims, volume.PersistentVolumeClaim.ClaimName)
		}
	}
	return claims
}

// requirements returns the resources, as namespace/kind/name, without which the pod does not start.
func (w *workload) requirements() []string {
	keys := []string{w.namespace + "/ServiceAccount/" + cmp.Or(w.pod.ServiceAccountName, defaultServiceAccount)}
	for _, ref := range podReferences(w.pod) {
		if !ref.optional {
			keys = append(keys, w.namespace+"/"+ref.key)
		}
	}
	for _, volume := range w.pod.Volumes {
		if claim := volume.PersistentVolumeClaim; claim != nil {
			keys = append(keys, claimOwner(w.namespace, claim.ClaimName))
		}
	}
	return keys
}

func (c *converter) restoredJobs() []*workload {
	return slices.DeleteFunc(slices.Clone(c.workloads), func(w *workload) bool { return !w.restored })
}

// convertUpgradeJobs runs after all other workloads, which therefore keep their names.
func (c *converter) convertUpgradeJobs() error {
	for _, w := range c.upgradeJobs {
		w.podID = w.workloadID + "/" + strings.Join(w.hook.types, ",")
		if err := c.convertWorkload(w); err != nil {
			return err
		}
		c.isolate(w, UpgradeProfile)
	}
	return nil
}

func (c *converter) markHooks() {
	for _, w := range slices.Concat(c.workloads, c.upgradeJobs) {
		if w.hook == nil {
			continue
		}
		hook := map[string]any{"job": w.namespace + "/" + w.name, "types": w.hook.types}
		if w.hook.weight != 0 {
			hook["weight"] = w.hook.weight
		}
		for _, name := range w.allServices {
			c.services[name].Extensions[kubeKey].(map[string]any)["hook"] = hook
		}
	}
}

// upgradeJobList is in the order in which Helm runs the hooks of one phase.
func (c *converter) upgradeJobList() []UpgradeJob {
	var jobs []UpgradeJob
	for _, w := range slices.Concat(c.workloads, c.upgradeJobs) {
		if w.hook != nil && w.hook.upgrade() {
			jobs = append(jobs, UpgradeJob{
				Job: w.namespace + "/" + w.name, Types: w.hook.types, Weight: w.hook.weight, Services: w.mainServices, Install: w.hook.install(),
			})
		}
	}
	slices.SortStableFunc(jobs, func(a, b UpgradeJob) int {
		return cmp.Or(cmp.Compare(a.Weight, b.Weight), CompareJobs(a.Job, b.Job))
	})
	return jobs
}

// CompareJobs orders Jobs of the same weight, given as namespace/name, by name like Helm.
func CompareJobs(a, b string) int {
	_, nameA, _ := strings.Cut(a, "/")
	_, nameB, _ := strings.Cut(b, "/")
	return cmp.Or(cmp.Compare(nameA, nameB), cmp.Compare(a, b))
}

// isolate must run after all services of the workload are built.
func (c *converter) isolate(w *workload, profile string) {
	if w.nonRoot && len(w.sharedVolumes)+len(w.fsGroupVolumes) > 0 || len(w.claimSubPaths) > 0 {
		c.addVolumePermissions(w)
	}
	for i, name := range w.allServices {
		svc := c.services[name]
		svc.Profiles = []string{profile}
		if w.cronJob != nil || i >= len(w.pod.InitContainers) || !isNativeSidecar(w.pod.InitContainers[i]) {
			svc.Restart = restartNever
		}
		svc.Extensions = types.Extensions{kubeKey: map[string]any{"composeOnly": true}}
	}
}
