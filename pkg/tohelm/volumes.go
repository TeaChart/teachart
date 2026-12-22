// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	core "k8s.io/api/core/v1"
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
	name := dns(key)
	if other, ok := b.claims[name]; ok && other != source {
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

func (p *podVolumes) nextName() string {
	return p.allocate(fmt.Sprintf("%s-file-%d", p.owner.name, len(p.list)+1))
}

type mountedFile struct {
	data []byte
	mode *types.FileMode
}

func (b *builder) files(p *podVolumes, mount object, files map[string]mountedFile, dir, secret bool) error {
	name := p.nextName()
	kind, field, ref := "ConfigMap", "configMap", "name"
	if secret {
		kind, field, ref = "Secret", "secret", "secretName"
	}
	data, binary := object{}, object{}
	obj := object{"apiVersion": "v1", "kind": kind, "metadata": object{"name": name}, "data": data}
	var items []object
	modes := map[types.FileMode]bool{}
	total := 0
	for i, file := range slices.Sorted(maps.Keys(files)) {
		content, mode := files[file].data, files[file].mode
		total += len(content)
		if total > maxFile {
			return fmt.Errorf("%s exceeds 1 MiB at %s", kind, file)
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
			mount["subPath"] = key
		}
		if mode != nil {
			modes[*mode] = true
		}
		items = append(items, object{"key": key, "path": target, "mode": fileMode(file, mode)})
	}
	if len(binary) > 0 {
		obj["binaryData"] = binary
	}
	b.registerResource("v1", kind, name, p.owner.file())
	b.Files[p.owner.file()] += "---\n" + b.yaml(obj)
	mount["name"] = name
	mount["readOnly"] = true
	projection := object{ref: name, "items": items}
	if len(modes) == 1 {
		for mode := range modes {
			projection["defaultMode"] = int(mode)
		}
	}
	p.list = append(p.list, object{"name": name, field: projection})
	return nil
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
			return b.files(p, mount, files, true, false)
		}
	} else if !inside(b.project.WorkingDir, file) {
		name := p.nextName()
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
		return b.files(p, mount, map[string]mountedFile{path.Base(mount["mountPath"].(string)): {data: data}}, false, false)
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

// fileDirectory returns the innermost original ConfigMap or Secret directory that contains target.
func (u *unit) fileDirectory(target string) string {
	best := ""
	for _, dir := range u.ext.FileDirectories {
		dir = path.Clean(dir)
		if len(dir) > len(best) && strings.HasPrefix(target, strings.TrimSuffix(dir, "/")+"/") {
			best = dir
		}
	}
	return best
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
	for _, v := range u.svc.Volumes {
		target := slash(v.Target)
		if skip(target) {
			continue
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
	type directory struct {
		files  map[string]mountedFile
		secret bool
	}
	directories := map[string]directory{}
	addFile := func(ref types.FileReferenceConfig, cfg types.FileObjectConfig, secret bool) error {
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
		file := mountedFile{data: data, mode: ref.Mode}
		if file.mode == nil && u.fromHelm() {
			file.mode = new(types.FileMode(core.ConfigMapVolumeSourceDefaultMode))
		}
		if dir := u.fileDirectory(target); dir != "" {
			group, ok := directories[dir]
			if !ok {
				group = directory{files: map[string]mountedFile{}, secret: secret}
				directories[dir] = group
			}
			if group.secret == secret {
				group.files[strings.TrimPrefix(target[len(dir):], "/")] = file
				return nil
			}
		}
		mount := object{"mountPath": target}
		if err := b.files(p, mount, map[string]mountedFile{target: file}, false, secret); err != nil {
			return err
		}
		mounts = append(mounts, mount)
		return nil
	}
	for _, ref := range u.svc.Configs {
		if err := addFile(types.FileReferenceConfig(ref), types.FileObjectConfig(b.project.Configs[ref.Source]), false); err != nil {
			return nil, err
		}
	}
	for _, ref := range u.svc.Secrets {
		if err := addFile(types.FileReferenceConfig(ref), types.FileObjectConfig(b.project.Secrets[ref.Source]), true); err != nil {
			return nil, err
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(directories)) {
		mount := object{"mountPath": dir}
		if err := b.files(p, mount, directories[dir].files, true, directories[dir].secret); err != nil {
			return nil, err
		}
		mounts = append(mounts, mount)
	}
	for _, target := range slices.Sorted(maps.Keys(u.ext.Files)) {
		mount := object{"mountPath": slash(target)}
		if err := b.files(p, mount, map[string]mountedFile{target: {data: []byte(u.ext.Files[target])}}, false, false); err != nil {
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
