// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
)

type podVolumes struct {
	owner     *unit
	claims    map[string]string
	emptyDirs map[string]string
	reserved  map[string]bool
	templates map[string]string
	list      []object
}

func newPodVolumes(u *unit) *podVolumes {
	p := &podVolumes{owner: u, claims: map[string]string{}, emptyDirs: map[string]string{}, reserved: map[string]bool{}, templates: map[string]string{}}
	if s := u.ext.StatefulSet; s != nil {
		for _, claim := range s.VolumeClaimTemplates {
			name := claim["metadata"].(object)["name"].(string)
			p.reserved[name] = true
			if source := s.Volumes[name]; source != "" {
				p.templates[source] = name
				continue
			}
			p.templates[fmt.Sprintf("%s-%s-%d", name, s.Name, s.Ordinal)] = name
			if s.Replicas <= 1 {
				p.templates[name] = name
				p.templates[name+"-"+s.Name] = name
			}
		}
	}
	return p
}

func (p *podVolumes) allocate(base string) string {
	name := dns(base)
	for i := 2; p.reserved[name]; i++ {
		name = dns(fmt.Sprintf("%s-%d", base, i))
	}
	p.reserved[name] = true
	return name
}

func slash(s string) string { return strings.ReplaceAll(s, `\`, "/") }

func inside(dir, file string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, file)
	return err == nil && filepath.IsLocal(rel)
}

func (b *builder) source(name string) string {
	file := filepath.FromSlash(slash(name))
	if !filepath.IsAbs(file) && !strings.HasPrefix(slash(name), "/") {
		file = filepath.Join(b.project.WorkingDir, file)
	}
	return filepath.Clean(file)
}

func (b *builder) claim(p *podVolumes, key, source string, v xkube.Volume) (string, error) {
	if name := p.claims[source]; name != "" {
		return name, nil
	}
	name := cmp.Or(v.ClaimName, dns(key))
	other, ok := b.claims[name]
	named := b.claimNames[name]
	if named == "" && ok && other != source ||
		named != "" && "volume:"+named != source && (!strings.HasPrefix(source, "volume:") || !sameClaim(v, b.volumes[named])) {
		return "", fmt.Errorf("multiple volumes map to PVC %s", name)
	}
	volumeName := p.allocate(name)
	p.claims[source] = volumeName
	if _, ok := b.claims[name]; !ok {
		b.claims[name] = source
		if len(v.AccessModes) == 0 {
			v.AccessModes = []string{"ReadWriteOnce"}
		}
		if v.Size == "" {
			v.Size = "1Gi"
		}
		storageClass := ""
		if v.StorageClassName != nil {
			storageClass = *v.StorageClassName
		}
		b.persistence[key] = object{"size": v.Size, "storageClass": storageClass}
		b.registerResource("v1", "PersistentVolumeClaim", name, p.owner.file())
		b.Files[p.owner.file()] += fmt.Sprintf(`---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: %q
spec:
%s  {{- $volume := index .Values.persistence %q }}
  {{- if or $volume.storageClass %t }}
  storageClassName: {{ $volume.storageClass | quote }}
  {{- end }}
  resources:
    requests:
      storage: {{ $volume.size | quote }}
`, name, indent(2, b.yaml(object{"accessModes": v.AccessModes})), key, v.StorageClassName != nil)
	}
	p.list = append(p.list, object{"name": volumeName, "persistentVolumeClaim": object{"claimName": name}})
	return volumeName, nil
}

const maxFile = 1 << 20

// checkClaimNames maps the claims that manifests refer to by name to their volumes, which may be mounted
// only by services outside the chart.
func (b *builder) checkClaimNames() error {
	b.claimNames = map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(b.volumes)) {
		name := b.volumes[key].ClaimName
		if name == "" {
			continue
		}
		if other := b.claimNames[name]; other != "" {
			if !sameClaim(b.volumes[other], b.volumes[key]) {
				return fmt.Errorf("volumes %s and %s both map to PVC %s, but have different settings; claims from different namespaces cannot have the same name in one chart", other, key, name)
			}
			continue
		}
		b.claimNames[name] = key
	}
	for _, key := range slices.Sorted(maps.Keys(b.project.Services)) {
		ext, err := xkube.DecodeService(key, b.project.Services[key].Extensions)
		if err != nil {
			return err
		}
		s := ext.StatefulSet
		if s == nil {
			continue
		}
		for _, template := range s.VolumeClaimTemplates {
			for ordinal := range max(s.Replicas, s.Ordinal+1) {
				name := fmt.Sprintf("%s-%s-%d", template["metadata"].(object)["name"], s.Name, ordinal)
				if volume := b.claimNames[name]; volume != "" && !b.preservesClaim(name, template["spec"]) {
					return fmt.Errorf("volume %s and StatefulSet %s both map to PVC %s, but have different settings; claims from different namespaces cannot have the same name in one chart", volume, s.Name, name)
				}
			}
		}
	}
	return nil
}

// sameClaim is false for claims that the chart does not contain, whose settings are unknown.
func sameClaim(a, b xkube.Volume) bool {
	a.ClaimName, b.ClaimName = "", ""
	return a.Size != "" && reflect.DeepEqual(a, b)
}

// preservesClaim reports whether the manifests have a claim with this name and an equal spec.
func (b *builder) preservesClaim(name string, spec any) bool {
	var want core.PersistentVolumeClaim
	if !decodeManifest(object{"spec": spec}, &want) {
		return false
	}
	return slices.ContainsFunc(b.top.Manifests, func(m map[string]any) bool {
		var claim core.PersistentVolumeClaim
		return m["kind"] == "PersistentVolumeClaim" && decodeManifest(m, &claim) && claim.Name == name && equality.Semantic.DeepEqual(claim.Spec, want.Spec)
	})
}

func readFile(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if len(data) > maxFile {
		return nil, fmt.Errorf("%s exceeds 1 MiB", name)
	}
	return data, err
}

func fileMode(name string, mode *types.FileMode) int {
	if mode != nil {
		return int(*mode)
	}
	if strings.HasSuffix(name, ".sh") {
		return 0755
	}
	return 0444
}

func (b *builder) nextName(p *podVolumes) string {
	for {
		name := p.allocate(fmt.Sprintf("%s-file-%d", p.owner.name, len(p.list)+1))
		if !b.preserved[name] {
			return name
		}
	}
}

type mountedFile struct {
	data   []byte
	mode   *types.FileMode
	secret bool
}

// fileObject writes a ConfigMap or Secret with the given files and returns the items that restore their paths.
func (b *builder) fileObject(p *podVolumes, name string, files map[string]mountedFile, dir, secret bool) ([]object, error) {
	kind := "ConfigMap"
	if secret {
		kind = "Secret"
	}
	data, binary := object{}, object{}
	obj := object{"apiVersion": "v1", "kind": kind, "metadata": object{"name": name}, "data": data}
	var items []object
	total := 0
	for i, file := range slices.Sorted(maps.Keys(files)) {
		content, mode := files[file].data, files[file].mode
		total += len(content)
		if total > maxFile {
			return nil, fmt.Errorf("%s exceeds 1 MiB at %s", kind, file)
		}
		key := fmt.Sprintf("file-%d", i)
		if secret {
			data[key] = base64.StdEncoding.EncodeToString(content)
		} else if !utf8.Valid(content) {
			binary[key] = base64.StdEncoding.EncodeToString(content)
		} else {
			data[key] = string(content)
		}
		target := file
		if !dir {
			target = key
		}
		items = append(items, object{"key": key, "path": target, "mode": fileMode(file, mode)})
	}
	if len(binary) > 0 {
		obj["binaryData"] = binary
	}
	b.registerResource("v1", kind, name, p.owner.file())
	b.Files[p.owner.file()] += "---\n" + b.yaml(obj)
	return items, nil
}

// files mounts one file by subPath, or a directory as one volume. Files from ConfigMaps and Secrets
// in the same directory need a projected volume, because kubelet cannot mount files into a read-only one.
func (b *builder) files(p *podVolumes, mount object, files map[string]mountedFile, dir bool) error {
	name := b.nextName(p)
	configs, secrets := map[string]mountedFile{}, map[string]mountedFile{}
	modes := map[types.FileMode]bool{}
	for file, content := range files {
		if content.secret {
			secrets[file] = content
		} else {
			configs[file] = content
		}
		if content.mode != nil {
			modes[*content.mode] = true
		}
	}
	volume := object{}
	var sources []object
	if len(configs) > 0 || len(secrets) == 0 {
		items, err := b.fileObject(p, name, configs, dir, false)
		if err != nil {
			return err
		}
		volume["configMap"] = object{"name": name, "items": items}
		sources = append(sources, object{"configMap": volume["configMap"]})
	}
	if len(secrets) > 0 {
		secretName, items := b.tlsSecretItems(secrets, dir)
		if secretName == "" {
			secretName = name
			var err error
			if items, err = b.fileObject(p, name, secrets, dir, true); err != nil {
				return err
			}
		}
		volume["secret"] = object{"secretName": secretName, "items": items}
		sources = append(sources, object{"secret": object{"name": secretName, "items": items}})
	}
	if len(sources) > 1 {
		volume = object{"projected": object{"sources": sources}}
	}
	if len(modes) == 1 {
		for mode := range modes {
			for _, source := range volume {
				source.(object)["defaultMode"] = int(mode)
			}
		}
	}
	if !dir {
		mount["subPath"] = "file-0"
	}
	mount["name"] = name
	mount["readOnly"] = true
	volume["name"] = name
	p.list = append(p.list, volume)
	return nil
}

// readDirectory reads a mounted directory as a container sees it: links are followed, and the
// ..data directory behind them is not listed itself.
func readDirectory(root string) (map[string][]byte, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	var walk func(dir, rel string, active []string) error
	walk = func(dir, rel string, active []string) error {
		active = append(active, dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if rel == "" && strings.HasPrefix(entry.Name(), "..") {
				continue
			}
			name := filepath.Join(dir, entry.Name())
			target, err := filepath.EvalSymlinks(name)
			if err != nil {
				return err
			}
			if !inside(real, target) || inside(target, dir) || slices.Contains(active, target) {
				return fmt.Errorf("%s: symbolic link must point to a file or directory below %s", name, root)
			}
			info, err := os.Stat(target)
			if err != nil {
				return err
			}
			file := path.Join(rel, entry.Name())
			if info.IsDir() {
				if err := walk(target, file, active); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%s: expected a regular file", name)
			}
			if files[file], err = readFile(target); err != nil {
				return err
			}
		}
		return nil
	}
	return files, walk(real, "", nil)
}

func (b *builder) bind(p *podVolumes, mount object, file string) error {
	if inside(b.renderDir, file) {
		info, err := os.Stat(file)
		if err == nil && info.IsDir() {
			files := map[string]mountedFile{}
			err = filepath.WalkDir(file, func(name string, d fs.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return err
				}
				rel, err := filepath.Rel(file, name)
				if err != nil {
					return err
				}
				data, err := readFile(name)
				files[slash(rel)] = mountedFile{data: data}
				return err
			})
			if err != nil {
				return err
			}
			return b.files(p, mount, files, true)
		}
	} else if !inside(b.project.WorkingDir, file) {
		name := b.nextName(p)
		mount["name"] = name
		mount["readOnly"] = true
		p.list = append(p.list, object{"name": name, "hostPath": object{"path": slash(file)}})
		b.warn(convert.WarningNotice, "%s: mounted %s as read-only hostPath", p.owner.key, slash(file))
		return nil
	}
	info, err := os.Stat(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info != nil && !info.IsDir() {
		data, err := readFile(file)
		if err != nil {
			return err
		}
		return b.files(p, mount, map[string]mountedFile{path.Base(mount["mountPath"].(string)): {data: data}}, false)
	}
	if info != nil {
		entries, err := os.ReadDir(file)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			b.warn(convert.WarningNotice, "%s: existing contents of %s will not be copied to the PVC", p.owner.key, slash(file))
		}
	}
	mount["name"], err = b.claim(p, dns(p.owner.name+"-"+filepath.Base(file)), file, xkube.Volume{})
	return err
}

func fileTarget(source, target string, secret bool) string {
	if target == "" {
		target = source
	}
	target = slash(target)
	if path.IsAbs(target) {
		return target
	}
	if secret {
		return path.Join("/run/secrets", target)
	}
	return "/" + target
}

// fileDirectory returns the innermost original ConfigMap or Secret directory that contains target
// and the path of target in it.
func (u *unit) fileDirectory(target string) (dir, file string) {
	for _, candidate := range u.ext.FileDirectories {
		clean := path.Clean(candidate.Path)
		rel, ok := strings.CutPrefix(target, strings.TrimSuffix(clean, "/")+"/")
		if ok && len(clean) > len(dir) {
			dir, file = clean, rel
		}
	}
	return dir, file
}

func (u *unit) listedDirectory(target string) *xkube.FileDirectory {
	i := slices.IndexFunc(u.ext.FileDirectories, func(dir xkube.FileDirectory) bool { return path.Clean(dir.Path) == path.Clean(target) })
	if i < 0 {
		return nil
	}
	return &u.ext.FileDirectories[i]
}

func directoryMode(dir xkube.FileDirectory, file string) *types.FileMode {
	mode := int(core.ConfigMapVolumeSourceDefaultMode)
	if dir.DefaultMode != nil {
		mode = *dir.DefaultMode
	}
	if own, ok := dir.Modes[file]; ok {
		mode = own
	}
	return new(types.FileMode(mode))
}
func (p *podVolumes) emptyDir(source string) string {
	if name := p.emptyDirs[source]; name != "" {
		return name
	}
	base := source
	if base == "" {
		base = fmt.Sprintf("%s-emptydir-%d", p.owner.name, len(p.list)+1)
	}
	name := p.allocate(base)
	p.list = append(p.list, object{"name": name, "emptyDir": object{}})
	if source != "" {
		p.emptyDirs[source] = name
	}
	return name
}

func (b *builder) mounts(p *podVolumes, u *unit) ([]object, error) {
	var mounts []object
	excluded := map[string]bool{}
	for _, target := range u.ext.ExcludeVolumes {
		excluded[slash(target)] = false
	}
	skip := func(target string) bool {
		_, ok := excluded[target]
		if ok {
			excluded[target] = true
		}
		return ok
	}
	directories := map[string]map[string]mountedFile{}
	addFile := func(target string, file mountedFile) error {
		dir, name := u.fileDirectory(target)
		if dir == "" {
			mount := object{"mountPath": target}
			mounts = append(mounts, mount)
			return b.files(p, mount, map[string]mountedFile{target: file}, false)
		}
		if directories[dir] == nil {
			directories[dir] = map[string]mountedFile{}
		}
		directories[dir][name] = file
		return nil
	}
	for _, v := range u.svc.Volumes {
		target := slash(v.Target)
		if skip(target) {
			continue
		}
		if v.Type == "bind" {
			handled, err := b.bindDirectoryFiles(u, target, b.source(v.Source), directories, addFile)
			if err != nil {
				return nil, err
			}
			if handled {
				continue
			}
		}
		mount := object{"mountPath": target, "readOnly": v.ReadOnly}
		switch v.Type {
		case "bind":
			file := b.source(v.Source)
			if strings.HasSuffix(slash(file), "/var/run/docker.sock") {
				b.warn(convert.WarningSkip, "%s: skipped /var/run/docker.sock mount", u.key)
				continue
			}
			if err := b.bind(p, mount, file); err != nil {
				return nil, err
			}
		case "volume", "":
			if v.Volume != nil && v.Volume.Subpath != "" {
				mount["subPath"] = slash(v.Volume.Subpath)
			}
			if v.Source == "" || b.volumes[v.Source].EmptyDir {
				mount["name"] = p.emptyDir(v.Source)
				if v.Source == "" {
					b.warn(convert.WarningNotice, "%s: mapped anonymous volume at %s to emptyDir", u.key, target)
				}
			} else if template := p.templates[v.Source]; template != "" {
				mount["name"] = template
			} else {
				name, err := b.claim(p, v.Source, "volume:"+v.Source, b.volumes[v.Source])
				if err != nil {
					return nil, err
				}
				mount["name"] = name
			}
		default:
			b.warn(convert.WarningSkip, "%s: skipped %s volume at %s", u.key, v.Type, target)
			continue
		}
		mounts = append(mounts, mount)
	}
	addReference := func(ref types.FileReferenceConfig, cfg types.FileObjectConfig, secret bool) error {
		target := fileTarget(ref.Source, ref.Target, secret)
		if skip(target) {
			return nil
		}
		data := []byte(cfg.Content)
		if cfg.File != "" {
			var err error
			data, err = readFile(b.source(cfg.File))
			if err != nil {
				return err
			}
		} else if bool(cfg.External) || cfg.Environment != "" {
			b.warn(convert.WarningSkip, "%s: skipped external or environment file %s", u.key, ref.Source)
			return nil
		}
		file := mountedFile{data: data, mode: ref.Mode, secret: secret}
		if file.mode == nil && u.fromHelm() {
			file.mode = new(types.FileMode(core.ConfigMapVolumeSourceDefaultMode))
		}
		return addFile(target, file)
	}
	for _, ref := range u.svc.Configs {
		if err := addReference(types.FileReferenceConfig(ref), types.FileObjectConfig(b.project.Configs[ref.Source]), false); err != nil {
			return nil, err
		}
	}
	for _, ref := range u.svc.Secrets {
		if err := addReference(types.FileReferenceConfig(ref), types.FileObjectConfig(b.project.Secrets[ref.Source]), true); err != nil {
			return nil, err
		}
	}
	for _, target := range slices.Sorted(maps.Keys(u.ext.Files)) {
		if err := addFile(slash(target), mountedFile{data: []byte(u.ext.Files[target])}); err != nil {
			return nil, err
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(directories)) {
		mount := object{"mountPath": dir}
		if err := b.files(p, mount, directories[dir], true); err != nil {
			return nil, err
		}
		mounts = append(mounts, mount)
	}
	for _, target := range slices.Sorted(maps.Keys(excluded)) {
		if !excluded[target] {
			b.warn(convert.WarningNotice, "%s: excludeVolumes path %s does not match a mount", u.key, target)
		}
	}
	return mounts, nil
}

// bindDirectoryFiles collects bind mounts that belong to an original ConfigMap or Secret directory:
// the directory itself or files added below it. It reports whether the mount needs no volume of its own.
func (b *builder) bindDirectoryFiles(u *unit, target, source string, directories map[string]map[string]mountedFile, addFile func(string, mountedFile) error) (bool, error) {
	local := inside(b.project.WorkingDir, source) || inside(b.renderDir, source)
	if listed := u.listedDirectory(target); listed != nil && local {
		contents, err := readDirectory(source)
		if err != nil {
			return false, fmt.Errorf("services.%s: read %s mounted at %s: %w", u.key, slash(source), target, err)
		}
		files := map[string]mountedFile{}
		for name, data := range contents {
			files[name] = mountedFile{data: data, mode: directoryMode(*listed, name), secret: listed.Secret}
		}
		// Files mounted over the directory replace its own files.
		maps.Copy(files, directories[path.Clean(target)])
		directories[path.Clean(target)] = files
		return true, nil
	}
	dir, _ := u.fileDirectory(target)
	info, err := os.Stat(source)
	if dir == "" || err != nil || info.IsDir() {
		return false, nil
	}
	if !local {
		b.warn(convert.WarningSkip, "%s: skipped bind mount %s, Kubernetes cannot mount a host file inside the ConfigMap or Secret directory %s", u.key, target, dir)
		return true, nil
	}
	data, err := readFile(source)
	if err != nil {
		return false, err
	}
	return true, addFile(target, mountedFile{data: data})
}
