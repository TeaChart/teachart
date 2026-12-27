package convert

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

const linkedDataDir = "..data"

// SymlinksSupported reports whether symbolic links can be created in dir or its nearest existing parent.
func SymlinksSupported(dir string) bool {
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
	probe, err := os.MkdirTemp(dir, ".teachart-*")
	if err != nil {
		// Writing the project will report this error.
		return true
	}
	defer func() { _ = os.RemoveAll(probe) }()
	return os.Symlink("target", filepath.Join(probe, "link")) == nil
}

func isFileDirectory(volume corev1.Volume, mount corev1.VolumeMount) bool {
	return (volume.ConfigMap != nil || volume.Secret != nil) && mount.SubPath == "" && mount.SubPathExpr == ""
}

func topName(file string) string {
	top, _, _ := strings.Cut(path.Clean(file), "/")
	return top
}

func (c *converter) topNames(w *workload, volume corev1.Volume) map[string]bool {
	var items []corev1.KeyToPath
	var content map[string][]byte
	if source := volume.ConfigMap; source != nil {
		cm, _, _ := c.findConfigMap(w, source.Name)
		items, content = source.Items, configMapData(cm)
	} else {
		secret, _, _ := c.findSecret(w, volume.Secret.SecretName)
		items, content = volume.Secret.Items, secretData(secret)
	}
	names := map[string]bool{}
	if len(items) == 0 {
		for key := range content {
			names[key] = true
		}
	}
	for _, item := range items {
		names[topName(item.Path)] = true
	}
	return names
}

func mountsFile(volume corev1.Volume, mount corev1.VolumeMount) bool {
	if volume.ConfigMap != nil || volume.Secret != nil {
		return !isFileDirectory(volume, mount)
	}
	if volume.HostPath == nil || volume.HostPath.Type == nil {
		return false
	}
	switch *volume.HostPath.Type {
	case corev1.HostPathFile, corev1.HostPathFileOrCreate, corev1.HostPathSocket, corev1.HostPathCharDev, corev1.HostPathBlockDev:
		return true
	}
	return false
}

// linkedDirectories maps each directory that can be mounted whole, having no other files mounted inside,
// to the mount points it must contain, because Docker cannot create them in a read-only directory.
func (c *converter) linkedDirectories(w *workload, volumes map[string]corev1.Volume, mounts []corev1.VolumeMount) map[string][]string {
	linked := map[string][]string{}
	if c.opts.NoSymlinks {
		return linked
	}
	mounts = slices.Clone(mounts)
	for i := range mounts {
		mounts[i].MountPath = path.Clean(mounts[i].MountPath)
	}
	// Nested directories come first because their result decides about the outer directory.
	slices.SortStableFunc(mounts, func(a, b corev1.VolumeMount) int { return strings.Compare(b.MountPath, a.MountPath) })
	for _, mount := range mounts {
		if !isFileDirectory(volumes[mount.Name], mount) {
			continue
		}
		prefix := strings.TrimSuffix(mount.MountPath, "/") + "/"
		names := c.topNames(w, volumes[mount.Name])
		var points []string
		whole := true
		for _, nested := range mounts {
			rel, inside := strings.CutPrefix(nested.MountPath, prefix)
			if !inside || rel == "" || slices.ContainsFunc(mounts, func(m corev1.VolumeMount) bool {
				return strings.HasPrefix(m.MountPath, prefix) && strings.HasPrefix(nested.MountPath, m.MountPath+"/")
			}) {
				continue
			}
			volume := volumes[nested.Name]
			_, nestedWhole := linked[nested.MountPath]
			if names[topName(rel)] || mountsFile(volume, nested) || isFileDirectory(volume, nested) && !nestedWhole {
				whole = false
				break
			}
			points = append(points, rel)
		}
		if whole {
			slices.Sort(points)
			linked[mount.MountPath] = points
		}
	}
	return linked
}

// mountDirectory mounts all entries as one directory with the links that kubelet creates:
// each name points into ..data. The links are relative, so the project can be moved.
func (c *converter) mountDirectory(svc *types.ServiceConfig, source fileSource, name string, defaultMode os.FileMode, entries []fileEntry, content map[string][]byte, mount corev1.VolumeMount, points []string) error {
	if len(entries) == 0 {
		return nil
	}
	complete := len(points) == 0 && len(entries) == len(content)
	hash := sha256.New()
	for _, entry := range entries {
		complete = complete && entry.relPath == entry.key && entry.mode == entries[0].mode
		_, _ = fmt.Fprintf(hash, "%q %q %o\n", entry.relPath, entry.key, entry.mode)
	}
	dir := fileDir(name, entries[0].mode, defaultMode)
	if !complete {
		_, _ = fmt.Fprintf(hash, "%q", points)
		dir = fmt.Sprintf("%s-%x", name, hash.Sum(nil)[:4])
	}
	if err := c.claimDirectory(dir, source); err != nil {
		return err
	}
	for _, entry := range entries {
		c.registerFile(path.Join(dir, linkedDataDir), entry.relPath, content[entry.key], entry.mode)
		top := topName(entry.relPath)
		link := path.Join(filesDirName, dir, top)
		c.files[link] = File{Path: link, Content: []byte(linkedDataDir + "/" + top), Mode: os.ModeSymlink}
	}
	for _, point := range points {
		target := path.Join(filesDirName, dir, point)
		c.files[target] = File{Path: target, Mode: os.ModeDir | 0o755}
	}
	svc.Volumes = append(svc.Volumes, types.ServiceVolumeConfig{
		Type:     types.VolumeTypeBind,
		Source:   "./" + path.Join(filesDirName, dir),
		Target:   mount.MountPath,
		ReadOnly: true,
		Bind:     &types.ServiceVolumeBind{CreateHostPath: true},
	})
	return nil
}

func (c *converter) warnSplitDirectory(svc *types.ServiceConfig, mount corev1.VolumeMount) {
	const effect = "programs that expect the symbolic links Kubernetes creates there may not work"
	if !c.opts.NoSymlinks {
		c.warn(WarningNotice, "volume mount %s of service %s is mounted file by file because of another mount inside %s; %s", mount.Name, svc.Name, mount.MountPath, effect)
		return
	}
	if !c.warnedSymlinks {
		c.warnedSymlinks = true
		c.warn(WarningNotice, "ConfigMap and Secret directories are mounted file by file because this host cannot create symbolic links; %s", effect)
	}
}
