package cmd

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"golang.org/x/sys/windows"
)

func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	require.NoError(t, err, string(out))
}

func volumeGUIDPath(t *testing.T, name string) string {
	t.Helper()
	root := filepath.VolumeName(name) + `\`
	path, err := windows.UTF16PtrFromString(root)
	require.NoError(t, err)
	var volume [windows.MAX_PATH]uint16
	require.NoError(t, windows.GetVolumeNameForVolumeMountPoint(path, &volume[0], uint32(len(volume))))
	rel, err := filepath.Rel(root, name)
	require.NoError(t, err)
	require.NotEqual(t, ".", rel, "tests must not use a volume root")
	return windows.UTF16ToString(volume[:]) + rel
}

func TestConvertForceComparesDirectoryIdentity(t *testing.T) {
	root := t.TempDir()
	victim, unrelated := filepath.Join(root, "victim"), filepath.Join(root, "unrelated")
	chart, userFile := filepath.Join(victim, "chart"), filepath.Join(victim, "notes.txt")
	require.NoError(t, os.MkdirAll(filepath.Join(chart, "templates"), 0o755))
	require.NoError(t, os.Mkdir(unrelated, 0o755))
	for name, content := range map[string]string{
		filepath.Join(chart, "Chart.yaml"):            "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		filepath.Join(chart, "templates", "pod.yaml"): "apiVersion: v1\nkind: Pod\nmetadata: {name: web}\nspec: {containers: [{name: web, image: nginx}]}\n",
		userFile:                          "mine",
		filepath.Join(unrelated, "stale"): "",
	} {
		require.NoError(t, os.WriteFile(name, []byte(content), 0o600))
	}
	plain, guid, other := filepath.Join(root, "plain"), filepath.Join(root, "guid"), filepath.Join(root, "other")
	makeJunction(t, plain, victim)
	makeJunction(t, guid, volumeGUIDPath(t, victim))
	makeJunction(t, other, volumeGUIDPath(t, unrelated))

	for _, tc := range []struct{ name, chart, output string }{
		{"junction", chart, plain},
		{"volume GUID junction", chart, guid},
		{"volume GUID path", chart, volumeGUIDPath(t, victim)},
		{"extended path", chart, `\\?\` + victim},
		{"chart through a junction", filepath.Join(guid, "chart"), victim},
		{"chart with an extended path", `\\?\` + chart, victim},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runTeachart(t, "convert", tc.chart, "-p", "demo", "-o", tc.output, "--force")
			require.ErrorContains(t, err, "refusing to remove")
			assert.FileExists(t, filepath.Join(chart, "Chart.yaml"))
			assert.FileExists(t, userFile)
			assert.NoFileExists(t, filepath.Join(victim, "compose.yaml"))
		})
	}

	_, _, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", other, "--force")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(unrelated, "compose.yaml"))
	assert.NoFileExists(t, filepath.Join(unrelated, "stale"))
	_, _, err = runTeachart(t, "convert", chart, "-p", "demo", "-o", filepath.Join(victim, "new"), "--force")
	require.NoError(t, err, "a new directory is allowed")
}

func TestConvertForceWithDeniedAncestor(t *testing.T) {
	root := t.TempDir()
	denied, output := filepath.Join(root, "denied"), filepath.Join(root, "out")
	parent := filepath.Join(denied, "parent")
	chart := filepath.Join(parent, "chart")
	stale := filepath.Join(output, "stale")
	require.NoError(t, os.MkdirAll(filepath.Join(chart, "templates"), 0o755))
	require.NoError(t, os.Mkdir(output, 0o755))
	for name, content := range map[string]string{
		filepath.Join(chart, "Chart.yaml"):            "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		filepath.Join(chart, "templates", "pod.yaml"): "apiVersion: v1\nkind: Pod\nmetadata: {name: web}\nspec: {containers: [{name: web, image: nginx}]}\n",
		stale: "",
	} {
		require.NoError(t, os.WriteFile(name, []byte(content), 0o600))
	}
	user, err := user.Current()
	require.NoError(t, err)
	icacls := func(args ...string) {
		out, err := exec.Command("icacls", append([]string{denied}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	t.Cleanup(func() { icacls("/remove:d", "*"+user.Uid) })
	icacls("/deny", "*"+user.Uid+":F")
	_, err = statIdentity(denied)
	require.ErrorIs(t, err, os.ErrPermission)

	_, _, err = runTeachart(t, "convert", chart, "-p", "demo", "-o", parent, "--force")
	require.ErrorContains(t, err, "refusing to remove")
	assert.FileExists(t, filepath.Join(chart, "Chart.yaml"))

	_, _, err = runTeachart(t, "convert", chart, "-p", "demo", "-o", output, "--force")
	require.NoError(t, err)
	assert.NoFileExists(t, stale)
	assert.FileExists(t, filepath.Join(output, "compose.yaml"))

	_, err = pathIdentities(denied)
	require.ErrorIs(t, err, os.ErrPermission, "the protected path itself must be identified")
}

func TestConvertForceThroughJunction(t *testing.T) {
	root := t.TempDir()
	real, junction := filepath.Join(root, "real"), filepath.Join(root, "junction")
	require.NoError(t, os.MkdirAll(filepath.Join(real, "sub"), 0o755))
	outside := filepath.Join(root, "outside")
	require.NoError(t, os.Mkdir(outside, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "private"), nil, 0o600))
	for link, target := range map[string]string{junction: real, filepath.Join(real, "old"): outside, filepath.Join(real, "files"): outside} {
		makeJunction(t, link, target)
	}
	require.ErrorContains(t, convert.WriteFiles(junction, nil), "expected a directory", "the release directory must not be a junction")

	for _, output := range []string{junction, filepath.Join(junction, "sub")} {
		stale := filepath.Join(output, "stale")
		require.NoError(t, os.WriteFile(stale, nil, 0o600))
		_, _, err := runTeachart(t, "convert", helmChartDir, "-p", "demo", "-o", output, "--force")
		require.NoError(t, err)
		assert.NoFileExists(t, stale)
		assert.FileExists(t, filepath.Join(output, "compose.yaml"))
		if output == junction {
			require.NoError(t, os.Mkdir(filepath.Join(real, "sub"), 0o755))
		}
	}
	assert.FileExists(t, filepath.Join(real, "compose.yaml"))
	assert.NoDirExists(t, filepath.Join(real, "old"))
	assert.FileExists(t, filepath.Join(outside, "private"))
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	require.NoError(t, os.Mkdir(filepath.Join(real, "work"), 0o755))
	for output, workingDir := range map[string]string{junction: filepath.Join(real, "work"), real: filepath.Join(junction, "work")} {
		t.Run(filepath.Base(output), func(t *testing.T) {
			chart, err := filepath.Abs(helmChartDir)
			require.NoError(t, err)
			t.Chdir(workingDir)
			_, _, err = runTeachart(t, "convert", chart, "-p", "demo", "-o", output, "--force")
			require.ErrorContains(t, err, "refusing to remove")
		})
	}
	assert.DirExists(t, filepath.Join(real, "work"))
}
