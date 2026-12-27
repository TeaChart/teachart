//go:build kind

package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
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

	run(t, helm(ns, "upgrade", "hooks", chart, "--wait", "--timeout", "5m"))
	check("job.batch/post-upgrade\njob.batch/pre-upgrade-a\njob.batch/pre-upgrade-b",
		installed+"\npre-upgrade-b"+values+"\npre-upgrade-a"+values+"\npost-upgrade"+values)
}

const accountTimeout = "3m"

// roundTripChart uses --strict only for the way back,
// because hook ServiceAccounts and RBAC count as skipped in Compose.
func roundTripChart(t *testing.T, release, source string) string {
	t.Helper()
	dir := t.TempDir()
	compose := filepath.Join(dir, "compose")
	run(t, exec.Command(buildCLI(t, dir), "convert", source, "-p", release, "-o", compose))
	return convertChart(t, release, "--strict", compose)
}

// checkHookJob returns the UID of the Job, which changes when Helm runs the hook again.
func checkHookJob(t *testing.T, ns, job, account string) string {
	t.Helper()
	run(t, kubectl(ns, "wait", "--for=condition=complete", "job/"+job, "--timeout=1m"))
	uid := output(t, kubectl(ns, "get", "job", job, "-o", "jsonpath={.metadata.uid}"))
	got := output(t, kubectl(ns, "get", "pods", "-l", "batch.kubernetes.io/controller-uid="+uid, "-o",
		`jsonpath={range .items[*]}{.status.phase} as {.spec.serviceAccountName}{"\n"}{end}`))
	if want := "Succeeded as " + account; got != want {
		t.Fatalf("pods of Job %s: %q, want %q", job, got, want)
	}
	return uid
}

func testInstallAccount(t *testing.T, release, source, job string, checkApp func(t *testing.T, ns string)) {
	requireKind(t)
	install := func(t *testing.T, ns, chart string) string {
		t.Helper()
		helmInstall(t, ns, release, chart, accountTimeout)
		uid := checkHookJob(t, ns, job, job)
		checkApp(t, ns)
		return uid
	}
	t.Run("original", func(t *testing.T) {
		install(t, createNamespace(t, release), source)
	})
	t.Run("converted", func(t *testing.T) {
		chart := roundTripChart(t, release, source)
		ns := createNamespace(t, release)
		first := install(t, ns, chart)
		run(t, helm(ns, "uninstall", release, "--wait", "--timeout", accountTimeout))
		if second := install(t, ns, chart); second == first {
			t.Fatalf("Job %s did not run again after reinstalling", job)
		}
	})
}

func TestPostInstallAccountOnKind(t *testing.T) {
	testInstallAccount(t, "post-install", "../data/post-install-account-chart", "seed", func(*testing.T, string) {})
}

func TestPreInstallAccountOnKind(t *testing.T) {
	testInstallAccount(t, "pre-install", "../data/pre-install-account-chart", "migrate", func(t *testing.T, ns string) {
		t.Helper()
		pods := output(t, kubectl(ns, "get", "pods", "-l", "pod-template-hash", "-o",
			`jsonpath={range .items[*]}account={.spec.serviceAccountName} init={.spec.initContainers[*].name}{"\n"}{end}`))
		// A pod of the previous release can still be terminating.
		for pod := range strings.Lines(pods + "\n") {
			if got, want := strings.TrimSpace(pod), "account=default init="; got != want {
				t.Fatalf("pod of web has %q, want %q", got, want)
			}
		}
		// can-i exits with 1 when the answer is no.
		answer, err := kubectl(ns, "auth", "can-i", "list", "pods", "--as=system:serviceaccount:"+ns+":default").Output()
		if got := string(answer); !strings.HasPrefix(got, "no") {
			t.Fatalf("default account can list pods: %q (%v), want no", got, err)
		}
	})
}

func TestSharedHookAccountOnKind(t *testing.T) {
	requireKind(t)
	const release, account = "shared", "hooks"
	chart := roundTripChart(t, release, "../data/shared-hook-account-chart")
	ns := createNamespace(t, release)

	helmInstall(t, ns, release, chart, accountTimeout)
	checkHookJob(t, ns, "pre-install", account)
	run(t, helm(ns, "upgrade", release, chart, "--wait", "--timeout", accountTimeout))
	checkHookJob(t, ns, "pre-upgrade", account)
	run(t, helm(ns, "uninstall", release, "--wait", "--timeout", accountTimeout))
	checkHookJob(t, ns, "pre-delete", account)
}
