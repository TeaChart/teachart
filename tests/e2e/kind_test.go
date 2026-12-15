//go:build kind

package e2e

import (
	"bufio"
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
)

const kubeContext = "kind-teachart"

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

var sensitiveLine = regexp.MustCompile(`(?im)^.*(password|token|authorization|private.key|[A-Z2-7]{26}Aa1!).*$`)

func run(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s failed: %v\n%s", cmd, err, sensitiveLine.ReplaceAllString(string(out), "[redacted]"))
	}
}

func kubectl(ns string, args ...string) *exec.Cmd {
	return kubectlContext(context.Background(), ns, args...)
}

func kubectlContext(ctx context.Context, ns string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "kubectl", append([]string{"--context", kubeContext, "-n", ns}, args...)...)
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

func install(t *testing.T, release string, input ...string) string {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "teachart")
	build := exec.Command("go", "build", "-o", cli, ".")
	build.Dir = "../.."
	run(t, build)
	chart := filepath.Join(dir, "chart")
	run(t, exec.Command(cli, append([]string{"convert", "-p", release, "-o", chart}, input...)...))
	run(t, exec.Command("helm", "lint", chart))

	ns := "teachart-" + release + "-" + strings.ToLower(rand.Text()[:10])
	run(t, kubectl(ns, "create", "namespace", ns))
	t.Cleanup(func() {
		if t.Failed() {
			diagnostics(t, ns)
		}
		run(t, kubectl(ns, "delete", "namespace", ns, "--timeout=3m"))
	})
	run(t, exec.Command("helm", "install", release, chart, "--kube-context", kubeContext,
		"--namespace", ns, "--wait", "--wait-for-jobs", "--timeout", "12m"))
	return ns
}

func checkForward(ctx context.Context, ns, service, port string, check func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	endpoints := kubectlContext(ctx, ns, "get", "endpointslices", "-l", "kubernetes.io/service-name="+service,
		"-o", "jsonpath={.items[*].endpoints[?(@.conditions.ready==true)].addresses[*]}")
	endpoints.Stderr = os.Stderr
	ready, err := endpoints.Output()
	if err != nil {
		return fmt.Errorf("get endpoints for %s: %w", service, err)
	}
	if len(ready) == 0 {
		return fmt.Errorf("no ready endpoints for %s", service)
	}

	// A pod can be Ready before it listens. A refused connection can terminate kubectl, so each attempt owns its forward.
	cmd := kubectlContext(ctx, ns, "port-forward", "--address=127.0.0.1", "svc/"+service, ":"+port)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		return fmt.Errorf("port-forward %s: %w", service, err)
	}
	var local int
	if _, err := fmt.Sscanf(line, "Forwarding from 127.0.0.1:%d", &local); err != nil {
		return fmt.Errorf("unexpected port-forward output %q", line)
	}
	return check(ctx, fmt.Sprintf("http://127.0.0.1:%d", local))
}

func eventuallyForward(t *testing.T, ns, service, port string, check func(context.Context, string) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	for {
		err := checkForward(ctx, ns, service, port, check)
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s:%s: %v", service, port, err)
		case <-time.After(3 * time.Second):
		}
	}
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
	password := rand.Text() + "Aa1!"
	values := filepath.Join(t.TempDir(), "admin.yaml")
	if err := os.WriteFile(values, []byte("gitea:\n  admin:\n    password: "+password+"\n"), 0600); err != nil {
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
