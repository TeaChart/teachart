//go:build kind || samples

package portforward

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const KubeContext = "kind-teachart"

// The URLs are valid only during check. A refused connection can terminate kubectl even after the pod is Ready.
func Eventually(t *testing.T, timeout, attemptTimeout time.Duration, ns, target string, ports []string, check func(context.Context, map[string]string) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	var last error
	for {
		err := attempt(ctx, attemptTimeout, ns, target, ports, check)
		if err == nil {
			return
		}
		if ctx.Err() != nil && last != nil {
			t.Fatalf("waiting for %s: %v interrupted attempt (%v), last completed attempt: %v", target, ctx.Err(), err, last)
		}
		last = err
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v: %v", target, ctx.Err(), last)
		case <-time.After(3 * time.Second):
		}
	}
}

func attempt(ctx context.Context, timeout time.Duration, ns, target string, ports []string, check func(context.Context, map[string]string) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	kubectl := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "kubectl", append([]string{"--context", KubeContext, "-n", ns}, args...)...)
		cmd.Stderr = os.Stderr
		return cmd
	}
	if service, ok := strings.CutPrefix(target, "svc/"); ok {
		ready, err := kubectl("get", "endpointslices", "-l", "kubernetes.io/service-name="+service,
			"-o", "jsonpath={.items[*].endpoints[?(@.conditions.ready==true)].addresses[*]}").Output()
		if err != nil {
			return fmt.Errorf("get endpoints for %s: %w", target, err)
		}
		if len(ready) == 0 {
			return fmt.Errorf("no ready endpoints for %s", target)
		}
	} else if err := kubectl("wait", "--for=condition=Ready", "--timeout=0s", target).Run(); err != nil {
		return fmt.Errorf("%s is not ready: %w", target, err)
	}

	args := []string{"port-forward", "--address=127.0.0.1", target}
	for _, port := range ports {
		args = append(args, ":"+port)
	}
	cmd := kubectl(args...)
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
	reader := bufio.NewReader(stdout)
	urls := make(map[string]string, len(ports))
	for range ports {
		line, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("port-forward %s: %w", target, err)
		}
		var local int
		var remote string
		if _, err := fmt.Sscanf(line, "Forwarding from 127.0.0.1:%d -> %s", &local, &remote); err != nil {
			return fmt.Errorf("unexpected port-forward output %q", line)
		}
		if len(ports) == 1 {
			// kubectl reports the resolved pod port, which can differ from the requested Service port.
			remote = ports[0]
		}
		urls[remote] = fmt.Sprintf("http://127.0.0.1:%d", local)
	}
	return check(ctx, urls)
}
