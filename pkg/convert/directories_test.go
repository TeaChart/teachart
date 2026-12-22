package convert

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const directorySources = `apiVersion: v1
kind: ConfigMap
metadata: {name: conf}
data: {app.conf: "x=1", run.sh: "true"}
---
apiVersion: v1
kind: Secret
metadata: {name: keys}
stringData: {token: t0p}
`

func convertDirectories(t *testing.T, opts Options, mounts, volumes string) *Result {
	t.Helper()
	opts.ProjectName = "demo"
	return convertWith(t, joinDocs(directorySources, deployment("web", "containers: [{name: web, image: nginx, volumeMounts: ["+mounts+"]}]\nvolumes: ["+volumes+"]")), opts)
}

func filesByPath(r *Result) map[string]File {
	files := map[string]File{}
	for _, file := range r.Files {
		files[file.Path] = file
	}
	return files
}

func TestDirectoriesUseLinksLikeKubelet(t *testing.T) {
	r := convertDirectories(t, Options{},
		"{name: conf, mountPath: /etc/app/}, {name: keys, mountPath: /keys}, {name: conf, mountPath: /single, subPath: app.conf}",
		"{name: conf, configMap: {name: conf}}, {name: keys, secret: {secretName: keys}}")
	assert.Equal(t, map[string]File{
		"files/configmap-conf/..data/app.conf": {"files/configmap-conf/..data/app.conf", []byte("x=1"), 0o644},
		"files/configmap-conf/..data/run.sh":   {"files/configmap-conf/..data/run.sh", []byte("true"), 0o644},
		"files/configmap-conf/app.conf":        {"files/configmap-conf/app.conf", []byte("..data/app.conf"), os.ModeSymlink},
		"files/configmap-conf/run.sh":          {"files/configmap-conf/run.sh", []byte("..data/run.sh"), os.ModeSymlink},
		"files/secret-keys/..data/token":       {"files/secret-keys/..data/token", []byte("t0p"), 0o600},
		"files/secret-keys/token":              {"files/secret-keys/token", []byte("..data/token"), os.ModeSymlink},
	}, filesByPath(r))
	web := r.Project.Services["web"]
	require.Len(t, web.Volumes, 2)
	require.Len(t, web.Configs, 1)
	assert.Equal(t, "/single", web.Configs[0].Target)
	assert.Equal(t, "./files/configmap-conf/app.conf", r.Project.Configs["configmap-conf-app.conf"].File)
	assert.Empty(t, web.Secrets)
	assert.Empty(t, r.Warnings)
}

func TestDirectoriesWithItems(t *testing.T) {
	r := convertDirectories(t, Options{},
		"{name: all, mountPath: /all}, {name: some, mountPath: /some}",
		"{name: all, configMap: {name: conf}}, {name: some, configMap: {name: conf, items: [{key: run.sh, path: bin/tools/run.sh, mode: 0555}, {key: app.conf, path: app.conf}]}}")
	files := filesByPath(r)
	web := r.Project.Services["web"]
	require.Len(t, web.Volumes, 2)
	some := strings.TrimPrefix(web.Volumes[1].Source, "./")
	require.NotEqual(t, web.Volumes[0].Source, web.Volumes[1].Source)
	assert.Equal(t, os.FileMode(0o555), files[some+"/..data/bin/tools/run.sh"].Mode)
	assert.Equal(t, "..data/bin", string(files[some+"/bin"].Content))
	assert.Equal(t, "..data/app.conf", string(files[some+"/app.conf"].Content))
	assert.NotContains(t, files, some+"/run.sh")
	assert.Len(t, files, 8)
}

func TestOverlappingDirectories(t *testing.T) {
	const volumes = "{name: conf, configMap: {name: conf}}, {name: keys, secret: {secretName: keys}}, {name: work, emptyDir: {}}, {name: nested, configMap: {name: conf, items: [{key: app.conf, path: sub/app.conf}]}}, {name: sock, hostPath: {path: /run/x.sock, type: Socket}}"
	for name, tc := range map[string]struct {
		mounts string
		points []string
		binds  int
		files  []string
	}{
		"directories":         {"{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /etc/app/keys}, {name: work, mountPath: /etc/app/keys/deep/work}, {name: work, mountPath: /etc/app/a/b}", []string{"a/b", "keys", "deep/work"}, 2, nil},
		"file inside":         {"{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /etc/app/token, subPath: token}", nil, 0, []string{"/etc/app/app.conf", "/etc/app/run.sh", "/etc/app/token"}},
		"file in inner":       {"{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /etc/app/keys}, {name: conf, mountPath: /etc/app/keys/app.conf, subPath: app.conf}", nil, 0, []string{"/etc/app/app.conf", "/etc/app/keys/app.conf", "/etc/app/keys/token", "/etc/app/run.sh"}},
		"inside a linked key": {"{name: nested, mountPath: /etc/app}, {name: keys, mountPath: /etc/app/sub/keys}", nil, 1, []string{"/etc/app/sub/app.conf"}},
		"host socket":         {"{name: conf, mountPath: /etc/app}, {name: sock, mountPath: /etc/app/x.sock}", nil, 1, []string{"/etc/app/app.conf", "/etc/app/run.sh"}},
		"similar name":        {"{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /etc/app-keys/token, subPath: token}", nil, 1, []string{"/etc/app-keys/token"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertDirectories(t, Options{}, tc.mounts, volumes)
			var points, files []string
			for _, file := range r.Files {
				if file.Mode.IsDir() {
					points = append(points, strings.SplitN(file.Path, "/", 3)[2])
				}
			}
			binds := 0
			web := r.Project.Services["web"]
			for _, mount := range web.Volumes {
				if mount.Type == "bind" {
					binds++
				}
			}
			for _, config := range web.Configs {
				files = append(files, config.Target)
			}
			for _, secret := range web.Secrets {
				files = append(files, secret.Target)
			}
			assert.ElementsMatch(t, tc.points, points)
			assert.Equal(t, tc.binds, binds)
			assert.ElementsMatch(t, tc.files, files)
			split := len(files) > 0 && name != "similar name"
			assert.Equal(t, split, strings.Contains(strings.Join(warningStrings(r.Warnings), "\n"), "file by file because of another mount inside /etc/app"))
		})
	}
}

func TestDirectoriesWithoutSymlinks(t *testing.T) {
	r := convertDirectories(t, Options{NoSymlinks: true},
		"{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /keys}",
		"{name: conf, configMap: {name: conf}}, {name: keys, secret: {secretName: keys}}")
	web := r.Project.Services["web"]
	assert.Len(t, web.Configs, 2)
	assert.Len(t, web.Secrets, 1)
	assert.Empty(t, web.Volumes)
	assert.Equal(t, 1, countWarnings(r, WarningNotice, "ConfigMap and Secret directories are mounted file by file because this host cannot create symbolic links; programs that expect the symbolic links Kubernetes creates there may not work"))
	assert.Len(t, r.Warnings, 1)
	assert.Empty(t, r.Skipped())
	require.NoError(t, r.Write(t.TempDir()))

	r = convertDirectories(t, Options{NoSymlinks: true}, "{name: conf, mountPath: /x, subPath: app.conf}", "{name: conf, configMap: {name: conf}}")
	assert.Empty(t, r.Warnings)
}

func TestWriteLinkedDirectories(t *testing.T) {
	if !SymlinksSupported(t.TempDir()) {
		t.Skip("this host cannot create symbolic links")
	}
	r := convertDirectories(t, Options{},
		"{name: conf, mountPath: /etc/app}, {name: keys, mountPath: /etc/app/keys}",
		"{name: conf, configMap: {name: conf}}, {name: keys, secret: {secretName: keys}}")
	root := t.TempDir()
	dir := filepath.Join(root, "out")
	require.NoError(t, r.Write(dir))
	require.NoError(t, r.Write(dir), "an existing project can be written again")
	require.NoError(t, os.Rename(dir, filepath.Join(root, "moved")))
	dir = filepath.Join(root, "moved")
	if runtime.GOOS != "windows" {
		require.NoError(t, exec.Command("cp", "-r", dir, filepath.Join(root, "copy")).Run())
		require.NoError(t, os.RemoveAll(dir))
		dir = filepath.Join(root, "copy")
	}
	conf := filepath.Join(dir, strings.TrimPrefix(r.Project.Services["web"].Volumes[0].Source, "./"))
	link, err := os.Readlink(filepath.Join(conf, "app.conf"))
	require.NoError(t, err)
	assert.Equal(t, filepath.FromSlash("..data/app.conf"), link)
	data, err := os.ReadFile(filepath.Join(conf, "app.conf"))
	require.NoError(t, err)
	assert.Equal(t, "x=1", string(data))
	assert.DirExists(t, filepath.Join(conf, "keys"))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "files", "secret-keys", "token"))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode())
	}
}

func TestConvertRejectsUnsafeFileNames(t *testing.T) {
	pod := func(volume string) string {
		return deployment("web", "containers: [{name: web, image: nginx, volumeMounts: [{name: v, mountPath: /etc/app}]}]\nvolumes: [{name: v, "+volume+"}]")
	}
	source := func(kind, name, data string) string {
		return "apiVersion: v1\nkind: " + kind + "\nmetadata: {name: " + name + "}\n" + data + "\n"
	}
	tests := map[string]string{}
	for item, reason := range map[string]string{
		"/etc/passwd":   "must be a relative path",
		"../x":          `must not contain ".."`,
		"a/../../../x":  `must not contain ".."`,
		"a/..":          `must not contain ".."`,
		`a\..\..\x`:     `must not contain ".."`,
		"..data/x":      `must not start with ".."`,
		"./..data/x":    `must not start with ".."`,
		"..2026/secret": `must not start with ".."`,
		"''":            "must name a file",
		".":             "must name a file",
	} {
		tests[joinDocs(directorySources, pod("configMap: {name: conf, items: [{key: app.conf, path: "+item+"}]}"))] = reason
		tests[joinDocs(directorySources, pod("secret: {secretName: keys, items: [{key: token, path: "+item+"}]}"))] = reason
	}
	const reason = "cannot be used as a file name"
	for _, name := range []string{"../../compose.yaml", "..data", `..\x`, "a/b", "/x"} {
		tests[joinDocs(source("ConfigMap", "conf", "data: {'"+name+"': x}"), pod("configMap: {name: conf}"))] = reason
		tests[joinDocs(source("ConfigMap", "conf", "binaryData: {'"+name+"': eA==}"), pod("configMap: {name: conf}"))] = reason
		tests[joinDocs(source("Secret", "keys", "stringData: {'"+name+"': x}"), pod("secret: {secretName: keys}"))] = reason
		tests[joinDocs(source("ConfigMap", "'"+name+"'", "data: {k: x}"), pod("configMap: {name: '"+name+"'}"))] = reason
		tests[joinDocs(source("Secret", "'"+name+"'", "stringData: {k: x}"), pod("secret: {secretName: '"+name+"'}"))] = reason
	}
	for manifest, reason := range tests {
		for _, noSymlinks := range []bool{false, true} {
			_, err := Convert([]Input{{Name: "test.yaml", Content: manifest}}, Options{ProjectName: "demo", NoSymlinks: noSymlinks})
			require.ErrorContains(t, err, reason, manifest)
		}
	}

	r := convertDirectories(t, Options{}, "{name: v, mountPath: /v}", "{name: v, configMap: {name: conf, items: [{key: app.conf, path: a..b/..c/x}]}}")
	assert.True(t, strings.HasSuffix(r.Files[0].Path, "/..data/a..b/..c/x"))
}
