# CronJobs

English | [简体中文](zh-CN/cronjobs.md) | [日本語](ja/cronjobs.md)

[Back to the homepage](../README.md)

A CronJob becomes a scheduler service `<cronjob>-scheduler` and a task service for each of its containers and init containers. The task services are in their own Compose profile, so `up` does not start them.
At each scheduled time, the scheduler creates new task containers and deletes them when they finish. Installing never runs the task at once. The first run starts at the next scheduled time.
The scheduler's log shows the task output and, with times in UTC, the start, failed attempts and result of each run. For a CronJob named `nightly`:

``` bash
teachart logs nightly-scheduler
```

**The scheduler mounts the Docker socket, which gives it root-equivalent access to the host.** teachart prints a notice for each converted CronJob. The notice does not make `--strict` fail.
If Docker uses another socket path, as rootless Docker does, run `teachart convert`, change the source of the `/var/run/docker.sock` mount in `compose.yaml` and start the project with `docker compose up -d`.
If nothing exists at the mounted socket path, Docker creates an empty directory there. You can remove it once the project no longer uses that path.
If the scheduler cannot reach Docker through the socket when it starts, it writes the reason to its log and exits with an error at once. Docker keeps restarting it, but no task runs.
If Docker becomes unreachable later, the scheduler waits. After about 5 minutes it exits with an error, so that Docker restarts it with the current socket.

| CronJob field | Behavior in Compose |
|---|---|
| `schedule` | Five fields, including names such as `MON` and `?`, or an alias such as `@daily`. With `@every` or an invalid schedule, the whole CronJob is skipped with a warning |
| `timeZone` | UTC if not set, whatever the time zone of the host. Daylight saving time is applied: a time that the clock skips does not run, and a time that occurs twice may run twice. The zone rules are fixed at conversion, so convert or upgrade again after a rule change. The new rules come from the system's time zone data or, if it has none, from a newer teachart build. The converted rules reach to the end of 2049. With an invalid zone, the whole CronJob is skipped with a warning |
| `suspend` | `true` sets the scheduler to 0 replicas (also `scale: 0`), so nothing runs. Set it to `false` and upgrade to resume |
| `concurrencyPolicy` | `Allow` (default) starts a run even if the previous one is still running. `Forbid` skips the new run and logs it. `Replace` stops the previous run first |
| `backoffLimit` | Number of retries after a failure, 6 by default. The delay starts at 10 seconds and doubles up to 6 minutes. Every retry uses new containers, even with `restartPolicy: OnFailure` |
| `activeDeadlineSeconds` | Time limit for the whole run, including retries. When it expires, the task is stopped and the run fails |
| `completions`, `parallelism` | Values above 1 are skipped with a warning. Each run executes the task once. If either is 0, the effect is the same as `suspend: true` |
| `status.podIP` in `env` | The variable is skipped with a warning |
| `livenessProbe` of task containers | No effect, with a notice |
| `startingDeadlineSeconds`, `successfulJobsHistoryLimit`, `failedJobsHistoryLimit` | No effect, without a message |

- If an init container fails, the attempt fails. A retry according to `backoffLimit` starts again from the first init container. Init containers with `restartPolicy: Always` run alongside the task. If one exits, it is not restarted and the run does not fail. A non-zero exit code is written to the scheduler log.
- Runs missed while the scheduler is stopped are not made up.
- Stopping or uninstalling the scheduler also stops a running task. So does an upgrade that recreates the scheduler.
- The scheduler does not have the registry login of the host. For images from private registries, pull the task images on the host beforehand, and again when an upgrade changes them. Run `docker compose --profile '*' pull` in the directory that contains `compose.yaml`, which is `.teachart` after `teachart install`.
- When you install only some services, select `<cronjob>-scheduler` to get the scheduled runs. If another service already has that name, the scheduler gets a suffix. Use the name in the printed notice.

Converting back to Helm restores the original CronJob with its ConfigMaps, Secrets and PVCs. Changes you make to the scheduler or task services in `compose.yaml` are not included.
For this purpose, `compose.yaml` contains the Secrets as the chart defines them, in plain text or base64. Base64 is not encryption. **Treat the file as sensitive.**
