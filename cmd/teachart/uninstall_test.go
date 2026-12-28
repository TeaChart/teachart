// Copyright © 2026 TeaChart Authors

package cmd

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

// uninstallFixture describes a temp directory that contains only what is set.
type uninstallFixture struct {
	record string
	// history lists the projects of the revisions from old to new.
	history []string
	// files are written last, so they can break a record.
	files map[string]string
}

func (f uninstallFixture) write(t *testing.T, tempDir string) {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	newRelease := func(project string, revision int) release.Release {
		return release.Release{
			Project: project, Revision: revision, InstalledAt: now, UpdatedAt: now,
			Chart: release.Chart{Ref: "demo", Source: "oci", ChartType: "auto", DetectedType: "teachart", Name: "demo", ChartVersion: "0.0.1"},
		}
	}
	if f.record != "" {
		r := newRelease(f.record, max(1, len(f.history)))
		require.NoError(t, release.Write(tempDir, &r))
	}
	for i, project := range f.history {
		require.NoError(t, release.WriteHistory(tempDir, &release.HistoryEntry{
			Operation: release.OperationInstall, Status: release.StatusFailed, TempDir: tempDir, Release: newRelease(project, i+1),
		}))
	}
	for name, content := range f.files {
		path := filepath.Join(tempDir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	}
}

func TestUninstallProject(t *testing.T) {
	const (
		firstEntry  = release.HistoryDirName + "/1.json"
		secondEntry = release.HistoryDirName + "/2.json"
	)
	for _, tc := range []struct {
		name     string
		fixture  uninstallFixture
		flag     string
		services []string
		want     string
		// unrecorded means that want does not come from a record.
		unrecorded bool
		// errs are parts of the error, and broken is the file it must name.
		errs   []string
		broken string
	}{
		{name: "record without -p in a directory of another name", fixture: uninstallFixture{record: "tc45pod"}, want: "tc45pod"},
		{name: "record without -p in a directory of the same name", fixture: uninstallFixture{record: "pod"}, want: "pod"},
		{name: "same -p", fixture: uninstallFixture{record: "tc45pod"}, flag: "tc45pod", want: "tc45pod"},
		{name: "-p in another case", fixture: uninstallFixture{record: "tc45pod"}, flag: "TC45Pod", want: "tc45pod"},
		{name: "other -p", fixture: uninstallFixture{record: "tc45pod"}, flag: "other",
			errs: []string{`"other"`, `"tc45pod"`, "run teachart uninstall -p tc45pod"}},
		{name: "directory name as -p", fixture: uninstallFixture{record: "tc45pod"}, flag: "pod",
			errs: []string{`"pod"`, `"tc45pod"`, "run teachart uninstall -p tc45pod"}},
		{name: "other -p with services", fixture: uninstallFixture{record: "tc45pod"}, flag: "other", services: []string{"web", "db"},
			errs: []string{`"other"`, `"tc45pod"`, "run teachart uninstall -p tc45pod web db"}},
		{name: "earlier project of the directory", fixture: uninstallFixture{record: "b", history: []string{"a", "b"}}, flag: "a",
			errs: []string{`"a"`, `"b"`, "run teachart uninstall -p b"}},
		{name: "record wins over history", fixture: uninstallFixture{record: "b", history: []string{"b", "a"}}, want: "b"},
		{name: "only history", fixture: uninstallFixture{history: []string{"a", "b"}}, want: "b"},
		{name: "only history and same -p", fixture: uninstallFixture{history: []string{"a", "b"}}, flag: "B", want: "b"},
		{name: "only history and other -p", fixture: uninstallFixture{history: []string{"a", "b"}}, flag: "a",
			errs: []string{`"a"`, `"b"`, "run teachart uninstall -p b"}},
		{name: "newest history unreadable", fixture: uninstallFixture{history: []string{"a", "b"}, files: map[string]string{secondEntry: "{"}}, want: "a"},
		{name: "all history unreadable", fixture: uninstallFixture{files: map[string]string{firstEntry: "{"}},
			errs: []string{"unexpected end of JSON input"}, broken: firstEntry},
		{name: "all history unreadable with -p", fixture: uninstallFixture{files: map[string]string{firstEntry: "{"}}, flag: "tc45pod",
			errs: []string{"unexpected end of JSON input"}, broken: firstEntry},
		{name: "broken record", fixture: uninstallFixture{history: []string{"tc45pod"}, files: map[string]string{release.FileName: "{"}},
			errs: []string{"unexpected end of JSON input"}, broken: release.FileName},
		{name: "broken record with -p", fixture: uninstallFixture{history: []string{"tc45pod"}, files: map[string]string{release.FileName: "{"}}, flag: "tc45pod",
			errs: []string{"unexpected end of JSON input"}, broken: release.FileName},
		{name: "unsupported record", fixture: uninstallFixture{files: map[string]string{release.FileName: `{"schemaVersion": 99, "project": "tc45pod"}`}},
			errs: []string{"unsupported schemaVersion 99"}, broken: release.FileName},
		{name: "no record", want: "pod", unrecorded: true},
		{name: "no record with -p", flag: "tc45pod", want: "tc45pod", unrecorded: true},
		{name: "generated files without record", fixture: uninstallFixture{files: map[string]string{"app.yaml": "services: {}"}}, want: "pod", unrecorded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			global := &options.GlobalOptions{
				ProjectDir: filepath.Join(t.TempDir(), "pod"), ProjectName: tc.flag, TempDirName: app.DefaultTempDirName,
			}
			tempDir := global.GetTempDir()
			tc.fixture.write(t, tempDir)

			project, recorded, err := uninstallProject(global, tc.services)
			assert.Equal(t, tc.flag, global.ProjectName)
			if len(tc.errs) > 0 {
				require.Error(t, err)
				for _, part := range append(tc.errs, filepath.Join(tempDir, filepath.FromSlash(tc.broken))) {
					assert.ErrorContains(t, err, part)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, project)
			assert.Equal(t, !tc.unrecorded, recorded)
		})
	}
}

func TestUninstallRejectsOtherProject(t *testing.T) {
	fakeDocker(t, func(w http.ResponseWriter) {
		t.Error("the command must fail before it asks Docker for containers")
		w.WriteHeader(http.StatusInternalServerError)
	})
	recorded := uninstallFixture{record: "tc45pod", history: []string{"tc45pod"}}
	brokenRecord := uninstallFixture{history: []string{"tc45pod"}, files: map[string]string{release.FileName: "{"}}
	brokenHistory := uninstallFixture{files: map[string]string{release.HistoryDirName + "/1.json": "{"}}
	for _, tc := range []struct {
		name    string
		fixture uninstallFixture
		args    []string
		err     string
	}{
		{"other project", recorded, []string{"-p", "other"}, "run teachart uninstall -p tc45pod"},
		{"other project with cleanup flags", recorded, []string{"-p", "other", "--volumes", "--clean-temp=false"}, "run teachart uninstall -p tc45pod"},
		{"service of another project", recorded, []string{"web", "-p", "other"}, "run teachart uninstall -p tc45pod web"},
		{"other project than the history", uninstallFixture{history: []string{"tc45pod"}}, []string{"-p", "other"}, "run teachart uninstall -p tc45pod"},
		{"unreadable record", brokenRecord, nil, release.FileName},
		{"unreadable record with -p", brokenRecord, []string{"-p", "tc45pod"}, release.FileName},
		{"unreadable record with a service", brokenRecord, []string{"web", "-p", "tc45pod"}, release.FileName},
		{"unreadable history", brokenHistory, nil, "1.json"},
		{"unreadable history with -p", brokenHistory, []string{"-p", "tc45pod"}, "1.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectDir := t.TempDir()
			tempDir := filepath.Join(projectDir, app.DefaultTempDirName)
			tc.fixture.write(t, tempDir)
			uninstallFixture{files: map[string]string{"app.yaml": "services: {}", "www/index.html": "hello"}}.write(t, tempDir)
			before := snapshot(t, tempDir)

			_, stderr, err := runTeachart(t, append([]string{"uninstall", "--project-directory", projectDir}, tc.args...)...)
			require.ErrorContains(t, err, tc.err)
			assert.ErrorContains(t, err, tempDir)
			assert.NotContains(t, stderr, "NOTICE")
			assert.Equal(t, before, snapshot(t, tempDir))
		})
	}
}

// uninstall omits -p unless args contain it.
func (p *dockerProject) uninstall(args ...string) (stderr string, err error) {
	p.t.Helper()
	_, stderr, err = runTeachart(p.t, append([]string{
		"uninstall", "--project-directory", p.global.ProjectDir, "--temp-dir-name", p.global.TempDirName, "--timeout", "1",
	}, args...)...)
	return stderr, err
}

func (p *dockerProject) requireNoContainers() {
	p.t.Helper()
	require.Empty(p.t, dockerOutput(p.t, "ps", "-aq", "--filter", "label=com.docker.compose.project="+p.global.ProjectName))
}

// useNamedDir moves the project to a new directory, whose name is the project name in upper case.
func (p *dockerProject) useNamedDir() {
	p.t.Helper()
	p.global.ProjectDir = filepath.Join(p.t.TempDir(), strings.ToUpper(p.global.ProjectName))
	require.NoError(p.t, os.Mkdir(p.global.ProjectDir, 0755))
}

func (p *dockerProject) installWithoutRecord() {
	p.t.Helper()
	_, err := p.run(newInstallCmd, "--dir", p.chart)
	require.NoError(p.t, err)
	require.NoError(p.t, release.Remove(p.path()))
	require.DirExists(p.t, p.path())
	require.NotEmpty(p.t, p.container("web"))
}

func TestUninstallRecordedProjectOnDocker(t *testing.T) {
	requireDocker(t)
	p := newDockerProject(t, "recorded")
	_, err := p.run(newInstallCmd, "--dir", p.chart)
	require.NoError(t, err)
	web, files := p.state("web"), snapshot(t, p.path())
	require.Contains(t, web, " running ")

	for _, args := range [][]string{{"-p", "other"}, {"web", "-p", "other"}} {
		_, err = p.uninstall(args...)
		require.ErrorContains(t, err, "teachart uninstall -p "+p.global.ProjectName)
		assert.Equal(t, web, p.state("web"))
		assert.Equal(t, files, snapshot(t, p.path()))
	}

	stderr, err := p.uninstall()
	require.NoError(t, err)
	assert.Contains(t, stderr, `NOTICE: uninstalling project "`+p.global.ProjectName+`" from the install record`)
	p.requireNoContainers()
	assert.NoDirExists(t, p.path())
}

func TestUninstallWithoutRecordOnDocker(t *testing.T) {
	requireDocker(t)

	t.Run("with -p", func(t *testing.T) {
		p := newDockerProject(t, "named")
		p.installWithoutRecord()
		_, err := p.uninstall("-p", p.global.ProjectName)
		require.NoError(t, err)
		p.requireNoContainers()
		assert.NoDirExists(t, p.path())
	})

	t.Run("stopped containers of the directory name", func(t *testing.T) {
		p := newDockerProject(t, "stopped")
		p.useNamedDir()
		p.installWithoutRecord()
		dockerOutput(t, "stop", "-t", "1", p.container("web"))
		stderr, err := p.uninstall()
		require.NoError(t, err)
		assert.NotContains(t, stderr, "install record")
		p.requireNoContainers()
		assert.NoDirExists(t, p.path())
	})

	t.Run("no containers but a temp directory", func(t *testing.T) {
		p := newDockerProject(t, "unknown")
		p.useNamedDir()
		uninstallFixture{files: map[string]string{"app.yaml": "services: {}"}}.write(t, p.path())
		network := p.global.ProjectName + "_default"
		dockerOutput(t, "network", "create", "--label", "com.docker.compose.project="+p.global.ProjectName,
			"--label", "com.docker.compose.network=default", network)
		before := snapshot(t, p.path())

		_, err := p.uninstall()
		require.ErrorContains(t, err, "pass -p")
		assert.ErrorContains(t, err, p.path())
		assert.Equal(t, before, snapshot(t, p.path()))
		assert.Equal(t, network, dockerOutput(t, "network", "ls", "--filter", "name="+network, "--format", "{{.Name}}"))

		_, err = p.uninstall("-p", p.global.ProjectName)
		require.NoError(t, err)
		assert.NoDirExists(t, p.path())
	})

	t.Run("no containers and no temp directory", func(t *testing.T) {
		p := newDockerProject(t, "volumes")
		p.useNamedDir()
		label := "com.docker.compose.project=" + p.global.ProjectName
		dockerOutput(t, "volume", "create", "--label", label, "--label", "com.docker.compose.volume=data", p.global.ProjectName+"_data")
		_, err := p.uninstall("--volumes")
		require.NoError(t, err)
		assert.Empty(t, dockerOutput(t, "volume", "ls", "-q", "--filter", "label="+label))
	})
}
