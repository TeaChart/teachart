//go:build kind

package e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	alpineBase  = "alpine:3.25.1"
	glibcBase   = "debian:bookworm-slim"
	projectName = "com.docker.compose.project"
	serviceName = "com.docker.compose.service"
)

type composeProject struct {
	name  string
	dir   string
	cli   string
	chart string
}

func newComposeProject(t *testing.T, chart string) *composeProject {
	t.Helper()
	dir := t.TempDir()
	p := &composeProject{
		name:  "teachart-e2e-" + strings.ToLower(rand.Text()[:10]),
		dir:   dir,
		cli:   buildCLI(t, dir),
		chart: chart,
	}
	t.Cleanup(func() {
		if t.Failed() {
			p.diagnostics(t)
		}
		run(t, p.teachart("uninstall", "--volumes", "--timeout", "1"))
	})
	return p
}

func newProbeProject(t *testing.T, containers ...corev1.Container) *composeProject {
	t.Helper()
	p := newComposeProject(t, filepath.Join(t.TempDir(), "chart"))
	writeFile(t, filepath.Join(p.chart, "Chart.yaml"), []byte("apiVersion: v2\nname: probes\nversion: 0.1.0\n"))
	for _, ctr := range containers {
		labels := map[string]string{"app": ctr.Name}
		manifest, err := json.Marshal(appsv1.Deployment{
			TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
			ObjectMeta: metav1.ObjectMeta{Name: ctr.Name},
			Spec: appsv1.DeploymentSpec{
				Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{ctr}},
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(p.chart, "templates", ctr.Name+".yaml"), manifest)
	}
	return p
}

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func buildProbeImage(t *testing.T, base string) string {
	t.Helper()
	dir := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "probe-server"), "../data/probe-server")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	run(t, build)
	image := "teachart-e2e-probe-server:" + strings.ToLower(rand.Text()[:10])
	run(t, exec.Command("docker", "build", "--build-arg", "BASE="+base, "-t", image,
		"-f", "../data/probe-server/Dockerfile", dir))
	t.Cleanup(func() { run(t, exec.Command("docker", "image", "rm", "--force", image)) })
	return image
}

func (p *composeProject) teachart(args ...string) *exec.Cmd {
	cmd := exec.Command(p.cli, append(args, "-p", p.name)...)
	cmd.Dir = p.dir
	return cmd
}

type healthCheck struct {
	Start    time.Time
	End      time.Time
	ExitCode int
	Output   string
}

type containerState struct {
	Name  string
	State struct {
		Status    string
		StartedAt time.Time
		Health    *struct {
			Status        string
			FailingStreak int
			Log           []healthCheck
		}
	}
	HostConfig struct {
		ReadonlyRootfs bool
		CapDrop        []string
	}
}

func (c containerState) health() string {
	if c.State.Health == nil {
		return "none"
	}
	return c.State.Health.Status
}

func (p *composeProject) containers(filters ...string) ([]containerState, error) {
	args := []string{"ps", "--all", "--quiet", "--filter", "label=" + projectName + "=" + p.name}
	for _, filter := range filters {
		args = append(args, "--filter", filter)
	}
	ids, err := exec.Command("docker", args...).Output()
	if err != nil || len(bytes.TrimSpace(ids)) == 0 {
		return nil, err
	}
	out, err := exec.Command("docker", append([]string{"inspect"}, strings.Fields(string(ids))...)...).Output()
	if err != nil {
		return nil, err
	}
	var states []containerState
	return states, json.Unmarshal(out, &states)
}

func (p *composeProject) container(t *testing.T, service string) containerState {
	t.Helper()
	states, err := p.containers("label=" + serviceName + "=" + service)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 {
		t.Fatalf("service %s has %d containers, want 1", service, len(states))
	}
	return states[0]
}

func (p *composeProject) diagnostics(t *testing.T) {
	t.Helper()
	states, err := p.containers()
	if err != nil {
		t.Logf("list containers: %v", err)
	}
	for _, state := range states {
		health, _ := json.MarshalIndent(state.State.Health, "", "  ")
		logs, err := exec.Command("docker", "logs", "--tail", "50", strings.TrimPrefix(state.Name, "/")).CombinedOutput()
		t.Logf("%s is %s\nhealth: %s\nlogs (%v):\n%s", state.Name, state.State.Status, health, err, logs)
	}
}

// waitForHealth fails as soon as the container reaches the opposite result.
func (p *composeProject) waitForHealth(t *testing.T, service, want string, observe func(containerState)) containerState {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		state := p.container(t, service)
		if observe != nil {
			observe(state)
		}
		got := state.health()
		if got == want {
			return state
		}
		if got != "starting" {
			t.Fatalf("service %s is %s, want %s", service, got, want)
		}
		if state.State.Status != "running" {
			t.Fatalf("service %s is %s before it became %s", service, state.State.Status, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("service %s is still %s, want %s", service, got, want)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func probeServer(name, image string, handler corev1.ProbeHandler, args ...string) corev1.Container {
	return corev1.Container{
		Name:  name,
		Image: image,
		Args:  args,
		Ports: []corev1.ContainerPort{{Name: "probe", ContainerPort: 8080}},
		LivenessProbe: &corev1.Probe{
			ProbeHandler:     handler,
			PeriodSeconds:    2,
			TimeoutSeconds:   5,
			FailureThreshold: 5,
		},
	}
}

func httpProbe(path string) corev1.ProbeHandler {
	return corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString("probe")}}
}

func TestProbeImages(t *testing.T) {
	nonRoot := &corev1.SecurityContext{RunAsUser: new(int64(65532)), RunAsGroup: new(int64(65532))}
	var containers []corev1.Container
	for _, base := range []struct{ name, image string }{
		{"scratch", "scratch"},
		{"glibc", glibcBase},
		{"alpine", alpineBase},
	} {
		image := buildProbeImage(t, base.image)
		root := probeServer(base.name+"-root", image, httpProbe("/"))
		user := probeServer(base.name+"-user", image, httpProbe("/"))
		user.SecurityContext = nonRoot
		containers = append(containers, root, user)
	}
	p := newProbeProject(t, containers...)
	run(t, p.teachart("install", p.chart, "--strict"))
	for _, ctr := range containers {
		p.waitForHealth(t, ctr.Name, "healthy", nil)
	}
}

func TestProbeProtocols(t *testing.T) {
	image := buildProbeImage(t, "scratch")
	const host = "probe.example.com"
	https, h2c, requiredHost := httpProbe("/"), httpProbe("/"), httpProbe("/")
	https.HTTPGet.Scheme = corev1.URISchemeHTTPS
	h2c.HTTPGet.Protocol = new(corev1.HTTPProtocolHTTP2)
	requiredHost.HTTPGet.HTTPHeaders = []corev1.HTTPHeader{{Name: "Host", Value: host}}
	containers := []corev1.Container{
		probeServer("container-ip", image, httpProbe("/"), "-container-ip"),
		probeServer("https", image, https, "-protocol", "https"),
		probeServer("h2c", image, h2c, "-protocol", "h2c"),
		probeServer("tcp", image, corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(8080)}}, "-protocol", "tcp"),
		probeServer("required-host", image, requiredHost, "-require-host", host),
		probeServer("redirect", image, httpProbe("/redirect")),
		probeServer("endless", image, httpProbe("/endless")),
	}
	p := newProbeProject(t, containers...)
	run(t, p.teachart("install", p.chart, "--strict"))
	for _, ctr := range containers {
		p.waitForHealth(t, ctr.Name, "healthy", nil)
	}
}

func TestProbeIsolation(t *testing.T) {
	ctr := probeServer("isolated", buildProbeImage(t, glibcBase), httpProbe("/"))
	const proxy = "http://127.0.0.1:1"
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		ctr.Env = append(ctr.Env, corev1.EnvVar{Name: name, Value: proxy})
	}
	// The musl loader fails if it picks up these glibc libraries, but silently ignores missing ones,
	// which allows listing the paths of both architectures. The static server ignores them all.
	ctr.Env = append(ctr.Env,
		corev1.EnvVar{Name: "LD_PRELOAD", Value: "/lib/x86_64-linux-gnu/libm.so.6:/lib/aarch64-linux-gnu/libm.so.6"},
		corev1.EnvVar{Name: "LD_LIBRARY_PATH", Value: "/lib/x86_64-linux-gnu:/lib/aarch64-linux-gnu"})
	ctr.SecurityContext = &corev1.SecurityContext{
		ReadOnlyRootFilesystem: new(true),
		Capabilities:           &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
	p := newProbeProject(t, ctr)
	out := filepath.Join(p.dir, "compose")
	run(t, p.teachart("convert", p.chart, "--strict", "-o", out))
	// teachart does not convert readOnlyRootFilesystem, so Compose adds it from a second file.
	override := filepath.Join(p.dir, "read-only.yaml")
	writeFile(t, override, []byte("services:\n  isolated:\n    read_only: true\n"))
	run(t, exec.Command("docker", "compose", "-p", p.name, "-f", filepath.Join(out, "compose.yaml"), "-f", override, "up", "--detach"))
	state := p.waitForHealth(t, "isolated", "healthy", nil)
	if !state.HostConfig.ReadonlyRootfs || strings.Join(state.HostConfig.CapDrop, ",") != "ALL" {
		t.Fatalf("container was not restricted: %+v", state.HostConfig)
	}
}

func TestProbeStartupAndFailure(t *testing.T) {
	image := buildProbeImage(t, "scratch")
	slow := probeServer("slow", image, httpProbe("/"), "-delay", "12s")
	slow.LivenessProbe.PeriodSeconds, slow.LivenessProbe.FailureThreshold = 1, 2
	slow.StartupProbe = &corev1.Probe{ProbeHandler: httpProbe("/"), PeriodSeconds: 2, FailureThreshold: 20}
	failing := probeServer("failing", image, httpProbe("/error"))
	failing.LivenessProbe.PeriodSeconds, failing.LivenessProbe.FailureThreshold = 1, 3
	p := newProbeProject(t, slow, failing)

	// Polling can miss a short unhealthy state, but the event stream cannot.
	var events bytes.Buffer
	stream := exec.Command("docker", "events", "--since", fmt.Sprint(time.Now().Unix()),
		"--filter", "label="+projectName+"="+p.name, "--filter", "label="+serviceName+"=slow",
		"--filter", "event=health_status", "--format", "{{.Action}}")
	stream.Stdout = &events
	if err := stream.Start(); err != nil {
		t.Fatal(err)
	}
	stopStream := sync.OnceFunc(func() {
		_ = stream.Process.Kill()
		_ = stream.Wait()
	})
	t.Cleanup(stopStream)
	run(t, p.teachart("install", p.chart, "--strict"))
	var checkFailed bool
	p.waitForHealth(t, "slow", "healthy", func(state containerState) {
		if state.State.Health == nil {
			return
		}
		for _, check := range state.State.Health.Log {
			checkFailed = checkFailed || check.ExitCode != 0
		}
	})
	if !checkFailed {
		t.Fatal("service slow became healthy without a failed check, so its delay was not tested")
	}
	time.Sleep(time.Second)
	stopStream()
	if got := strings.TrimSpace(events.String()); got != "health_status: healthy" {
		t.Fatalf("service slow had health events %q, want only healthy", got)
	}

	state := p.waitForHealth(t, "failing", "unhealthy", nil)
	if state.State.Health.FailingStreak < 3 {
		t.Fatalf("service failing became unhealthy after %d failed checks, want 3", state.State.Health.FailingStreak)
	}
}
