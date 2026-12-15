//go:build samples

package samples_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type chart struct {
	name, repo, version, image, port string
}

var gitea = chart{"gitea", "https://dl.gitea.com/charts/", "12.7.0", "docker.gitea.com/gitea:", "3000"}

var charts = map[string]chart{
	"gitea-default": gitea,
	"gitea-ha":      gitea,
	"grafana":       {"grafana", "https://grafana-community.github.io/helm-charts/", "15.0.0", "grafana/grafana:", "3000"},
	"keycloak":      {"keycloakx", "https://codecentric.github.io/helm-charts/", "7.4.0", "quay.io/keycloak/keycloak:", "8080"},
}

const kubeContext = "kind-teachart"
const fixturePassword = "TeachartFixture42!"

type sample struct {
	chart
	id, project, dir, binary, values string
}

func TestSamples(t *testing.T) {
	mode := os.Getenv("SAMPLES_MODE")
	if mode != "" && mode != "roundtrip" {
		t.Fatalf("unknown SAMPLES_MODE %q, use roundtrip or leave unset", mode)
	}
	ids := []string{"gitea-default", "gitea-ha", "grafana", "keycloak"}
	if selection := strings.TrimSpace(os.Getenv("SAMPLES")); selection != "" {
		ids = strings.Split(selection, ",")
		for i, id := range ids {
			ids[i] = strings.TrimSpace(id)
			if _, ok := charts[ids[i]]; !ok {
				t.Fatalf("unknown sample %q", id)
			}
		}
	}
	if _, err := exec.LookPath("helm"); err != nil && mode == "roundtrip" {
		t.Skip("install Helm and add helm to PATH to run sample round trips")
	}
	if mode == "" {
		for _, tool := range []string{"helm", "docker", "kind", "kubectl"} {
			if _, err := exec.LookPath(tool); err != nil {
				t.Fatalf("install %s and add it to PATH, then run make kind-up", tool)
			}
		}
		if _, err := command(".", "docker", "compose", "version"); err != nil {
			t.Fatalf("install the Docker Compose plugin: %v", err)
		}
		run(t, ".", "docker", "version")
		run(t, ".", "kubectl", "--context", kubeContext, "get", "nodes")
	}
	bin := filepath.Join(t.TempDir(), "teachart")
	run(t, "../..", "go", "build", "-o", bin, ".")
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			values, err := filepath.Abs(filepath.Join(id, "values.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			s := sample{charts[id], id, fmt.Sprintf("tc-%x", rand.Text()[:6]), t.TempDir(), bin, values}
			if mode == "" {
				t.Run("compose", s.compose)
			}
			if t.Run("roundtrip", s.roundtrip) && mode == "" {
				t.Run("kind", s.kind)
			}
		})
	}
}

func command(dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if name == "helm" && args[0] == "lint" {
			stderr.Write(out)
		}
		msg := strings.ReplaceAll(stderr.String(), fixturePassword, "[redacted]")
		return "", fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, msg[max(0, len(msg)-3000):])
	}
	return strings.TrimSpace(string(out)), nil
}

func run(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	out, err := command(dir, name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (s sample) source() []string {
	return []string{s.name, "--repo", s.repo, "--version", s.version, "--namespace", s.project, "-f", s.values}
}

func (s sample) compose(t *testing.T) {
	t.Cleanup(func() {
		if t.Failed() {
			out, err := command(s.dir, "docker", "ps", "-a", "--filter", s.filter(), "--format", "{{.Names}} {{.Status}} {{.Ports}}")
			t.Logf("Compose containers (%v)\n%s", err, out)
		}
		run(t, s.dir, s.binary, "uninstall", "-p", s.project, "--volumes")
	})
	args := append([]string{"install", "-p", s.project, "--publish-all"}, s.source()...)
	run(t, s.dir, s.binary, args...)
	s.verify(t, false)
}

func (s sample) filter() string { return "label=com.docker.compose.project=" + s.project }

func (s sample) kube(args ...string) []string {
	return append([]string{"--context", kubeContext, "-n", s.project}, args...)
}

func (s sample) kind(t *testing.T) {
	run(t, s.dir, "kubectl", "--context", kubeContext, "create", "namespace", s.project)
	t.Cleanup(func() {
		if t.Failed() {
			for _, args := range [][]string{{"get", "pods,svc,pvc", "-o", "wide"}, {"get", "events", "--field-selector=type=Warning"}} {
				out, err := command(s.dir, "kubectl", s.kube(args...)...)
				t.Logf("kind diagnostics (%v)\n%s", err, out)
			}
		}
		run(t, s.dir, "kubectl", "--context", kubeContext, "delete", "namespace", s.project, "--timeout=3m")
	})
	run(t, s.dir, "helm", "install", s.project, "./chart", "--kube-context", kubeContext, "-n", s.project, "--wait", "--timeout", "15m")
	if s.id == "gitea-ha" {
		claims := run(t, s.dir, "kubectl", s.kube("get", "pvc", "-o", `jsonpath={range .items[*]}{.spec.storageClassName} {.status.phase} {.status.accessModes[*]}{"\n"}{end}`)...)
		if !strings.Contains(claims, "teachart-rwx Bound ReadWriteMany") {
			t.Fatalf("missing bound shared Gitea volume\n%s", claims)
		}
	}
	s.verify(t, true)
}
