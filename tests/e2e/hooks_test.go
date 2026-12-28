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

// checkPods checks all matching pods, including failed attempts of a Job and terminating pods.
func checkPods(t *testing.T, ns, selector, fields, want string) {
	t.Helper()
	pods := output(t, kubectl(ns, "get", "pods", "-l", selector, "-o", `jsonpath={range .items[*]}`+fields+`{"\n"}{end}`))
	for pod := range strings.Lines(pods + "\n") {
		if got := strings.TrimSpace(pod); got != strings.TrimSpace(want) {
			t.Fatalf("pod with %s has %q, want %q", selector, got, want)
		}
	}
}

// checkHookJob returns the UID of the Job, which changes when Helm runs the hook again.
func checkHookJob(t *testing.T, ns, job, account string) string {
	t.Helper()
	run(t, kubectl(ns, "wait", "--for=condition=complete", "job/"+job, "--timeout=1m"))
	uid := output(t, kubectl(ns, "get", "job", job, "-o", "jsonpath={.metadata.uid}"))
	checkPods(t, ns, "batch.kubernetes.io/controller-uid="+uid, "account={.spec.serviceAccountName}", "account="+account)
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
		checkPods(t, ns, "pod-template-hash", "account={.spec.serviceAccountName} init={.spec.initContainers[*].name}", "account=default init=")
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

func TestSharedClaimsOnKind(t *testing.T) {
	requireKind(t)
	const release, source = "claims", "../data/shared-claims-chart"
	check := func(t *testing.T, chart string) {
		t.Helper()
		ns := createNamespace(t, release)
		checkOutput := func(want string, args ...string) {
			t.Helper()
			if got := output(t, kubectl(ns, args...)); got != want {
				t.Fatalf("kubectl %s returned %q, want %q", strings.Join(args, " "), got, want)
			}
		}

		helmInstall(t, ns, release, chart, accountTimeout)
		checkOutput("written by db", "exec", "deployment/reader", "--", "cat", "/data/message")
		// Helm keeps the hook Job, whose pod blocks the deletion of its PVC, so --wait would time out.
		run(t, helm(ns, "uninstall", release, "--timeout", accountTimeout))
		checkHookJob(t, ns, "clean", "default")
		checkOutput("written by writer", "logs", "job/clean")

		run(t, kubectl(ns, "wait", "--for=delete", "pod", "-l", "!batch.kubernetes.io/job-name", "--timeout=2m"))
		if deleted := output(t, kubectl(ns, "get", "pvc", "data", "-o", "jsonpath={.metadata.deletionTimestamp}")); deleted == "" {
			t.Fatal("PVC data is not being deleted")
		}
		run(t, kubectl(ns, "delete", "job", "clean", "--timeout=1m"))
		run(t, kubectl(ns, "wait", "--for=delete", "pvc/data", "--timeout=1m"))
	}
	t.Run("original", func(t *testing.T) { check(t, source) })
	t.Run("converted", func(t *testing.T) { check(t, roundTripChart(t, release, source)) })
}
