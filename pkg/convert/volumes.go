// Copyright © 2024 TeaChart Authors

package convert

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

const (
	secretFileMode         os.FileMode = 0o600
	configFileMode         os.FileMode = 0o644
	volumePermissionsImage             = "alpine:3.25.1"
)

func needsVolumePermissions(pod corev1.PodSpec) bool {
	var podUID *int64
	var podNonRoot *bool
	if ctx := pod.SecurityContext; ctx != nil {
		podUID, podNonRoot = ctx.RunAsUser, ctx.RunAsNonRoot
	}
	nonRoot := func(ctr corev1.Container) bool {
		uid, required := podUID, podNonRoot
		if ctx := ctr.SecurityContext; ctx != nil {
			if ctx.RunAsUser != nil {
				uid = ctx.RunAsUser
			}
			if ctx.RunAsNonRoot != nil {
				required = ctx.RunAsNonRoot
			}
		}
		if uid != nil {
			return *uid != 0
		}
		return required != nil && *required
	}
	return slices.ContainsFunc(pod.InitContainers, nonRoot) || slices.ContainsFunc(pod.Containers, nonRoot)
}

func (c *converter) addVolumePermissions(w *workload) {
	name := c.freeServiceName(w.primaryService + "-volume-permissions")
	helper := &types.ServiceConfig{
		Name:       name,
		Image:      volumePermissionsImage,
		User:       "root",
		Restart:    restartNever,
		Extensions: types.Extensions{kubeKey: map[string]any{"composeOnly": true}},
	}
	targets := map[string]string{}
	mount := func(source string) string {
		if target, ok := targets[source]; ok {
			return target
		}
		target := fmt.Sprintf("/teachart-volumes/%d", len(helper.Volumes))
		targets[source] = target
		helper.Volumes = append(helper.Volumes, types.ServiceVolumeConfig{
			Type:   types.VolumeTypeVolume,
			Source: source,
			Target: target,
			// The helper image must not populate the application's empty directory.
			Volume: &types.ServiceVolumeVolume{NoCopy: true},
		})
		return target
	}
	var emptyDirs, claims []string
	if w.nonRoot {
		for _, source := range slices.Compact(slices.Sorted(maps.Values(w.sharedVolumes))) {
			emptyDirs = append(emptyDirs, mount(source))
		}
	}
	for _, source := range sortedKeys(w.fsGroupVolumes) {
		claims = append(claims, mount(source))
	}
	var commands []string
	if len(emptyDirs) > 0 {
		commands = append(commands, "chmod 0777 "+strings.Join(emptyDirs, " "))
	}
	if len(claims) > 0 {
		list := strings.Join(claims, " ")
		commands = append(commands, fmt.Sprintf("chgrp %d %s", *w.pod.SecurityContext.FSGroup, list), "chmod g+rwxs "+list)
	}
	switch {
	case len(w.claimSubPaths) > 0:
		helper.Command = types.ShellCommand{"sh", "-c", c.subPathScript(w, helper, commands, mount)}
	case len(claims) > 0:
		helper.Command = types.ShellCommand{"sh", "-c", strings.Join(commands, " && ")}
	default:
		helper.Command = append(types.ShellCommand{"chmod", "0777"}, emptyDirs...)
	}
	if w.managesFSGroup() && len(claims)+len(w.claimSubPaths) > 0 {
		for _, service := range w.allServices {
			addGroup(c.services[service], *w.pod.SecurityContext.FSGroup)
		}
	}
	for _, service := range w.allServices {
		c.addDependency(c.services[service], name)
	}
	c.services[name] = helper
	w.allServices = append(w.allServices, name)
}

// subPathGuard reports the Docker name of the volume, which an override file may set. It is not visible
// to the container if the volume has driver options.
const subPathGuard = `guard() {
  volume=$1 root=$2
  shift 2
  for dir; do
    if [ -e "$root/$dir" ]; then return; fi
  done
  if [ -z "$(ls -A "$root" | grep -vxF lost+found)" ]; then return; fi
  name=$(awk -v root="$root" '$5 == root && $4 ~ "/volumes/[^/]+/_data$" { n = split($4, dirs, "/"); print dirs[n-1] }' /proc/self/mountinfo)
  echo "ERROR: Docker volume ${name:-${COMPOSE_PROJECT_NAME}_$volume} has data at its root, but none of the sub-directories of this release exists: $*" >&2
  echo "An earlier teachart version may have mounted the whole volume. Nothing was changed. Move the data into the sub-directory as described in the teachart README, or delete the volume if you do not need the data, then run teachart again." >&2
  exit 1
}`

// subPathScript creates the missing sub-directories, which Docker does not do. Other helpers may
// create the same ones at the same time, and existing ones may need stricter modes.
func (c *converter) subPathScript(w *workload, helper *types.ServiceConfig, commands []string, mount func(string) string) string {
	var guards, dirs []string
	for _, volume := range sortedKeys(w.claimSubPaths) {
		root := mount(volume)
		subPaths := slices.Compact(slices.Sorted(slices.Values(w.claimSubPaths[volume])))
		if slices.Contains(slices.Collect(maps.Values(w.claimVolumes)), volume) {
			// A recorded release may not have started this workload, so its record alone proves nothing.
			guard := "guard " + shellQuote(volume) + " " + root
			for _, subPath := range c.subPathVolumes[volume] {
				guard += " " + shellQuote(subPath)
			}
			guards = append(guards, guard)
		}
		for _, subPath := range subPaths {
			dir := root
			for _, name := range strings.Split(subPath, "/") {
				dir += "/" + name
				if quoted := shellQuote(dir); !slices.Contains(dirs, quoted) {
					dirs = append(dirs, quoted)
				}
			}
		}
	}
	script := []string{"set -eu"}
	if len(guards) > 0 {
		// Compose fills in the name of the project that it runs.
		helper.Environment = types.MappingWithEquals{"COMPOSE_PROJECT_NAME": nil}
		script = append(script, subPathGuard)
		script = append(script, guards...)
	}
	script = append(script, commands...)
	loop := "for dir in " + strings.Join(dirs, " ") + "; do\n  if [ -e \"$dir\" ]; then continue; fi\n"
	if w.managesFSGroup() {
		loop += fmt.Sprintf(`  if mkdir "$dir"; then
    chgrp %d "$dir"
    chmod g+rwxs "$dir"
  else
    [ -e "$dir" ]
  fi
done`, *w.pod.SecurityContext.FSGroup)
	} else {
		script = append(script, "umask 0")
		loop += "  mkdir \"$dir\" || [ -e \"$dir\" ]\ndone"
	}
	return strings.Join(append(script, loop), "\n") + "\n"
}

// volumeKey has a subPath only for an emptyDir split into one volume per subPath.
type volumeKey struct{ name, subPath string }

func (k volumeKey) String() string {
	if k.subPath == "" {
		return k.name
	}
	return fmt.Sprintf("%s (subPath %s)", k.name, k.subPath)
}

var invalidVolumeName = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func (k volumeKey) volumeName() string {
	if k.subPath == "" {
		return k.name
	}
	name := invalidVolumeName.ReplaceAllString(k.subPath, "-")
	// Paths such as a/b and a-b need distinct names that do not depend on mount order.
	if name != k.subPath || len(name) > 63 {
		sum := sha256.Sum256([]byte(k.subPath))
		name = fmt.Sprintf("%s-%x", name[:min(len(name), 54)], sum[:4])
	}
	return k.name + "-" + name
}

func cleanSubPath(subPath string) string {
	if clean := path.Clean(subPath); clean != "." {
		return clean
	}
	return ""
}

func (w *workload) volumeKey(mount corev1.VolumeMount) volumeKey {
	key := volumeKey{name: mount.Name}
	if w.splitVolumes[mount.Name] {
		key.subPath = cleanSubPath(mount.SubPath)
	}
	return key
}

// splitEmptyDirs returns the emptyDirs whose mounts all use subPaths that do not contain each other.
func splitEmptyDirs(pod corev1.PodSpec) map[string]bool {
	subPaths := map[string][]string{}
	for _, containers := range [][]corev1.Container{pod.InitContainers, pod.Containers} {
		for _, ctr := range containers {
			for _, mount := range ctr.VolumeMounts {
				if mount.SubPathExpr == "" {
					subPaths[mount.Name] = append(subPaths[mount.Name], cleanSubPath(mount.SubPath))
				}
			}
		}
	}
	split := map[string]bool{}
	for _, volume := range pod.Volumes {
		paths := subPaths[volume.Name]
		if volume.EmptyDir == nil || len(paths) == 0 {
			continue
		}
		split[volume.Name] = !slices.ContainsFunc(paths, func(parent string) bool {
			return parent == "" || slices.ContainsFunc(paths, func(child string) bool { return strings.HasPrefix(child, parent+"/") })
		})
	}
	return split
}

func (w *workload) countVolumeMounts() map[volumeKey]int {
	counts := map[volumeKey]int{}
	for _, containers := range [][]corev1.Container{w.pod.InitContainers, w.pod.Containers} {
		for _, ctr := range containers {
			for _, mount := range ctr.VolumeMounts {
				counts[w.volumeKey(mount)]++
			}
		}
	}
	return counts
}

// isWholeVolume reports whether the previous release mounted the whole volume of a claim template.
// Mounting its subPaths would hide the data that it keeps at the root of the volume.
func (c *converter) isWholeVolume(volume string) bool {
	_, known := c.opts.PreviousVolumeOwners[volume]
	return known && len(c.opts.PreviousSubPathVolumes[volume]) == 0
}

// warnClaimSubPaths reports subPaths of volume claim templates that are not mounted, once per StatefulSet.
func (c *converter) warnClaimSubPaths(w *workload) {
	for _, claim := range w.stateful.Spec.VolumeClaimTemplates {
		existing := c.isWholeVolume(w.claimVolumes[claim.Name])
		paths := map[string]bool{}
		skipsSubPath := false
		for _, ctr := range slices.Concat(w.pod.InitContainers, w.pod.Containers) {
			for _, mount := range ctr.VolumeMounts {
				if mount.Name != claim.Name {
					continue
				}
				subPath := cleanSubPath(mount.SubPath)
				switch {
				case mount.SubPathExpr != "":
					subPath = mount.SubPathExpr
				case subPath != "" && !existing:
					continue
				case subPath != "":
					skipsSubPath = true
				}
				paths[subPath] = true
			}
		}
		names := sortedKeys(paths)
		whole := paths[""]
		if whole {
			names = names[1:]
		}
		if len(names) == 0 {
			continue
		}
		effect := "the whole volume is mounted instead"
		switch {
		case len(names) > 1:
			effect += ", so these paths share the same files"
		case whole:
			effect += ", so this path shares the same files with the other mounts of the claim"
		}
		if skipsSubPath {
			effect += ". The existing volume may keep its data at the root, see the README for how to move it to the subPath"
		}
		warning := Warning{WarningSkip, fmt.Sprintf("skipped subPath %s of volume claim template %s in StatefulSet %s: %s", strings.Join(names, ", "), claim.Name, w.stateful.Name, effect)}
		if !slices.Contains(c.warnings, warning) {
			c.warnings = append(c.warnings, warning)
		}
	}
}

func (c *converter) applyVolumes(svc *types.ServiceConfig, w *workload, ctr corev1.Container, mounts map[volumeKey]int) error {
	podVolumes := map[string]corev1.Volume{}
	for _, volume := range w.pod.Volumes {
		if err := checkItemPaths(volume); err != nil {
			return fmt.Errorf("%s %s: %w", w.kind, w.name, err)
		}
		podVolumes[volume.Name] = volume
	}
	linked := c.linkedDirectories(w.namespace, podVolumes, ctr.VolumeMounts)

	for _, mount := range ctr.VolumeMounts {
		if name, found := w.claimVolumes[mount.Name]; found {
			if !hasSubPath(mount) || c.isWholeVolume(name) {
				c.mountClaim(svc, w, name, mount)
			} else if c.mountClaimSubPath(svc, w, name, mount) {
				subPaths := append(c.subPathVolumes[name], cleanSubPath(mount.SubPath))
				slices.Sort(subPaths)
				c.subPathVolumes[name] = slices.Compact(subPaths)
			}
			continue
		}
		volume, ok := podVolumes[mount.Name]
		if !ok {
			c.warn(WarningSkip, "skipped volume mount %s of service %s: volume is not defined", mount.Name, svc.Name)
			continue
		}

		switch {
		case volume.ConfigMap != nil:
			if err := c.mountConfigMap(svc, w.namespace, volume, mount, linked); err != nil {
				return err
			}
		case volume.Secret != nil:
			if err := c.mountSecret(svc, w.namespace, volume, mount, linked); err != nil {
				return err
			}
		case volume.PersistentVolumeClaim != nil:
			c.mountPersistentVolumeClaim(svc, w, volume.PersistentVolumeClaim, mount)
		case volume.EmptyDir != nil:
			c.mountEmptyDir(svc, w, volume, mount, mounts[w.volumeKey(mount)])
		case volume.HostPath != nil:
			source := volume.HostPath.Path
			if mount.SubPath != "" {
				source = path.Join(source, mount.SubPath)
			}
			svc.Volumes = append(svc.Volumes, types.ServiceVolumeConfig{
				Type:     types.VolumeTypeBind,
				Source:   source,
				Target:   mount.MountPath,
				ReadOnly: mount.ReadOnly,
				Bind:     &types.ServiceVolumeBind{CreateHostPath: true},
			})
		default:
			c.warn(WarningSkip, "skipped volume %s of service %s: unsupported volume type", volume.Name, svc.Name)
		}
	}
	return nil
}

func (c *converter) volumeOwners() map[string]string {
	owners := map[string]string{}
	maps.Copy(owners, c.opts.PreviousVolumeOwners)
	for name := range c.volumes {
		owners[name] = c.reservedVolumes[name]
	}
	return owners
}

func claimOwner(namespace, claim string) string {
	return namespace + "/PersistentVolumeClaim/" + claim
}

func (c *converter) reservePVC(namespace, claim string) string {
	if namespace == "" {
		namespace = c.namespace()
	}
	owner := claimOwner(namespace, claim)
	if _, taken := c.reservedVolumes[claim]; !taken && c.volumeNames[owner] == "" {
		c.reservedVolumes[claim] = owner
		c.volumeNames[owner] = claim
	}
	return owner
}

func (c *converter) claimTemplateVolume(w *workload, template string) string {
	// Ordinal zero must keep the single-replica volume across scale changes.
	name := template
	if w.ordinal > 0 {
		name = template + "-" + w.name
	} else if _, taken := c.reservedVolumes[name]; taken {
		name = template + "-" + w.stateful.Name
	}
	owner := fmt.Sprintf("%s/%d/%s", w.workloadID, w.ordinal, template)
	return c.reserveVolume(name, owner)
}

func (c *converter) reserveVolume(base, owner string) string {
	if name, ok := c.volumeNames[owner]; ok {
		return name
	}
	name := base
	for i := 1; ; i++ {
		if _, taken := c.reservedVolumes[name]; !taken {
			break
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	c.reservedVolumes[name] = owner
	c.volumeNames[owner] = name
	return name
}

// noCopy keeps Docker from resetting the ownership and mode of an empty volume to those of the image directory.
func (c *converter) mountNamedVolume(svc *types.ServiceConfig, volume string, mount corev1.VolumeMount, noCopy bool) {
	if _, exists := c.volumes[volume]; !exists {
		c.volumes[volume] = types.VolumeConfig{}
	}
	svc.Volumes = append(svc.Volumes, types.ServiceVolumeConfig{
		Type:     types.VolumeTypeVolume,
		Source:   volume,
		Target:   mount.MountPath,
		ReadOnly: mount.ReadOnly,
		Volume:   &types.ServiceVolumeVolume{NoCopy: noCopy},
	})
}

func (w *workload) managesFSGroup() bool {
	return w.nonRoot && w.pod.SecurityContext != nil && w.pod.SecurityContext.FSGroup != nil
}

func (c *converter) mountClaim(svc *types.ServiceConfig, w *workload, volume string, mount corev1.VolumeMount) {
	managed := w.managesFSGroup()
	if managed {
		w.fsGroupVolumes[volume] = true
	}
	c.mountNamedVolume(svc, volume, mount, managed)
}

func isInvalidSubPath(subPath string) bool {
	return path.IsAbs(subPath) || slices.Contains(strings.Split(subPath, "/"), "..")
}

func hasSubPath(mount corev1.VolumeMount) bool {
	return mount.SubPathExpr == "" && (cleanSubPath(mount.SubPath) != "" || isInvalidSubPath(mount.SubPath))
}

// mountClaimSubPath reports whether the subPath is one that Kubernetes accepts.
func (c *converter) mountClaimSubPath(svc *types.ServiceConfig, w *workload, volume string, mount corev1.VolumeMount) bool {
	if isInvalidSubPath(mount.SubPath) {
		c.warn(WarningSkip, "skipped volume mount %s of service %s: subPath %s must be a relative path without \"..\"", mount.Name, svc.Name, mount.SubPath)
		return false
	}
	subPath := cleanSubPath(mount.SubPath)
	w.claimSubPaths[volume] = append(w.claimSubPaths[volume], subPath)
	c.mountNamedVolume(svc, volume, mount, true)
	svc.Volumes[len(svc.Volumes)-1].Volume.Subpath = subPath
	return true
}

func (c *converter) mountPersistentVolumeClaim(svc *types.ServiceConfig, w *workload, source *corev1.PersistentVolumeClaimVolumeSource, mount corev1.VolumeMount) {
	name, whole := "", false
	if w.cronJob != nil {
		name, whole = c.statefulSetVolume(w.namespace, source.ClaimName)
	}
	owner := ""
	if name == "" {
		owner = c.reservePVC(w.namespace, source.ClaimName)
		name = c.reserveVolume(source.ClaimName, owner)
	}
	if mount.SubPathExpr != "" {
		c.warn(WarningSkip, "skipped subPathExpr %s of volume mount %s in service %s: the whole volume is mounted instead", mount.SubPathExpr, mount.Name, svc.Name)
	}
	if whole && hasSubPath(mount) {
		c.warn(WarningSkip, "skipped subPath %s of volume mount %s in service %s: the whole volume is mounted instead, as in the StatefulSet that owns it", mount.SubPath, mount.Name, svc.Name)
	}
	switch {
	case hasSubPath(mount) && !whole:
		if !c.mountClaimSubPath(svc, w, name, mount) {
			return
		}
	case source.ReadOnly:
		c.mountNamedVolume(svc, name, mount, false)
	default:
		c.mountClaim(svc, w, name, mount)
	}
	if spec, ok := c.claims[owner]; ok {
		c.volumes[name] = claimVolume(spec)
	}
}

func (c *converter) mountEmptyDir(svc *types.ServiceConfig, w *workload, volume corev1.Volume, mount corev1.VolumeMount, mounts int) {
	if mount.SubPathExpr != "" {
		c.warn(WarningSkip, "skipped volume mount %s of service %s: subPathExpr on an emptyDir is not supported", mount.Name, svc.Name)
		return
	}
	if subPath := cleanSubPath(mount.SubPath); subPath != "" && !w.splitVolumes[volume.Name] {
		c.warn(WarningSkip, "skipped volume mount %s of service %s: subPath %s overlaps another mount of the same emptyDir", mount.Name, svc.Name, subPath)
		return
	}
	key := w.volumeKey(mount)
	memory := volume.EmptyDir.Medium == corev1.StorageMediumMemory
	scaled := w.replicas != nil && *w.replicas > 1
	if scaled && mounts > 1 {
		private := Warning{WarningNotice, fmt.Sprintf("emptyDir %s of replicated %s %s: service %s uses a private mount because Compose cannot share it only within each replica", key, w.kind, w.name, svc.Name)}
		if !slices.Contains(c.warnings, private) {
			c.warnings = append(c.warnings, private)
		}
	}
	switch {
	case memory && (mounts == 1 || scaled):
		tmpfs := &types.ServiceVolumeTmpfs{Mode: 0o1777}
		if limit := volume.EmptyDir.SizeLimit; limit != nil {
			tmpfs.Size = types.UnitBytes(limit.Value())
		}
		svc.Volumes = append(svc.Volumes, types.ServiceVolumeConfig{
			Type:     types.VolumeTypeTmpfs,
			Target:   mount.MountPath,
			ReadOnly: mount.ReadOnly,
			Tmpfs:    tmpfs,
		})
	case !scaled && (mounts > 1 || w.nonRoot):
		name, ok := w.sharedVolumes[key]
		if !ok {
			owner := w.podID + "/emptyDir/" + volume.Name
			if key.subPath != "" {
				owner += "/" + key.subPath
			}
			name = c.reserveVolume(w.name+"-"+key.volumeName(), owner)
			w.sharedVolumes[key] = name
			c.volumes[name] = types.VolumeConfig{Extensions: types.Extensions{kubeKey: map[string]any{"emptyDir": true}}}
			if memory {
				c.warn(WarningNotice, "emptyDir %s of %s %s uses a named volume instead of medium Memory because Compose services cannot share tmpfs", key, w.kind, w.name)
			}
		}
		c.mountNamedVolume(svc, name, mount, w.nonRoot)
	default:
		if scaled && w.nonRoot {
			c.warn(WarningNotice, "emptyDir %s of replicated %s %s: Compose does not adjust non-root write permissions on per-replica anonymous volumes", key, w.kind, w.name)
		}
		svc.Volumes = append(svc.Volumes, types.ServiceVolumeConfig{
			Type:     types.VolumeTypeVolume,
			Target:   mount.MountPath,
			ReadOnly: mount.ReadOnly,
			Volume:   &types.ServiceVolumeVolume{},
		})
	}
}

type fileEntry struct {
	relPath   string
	key       string
	mode      os.FileMode
	mountMode *types.FileMode
}

func newFileEntry(key, path string, mode *int32, fallback os.FileMode) fileEntry {
	entry := fileEntry{relPath: path, key: key, mode: fallback}
	if mode != nil {
		entry.mode = os.FileMode(*mode).Perm()
		entry.mountMode = new(types.FileMode(entry.mode))
	}
	return entry
}

func configMapData(cm corev1.ConfigMap) map[string][]byte {
	content := map[string][]byte{}
	for key, value := range cm.Data {
		content[key] = []byte(value)
	}
	maps.Copy(content, cm.BinaryData)
	return content
}

func (c *converter) mountConfigMap(svc *types.ServiceConfig, namespace string, volume corev1.Volume, mount corev1.VolumeMount, linked map[string][]string) error {
	source := volume.ConfigMap
	cm, ok := c.configMaps[namespace+"/"+source.Name]
	if !ok {
		c.warnMissingVolumeSource(svc, "ConfigMap", namespace, source.Name, source.Optional)
		return nil
	}
	content := configMapData(cm)
	if err := checkFileNames("ConfigMap", source.Name, content); err != nil {
		return err
	}
	origin := fileSource{"ConfigMap", namespace, source.Name}
	artifact, err := c.artifactName(origin)
	if err != nil {
		return err
	}
	entries := c.fileEntries(svc, "ConfigMap", source.Name, content, source.Items, source.DefaultMode, configFileMode, source.Optional)
	if isFileDirectory(volume, mount) && len(entries) > 0 {
		if points, ok := linked[path.Clean(mount.MountPath)]; ok {
			return c.mountDirectory(svc, origin, artifact, configFileMode, entries, content, mount, points)
		}
		c.warnSplitDirectory(svc, mount)
	}

	for _, entry := range selectEntries(entries, mount.SubPath) {
		dir := fileDir(artifact, entry.mode, configFileMode)
		if err := c.claimDirectory(dir, origin); err != nil {
			return err
		}
		fileRef := c.registerFile(dir, entry.key, content[entry.key], entry.mode)
		name := dir + "-" + entry.key
		if err := c.registerConfig(name, fileRef); err != nil {
			return err
		}
		svc.Configs = append(svc.Configs, types.ServiceConfigObjConfig{Source: name, Target: mountTarget(mount, entry), Mode: entry.mountMode})
	}
	c.warnMissingSubPath(svc, mount, entries)
	return nil
}

func (c *converter) mountSecret(svc *types.ServiceConfig, namespace string, volume corev1.Volume, mount corev1.VolumeMount, linked map[string][]string) error {
	source := volume.Secret
	secret, ok := c.secrets[namespace+"/"+source.SecretName]
	if !ok {
		c.warnMissingVolumeSource(svc, "Secret", namespace, source.SecretName, source.Optional)
		return nil
	}
	content := secretData(secret)
	if err := checkFileNames("Secret", source.SecretName, content); err != nil {
		return err
	}
	origin := fileSource{"Secret", namespace, source.SecretName}
	artifact, err := c.artifactName(origin)
	if err != nil {
		return err
	}
	entries := c.fileEntries(svc, "Secret", source.SecretName, content, source.Items, source.DefaultMode, secretFileMode, source.Optional)
	if isFileDirectory(volume, mount) && len(entries) > 0 {
		if points, ok := linked[path.Clean(mount.MountPath)]; ok {
			return c.mountDirectory(svc, origin, artifact, secretFileMode, entries, content, mount, points)
		}
		c.warnSplitDirectory(svc, mount)
	}

	for _, entry := range selectEntries(entries, mount.SubPath) {
		dir := fileDir(artifact, entry.mode, secretFileMode)
		if err := c.claimDirectory(dir, origin); err != nil {
			return err
		}
		fileRef := c.registerFile(dir, entry.key, content[entry.key], entry.mode)
		name := dir + "-" + entry.key
		if existing, exists := c.secretsC[name]; exists && existing.File != fileRef {
			return fmt.Errorf("secret name %q is generated for two different files", name)
		}
		c.secretsC[name] = types.SecretConfig{File: fileRef}
		svc.Secrets = append(svc.Secrets, types.ServiceSecretConfig{Source: name, Target: mountTarget(mount, entry), Mode: entry.mountMode})
	}
	c.warnMissingSubPath(svc, mount, entries)
	return nil
}

// checkItemPaths applies the rules of the Kubernetes API server.
func checkItemPaths(volume corev1.Volume) error {
	var items []corev1.KeyToPath
	switch {
	case volume.ConfigMap != nil:
		items = volume.ConfigMap.Items
	case volume.Secret != nil:
		items = volume.Secret.Items
	}
	for _, item := range items {
		reason := ""
		switch name := strings.ReplaceAll(item.Path, `\`, "/"); {
		case path.IsAbs(name):
			reason = "must be a relative path"
		case slices.Contains(strings.Split(name, "/"), ".."):
			reason = "must not contain \"..\""
		case strings.HasPrefix(path.Clean(name), ".."):
			reason = "must not start with \"..\""
		case path.Clean(name) == ".":
			reason = "must name a file"
		}
		if reason != "" {
			return fmt.Errorf("volume %s: item path %q of key %s %s", volume.Name, item.Path, item.Key, reason)
		}
	}
	return nil
}

func isInvalidFileName(name string) bool {
	return name == "" || name == "." || strings.HasPrefix(name, "..") || strings.ContainsAny(name, `/\`)
}

// checkFileNames rejects names that Kubernetes does not allow and that would change the output path.
func checkFileNames(kind, name string, content map[string][]byte) error {
	if isInvalidFileName(name) {
		return fmt.Errorf("%s name %q cannot be used as a file name", kind, name)
	}
	for _, key := range sortedKeys(content) {
		if isInvalidFileName(key) {
			return fmt.Errorf("key %q of %s %s cannot be used as a file name", key, kind, name)
		}
	}
	return nil
}

func fileDir(dir string, mode, defaultMode os.FileMode) string {
	if mode == defaultMode {
		return dir
	}
	return fmt.Sprintf("%s-%04o", dir, mode)
}

func (c *converter) fileEntries(svc *types.ServiceConfig, kind, name string, content map[string][]byte, items []corev1.KeyToPath, defaultMode *int32, fallback os.FileMode, optional *bool) []fileEntry {
	if len(items) == 0 {
		var entries []fileEntry
		for key := range content {
			entries = append(entries, newFileEntry(key, key, defaultMode, fallback))
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
		return entries
	}
	var entries []fileEntry
	for _, item := range items {
		if _, exists := content[item.Key]; !exists {
			if optional == nil || !*optional {
				c.warn(WarningSkip, "skipped key %s of %s %s mounted in service %s: key not found", item.Key, kind, name, svc.Name)
			}
			continue
		}
		mode := defaultMode
		if item.Mode != nil {
			mode = item.Mode
		}
		entries = append(entries, newFileEntry(item.Key, item.Path, mode, fallback))
	}
	return entries
}

func selectEntries(entries []fileEntry, subPath string) []fileEntry {
	if subPath == "" {
		return entries
	}
	for _, entry := range entries {
		if entry.relPath == subPath {
			return []fileEntry{entry}
		}
	}
	return nil
}

func mountTarget(mount corev1.VolumeMount, entry fileEntry) string {
	if mount.SubPath != "" {
		return mount.MountPath
	}
	return path.Join(mount.MountPath, entry.relPath)
}

func (c *converter) warnMissingSubPath(svc *types.ServiceConfig, mount corev1.VolumeMount, entries []fileEntry) {
	if mount.SubPath == "" || len(selectEntries(entries, mount.SubPath)) > 0 {
		return
	}
	c.warn(WarningSkip, "skipped volume mount %s of service %s: subPath %s matches no key", mount.Name, svc.Name, mount.SubPath)
}

func (c *converter) warnMissingVolumeSource(svc *types.ServiceConfig, kind, namespace, name string, optional *bool) {
	if optional != nil && *optional {
		return
	}
	c.warn(WarningSkip, "skipped %s volume %s of service %s: not part of the rendered manifests%s", kind, name, svc.Name, c.otherNamespaces(kind, namespace, name))
}

func (c *converter) registerFile(dir, key string, content []byte, mode os.FileMode) string {
	mode |= 0o400
	if mode&0o111 != 0 {
		mode |= 0o100
	}
	relative := path.Join(filesDirName, dir, key)
	if c.files[relative].Mode.Type() == os.ModeSymlink {
		// A directory mount of the same source already links this path to the same content.
		return "./" + relative
	}
	c.files[relative] = File{Path: relative, Content: content, Mode: mode}
	return "./" + relative
}

func (c *converter) registerConfig(name, file string) error {
	if existing, exists := c.configs[name]; exists && existing.File != file {
		return fmt.Errorf("config name %q is generated for two different files", name)
	}
	c.configs[name] = types.ConfigObjConfig{File: file}
	return nil
}
