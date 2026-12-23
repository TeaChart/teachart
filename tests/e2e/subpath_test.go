//go:build kind

package e2e

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func newDatabaseProject(t *testing.T) *composeProject {
	t.Helper()
	chart, err := filepath.Abs("../data/probe-chart")
	if err != nil {
		t.Fatal(err)
	}
	return newComposeProject(t, chart)
}

func (p *composeProject) installDatabase(subPath string) *exec.Cmd {
	return p.teachart("install", p.chart, "--strict",
		"--set", "http.enabled=false,tcp.enabled=false,files.enabled=false,database.subPath="+subPath)
}

// leaveVolume leaves a volume as earlier versions of teachart did, which mounted it whole.
func (p *composeProject) leaveVolume(t *testing.T, script string) {
	t.Helper()
	run(t, p.installDatabase(""))
	p.inDatabase(t, script)
	run(t, p.teachart("uninstall"))
}

func output(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", cmd, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (p *composeProject) inDatabase(t *testing.T, script string) string {
	t.Helper()
	name := strings.TrimPrefix(p.container(t, "database").Name, "/")
	return output(t, exec.Command("docker", "exec", name, "sh", "-euc", script))
}

func (p *composeProject) inVolume(t *testing.T, script string) string {
	t.Helper()
	return output(t, exec.Command("docker", "run", "--rm", "--volume", p.name+"_data:/volume:ro", "--workdir", "/volume",
		alpineBase, "sh", "-euc", script))
}

func TestClaimSubPathKeepsOldData(t *testing.T) {
	p := newDatabaseProject(t)
	p.leaveVolume(t, "echo old > /data/file")

	if out, err := p.installDatabase("pgdata").CombinedOutput(); err == nil {
		t.Fatalf("install succeeded although it hides the data at the root of the volume\n%s", out)
	}
	states, err := p.containers("label=" + serviceName + "=database")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range states {
		if !state.State.StartedAt.IsZero() {
			t.Fatalf("%s was started at %s", state.Name, state.State.StartedAt)
		}
	}
	logs := output(t, p.teachart("logs", "--no-color", "--no-log-prefix", "database-volume-permissions"))
	want := regexp.MustCompile(`volume (` + regexp.QuoteMeta(p.name) + `_)?data has data at its root.*: pgdata\b`)
	if !want.MatchString(logs) {
		t.Fatalf("helper logs do not match %s:\n%s", want, logs)
	}
	if got := p.inVolume(t, "find . -type f; cat file"); got != "./file\nold" {
		t.Fatalf("volume contains %q, want only the old file at its root", got)
	}
}

func TestClaimSubPathStoresData(t *testing.T) {
	p := newDatabaseProject(t)
	p.leaveVolume(t, "mkdir /data/lost+found")

	run(t, p.installDatabase("pgdata"))
	p.inDatabase(t, "echo new > /data/file; chmod 0700 /data")
	first := p.container(t, "database").State.StartedAt
	run(t, p.teachart("upgrade", "--strict", "--force-recreate"))
	if second := p.container(t, "database").State.StartedAt; !second.After(first) {
		t.Fatalf("database was not started again after %s", first)
	}
	if got := p.inDatabase(t, "cat /data/file; stat -c %a /data"); got != "new\n700" {
		t.Fatalf("database sees %q, want its file and mode 700", got)
	}
	if got := p.inVolume(t, "find . -type f"); got != "./pgdata/file" {
		t.Fatalf("volume contains %q, want the file only in pgdata", got)
	}
}
