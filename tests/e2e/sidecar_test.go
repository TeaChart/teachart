//go:build kind

package e2e

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

const sidecarDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  selector:
    matchLabels: {app: web}
  template:
    metadata:
      labels: {app: web}
    spec:
      initContainers:
        - name: proxy
          image: ` + alpineBase + `
          restartPolicy: Always
          command: [sh, -c, "sleep 3; touch /tmp/ready; exec sleep infinity"]
          startupProbe:
            exec: {command: [test, -f, /tmp/ready]}
            periodSeconds: 1
            failureThreshold: 60
      containers:
        - name: web
          image: ` + alpineBase + `
          command: [sleep, infinity]
`

func TestNativeSidecarRoundTripOnKind(t *testing.T) {
	requireKind(t)
	dir := t.TempDir()
	chart, compose := filepath.Join(dir, "source"), filepath.Join(dir, "compose")
	writeFile(t, filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: sidecar\nversion: 0.1.0\n"))
	writeFile(t, filepath.Join(chart, "templates", "web.yaml"), []byte(sidecarDeployment))
	run(t, exec.Command(buildCLI(t, dir), "convert", chart, "-p", "sidecar", "-o", compose, "--strict"))
	ns := install(t, "sidecar", compose)

	workloads := output(t, kubectl(ns, "get", "deployments,statefulsets,daemonsets,jobs,cronjobs", "-o", "name"))
	if want := "deployment.apps/web"; workloads != want {
		t.Fatalf("installed workloads are %q, want %q", workloads, want)
	}
	run(t, kubectl(ns, "wait", "--for=condition=Ready", "pod", "--all", "--timeout=1m"))

	var pods corev1.PodList
	if err := json.Unmarshal([]byte(output(t, kubectl(ns, "get", "pods", "-o", "json"))), &pods); err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) != 1 {
		t.Fatalf("found %d pods, want 1", len(pods.Items))
	}
	spec, status := pods.Items[0].Spec, pods.Items[0].Status
	if len(spec.InitContainers) != 1 || len(spec.Containers) != 1 {
		t.Fatalf("pod has %d initContainers and %d containers, want 1 of each", len(spec.InitContainers), len(spec.Containers))
	}
	sidecar := spec.InitContainers[0]
	if sidecar.RestartPolicy == nil || *sidecar.RestartPolicy != corev1.ContainerRestartPolicyAlways {
		t.Errorf("initContainer %s does not have restartPolicy Always", sidecar.Name)
	}
	probe := sidecar.StartupProbe
	if probe == nil || probe.Exec == nil || !slices.Equal(probe.Exec.Command, []string{"test", "-f", "/tmp/ready"}) {
		t.Errorf("initContainer %s has startupProbe %v, want the original exec probe", sidecar.Name, probe)
	}
	statuses := slices.Concat(status.InitContainerStatuses, status.ContainerStatuses)
	if len(statuses) != 2 {
		t.Fatalf("pod reports %d container statuses, want 2", len(statuses))
	}
	for _, s := range statuses {
		if s.State.Running == nil || !s.Ready {
			t.Errorf("container %s is not running and ready: %+v", s.Name, s.State)
		}
	}
}
