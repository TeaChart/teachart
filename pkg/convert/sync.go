package convert

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// WriteFiles writes files into dir in place, so running containers keep the directories they mounted.
// Stale entries of the mounted directories in files are removed, as Kubernetes does for dropped keys.
// Everything else stays in dir until PruneFiles is called.
func WriteFiles(dir string, files []File) error {
	want, err := outputLayout(files)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	root, err := openOutput(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	for _, name := range sortedKeys(want) {
		if want[name].IsDir() {
			if err := syncDirectory(root, name, want[name].Perm()); err != nil {
				return err
			}
		}
	}
	// Links come after the files they point to.
	for _, links := range []bool{false, true} {
		for _, file := range files {
			if file.Mode.IsDir() || (file.Mode.Type() == os.ModeSymlink) != links {
				continue
			}
			if err := file.sync(root); err != nil {
				return err
			}
		}
	}
	for _, mounted := range mountedDirectories(files) {
		if err := removeStale(root, mounted, want, nil); err != nil {
			return err
		}
	}
	return nil
}

// mountedDirectories returns the directories that containers mount whole, which are those with links.
func mountedDirectories(files []File) []string {
	var dirs []string
	for _, file := range files {
		if dir := path.Dir(file.Path); dir != "." && file.Mode.Type() == os.ModeSymlink {
			dirs = append(dirs, dir)
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// PruneFiles removes everything from dir except files and the top-level names in keep.
func PruneFiles(dir string, files []File, keep ...string) error {
	want, err := outputLayout(files)
	if err != nil {
		return err
	}
	root, err := openOutput(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return removeStale(root, ".", want, keep)
}

func openOutput(dir string) (*os.Root, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("refusing to change %s: expected a directory", dir)
	}
	return os.OpenRoot(dir)
}

// outputLayout returns the mode of every path to keep. Directories without permission bits are only
// parents; the others must be accessible to container users despite a restrictive umask.
func outputLayout(files []File) (map[string]os.FileMode, error) {
	want := map[string]os.FileMode{}
	for _, file := range files {
		if err := file.checkLocal(); err != nil {
			return nil, err
		}
		want[file.Path] = file.Mode
	}
	for _, file := range files {
		for dir := path.Dir(file.Path); dir != "."; dir = path.Dir(dir) {
			mode, exists := want[dir]
			if exists && !mode.IsDir() {
				return nil, fmt.Errorf("refusing to write %q: %q is a file", file.Path, dir)
			}
			want[dir] = mode | os.ModeDir
		}
	}
	mounted := mountedDirectories(files)
	for name, mode := range want {
		if mode.IsDir() && slices.ContainsFunc(mounted, func(dir string) bool { return strings.HasPrefix(name+"/", dir+"/") }) {
			want[name] = os.ModeDir | 0o755
		}
	}
	return want, nil
}

func isLocalPath(name string) bool {
	return name != "." && name == path.Clean(name) && filepath.IsLocal(filepath.FromSlash(name))
}

func (f File) checkLocal() error {
	if !isLocalPath(f.Path) {
		return fmt.Errorf("refusing to write %q: the path is not inside the output directory", f.Path)
	}
	if f.Mode.Type() != os.ModeSymlink {
		return nil
	}
	target := string(f.Content)
	if target == "" || os.IsPathSeparator(target[0]) || filepath.VolumeName(target) != "" ||
		target != path.Clean(target) || !filepath.IsLocal(filepath.Join(filepath.FromSlash(path.Dir(f.Path)), filepath.FromSlash(target))) {
		return fmt.Errorf("refusing to write link %q: the target %q is not inside the output directory", f.Path, target)
	}
	return nil
}

func syncDirectory(root *os.Root, name string, perm os.FileMode) error {
	info, err := root.Lstat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err != nil || !info.IsDir() {
		if err == nil {
			if err := moveAside(root, name); err != nil {
				return err
			}
		}
		if err := root.Mkdir(name, 0o755); err != nil {
			return err
		}
		if info, err = root.Lstat(name); err != nil {
			return err
		}
	}
	if perm == 0 || info.Mode().Perm() == perm {
		return nil
	}
	return root.Chmod(name, perm)
}

func (f File) sync(root *os.Root) error {
	info, err := root.Lstat(f.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	exists := err == nil
	if exists && f.unchanged(root, info) {
		return nil
	}
	temp := tempName(f.Path)
	defer func() { _ = root.Remove(temp) }()
	if f.Mode.Type() == os.ModeSymlink {
		err = root.Symlink(filepath.FromSlash(string(f.Content)), temp)
	} else {
		err = writeNew(root, temp, f.Content, f.Mode)
	}
	if err != nil {
		return err
	}
	if exists && info.IsDir() {
		if err := moveAside(root, f.Path); err != nil {
			return err
		}
	}
	if runtime.GOOS == "windows" && exists && info.Mode().IsRegular() {
		// Windows does not replace read-only files.
		if err := root.Chmod(f.Path, 0o600); err != nil {
			return err
		}
	}
	return root.Rename(temp, f.Path)
}

func (f File) unchanged(root *os.Root, info os.FileInfo) bool {
	if info.Mode().Type() != f.Mode.Type() {
		return false
	}
	if f.Mode.Type() == os.ModeSymlink {
		target, err := root.Readlink(f.Path)
		return err == nil && target == filepath.FromSlash(string(f.Content))
	}
	perm := os.FileMode(0o777)
	if runtime.GOOS == "windows" {
		perm = 0o200
	}
	if info.Mode()&perm != f.Mode&perm || info.Size() != int64(len(f.Content)) {
		return false
	}
	content, err := root.ReadFile(f.Path)
	return err == nil && bytes.Equal(content, f.Content)
}

func writeNew(root *os.Root, name string, content []byte, mode os.FileMode) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Chmod(mode), file.Close())
}

func tempName(name string) string {
	return path.Join(path.Dir(name), ".teachart-"+rand.Text())
}

// moveAside frees a path that changes its type. PruneFiles deletes the old entry.
func moveAside(root *os.Root, name string) error {
	return root.Rename(name, tempName(name))
}

func removeStale(root *os.Root, dir string, want map[string]os.FileMode, keep []string) error {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if dir == "." && slices.Contains(keep, entry.Name()) {
			continue
		}
		name := path.Join(dir, entry.Name())
		if _, wanted := want[name]; !wanted {
			name = wantedAlias(root, name, want)
		}
		switch mode, wanted := want[name]; {
		case !wanted:
			err = root.RemoveAll(name)
		case mode.IsDir():
			err = removeStale(root, name, want, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// wantedAlias finds the wanted name of an entry that differs only in case on a case-insensitive file system.
func wantedAlias(root *os.Root, name string, want map[string]os.FileMode) string {
	for alias := range want {
		if !strings.EqualFold(alias, name) {
			continue
		}
		a, errA := root.Lstat(name)
		b, errB := root.Lstat(alias)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return alias
		}
	}
	return name
}
