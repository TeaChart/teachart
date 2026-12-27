//go:build kind

package e2e

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestUpgradeHookRoundTripOnKind(t *testing.T) {
	requireKind(t)
	dir := t.TempDir()
	compose := filepath.Join(dir, "compose")
	run(t, exec.Command(buildCLI(t, dir), "convert", "../data/upgrade-hooks-chart", "-p", "hooks", "-o", compose, "--strict"))
	ns, chart := installChart(t, "hooks", compose)

	check := func(wantJobs, wantLog string) {
		t.Helper()
		if jobs := output(t, kubectl(ns, "get", "jobs", "-o", "name")); jobs != wantJobs {
			t.Fatalf("Jobs are %q, want %q", jobs, wantJobs)
		}
		if log := output(t, kubectl(ns, "exec", "deployment/web", "-c", "web", "--", "cat", "/data/log")); log != wantLog {
			t.Fatalf("log is %q, want %q", log, wantLog)
		}
	}
	const values = " config=config-ok secret=fake-secret-ok"
	const installed = "install-and-upgrade" + values + "\ninstall-only" + values
	check("", installed)

	run(t, exec.Command("helm", "upgrade", "hooks", chart, "--kube-context", kubeContext,
		"--namespace", ns, "--wait", "--timeout", "5m"))
	check("job.batch/post-upgrade\njob.batch/pre-upgrade-a\njob.batch/pre-upgrade-b",
		installed+"\npre-upgrade-b"+values+"\npre-upgrade-a"+values+"\npost-upgrade"+values)
}
