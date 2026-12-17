// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"sort"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

const (
	secretFileMode         os.FileMode = 0o600
	configFileMode         os.FileMode = 0o644
	volumePermissionsImage             = "alpine:3.25.0"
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
	base := w.primaryService + "-volume-permissions"
	name := base
	for i := 1; c.services[name] != nil; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	helper := &types.ServiceConfig{
		Name:       name,
		Image:      volumePermissionsImage,
		User:       "root",
		Restart:    restartNever,
		Command:    types.ShellCommand{"chmod", "0777"},
		Extensions: types.Extensions{kubeKey: map[string]any{"composeOnly": true}},
	}
	for i, source := range slices.Compact(slices.Sorted(maps.Values(w.sharedVolumes))) {
		target := fmt.Sprintf("/teachart-volumes/%d", i)
		helper.Command = append(helper.Command, target)
		helper.Volumes = append(helper.Volumes, types.ServiceVolumeConfig{
			Type:   types.VolumeTypeVolume,
			Source: source,
			Target: target,
			// The helper image must not populate the application's empty directory.
			Volume: &types.ServiceVolumeVolume{NoCopy: true},
		})
	}
	for _, service := range w.allServices {
		c.addDependency(c.services[service], name)
	}
	c.services[name] = helper
	w.allServices = append(w.allServices, name)
}

type volumeUsage struct {
	mounts, containers int
}

func countVolumeMounts(pod corev1.PodSpec) map[string]volumeUsage {
	counts := map[string]volumeUsage{}
	for _, containers := range [][]corev1.Container{pod.InitContainers, pod.Containers} {
		for _, ctr := range containers {
			seen := map[string]bool{}
			for _, mount := range ctr.VolumeMounts {
				usage := counts[mount.Name]
				usage.mounts++
				if !seen[mount.Name] {
					usage.containers++
					seen[mount.Name] = true
				}
				counts[mount.Name] = usage
			}
		}
	}
	return counts
}

func (c *converter) applyVolumes(svc *types.ServiceConfig, w *workload, ctr corev1.Container, mounts map[string]volumeUsage) error {
	podVolumes := map[string]corev1.Volume{}
	for _, volume := range w.pod.Volumes {
		podVolumes[volume.Name] = volume
	}

	for _, mount := range ctr.VolumeMounts {
		if name, found := w.claimVolumes[mount.Name]; found {
			c.mountNamedVolume(svc, name, mount)
			continue
		}
		volume, ok := podVolumes[mount.Name]
		if !ok {
			c.warn(WarningSkip, "skipped volume mount %s of service %s: volume is not defined", mount.Name, svc.Name)
			continue
		}

		switch {
		case volume.ConfigMap != nil:
			if err := c.mountConfigMap(svc, volume, mount); err != nil {
				return err
			}
		case volume.Secret != nil:
			if err := c.mountSecret(svc, volume, mount); err != nil {
				return err
			}
		case volume.PersistentVolumeClaim != nil:
			c.mountPersistentVolumeClaim(svc, w.namespace, volume.PersistentVolumeClaim.ClaimName, mount)
		case volume.EmptyDir != nil:
			c.mountEmptyDir(svc, w, volume, mount, mounts[volume.Name])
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

func (c *converter) reservePVC(namespace, claim string) string {
	if namespace == "" {
		namespace = c.namespace()
	}
	owner := namespace + "/PersistentVolumeClaim/" + claim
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

func (c *converter) mountNamedVolume(svc *types.ServiceConfig, volume string, mount corev1.VolumeMount) {
	if _, exists := c.volumes[volume]; !exists {
		c.volumes[volume] = types.VolumeConfig{}
	}
	svc.Volumes = append(svc.Volumes, types.ServiceVolumeConfig{
		Type:     types.VolumeTypeVolume,
		Source:   volume,
		Target:   mount.MountPath,
		ReadOnly: mount.ReadOnly,
		Volume:   &types.ServiceVolumeVolume{},
	})
}

func (c *converter) mountPersistentVolumeClaim(svc *types.ServiceConfig, namespace, claim string, mount corev1.VolumeMount) {
	if mount.SubPath != "" {
		c.warn(WarningSkip, "skipped volume mount %s of service %s: subPath on a persistent volume claim is not supported", mount.Name, svc.Name)
		return
	}
	owner := c.reservePVC(namespace, claim)
	name := c.reserveVolume(claim, owner)
	c.mountNamedVolume(svc, name, mount)
	if spec, ok := c.claims[owner]; ok {
		c.volumes[name] = claimVolume(spec)
	}
}

func (c *converter) mountEmptyDir(svc *types.ServiceConfig, w *workload, volume corev1.Volume, mount corev1.VolumeMount, usage volumeUsage) {
	if mount.SubPath != "" {
		c.warn(WarningSkip, "skipped volume mount %s of service %s: subPath on an emptyDir is not supported", mount.Name, svc.Name)
		return
	}
	memory := volume.EmptyDir.Medium == corev1.StorageMediumMemory
	scaled := w.replicas != nil && *w.replicas > 1
	if scaled && usage.containers > 1 {
		c.warn(WarningNotice, "emptyDir %s of replicated %s %s: service %s uses a private mount because Compose cannot share it only within each replica", volume.Name, w.kind, w.name, svc.Name)
	}
	switch {
	case memory && (usage.containers == 1 || scaled):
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
	case !scaled && (usage.mounts > 1 || w.nonRoot):
		name, ok := w.sharedVolumes[volume.Name]
		if !ok {
			owner := w.podID + "/emptyDir/" + volume.Name
			name = c.reserveVolume(w.name+"-"+volume.Name, owner)
			w.sharedVolumes[volume.Name] = name
			c.volumes[name] = types.VolumeConfig{Extensions: types.Extensions{kubeKey: map[string]any{"emptyDir": true}}}
			if memory {
				c.warn(WarningNotice, "emptyDir %s of %s %s uses a named volume instead of medium Memory because Compose services cannot share tmpfs", volume.Name, w.kind, w.name)
			}
		}
		c.mountNamedVolume(svc, name, mount)
	default:
		if scaled && w.nonRoot {
			c.warn(WarningNotice, "emptyDir %s of replicated %s %s: Compose does not adjust non-root write permissions on per-replica anonymous volumes", volume.Name, w.kind, w.name)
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

func (c *converter) mountConfigMap(svc *types.ServiceConfig, volume corev1.Volume, mount corev1.VolumeMount) error {
	source := volume.ConfigMap
	cm, ok := c.configMaps[source.Name]
	if !ok {
		c.warnMissingVolumeSource(svc, "ConfigMap", source.Name, source.Optional)
		return nil
	}
	content := map[string][]byte{}
	for key, value := range cm.Data {
		content[key] = []byte(value)
	}
	for key, value := range cm.BinaryData {
		content[key] = value
	}
	entries := c.fileEntries(svc, "ConfigMap", source.Name, content, source.Items, source.DefaultMode, configFileMode, source.Optional)

	for _, entry := range selectEntries(entries, mount.SubPath) {
		dir := fileDir("configmap-"+source.Name, entry.mode, configFileMode)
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

func (c *converter) mountSecret(svc *types.ServiceConfig, volume corev1.Volume, mount corev1.VolumeMount) error {
	source := volume.Secret
	secret, ok := c.secrets[source.SecretName]
	if !ok {
		c.warnMissingVolumeSource(svc, "Secret", source.SecretName, source.Optional)
		return nil
	}
	content := secretData(secret)
	entries := c.fileEntries(svc, "Secret", source.SecretName, content, source.Items, source.DefaultMode, secretFileMode, source.Optional)

	for _, entry := range selectEntries(entries, mount.SubPath) {
		dir := fileDir("secret-"+source.SecretName, entry.mode, secretFileMode)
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

func (c *converter) warnMissingVolumeSource(svc *types.ServiceConfig, kind, name string, optional *bool) {
	if optional != nil && *optional {
		return
	}
	c.warn(WarningSkip, "skipped %s volume %s of service %s: not part of the rendered manifests", kind, name, svc.Name)
}

func (c *converter) registerFile(dir, key string, content []byte, mode os.FileMode) string {
	mode |= 0o400
	if mode&0o111 != 0 {
		mode |= 0o100
	}
	relative := path.Join(filesDirName, dir, key)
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
