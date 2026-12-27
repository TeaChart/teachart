// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	"sigs.k8s.io/yaml"
)

type object = map[string]any

type Result struct {
	Files    map[string]string
	Warnings []convert.Warning
}

// Write makes dir contain exactly this chart and the top-level names in keep.
func (r *Result) Write(dir string, keep ...string) error {
	files := []convert.File{{Path: "templates", Mode: os.ModeDir | 0755}}
	for _, name := range slices.Sorted(maps.Keys(r.Files)) {
		files = append(files, convert.File{Path: name, Content: []byte(r.Files[name]), Mode: 0600})
	}
	if err := convert.WriteFiles(dir, files); err != nil {
		return err
	}
	return convert.PruneFiles(dir, files, keep...)
}

type builder struct {
	Result
	project     *types.Project
	renderDir   string
	top         xkube.Project
	units       map[string]*unit
	replicas    map[string]bool // services of the further replicas of a StatefulSet
	workloads   []*unit
	persistence object
	volumes     map[string]xkube.Volume
	services    map[string]object
	claims      map[string]string
	claimNames  map[string]string
	resources   map[string]string
	manifests   map[string]manifestSource
	tlsSecrets  []tlsSecret
	preserved   map[string]bool
	// hookClaims are the hook PVCs in the manifests by name. ordinaryClaims lose their hook, and
	// preInstallClaims keep only pre-install.
	hookClaims       map[string][]object
	ordinaryClaims   map[string]bool
	preInstallClaims map[string]bool
	// installJobClaims are the names of the claims that pre-install Jobs in the manifests use.
	installJobClaims map[string]bool
	hookJobs         map[string]bool
	notes            strings.Builder
	err              error
}

type manifestSource struct {
	namespace, file string
}

type unit struct {
	key, name     string
	svc           types.ServiceConfig
	ext           xkube.Workload
	init          []*unit
	sidecars      []*unit
	used          int
	nested        bool  // runs as an init container of another unit
	statefulSet   *unit // set on init services shared by the replicas of a StatefulSet
	labels        map[string]string
	ports         []object
	inheritedFile string
}

func (u *unit) once() bool {
	return !u.native() && u.ext.StatefulSet == nil && (u.svc.Restart == "no" || strings.SplitN(u.svc.Restart, ":", 2)[0] == "on-failure")
}

func (u *unit) native() bool { return u.ext.Container.Sidecar }

func (u *unit) canInit() bool { return u.once() || u.native() }

// companions returns the containers that run next to u in its pod.
func (u *unit) companions() []*unit {
	companions := slices.Clone(u.sidecars)
	for _, c := range u.init {
		if c.native() {
			companions = append(companions, c)
		}
	}
	return companions
}

// Helm → Compose always writes container.ports, even when the list is empty.
func (u *unit) fromHelm() bool { return u.ext.Container.Ports != nil }

func (u *unit) file() string { return "templates/" + u.name + ".yaml" }

func (b *builder) addFile(file, body string) {
	if _, exists := b.Files[file]; exists {
		b.err = fmt.Errorf("duplicate generated template %s", file)
		return
	}
	b.Files[file] = body
}

func apiGroup(version string) string {
	group, _, ok := strings.Cut(version, "/")
	if !ok {
		return ""
	}
	return group
}

func (b *builder) registerResource(version, kind, name, file string) {
	if name == "" {
		return
	}
	b.register(apiGroup(version)+"/"+kind+"/"+name, "", file)
}

func (b *builder) register(key, hooks, file string) {
	id := key
	if hooks != "" {
		id += " with hook " + hooks
	}
	if previous, exists := b.resources[id]; exists {
		b.duplicate(id, previous, file)
		return
	}
	b.resources[id] = file
}

func (b *builder) duplicate(id, previous, file string) {
	b.err = fmt.Errorf("duplicate generated resource %s in %s and %s; resources from different namespaces cannot have the same name in one chart", id, previous, file)
}

// registerManifest accepts resources of the same name if they have different hooks, as Helm does.
func (b *builder) registerManifest(m, meta object, file string) {
	name, _ := meta["name"].(string)
	if name == "" {
		return
	}
	version, _ := m["apiVersion"].(string)
	kind, _ := m["kind"].(string)
	namespace, _ := meta["namespace"].(string)
	key := apiGroup(version) + "/" + kind + "/" + name
	if previous, exists := b.manifests[key]; exists && previous.namespace != namespace {
		b.duplicate(key, previous.file, file)
		return
	}
	b.manifests[key] = manifestSource{namespace, file}
	b.register(key, strings.Join(manifestHooks(m), ","), file)
}

func (b *builder) warn(kind convert.WarningKind, format string, args ...any) {
	w := convert.Warning{Kind: kind, Message: fmt.Sprintf(format, args...)}
	if !slices.Contains(b.Warnings, w) {
		b.Warnings = append(b.Warnings, w)
	}
}

var invalidName = regexp.MustCompile(`[^a-z0-9-]+`)

func dns(s string) string {
	name := strings.Trim(invalidName.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if name == "" || name[0] < 'a' {
		name = "svc-" + name
	}
	if len(name) > 63 || strings.HasSuffix(name, "-") {
		sum := sha256.Sum256([]byte(s))
		name = fmt.Sprintf("%s-%x", strings.TrimRight(name[:min(len(name), 54)], "-"), sum[:4])
	}
	return name
}

func (b *builder) yaml(v any) string {
	data, err := yaml.Marshal(v)
	if err != nil {
		b.err = err
	}
	return strings.ReplaceAll(string(data), "{{", `{{ "{{" }}`)
}

// Convert expects a resolved Compose project. renderDir identifies temporary
// teachart files that must be embedded before the caller removes them.
func Convert(project *types.Project, renderDir string) (*Result, error) {
	top, err := xkube.DecodeProject(project.Extensions)
	if err != nil {
		return nil, err
	}
	b := &builder{
		Result:  Result{Files: map[string]string{}},
		project: project, renderDir: renderDir, top: top,
		units: map[string]*unit{}, replicas: map[string]bool{}, services: map[string]object{},
		resources: map[string]string{}, manifests: map[string]manifestSource{},
		preserved:   map[string]bool{},
		persistence: object{}, volumes: map[string]xkube.Volume{}, claims: map[string]string{},
	}
	for _, key := range slices.Sorted(maps.Keys(project.Volumes)) {
		v, err := xkube.DecodeVolume(key, project.Volumes[key].Extensions)
		if err != nil {
			return nil, err
		}
		b.volumes[key] = v
	}
	for _, m := range top.Manifests {
		if kind := m["kind"]; kind == "ConfigMap" || kind == "Secret" {
			meta, _ := m["metadata"].(object)
			name, _ := meta["name"].(string)
			b.preserved[name] = true
		}
	}
	b.readHooks()
	if err := b.plan(); err != nil {
		return nil, err
	}
	if err := b.checkClaimNames(); err != nil {
		return nil, err
	}
	if err := b.readTLSSecrets(); err != nil {
		return nil, err
	}
	b.addFile("templates/_helpers.tpl", helpers)
	b.notes.WriteString("Resource names are fixed. Install only one release per namespace.\n")
	if err := b.addServices(); err != nil {
		return nil, err
	}
	for _, u := range b.workloads {
		if err := b.workload(u); err != nil {
			return nil, fmt.Errorf("services.%s: %w", u.key, err)
		}
	}
	for i, m := range b.restoredManifests() {
		file := fmt.Sprintf("templates/manifest.%d.yaml", i)
		if meta, ok := m["metadata"].(object); ok {
			b.registerManifest(m, meta, file)
			delete(meta, "namespace")
		}
		if isBinding(m) {
			b.addFile(file, b.bindingYAML(m))
		} else {
			b.addFile(file, b.yaml(m))
		}
	}
	b.addTLSSecrets()
	b.addFile("templates/NOTES.txt", b.notes.String())
	for name, v := range map[string]object{
		"Chart.yaml":  {"apiVersion": "v2", "name": project.Name, "version": "0.1.0", "description": "Generated by teachart from Docker Compose"},
		"values.yaml": {"services": b.services, "persistence": b.persistence},
	} {
		data, err := yaml.Marshal(v)
		if err != nil {
			return nil, err
		}
		b.addFile(name, string(data))
	}
	if b.err != nil {
		return nil, b.err
	}
	return &b.Result, nil
}

func (u *unit) statefulSource() string {
	s := u.ext.StatefulSet
	ns, rest, ok := strings.Cut(u.ext.Container.Pod, "/")
	if !ok || ns == "" || s == nil {
		return ""
	}
	base := "StatefulSet/" + s.Name
	if rest == base || rest == fmt.Sprintf("%s/%d", base, s.Ordinal) {
		return ns + "/" + base
	}
	return ""
}

func (b *builder) groupPod(members []*unit) error {
	slices.SortStableFunc(members, func(a, b *unit) int {
		return cmp.Compare(a.ext.Container.Index, b.ext.Container.Index)
	})
	var owner *unit
	ordinals := map[int][]*unit{}
	for _, u := range members {
		s := u.ext.StatefulSet
		if s == nil {
			continue
		}
		if owner == nil {
			owner = u
		}
		first := owner.ext.StatefulSet
		if first.Name != s.Name || first.Ordinal != s.Ordinal && (owner.statefulSource() != "" || u.statefulSource() != "") {
			return fmt.Errorf("services %s and %s have conflicting StatefulSet metadata for pod %s", owner.key, u.key, u.ext.Container.Pod)
		}
		if first.ServiceName != s.ServiceName {
			return fmt.Errorf("services %s and %s have conflicting StatefulSet serviceName values %q and %q for pod %s", owner.key, u.key, first.ServiceName, s.ServiceName, u.ext.Container.Pod)
		}
		ordinals[s.Ordinal] = append(ordinals[s.Ordinal], u)
	}
	// Older projects can reuse one opaque pod ID across several replicas.
	if len(ordinals) > 1 {
		for _, u := range members {
			if u.ext.StatefulSet == nil {
				return fmt.Errorf("service %s has no ordinal for pod %s shared by multiple replicas", u.key, u.ext.Container.Pod)
			}
		}
		for _, replica := range ordinals {
			b.joinContainers(replica, replica[0].ext.StatefulSet)
		}
		return nil
	}
	if owner == nil {
		owner = members[0]
	}
	b.joinContainers(members, owner.ext.StatefulSet)
	return nil
}

func (b *builder) joinContainers(members []*unit, stateful *xkube.StatefulSet) {
	for _, u := range members {
		if u.ext.StatefulSet == nil {
			u.ext.StatefulSet = stateful
		}
	}
	members = slices.DeleteFunc(members, (*unit).once)
	if len(members) == 0 {
		return
	}
	if i := slices.IndexFunc(members, (*unit).hasPrimary); i > 0 && members[i].ext.Container.Index == members[0].ext.Container.Index {
		members[0], members[i] = members[i], members[0]
	}
	root := members[0]
	root.sidecars = members[1:]
	for _, u := range root.sidecars {
		b.units[u.key] = root
	}
}

func (b *builder) plan() error {
	names := map[string]string{}
	pods := map[string][]*unit{}
	groups := map[string][]*unit{}
	composeOnly := map[string]bool{}
	restored := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(b.project.Services)) {
		svc := b.project.Services[key]
		ext, err := xkube.DecodeService(key, svc.Extensions)
		if err != nil {
			return err
		}
		if ext.ComposeOnly {
			composeOnly[key] = true
			if ext.Hook != nil {
				restored[hookJobKey(ext.Hook.Job, ext.Hook.Types)] = true
			}
			continue
		}
		if svc.Image == "" {
			return fmt.Errorf("services.%s: image is required, build alone is unsupported", key)
		}
		if ext.Container.Sidecar {
			// Pod metadata would make it a regular container of that pod.
			ext.Container.Pod, ext.StatefulSet = "", nil
		}
		u := &unit{key: key, svc: svc, ext: ext, labels: map[string]string{}}
		b.units[key] = u
		if pod := ext.Container.Pod; pod != "" {
			pods[pod] = append(pods[pod], u)
		}
	}
	b.noticeRestoredJobs(restored)
	keys := slices.Sorted(maps.Keys(b.units))
	dependencies := make(map[string]types.DependsOnConfig, len(keys))
	for _, key := range keys {
		u := b.units[key]
		if len(composeOnly)+len(u.ext.ComposeOnlyDependsOn) > 0 {
			u.svc.DependsOn = maps.Clone(u.svc.DependsOn)
			for name := range u.svc.DependsOn {
				if composeOnly[name] || slices.Contains(u.ext.ComposeOnlyDependsOn, name) {
					delete(u.svc.DependsOn, name)
				}
			}
		}
		dependencies[key] = u.svc.DependsOn
		b.skipped(u)
	}
	for _, pod := range slices.Sorted(maps.Keys(pods)) {
		if err := b.groupPod(pods[pod]); err != nil {
			return err
		}
	}
	for _, key := range keys {
		u := b.units[key]
		if u.key != key {
			continue
		}
		name := key
		if s := u.ext.StatefulSet; s != nil {
			name = s.Name
		}
		u.name = dns(name)
		if u.name != name {
			b.warn(convert.WarningNotice, "renamed %s to %s, environment references to %s are unchanged", name, u.name, name)
		}
		source := key
		if pod := u.ext.Container.Pod; pod != "" {
			source = fmt.Sprintf("%s (%s)", key, pod)
		}
		if s := u.ext.StatefulSet; s != nil {
			groups[s.Name] = append(groups[s.Name], u)
			if len(groups[s.Name]) > 1 {
				continue
			}
		}
		if other, ok := names[u.name]; ok {
			return fmt.Errorf("services %s and %s both map to %s", other, source, u.name)
		}
		names[u.name] = source
	}
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		if err := b.mergeGroup(groups[name]); err != nil {
			return err
		}
	}
	b.nestInitContainers(keys)
	b.renameHookedJobs(names)
	if err := b.validateDependencies(keys, dependencies); err != nil {
		return err
	}
	for _, key := range keys {
		u := b.units[key]
		if u.key != key {
			continue
		}
		if !u.once() && !u.nested {
			b.collectInitContainers(u)
		}
		b.addFile(u.file(), "")
		b.services[key] = serviceValues(u)
		for _, c := range u.sidecars {
			c.name = dns(c.key)
			if other, ok := names[c.name]; ok {
				return fmt.Errorf("services %s and %s both map to %s", other, c.key, c.name)
			}
			names[c.name] = c.key
			b.addFile(c.file(), "")
			b.services[c.key] = serviceValues(c)
		}
	}
	for _, key := range keys {
		u := b.units[key]
		if u.key != key {
			continue
		}
		if u.used == 0 {
			b.workloads = append(b.workloads, u)
			continue
		}
		switch {
		case u.used > 1 && u.native():
			b.warn(convert.WarningNotice, "%s runs as a native sidecar in %d pods, one copy in each", key, u.used)
		case u.used > 1:
			b.warn(convert.WarningNotice, "%s runs as an initContainer in %d pods and will execute multiple times", key, u.used)
		}
		if !u.native() && len(u.svc.Ports)+len(u.svc.Expose)+len(u.ext.Ports)+len(u.ext.Container.Ports) > 0 {
			b.warn(convert.WarningSkip, "%s: skipped ports on initContainer", key)
		}
	}
	return nil
}

func (b *builder) mergeGroup(group []*unit) error {
	var source *unit
	for _, u := range group {
		id := u.statefulSource()
		if id == "" {
			continue
		}
		if source != nil && source.statefulSource() != id {
			return fmt.Errorf("services %s (%s) and %s (%s) both map to %s", source.key, source.ext.Container.Pod, u.key, u.ext.Container.Pod, u.name)
		}
		source = u
	}
	slices.SortStableFunc(group, func(a, c *unit) int { return a.ext.StatefulSet.Ordinal - c.ext.StatefulSet.Ordinal })
	first := group[0]
	s := first.ext.StatefulSet
	previous, count := -1, 0
	for _, u := range group {
		ordinal := u.ext.StatefulSet.Ordinal
		if ordinal != previous {
			if ordinal != count {
				b.warn(convert.WarningNotice, "StatefulSet %s: ignored ordinal %d for %s, using %d", s.Name, ordinal, u.key, count)
			}
			previous = ordinal
			count++
		}
		if ordinal == s.Ordinal && u != first {
			first.sidecars = append(first.sidecars, u)
			first.sidecars = append(first.sidecars, u.sidecars...)
		}
		b.units[u.key] = first
		b.replicas[u.key] = ordinal != s.Ordinal
		for _, c := range u.sidecars {
			b.units[c.key] = first
			b.replicas[c.key] = ordinal != s.Ordinal
		}
		// Each expanded pod depends on its own copy of the same init services.
		prefix := fmt.Sprintf("%s-%d-init-", s.Name, ordinal)
		for dep := range u.svc.DependsOn {
			if suffix, ok := strings.CutPrefix(dep, prefix); ok {
				original := b.units[fmt.Sprintf("%s-%d-init-%s", s.Name, s.Ordinal, suffix)]
				if original != nil && original.canInit() && b.units[dep] != nil && b.units[dep].canInit() {
					b.units[dep] = original
					b.replicas[dep] = dep != original.key
					original.statefulSet = first
				}
			}
		}
	}
	if s.Replicas == 0 && count == 1 && first.svc.GetScale() == 0 {
		return nil
	}
	if count != s.Replicas {
		b.warn(convert.WarningNotice, "StatefulSet %s: ignored replicas=%d, found %d distinct ordinals", s.Name, s.Replicas, count)
		if previous+1 < s.Replicas {
			b.warn(convert.WarningNotice, "StatefulSet %s: ignored missing replicas starting at %s-%d", s.Name, s.Name, previous+1)
		}
	}
	s.Replicas = count
	return nil
}

// nestInitContainers finds the services that collectInitContainers will add to another pod.
func (b *builder) nestInitContainers(keys []string) {
	var visit func(*unit)
	visit = func(u *unit) {
		for name := range u.svc.DependsOn {
			if dep := b.units[name]; dep != nil && dep.canInit() && !dep.nested {
				dep.nested = true
				visit(dep)
			}
		}
	}
	for _, key := range keys {
		if u := b.units[key]; u.key == key && !u.once() {
			visit(u)
			for _, c := range u.sidecars {
				visit(c)
			}
		}
	}
}

// startsBefore reports whether the pod itself starts dep before u, or needs no order between them.
func (u *unit) startsBefore(dep *unit) bool {
	switch {
	case u == dep || dep.once():
		return true
	case dep.nested:
		// A Job of its own does not contain dep.
		return u.nested || !u.once()
	default:
		// Ordered replicas start after the previous one in Kubernetes too.
		return u.native() && u.statefulSet == dep
	}
}

func (b *builder) validateDependencies(keys []string, dependencies map[string]types.DependsOnConfig) error {
	seen := map[string]bool{}
	var stack []string
	var visit func(string) error
	visit = func(key string) error {
		if i := slices.Index(stack, key); i >= 0 {
			return fmt.Errorf("dependency cycle: %s", strings.Join(append(stack[i:], key), " -> "))
		}
		if seen[key] {
			return nil
		}
		seen[key] = true
		stack = append(stack, key)
		for _, dep := range slices.Sorted(maps.Keys(dependencies[key])) {
			if b.units[dep] == nil {
				b.warn(convert.WarningNotice, "%s: ignored dependency on missing service %s", key, dep)
				continue
			}
			if err := visit(dep); err != nil {
				return err
			}
			target := b.units[dep]
			if !b.units[key].startsBefore(target) {
				b.warn(convert.WarningSkip, "%s: skipped depends_on %s, Kubernetes does not guarantee startup order", key, dep)
			} else if dependencies[key][dep].Condition == types.ServiceConditionHealthy && target.native() && target.nested && target.ext.StartupProbe == nil && !b.replicas[key] {
				b.warn(convert.WarningSkip, "%s: skipped condition service_healthy of depends_on %s, the native sidecar has no startupProbe in x-kubernetes", key, dep)
			}
		}
		stack = stack[:len(stack)-1]
		return nil
	}
	for _, key := range keys {
		if err := visit(key); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) collectInitContainers(root *unit) {
	seen := map[*unit]bool{}
	var visit func(*unit)
	visit = func(u *unit) {
		for _, key := range slices.Sorted(maps.Keys(u.svc.DependsOn)) {
			dep := b.units[key]
			if dep == nil || !dep.canInit() || seen[dep] {
				continue
			}
			seen[dep] = true
			visit(dep)
			root.init = append(root.init, dep)
			dep.used++
		}
	}
	visit(root)
	for _, c := range root.sidecars {
		visit(c)
	}
}
