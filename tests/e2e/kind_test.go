//go:build kind

package e2e

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yp05327/teachart/tests/internal/portforward"
)

const kubeContext = portforward.KubeContext

func requireKind(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"kind", "kubectl", "helm", "docker"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("Install %s (Docker Engine, or make kind-tools and add ./bin to PATH) and run make kind-up", tool)
		}
	}
	if err := exec.Command("kubectl", "config", "get-contexts", kubeContext).Run(); err != nil {
		t.Skipf("Missing context %s. Run make kind-up", kubeContext)
	}
}

var sensitiveLine = regexp.MustCompile(`(?im)^.*(password|token|authorization|private.key|[A-Z2-7]{26}Aa1).*$`)

func run(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s failed: %v\n%s", cmd, err, sensitiveLine.ReplaceAllString(string(out), "[redacted]"))
	}
}

func kubectl(ns string, args ...string) *exec.Cmd {
	return exec.Command("kubectl", append([]string{"--context", kubeContext, "-n", ns}, args...)...)
}

func diagnostics(t *testing.T, ns string) {
	t.Helper()
	for _, args := range [][]string{
		{"get", "pods,svc,pvc,jobs", "-o", "wide"},
		{"get", "events", "--sort-by=.metadata.creationTimestamp"},
		{"logs", "-l", "pod-template-hash", "--all-containers", "--prefix", "--tail=50"},
		{"logs", "-l", "job-name", "--all-containers", "--prefix", "--tail=50"},
	} {
		cmd := kubectl(ns, args...)
		out, err := cmd.CombinedOutput()
		t.Logf("%s (%v)\n%s", cmd, err, sensitiveLine.ReplaceAllString(string(out), "[redacted]"))
	}
}

func buildCLI(t *testing.T, dir string) string {
	t.Helper()
	cli := filepath.Join(dir, "teachart")
	build := exec.Command("go", "build", "-o", cli, ".")
	build.Dir = "../.."
	run(t, build)
	return cli
}

func install(t *testing.T, release string, input ...string) string {
	t.Helper()
	ns, _ := installChart(t, release, input...)
	return ns
}

func installChart(t *testing.T, release string, input ...string) (ns, chart string) {
	t.Helper()
	chart = convertChart(t, release, input...)
	ns = createNamespace(t, release)
	helmInstall(t, ns, release, chart, "12m")
	return ns, chart
}

func convertChart(t *testing.T, release string, input ...string) string {
	t.Helper()
	dir := t.TempDir()
	cli := buildCLI(t, dir)
	chart := filepath.Join(dir, "chart")
	run(t, exec.Command(cli, append([]string{"convert", "-p", release, "-o", chart}, input...)...))
	run(t, exec.Command("helm", "lint", chart))
	return chart
}

func createNamespace(t *testing.T, release string) string {
	t.Helper()
	ns := "teachart-" + release + "-" + strings.ToLower(rand.Text()[:10])
	run(t, kubectl(ns, "create", "namespace", ns))
	t.Cleanup(func() {
		if t.Failed() {
			diagnostics(t, ns)
		}
		run(t, kubectl(ns, "delete", "namespace", ns, "--timeout=3m"))
	})
	return ns
}

func helm(ns string, args ...string) *exec.Cmd {
	return exec.Command("helm", append(args, "--kube-context", kubeContext, "--namespace", ns)...)
}

func helmInstall(t *testing.T, ns, release, chart, timeout string) {
	t.Helper()
	run(t, helm(ns, "install", release, chart, "--wait", "--wait-for-jobs", "--timeout", timeout))
}

func eventuallyForward(t *testing.T, ns, service, port string, check func(context.Context, string) error) {
	t.Helper()
	portforward.Eventually(t, 3*time.Minute, 20*time.Second, ns, "svc/"+service, []string{port}, func(ctx context.Context, forward portforward.Forward) error {
		return check(ctx, forward.URLs[port])
	})
}

var client = &http.Client{Timeout: 5 * time.Second}

func TestCompose(t *testing.T) {
	requireKind(t)
	ns := install(t, "demo", "../data/compose")
	run(t, kubectl(ns, "wait", "--for=condition=complete", "job/report", "--timeout=1m"))
	const want = "env=hello-kind\nconfig=config-ok\nsecret=secret-ok\nbackend=backend-ok\nstate=initialized\n"
	eventuallyForward(t, ns, "web", "8080", func(ctx context.Context, url string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK || string(body) != want {
			return fmt.Errorf("web returned %s %q, want 200 %q", resp.Status, body, want)
		}
		return nil
	})
}

func TestGitea(t *testing.T) {
	requireKind(t)
	chart := os.Getenv("TEACHART_GITEA_CHART_DIR")
	if chart == "" {
		t.Skip("Set TEACHART_GITEA_CHART_DIR to a checkout of TeaChart/gitea")
	}
	const admin = "kindadmin"
	password, dbPassword := rand.Text()+"Aa1", rand.Text()+"Aa1"
	values := filepath.Join(t.TempDir(), "passwords.yaml")
	if err := os.WriteFile(values, []byte("gitea:\n  admin:\n    password: "+password+"\npostgresql:\n  auth:\n    password: "+dbPassword+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ns := install(t, "gitea", "--dir", chart, "--set", "gitea.admin.username="+admin, "-f", values)
	get := func(ctx context.Context, base, path string, result any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/"+path, nil)
		if err != nil {
			return err
		}
		req.SetBasicAuth(admin, password)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("Gitea GET %s: %s", path, resp.Status)
		}
		return json.NewDecoder(resp.Body).Decode(result)
	}
	eventuallyForward(t, ns, "gitea", "3000", func(ctx context.Context, base string) error {
		var user struct {
			Login string
			Admin bool `json:"is_admin"`
		}
		if err := get(ctx, base, "user", &user); err != nil {
			return err
		}
		if user.Login != admin || !user.Admin {
			return fmt.Errorf("Gitea did not authenticate the configured administrator")
		}
		return nil
	})
	eventuallyForward(t, ns, "gitea", "3000", func(ctx context.Context, base string) error {
		var list struct {
			Runners []struct {
				Status   string
				Disabled bool
			}
		}
		if err := get(ctx, base, "admin/actions/runners", &list); err != nil {
			return err
		}
		for _, runner := range list.Runners {
			if runner.Status == "online" && !runner.Disabled {
				return nil
			}
		}
		return fmt.Errorf("no enabled online Gitea runner, statuses: %+v", list.Runners)
	})
}
