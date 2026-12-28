// Copyright © 2024 TeaChart Authors

package cmd

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/release"
)

func filePerm(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Mode().Perm()
}

func TestTempDirIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support Unix permission bits")
	}
	for _, tc := range []struct {
		name  string
		chart func(*testing.T) string
		// exact is set if the files get their modes regardless of the umask.
		exact bool
		modes map[string]fs.FileMode
	}{
		{"teachart", teaTestChart, false, map[string]fs.FileMode{
			"compose.yaml": 0o644, "extra.yaml": 0o644, "index.html": 0o644, "start.sh": 0o755,
		}},
		{"helm", helmTestChart, true, map[string]fs.FileMode{
			"compose.yaml": 0o644, "index.html": 0o644, "run.sh": 0o755,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := filepath.Join(t.TempDir(), "control")
			require.NoError(t, os.Mkdir(control, 0o755))
			for name, mode := range tc.modes {
				path := filepath.Join(control, name)
				require.NoError(t, os.WriteFile(path, nil, mode))
				if tc.exact {
					require.NoError(t, os.Chmod(path, mode))
				}
			}
			chart := tc.chart(t)
			p := newTestProject(t)
			requirePrivate := func() {
				t.Helper()
				require.Equal(t, fs.FileMode(0o700), filePerm(t, p.path()))
				seen := map[string]bool{}
				require.NoError(t, filepath.WalkDir(p.path(), func(path string, entry fs.DirEntry, err error) error {
					if err != nil || path == p.path() || path == release.Path(p.path()) {
						return err
					}
					if path == release.HistoryPath(p.path()) {
						return filepath.SkipDir
					}
					switch {
					case entry.IsDir():
						want := filePerm(t, control)
						require.Equal(t, want, filePerm(t, path)&want, path)
					case entry.Type().IsRegular():
						require.Contains(t, tc.modes, entry.Name())
						require.Equal(t, filePerm(t, filepath.Join(control, entry.Name())), filePerm(t, path), path)
						seen[entry.Name()] = true
					}
					return nil
				}))
				require.Len(t, seen, len(tc.modes))
			}

			p.installed(chart, "v1")
			requirePrivate()
			for _, run := range []func(){
				func() { p.installed(chart, "v1") },
				func() { p.upgrade("v2") },
				func() { p.mustRun(newRollbackCmd) },
				func() {
					_, err := p.root("template", "--dir", chart, "--save")
					require.NoError(t, err)
				},
			} {
				require.NoError(t, os.Chmod(p.path(), 0o755))
				run()
				requirePrivate()
			}

			require.NoError(t, os.Chmod(p.path(), 0o755))
			_, err := p.root("template", "--dir", chart)
			require.NoError(t, err)
			require.Equal(t, fs.FileMode(0o755), filePerm(t, p.path()))
		})
	}
}

func TestTemplateCreatesTempDirOnlyForFiles(t *testing.T) {
	tea, helm := teaTestChart(t), helmTestChart(t)
	p := newTestProject(t)
	for _, args := range [][]string{{"--dir", tea}, {"--dir", helm}, {"--dir", helm, "--save"}} {
		_, err := p.root(append([]string{"template"}, args...)...)
		require.NoError(t, err)
		require.NoDirExists(t, p.path())
	}
	_, err := p.root("template", "--dir", tea, "--save", "--set", "broken=true")
	require.ErrorContains(t, err, "broken chart")
	require.NoDirExists(t, p.path())

	_, err = p.root("template", "--dir", tea, "--save")
	require.NoError(t, err)
	require.FileExists(t, p.path("compose.yaml"))
	if runtime.GOOS != "windows" {
		require.Equal(t, fs.FileMode(0o700), filePerm(t, p.path()))
	}
}

func TestTempDirPermissionFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs procfs, which refuses mode changes even for root")
	}
	for _, tc := range []struct {
		name  string
		chart func(*testing.T) string
	}{{"teachart", teaTestChart}, {"helm", helmTestChart}} {
		t.Run(tc.name, func(t *testing.T) {
			chart := tc.chart(t)
			p := newTestProject(t)
			require.NoError(t, os.Symlink("/proc/self/task", p.path()))
			// procfs refuses new files too, so only the failed operation shows that nothing was written before.
			requireChmodError := func(err error) {
				t.Helper()
				var pathErr *fs.PathError
				require.ErrorAs(t, err, &pathErr)
				require.Equal(t, "chmod", pathErr.Op)
				require.NoFileExists(t, p.path("compose.yaml"))
			}

			_, _, err := p.run(newInstallCmd, "--dir", chart)
			requireChmodError(err)
			require.Zero(t, p.client.ups)
			require.Empty(t, p.client.events)

			_, err = p.root("template", "--dir", chart, "--save")
			requireChmodError(err)
		})
	}
}
