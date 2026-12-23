// Copyright © 2024 TeaChart Authors

package convert

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The stubs keep one task container in the file "container" and fail while the file "outage" exists.
const stubDocker = `#!/bin/sh
if [ "$1" = version ] && [ -e "$STUB_STATE/hang" ]; then exec sleep 10; fi
cd "$STUB_STATE"
if [ -e outage ]; then
  echo x >>failed-calls
  if [ -e recovers ] && [ "$(wc -l <failed-calls)" -ge 5 ]; then rm outage; fi
  exit 1
fi
case $1 in
  ps) cat container 2>/dev/null || true ;;
  rm)
    if [ -e removing ]; then
      rm removing
      echo "removal is already in progress" >&2
      exit 1
    fi
    rm -f container
    ;;
esac
`

const stubCompose = `#!/bin/sh
cd "$STUB_STATE"
for service; do :; done
if [ "$service" = proxy ]; then exit 3; fi
if [ -e container ]; then echo overlap >>starts; fi
first=
if ! [ -e starts ]; then
  first=1
  touch outage
fi
echo start >>starts
echo task >container
if [ -n "$first" ]; then exit 1; fi
rm container
`

// schedulerMain is the part of the script after the functions, without the steps that need a real container.
func schedulerMain(t *testing.T) string {
	t.Helper()
	_, main, _ := strings.Cut(schedulerScript, "\ntrap 'exit 0' TERM INT\n")
	const setup = "connect\nidentify\nlink_project\n"
	require.Equal(t, 1, strings.Count(main, setup))
	return strings.Replace(main, setup, "", 1)
}

func runScheduler(t *testing.T, driver string, states ...string) (output string, state string, err error) {
	t.Helper()
	bin, state := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(stubDocker), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker-compose"), []byte(stubCompose), 0o755))
	for _, name := range states {
		require.NoError(t, os.WriteFile(filepath.Join(state, name), []byte("task\n"), 0o644))
	}
	functions, _, found := strings.Cut(schedulerScript, "\ntrap 'exit 0' TERM INT\n")
	require.True(t, found)
	for old, replacement := range map[string]string{
		"state=/run/teachart": `state="$STUB_STATE/run"`,
		"stop_margin=20":      "stop_margin=1",
		"interval=60":         "interval=2",
		"delay=10":            "delay=0",
	} {
		require.Equal(t, 1, strings.Count(functions, old), old)
		functions = strings.Replace(functions, old, replacement, 1)
	}
	script := filepath.Join(bin, "scheduler.sh")
	require.NoError(t, os.WriteFile(script, []byte(functions+`
project=demo scheduler=nightly-scheduler network=demo_default workdir=/ COMPOSE_FILE= persistent_volumes=
mkdir -p "$runs/first" "$ended"
`+driver+"\n"), 0o644))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// The container ends all processes of the script with it. Here, they are in a session of their own.
	cmd := exec.CommandContext(ctx, "setsid", "sh", script)
	every := fieldValues(1<<60 - 1)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "STUB_STATE="+filepath.ToSlash(state),
		"CRONJOB=nightly", "TASK_PROFILE=cronjob-nightly", "INIT_SERVICES=proxy", "SIDECAR_SERVICES=proxy", "MAIN_SERVICES=nightly",
		"SCHEDULE=* * * * *", "TIME_ZONE=UTC", "ZONE_OFFSETS=0:0", "DAY_MATCH=all", "CONCURRENCY_POLICY=Replace",
		"MINUTES="+every, "HOURS="+every, "DAYS="+every, "MONTHS="+every, "WEEKDAYS="+every,
		"RUN_VOLUMES=", "BACKOFF_LIMIT=1", "ACTIVE_DEADLINE_SECONDS=", "GRACE_PERIOD_SECONDS=0")
	// With a pipe, Run would wait for the background processes that the shell leaves behind.
	log, err := os.Create(filepath.Join(bin, "output"))
	require.NoError(t, err)
	defer func() { _ = log.Close() }()
	cmd.Stdout, cmd.Stderr = log, log
	err = cmd.Run()
	if cmd.Process != nil {
		_ = exec.Command("kill", "-KILL", "--", fmt.Sprintf("-%d", cmd.Process.Pid)).Run()
	}
	out, readErr := os.ReadFile(log.Name())
	require.NoError(t, readErr)
	return string(out), state, err
}

func TestCronJobSchedulerDaemonOutage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs the Linux commands date -d @, setsid and timeout")
	}

	t.Run("retry waits for the original task", func(t *testing.T) {
		output, state, err := runScheduler(t, `(run_task first)`, "recovers")
		require.NoError(t, err, output)
		starts, err := os.ReadFile(filepath.Join(state, "starts"))
		require.NoError(t, err)
		assert.Equal(t, "start\nstart\n", string(starts), output)
		assert.NoFileExists(t, filepath.Join(state, "container"))
		assert.NoDirExists(t, filepath.Join(state, "run", "runs", "first"))
		assert.Equal(t, 1, strings.Count(output, "waiting until its containers and volumes are removed"), output)
		assert.Contains(t, output, "proxy failed with exit code 3")
		assert.Contains(t, output, "run first: succeeded")
	})

	t.Run("run ends while it is being stopped", func(t *testing.T) {
		output, state, err := runScheduler(t, `rm() {
  find "$2" -type f -exec rm -f {} +
  stop_run first "a late request"
  rmdir "$2"
}
(run_task first)`, "starts")
		require.NoError(t, err, output)
		assert.Contains(t, output, "run first: succeeded")
		assert.NoDirExists(t, filepath.Join(state, "run", "runs", "first"))
		assert.NoDirExists(t, filepath.Join(state, "run", "ended", "first"))
	})

	t.Run("shutdown is limited", func(t *testing.T) {
		output, state, err := runScheduler(t, `shut_down`, "outage")
		require.Error(t, err)
		assert.Contains(t, output, "Docker did not remove all tasks in time")
		assert.FileExists(t, filepath.Join(state, "run", "runs", "first", "stop"))
	})

	t.Run("scheduler exits after a long outage", func(t *testing.T) {
		output, state, err := runScheduler(t, schedulerMain(t))
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit, output)
		assert.Equal(t, 1, exit.ExitCode(), output)
		assert.Contains(t, output, "Docker has been unreachable")
		assert.Contains(t, output, ": replaces run ")
		starts, err := os.ReadFile(filepath.Join(state, "starts"))
		require.NoError(t, err)
		assert.Equal(t, "start\n", string(starts), output)
		assert.FileExists(t, filepath.Join(state, "container"))
	})

	t.Run("successful check resets the count", func(t *testing.T) {
		output, _, err := runScheduler(t, `unreachable=0
fail_checks() { touch "$STUB_STATE/outage"; for n in 1 2 3 4; do check_docker; done; }
fail_checks
rm "$STUB_STATE/outage"
check_docker
fail_checks
echo still scheduling
check_docker
echo not reached`)
		require.Error(t, err)
		assert.Contains(t, output, "still scheduling")
		assert.Contains(t, output, "Docker has been unreachable")
		assert.NotContains(t, output, "not reached")
	})

	t.Run("signal interrupts the check", func(t *testing.T) {
		start := time.Now()
		output, _, err := runScheduler(t, `MINUTES=
(sleep 4; kill -TERM $$) &
`+schedulerMain(t), "hang")
		require.NoError(t, err, output)
		assert.Contains(t, output, "stopping the scheduler")
		assert.Less(t, time.Since(start), 9*time.Second)
	})

	t.Run("start waits for a removal in progress", func(t *testing.T) {
		output, state, err := runScheduler(t, `remove_leftovers`, "container", "removing")
		require.NoError(t, err, output)
		assert.NoFileExists(t, filepath.Join(state, "container"))
	})

	t.Run("start fails without Docker", func(t *testing.T) {
		output, _, err := runScheduler(t, `sleep() { :; }; remove_leftovers; echo scheduling`, "outage")
		require.Error(t, err)
		assert.Contains(t, output, "cannot remove what an earlier run left behind: cannot list containers and volumes")
		assert.NotContains(t, output, "scheduling")
	})
}
