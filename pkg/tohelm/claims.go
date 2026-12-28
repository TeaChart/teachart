// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
)

const (
	claimRemedy     = "claims from different namespaces cannot have the same name in one chart, rename one in the original chart and convert it again"
	claimNameRemedy = "different claims cannot have the same name in one chart, rename one in the original chart or project and convert it again"
)

// claimUse is a user of a PVC, or a PVC in the manifests.
type claimUse struct {
	kind string
	// users are the services that mount the volume, or the name of the resource.
	users []string
	// source is the original name of the claim and label describes it. name is its name in the chart.
	source, label, name string
	// namespace is empty if the project does not record it. release marks manifests without a namespace.
	namespace string
	release   bool
	// missing is the field that would record the namespace.
	missing string
	// volume is the Compose volume behind the claim.
	volume string
	// chosen claims have no namespace, but the project sets their claimName.
	chosen bool
	// renamed claims got their name from a volume that is not named like the claim.
	renamed bool
	// renamedSet is the new name of the StatefulSet that creates the claim, if it changed.
	renamedSet string
	// saved is set for everything that comes from the manifests.
	saved bool
	// ordinary PVCs in the manifests have no hook.
	ordinary bool
	// pods and owners are the namespaces of the services and of the pods that contain them.
	pods, owners []string
}

func (use *claimUse) String() string {
	text := use.kind + " " + use.users[0]
	switch {
	case use.release:
		text += " of the release namespace"
	case use.namespace != "":
		text += " of namespace " + use.namespace
	}
	if use.kind == "PVC" {
		text += " in the manifests"
	}
	return text
}

func manifestNamespace(m object) string {
	meta, _ := m["metadata"].(object)
	namespace, _ := meta["namespace"].(string)
	return namespace
}

func (u *unit) podNamespace() string {
	namespace, _, ok := strings.Cut(u.ext.Container.Pod, "/")
	if !ok {
		return ""
	}
	return namespace
}

// useVolume expects the name of the claim in the chart. source identifies the volume or directory.
func (b *builder) useVolume(owner, u *unit, key, source, name string, v xkube.Volume) {
	use := b.claims[source]
	if use == nil {
		use = &claimUse{kind: "service", name: name, missing: "claim in x-kubernetes of volume " + key}
		if source == volumeSource(key) {
			use.volume = key
		}
		switch {
		case v.Claim != nil:
			use.source, use.namespace = v.Claim.Name, v.Claim.Namespace
			use.label = "PVC " + use.source
			use.renamed = cmp.Or(v.ClaimName, key) != v.Claim.Name
		case v.ClaimName != "":
			use.source, use.label = v.ClaimName, "PVC "+v.ClaimName
		case source == volumeSource(key):
			use.source, use.label = key, "volume "+key
		default:
			use.source, use.label = source, "directory "+slash(source)
		}
		use.chosen = v.Claim == nil && v.ClaimName != ""
		b.claims[source] = use
	}
	if !slices.Contains(use.users, u.key) {
		use.users = append(use.users, u.key)
	}
	use.pods = append(use.pods, u.podNamespace())
	use.owners = append(use.owners, owner.podNamespace())
}

func volumeSource(key string) string { return "volume:" + key }

// onlyNamespace returns "" if there are several namespaces.
func onlyNamespace(namespaces []string) string {
	found := slices.DeleteFunc(slices.Clone(namespaces), func(namespace string) bool { return namespace == "" })
	if slices.Sort(found); len(slices.Compact(found)) != 1 {
		return ""
	}
	return found[0]
}

func (b *builder) volumeClaims() []*claimUse {
	var uses []*claimUse
	for _, source := range slices.Sorted(maps.Keys(b.claims)) {
		use := b.claims[source]
		if use.namespace == "" {
			// Init containers do not record their pod. The pod that contains them can be that of another workload.
			namespaces := use.pods
			if !slices.ContainsFunc(namespaces, func(namespace string) bool { return namespace != "" }) {
				namespaces = use.owners
			}
			use.namespace = onlyNamespace(namespaces)
		}
		use.chosen = use.chosen && use.namespace == ""
		uses = append(uses, use)
	}
	return uses
}

// manifestClaims returns the claims that the manifests use and those that they contain.
func (b *builder) manifestClaims() (uses, claims []*claimUse) {
	for _, m := range b.top.Manifests {
		meta, _ := m["metadata"].(object)
		kind, _ := m["kind"].(string)
		name, _ := meta["name"].(string)
		namespace := manifestNamespace(m)
		use := claimUse{
			kind: kind, users: []string{name}, release: namespace == "", saved: true,
			namespace: cmp.Or(namespace, b.releaseNamespace), missing: "namespace in x-kubernetes of the project",
		}
		add := func(list *[]*claimUse, claim string) {
			added := use
			added.source, added.label, added.name = claim, "PVC "+claim, claim
			*list = append(*list, &added)
		}
		if kind == "PersistentVolumeClaim" {
			use.kind = "PVC"
			use.ordinary = len(manifestHooks(m)) == 0
			add(&claims, name)
		}
		for _, claim := range convert.ManifestClaims(m) {
			add(&uses, claim)
		}
	}
	return uses, claims
}

// recordedSet is what the services of a StatefulSet record before the conversion merges them.
type recordedSet struct {
	replicas   int
	namespaces []string
}

// readNamespaces guesses the namespace of the release for projects of earlier versions of teachart.
func (b *builder) readNamespaces() error {
	b.otherNamespaces, b.sets = map[string]bool{}, map[string]recordedSet{}
	for _, m := range b.top.Manifests {
		if namespace := manifestNamespace(m); namespace != "" {
			b.otherNamespaces[namespace] = true
		}
	}
	var namespaces []string
	addNamespaces := func(ext xkube.Workload) {
		namespaces = append(namespaces, (&unit{ext: ext}).podNamespace())
		if ext.Hook != nil {
			if namespace, _, ok := strings.Cut(ext.Hook.Job, "/"); ok {
				namespaces = append(namespaces, namespace)
			}
		}
	}
	// Upgrade Jobs have a profile, so they are usually disabled.
	for key, svc := range b.project.DisabledServices {
		if ext, err := xkube.DecodeService(key, svc.Extensions); err == nil {
			addNamespaces(ext)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(b.project.Services)) {
		ext, err := xkube.DecodeService(key, b.project.Services[key].Extensions)
		if err != nil {
			return err
		}
		addNamespaces(ext)
		if s := ext.StatefulSet; s != nil && !ext.ComposeOnly {
			set := b.sets[s.Name]
			b.sets[s.Name] = recordedSet{max(set.replicas, s.Replicas, s.Ordinal+1), append(set.namespaces, (&unit{ext: ext}).podNamespace())}
		}
	}
	b.releaseNamespace = b.top.Namespace
	if namespace := onlyNamespace(namespaces); b.releaseNamespace == "" && !b.otherNamespaces[namespace] {
		b.releaseNamespace = namespace
	}
	return nil
}

func (b *builder) statefulSetClaims() []*claimUse {
	var uses []*claimUse
	for _, key := range slices.Sorted(maps.Keys(b.units)) {
		u := b.units[key]
		s := u.ext.StatefulSet
		if u.key != key || s == nil {
			continue
		}
		set := b.sets[s.Name]
		use := claimUse{
			kind: "StatefulSet", users: []string{s.Name}, namespace: onlyNamespace(set.namespaces),
			missing: "container.pod in x-kubernetes of the services of StatefulSet " + s.Name,
		}
		if u.name != s.Name {
			use.renamedSet = u.name
		}
		for _, template := range s.VolumeClaimTemplates {
			for ordinal := range set.replicas {
				claim := use
				name := template["metadata"].(object)["name"]
				claim.source = fmt.Sprintf("%s-%s-%d", name, s.Name, ordinal)
				claim.label = "PVC " + claim.source
				claim.name = fmt.Sprintf("%s-%s-%d", name, u.name, ordinal)
				uses = append(uses, &claim)
			}
		}
	}
	return uses
}

// sameNamespace returns known as false if the project does not record enough to decide.
func (b *builder) sameNamespace(x, y *claimUse) (same, known bool) {
	switch {
	case x.release && y.release, x.namespace != "" && x.namespace == y.namespace:
		return true, true
	case x.namespace != "" && y.namespace != "",
		x.release && b.otherNamespaces[y.namespace], y.release && b.otherNamespaces[x.namespace]:
		return false, true
	}
	return false, false
}

// checkClaims must run once all claims have their names in the chart. It must apply the same rules as
// claimsConflict in pkg/convert.
func (b *builder) checkClaims() error {
	uses, claims := b.manifestClaims()
	volumes, sets := b.volumeClaims(), b.statefulSetClaims()
	for _, volume := range volumes {
		for _, saved := range slices.Concat(uses, claims) {
			b.warnRenamedVolume(volume, saved)
		}
	}
	uses = slices.Concat(uses, volumes, sets)
	for i, x := range uses {
		for _, y := range uses[i+1:] {
			b.warnRenamedSet(x, y)
			b.warnRenamedSet(y, x)
		}
	}
	for i, x := range uses {
		for _, y := range uses[i+1:] {
			if err := b.differentClaims(x, y); err != nil {
				return err
			}
		}
	}
	for _, x := range uses {
		if err := b.differentManifests(x, claims); err != nil {
			return err
		}
	}
	if err := b.checkUnrecordedClaims(volumes, sets); err != nil {
		return err
	}
	for i, x := range uses {
		for _, y := range slices.Concat(uses[i+1:], claims) {
			if err := b.unknownOrSplitClaims(x, y); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *builder) differentClaims(x, y *claimUse) error {
	if x.name != y.name {
		return nil
	}
	if x.source != y.source {
		if b.unnamedVolume(y) {
			x, y = y, x
		}
		if b.unnamedVolume(x) && y.saved {
			if same, known := b.sameNamespace(x, y); known && !same {
				return fmt.Errorf("%s and %s both map to PVC %s; %s", x, y, x.name, claimRemedy)
			}
			return unrecordedClaim(x, y, x.name, b.claimNameField(x, y))
		}
		return fmt.Errorf("%s (%s) and %s (%s) both map to PVC %s; %s", x, x.label, y, y.label, x.name, claimNameRemedy)
	}
	if same, known := b.sameNamespace(x, y); known && !same {
		return fmt.Errorf("%s and %s both map to PVC %s; %s", x, y, x.name, claimRemedy)
	}
	return nil
}

// unnamedVolume reports whether the use is a Compose volume that does not record the name of its claim.
func (b *builder) unnamedVolume(use *claimUse) bool {
	v := b.volumes[use.volume]
	return use.volume != "" && v.Claim == nil && v.ClaimName == ""
}

func (b *builder) claimNameField(volume *claimUse, others ...*claimUse) string {
	field := fmt.Sprintf("claimName to %s in x-kubernetes of volume %s", volume.name, volume.volume)
	replace, conditional := b.replaceClaim(volume.name, append(others, volume)...)
	if conditional {
		return field + " if they do" + replace
	}
	return field + replace + " if they do"
}

// replaceClaim completes advice that makes a volume generate the PVC, which the manifests then must not contain
// without a hook. conditional is set if the advice states its own condition. The message must ask about users.
func (b *builder) replaceClaim(name string, users ...*claimUse) (advice string, conditional bool) {
	elsewhere := func(claim *claimUse) bool {
		return slices.ContainsFunc(users, func(use *claimUse) bool {
			same, known := b.sameNamespace(use, claim)
			return known && !same
		})
	}
	_, claims := b.manifestClaims()
	i := slices.IndexFunc(claims, func(claim *claimUse) bool { return claim.ordinary && claim.name == name && !elsewhere(claim) })
	if i < 0 {
		return "", false
	}
	claim := claims[i]
	asked := slices.ContainsFunc(users, func(use *claimUse) bool { return use.ordinary && use.String() == claim.String() })
	var volumes []string
	for _, source := range slices.Sorted(maps.Keys(b.claims)) {
		use := b.claims[source]
		if use.volume == "" || use.name != name && !slices.Contains(users, use) || elsewhere(use) {
			continue
		}
		volumes = append(volumes, use.volume)
		same, _ := b.sameNamespace(use, claim)
		conditional = conditional || !asked && !same
	}
	// Only the first volume generates the PVC, and its order depends on the services.
	target := "the volume"
	if len(volumes) > 1 {
		target = "each of the volumes " + strings.Join(volumes, " and ")
	}
	values := "from the manifests and set its size, accessModes and storageClassName on " + target
	if conditional {
		return fmt.Sprintf(", and if PVC %s of %s is the same claim, remove it %s", name, describeNamespace(claim), values), true
	}
	return fmt.Sprintf(", remove PVC %s %s", name, values), false
}

func (b *builder) differentManifests(use *claimUse, claims []*claimUse) error {
	var others []string
	compared := use
	for _, claim := range claims {
		if claim.name != use.name {
			continue
		}
		if claim.source != use.source {
			return b.differentClaims(use, claim)
		}
		if use.chosen && compared == use {
			compared = claim
		}
		same, known := b.sameNamespace(compared, claim)
		if !known || same {
			continue
		}
		if use.chosen && len(others) == 0 {
			others = append(others, describeNamespace(compared))
		}
		others = append(others, describeNamespace(claim))
	}
	if len(others) == 0 {
		return nil
	}
	slices.Sort(others)
	return fmt.Errorf("%s uses PVC %s, but manifests contain PVC %s of %s; %s",
		use, use.name, use.name, strings.Join(slices.Compact(others), " and "), claimRemedy)
}

func describeNamespace(use *claimUse) string {
	if use.release {
		return "the release namespace"
	}
	return "namespace " + use.namespace
}

// checkUnrecordedClaims covers projects of earlier versions of teachart, whose release namespace is only a
// guess. They set claimName on the volume of each claim that a CronJob, restored Job or hook PVC refers to.
func (b *builder) checkUnrecordedClaims(volumes, sets []*claimUse) error {
	named := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(b.volumes)) {
		if name := b.volumes[key].ClaimName; name != "" {
			named[name] = append(named[name], key)
		}
	}
	for _, set := range sets {
		for _, key := range named[set.name] {
			if b.volumes[key].Claim == nil && b.claims[volumeSource(key)] == nil {
				return unrecordedClaim("volume "+key, set, set.name, "claim in x-kubernetes of the volume and namespace in x-kubernetes of the project")
			}
		}
	}
	for _, use := range volumes {
		if v := b.volumes[use.volume]; v.Claim != nil || v.ClaimName != "" {
			continue
		}
		others := named[use.name]
		if len(others) > 0 && use.volume == "" {
			return fmt.Errorf("%s (%s) and volume %s both map to PVC %s; %s", use, use.label, others[0], use.name, claimNameRemedy)
		}
		if len(others) > 0 {
			return unrecordedClaim(use, "volume "+others[0], use.name, b.claimNameField(use))
		}
		if len(b.hookClaims[use.name]) > 0 {
			return unrecordedClaim(use, "a hook PVC in the manifests", use.name, b.claimNameField(use))
		}
	}
	return nil
}

func unrecordedClaim(x, y any, name, remedy string) error {
	return fmt.Errorf("%s and %s both map to PVC %s, but the project does not record whether they use the same claim; convert the original chart again with this version of teachart, or set %s",
		x, y, name, remedy)
}

func (b *builder) unknownOrSplitClaims(x, y *claimUse) error {
	if x.source != y.source {
		return nil
	}
	same, known := b.sameNamespace(x, y)
	switch {
	case x.name == y.name && !known && !x.chosen && !y.chosen:
		var missing []string
		for _, use := range []*claimUse{x, y} {
			if use.namespace == "" {
				missing = append(missing, use.missing)
			}
		}
		remedy := strings.Join(missing, " and ")
		if x.volume != "" || y.volume != "" {
			replace, conditional := b.replaceClaim(x.name, x, y)
			if replace != "" && !conditional {
				remedy += ", and if they do"
			}
			remedy += replace
		}
		return unrecordedClaim(x, y, x.name, remedy)
	case x.name != y.name && same && (x.renamed || y.renamed) && x.renamedSet == "" && y.renamedSet == "":
		return fmt.Errorf("%s and %s share PVC %s, but would get the PVCs %s and %s; %s", x, y, x.source, x.name, y.name, claimRemedy)
	}
	return nil
}

// warnRenamedVolume covers projects that do not record the PVC, where the volume key can be its original name.
func (b *builder) warnRenamedVolume(volume, saved *claimUse) {
	same, known := b.sameNamespace(volume, saved)
	if !b.unnamedVolume(volume) || volume.source != saved.source || volume.name == saved.name || known && !same {
		return
	}
	replace, _ := b.replaceClaim(saved.name, volume, saved)
	b.warn(convert.WarningSkip, "%s: volume %s maps to PVC %s, but %s keeps PVC %s, so they may no longer share the claim; if they do share it, set claimName to %s in x-kubernetes of the volume%s, or convert the original chart again with this version of teachart",
		volume, volume.volume, volume.name, saved, saved.name, saved.name, replace)
}

// warnRenamedSet also warns if the project does not record the namespaces.
func (b *builder) warnRenamedSet(use, set *claimUse) {
	same, known := b.sameNamespace(use, set)
	if set.renamedSet == "" || use.renamedSet != "" || use.source != set.source || use.name == set.name || known && !same {
		return
	}
	for _, user := range use.users {
		if use.kind != "service" {
			user = use.kind + " " + user
		}
		b.warn(convert.WarningSkip, "%s: PVC %s is no longer a claim of StatefulSet %s, which is renamed to %s and uses PVC %s instead; if they shared the claim, they no longer do, rename the StatefulSet in the original chart and convert it again",
			user, use.source, set.users[0], set.renamedSet, set.name)
	}
}
