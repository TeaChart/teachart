package convert

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tree maps each path below dir to its content, "-> target" for links and "/" for directories.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == dir {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		value := "/"
		switch {
		case entry.Type() == os.ModeSymlink:
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}
			value = "-> " + filepath.ToSlash(target)
		case !entry.IsDir():
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			value = string(data)
		}
		found[filepath.ToSlash(rel)] = value
		return nil
	}))
	return found
}

func statOpen(t *testing.T, name string) os.FileInfo {
	t.Helper()
	file, err := os.Open(name)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	require.NoError(t, err)
	return info
}

func requireSymlinks(t *testing.T) {
	t.Helper()
	if !SymlinksSupported(t.TempDir()) {
		t.Skip("this host cannot create symbolic links")
	}
}

func syncFiles(dir string, files []File, keep ...string) error {
	if err := WriteFiles(dir, files); err != nil {
		return err
	}
	return PruneFiles(dir, files, keep...)
}

func TestWriteFilesKeepsStaleFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, WriteFiles(dir, []File{{"old/a", []byte("a"), 0o644}, {"d/b", []byte("b"), 0o644}}))
	files := []File{{"new/a", []byte("a"), 0o644}, {"d/c", []byte("c"), 0o644}}
	require.NoError(t, WriteFiles(dir, files))
	assert.Equal(t, map[string]string{"old": "/", "old/a": "a", "new": "/", "new/a": "a", "d": "/", "d/b": "b", "d/c": "c"}, tree(t, dir))
	require.NoError(t, PruneFiles(dir, files))
	assert.Equal(t, map[string]string{"new": "/", "new/a": "a", "d": "/", "d/c": "c"}, tree(t, dir))
}

func TestWriteFilesRemovesDroppedKeys(t *testing.T) {
	requireSymlinks(t)
	keys := func(dir string, names ...string) []File {
		var files []File
		for _, name := range names {
			files = append(files, File{dir + "/..data/" + name, []byte(name), 0o644}, File{dir + "/" + name, []byte("..data/" + name), os.ModeSymlink})
		}
		return files
	}
	dir := t.TempDir()
	require.NoError(t, WriteFiles(dir, append(append(keys("files/kept", "a", "b"), keys("files/renamed", "a")...), File{"files/single/a", []byte("a"), 0o644})))
	require.NoError(t, WriteFiles(dir, keys("files/kept", "a")))
	assert.Equal(t, map[string]string{
		"files": "/", "files/kept": "/", "files/kept/..data": "/", "files/kept/..data/a": "a", "files/kept/a": "-> ..data/a",
		"files/renamed": "/", "files/renamed/..data": "/", "files/renamed/..data/a": "a", "files/renamed/a": "-> ..data/a",
		"files/single": "/", "files/single/a": "a",
	}, tree(t, dir))
}

func TestWriteFilesUpdatesInPlace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	require.NoError(t, syncFiles(dir, []File{
		{"d/changed", []byte("old"), 0o400},
		{"d/same", []byte("same"), 0o600},
		{"d/mode", []byte("mode"), 0o600},
		{"d/stale", []byte("x"), 0o400},
		{"d/gone/deep", []byte("x"), 0o644},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "record"), []byte("1"), 0o600))
	mounted, err := os.Open(filepath.Join(dir, "d"))
	require.NoError(t, err)
	defer func() { _ = mounted.Close() }()
	changed, same := statOpen(t, filepath.Join(dir, "d", "changed")), statOpen(t, filepath.Join(dir, "d", "same"))

	require.NoError(t, syncFiles(dir, []File{
		{"d/changed", []byte("new"), 0o400},
		{"d/same", []byte("same"), 0o600},
		{"d/mode", []byte("mode"), 0o444},
		{"d/added", []byte("added"), 0o644},
	}, "record"))

	assert.Equal(t, map[string]string{
		"record": "1", "d": "/", "d/changed": "new", "d/same": "same", "d/mode": "mode", "d/added": "added",
	}, tree(t, dir))
	entries, err := mounted.ReadDir(-1)
	require.NoError(t, err)
	assert.Len(t, entries, 4, "a container that mounted the directory sees the new files")
	assert.True(t, os.SameFile(same, statOpen(t, filepath.Join(dir, "d", "same"))))
	assert.False(t, os.SameFile(changed, statOpen(t, filepath.Join(dir, "d", "changed"))), "a changed file is replaced, not rewritten")
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o400), statOpen(t, filepath.Join(dir, "d", "changed")).Mode())
		assert.Equal(t, os.FileMode(0o444), statOpen(t, filepath.Join(dir, "d", "mode")).Mode())
	}
}

func TestWriteFilesChangesTypes(t *testing.T) {
	layouts := map[string][]File{
		"file":      {{"d/data", []byte("data"), 0o644}, {"d/x", []byte("file"), 0o644}},
		"directory": {{"d/data", []byte("data"), 0o644}, {"d/x/y/z", []byte("deep"), 0o644}},
		"empty":     {{"d/data", []byte("data"), 0o644}, {"d/x", nil, os.ModeDir | 0o755}},
		"link":      {{"d/data", []byte("data"), 0o644}, {"d/x", []byte("data"), os.ModeSymlink}},
		"other":     {{"d/data", []byte("data"), 0o644}, {"d/more", nil, 0o644}, {"d/x", []byte("more"), os.ModeSymlink}},
	}
	want := map[string]map[string]string{
		"file":      {"d": "/", "d/data": "data", "d/x": "file"},
		"directory": {"d": "/", "d/data": "data", "d/x": "/", "d/x/y": "/", "d/x/y/z": "deep"},
		"empty":     {"d": "/", "d/data": "data", "d/x": "/"},
		"link":      {"d": "/", "d/data": "data", "d/x": "-> data"},
		"other":     {"d": "/", "d/data": "data", "d/more": "", "d/x": "-> more"},
	}
	for from := range layouts {
		for to := range layouts {
			t.Run(from+" to "+to, func(t *testing.T) {
				for _, name := range []string{from, to} {
					if name == "link" || name == "other" {
						requireSymlinks(t)
					}
				}
				dir := t.TempDir()
				require.NoError(t, syncFiles(dir, layouts[from]))
				before := statOpen(t, filepath.Join(dir, "d"))
				require.NoError(t, syncFiles(dir, layouts[to]))
				assert.Equal(t, want[to], tree(t, dir))
				assert.True(t, os.SameFile(before, statOpen(t, filepath.Join(dir, "d"))))
			})
		}
	}
}

func TestWriteChangesMountLayout(t *testing.T) {
	requireSymlinks(t)
	mounts, volumes := "{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /keys}",
		"{name: conf, configMap: {name: conf}}, {name: keys, secret: {secretName: keys}}"
	split := convertDirectories(t, Options{NoSymlinks: true}, mounts, volumes)
	linked := convertDirectories(t, Options{}, mounts, volumes)
	dir := t.TempDir()
	for _, r := range []*Result{split, linked, split} {
		require.NoError(t, r.Write(dir))
		require.NoError(t, r.Prune(dir))
		clean := t.TempDir()
		require.NoError(t, r.Write(clean))
		assert.Equal(t, tree(t, clean), tree(t, dir))
	}
}

func TestWriteFilesDoesNotFollowLinks(t *testing.T) {
	requireSymlinks(t)
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "a"), []byte("private"), 0o600))
	for name, links := range map[string]map[string]string{
		"directory": {"d": outside},
		"file":      {"d/a": filepath.Join(outside, "a")},
		"stale":     {"old": outside, "d/old": outside},
		"inside":    {"d": "other", "other/a": filepath.Join(outside, "a")},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for link, target := range links {
				link = filepath.Join(dir, link)
				require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
				require.NoError(t, os.Symlink(target, link))
			}
			require.NoError(t, syncFiles(dir, []File{{"d/a", []byte("new"), 0o644}}))
			assert.Equal(t, map[string]string{"d": "/", "d/a": "new"}, tree(t, dir))
			assert.Equal(t, map[string]string{"a": "private"}, tree(t, outside))
		})
	}
	link := filepath.Join(t.TempDir(), "out")
	require.NoError(t, os.Symlink(outside, link))
	require.ErrorContains(t, syncFiles(link, nil), "expected a directory")
	assert.Equal(t, map[string]string{"a": "private"}, tree(t, outside))
}

func TestWriteFilesRefusesOutsidePaths(t *testing.T) {
	const link = os.ModeSymlink
	for _, files := range [][]File{
		{{"../x", nil, 0o644}},
		{{"/x", nil, 0o644}},
		{{"a/../../x", nil, 0o644}},
		{{"a/../x", nil, 0o644}},
		{{"", nil, 0o644}},
		{{".", nil, os.ModeDir | 0o755}},
		{{"..", nil, os.ModeDir | 0o755}},
		{{"a/l", []byte("../../x"), link}},
		{{"a/l", []byte("/x"), link}},
		{{"a/l", []byte("b/../../x"), link}},
		{{"a/l", nil, link}},
		{{"a", nil, 0o644}, {"a/b", nil, 0o644}},
		{{"a", []byte("b"), link}, {"a/b", nil, 0o644}},
	} {
		parent := t.TempDir()
		require.ErrorContains(t, syncFiles(filepath.Join(parent, "out"), files), "refusing to write", "%v", files)
		assert.Empty(t, tree(t, parent))
	}
	r := convertDirectories(t, Options{}, "", "")
	r.Files = []File{{"../x", nil, 0o644}}
	require.ErrorContains(t, r.Write(t.TempDir()), "refusing to write")
}

func TestWriteFilesRenamesCase(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syncFiles(dir, []File{{"Dir/File", []byte("x"), 0o644}}))
	require.NoError(t, syncFiles(dir, []File{{"dir/file", []byte("x"), 0o644}}))
	data, err := os.ReadFile(filepath.Join(dir, "dir", "file"))
	require.NoError(t, err)
	assert.Equal(t, "x", string(data))
	assert.Len(t, tree(t, dir), 2)
}
