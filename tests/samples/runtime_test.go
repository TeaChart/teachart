//go:build samples

package samples_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/yp05327/teachart/tests/internal/portforward"
)

type runtime struct {
	sample
	kind bool
}

func eventually(t *testing.T, timeout time.Duration, check func() error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s: %v", timeout, err)
		}
		time.Sleep(3 * time.Second)
	}
}

func (s sample) verify(t *testing.T, kind bool) {
	r := runtime{s, kind}
	count := 1
	if s.id == "gitea-ha" {
		count = 2
	}
	web := r.instances(t, s.image, count)
	for _, instance := range web {
		r.verifyWeb(t, instance)
		t.Logf("%s passed readiness and administrator login", instance)
		if s.id == "gitea-ha" {
			eventually(t, time.Minute, func() error {
				cmd := exec.CommandContext(t.Context(), "docker", "logs", "--tail=200", instance)
				if kind {
					cmd = exec.CommandContext(t.Context(), "kubectl", s.kube("logs", instance, "--tail=200")...)
				}
				logs, err := cmd.CombinedOutput()
				if err != nil {
					return fmt.Errorf("read %s logs: %w", instance, err)
				}
				if !strings.Contains(string(logs), "/api/v1/user") {
					return fmt.Errorf("no login request in access log for %s", instance)
				}
				return nil
			})
		}
	}
	if s.id == "gitea-ha" {
		r.checkHA(t, web)
	}
}

func (r runtime) instances(t *testing.T, image string, expected int) []string {
	t.Helper()
	var ids []string
	eventually(t, 5*time.Minute, func() error {
		var list string
		if r.kind {
			list = run(t, r.dir, "kubectl", r.kube("get", "pods", "--field-selector=status.phase=Running", "-o", "custom-columns=NAME:.metadata.name,IMAGE:.spec.containers[*].image", "--no-headers")...)
		} else {
			list = run(t, r.dir, "docker", "ps", "--filter", r.filter(), "--format", "{{.ID}} {{.Image}} {{.Ports}}")
		}
		ids = nil
		for line := range strings.SplitSeq(list, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || !strings.Contains(fields[1], image) {
				continue
			}
			// Gitea init containers use the same image as the HTTP server.
			if !r.kind && image == r.image && !strings.Contains(line, "->"+r.port+"/tcp") {
				continue
			}
			ids = append(ids, fields[0])
		}
		if len(ids) != expected {
			return fmt.Errorf("expected %d running instances of %s, found %d\n%s", expected, image, len(ids), list)
		}
		return nil
	})
	return ids
}

func (r runtime) verifyWeb(t *testing.T, id string) {
	t.Helper()
	const timeout = 8 * time.Minute
	ports := []string{r.port}
	management := r.port
	requests := 2
	if r.id == "keycloak" {
		management = "9000"
		ports = append(ports, management)
		requests = 8
	}
	if r.kind {
		attemptTimeout := 20*time.Second + time.Duration(requests)*client.Timeout
		portforward.Eventually(t, timeout, attemptTimeout, r.project, "pod/"+id, ports, func(ctx context.Context, forward portforward.Forward) error {
			return r.checkWeb(ctx, forward.URLs[r.port], forward.URLs[management])
		})
		return
	}
	eventually(t, timeout, func() error {
		// Docker assigns new ephemeral ports when a replica restarts.
		web, err := r.dockerEndpoint(id, r.port)
		if err != nil {
			return err
		}
		health, err := r.dockerEndpoint(id, management)
		if err != nil {
			return err
		}
		return r.checkWeb(t.Context(), web, health)
	})
}

func (r runtime) dockerEndpoint(id, port string) (string, error) {
	ports, err := command(r.dir, "docker", "port", id, port+"/tcp")
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(ports, "\n")
	_, hostPort, err := net.SplitHostPort(strings.TrimSpace(first))
	if err != nil {
		return "", err
	}
	return "http://127.0.0.1:" + hostPort, nil
}

func (r runtime) exec(id string, args ...string) (string, error) {
	if r.kind {
		return command(r.dir, "kubectl", append(r.kube("exec", id, "--"), args...)...)
	}
	return command(r.dir, "docker", append([]string{"exec", id}, args...)...)
}

const replication = `export PGPASSWORD="${POSTGRES_POSTGRES_PASSWORD:?missing PostgreSQL administrator password}"
exec psql -XAtw -h 127.0.0.1 -U postgres -d postgres -c "SELECT count(*) FROM pg_stat_replication WHERE state = 'streaming' AND NOT pg_is_in_recovery()"`

func (r runtime) checkHA(t *testing.T, web []string) {
	db := r.instances(t, "postgresql-repmgr:", 3)
	eventually(t, 5*time.Minute, func() error {
		for _, id := range db {
			count, err := r.exec(id, "sh", "-ec", replication)
			if err != nil {
				return err
			}
			if count == "2" {
				t.Logf("PostgreSQL primary %s has two streaming replicas", id)
				return nil
			}
		}
		return fmt.Errorf("no PostgreSQL primary with two streaming replicas in %v", db)
	})
	cache := r.instances(t, "valkey-cluster:", 6)
	eventually(t, 2*time.Minute, func() error {
		info, err := r.exec(cache[0], "valkey-cli", "cluster", "info")
		if err != nil {
			return err
		}
		if !strings.Contains(info, "cluster_state:ok") {
			return fmt.Errorf("Valkey cluster unhealthy: %s", info)
		}
		return nil
	})
	t.Log("Valkey cluster_state:ok")
	var pageErr error
	if r.kind {
		run(t, r.dir, "kubectl", r.kube("delete", "pod", web[0], "--timeout=2m")...)
		portforward.Eventually(t, time.Minute, 20*time.Second+client.Timeout, r.project, "pod/"+web[1], []string{r.port}, func(ctx context.Context, forward portforward.Forward) error {
			pageErr = giteaPage(ctx, forward.URLs[r.port])
			if errors.Is(pageErr, errNoResponse) && forward.Exited(ctx) {
				return pageErr
			}
			return nil
		})
	} else {
		run(t, r.dir, "docker", "stop", web[0])
		endpoint, err := r.dockerEndpoint(web[1], r.port)
		if err != nil {
			t.Fatal(err)
		}
		pageErr = giteaPage(t.Context(), endpoint)
	}
	if pageErr != nil {
		t.Fatalf("surviving replica %s after stopping %s: %v", web[1], web[0], pageErr)
	}
	t.Logf("%s still serves Gitea after stopping %s", web[1], web[0])
}
