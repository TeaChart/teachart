//go:build kind

package e2e

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCronJobRoundTripOnKind(t *testing.T) {
	requireKind(t)
	dir := t.TempDir()
	compose := filepath.Join(dir, "compose")
	run(t, exec.Command(buildCLI(t, dir), "convert", "../data/cronjob-chart", "-p", "cron", "-o", compose, "--strict"))
	ns := install(t, "cron", compose)

	workloads := output(t, kubectl(ns, "get", "deployments,statefulsets,daemonsets,jobs,cronjobs", "-o", "name"))
	if want := "deployment.apps/web\ncronjob.batch/nightly"; workloads != want {
		t.Fatalf("installed workloads are %q, want %q", workloads, want)
	}
	spec := output(t, kubectl(ns, "get", "cronjob", "nightly", "-o",
		"jsonpath={.spec.schedule}|{.spec.timeZone}|{.spec.concurrencyPolicy}"))
	if want := "30 3 29 2 *|Asia/Shanghai|Forbid"; spec != want {
		t.Fatalf("CronJob nightly has %q, want %q", spec, want)
	}

	run(t, kubectl(ns, "create", "job", "nightly-manual", "--from=cronjob/nightly"))
	run(t, kubectl(ns, "wait", "--for=condition=complete", "job/nightly-manual", "--timeout=3m"))
	const want = "config=config-ok\nsecret=fake-secret-ok\nshared=shared-ok\nprivate=private-ok"
	if logs := output(t, kubectl(ns, "logs", "job/nightly-manual")); logs != want {
		t.Fatalf("job logged %q, want %q", logs, want)
	}
}
