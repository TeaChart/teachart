# Use standard Helm charts

English | [简体中文](zh-CN/helm-charts.md) | [日本語](ja/helm-charts.md)

[Back to the homepage](../README.md)

Besides TeaChart's own charts, `teachart` can use standard Helm charts.
The chart is rendered with Helm's engine (the result is the same as `helm template`),
then the Kubernetes resources are converted to a docker compose project.
No `helm` binary and no Kubernetes cluster is needed, only Docker.

## Chart type

If `Chart.yaml` has an `apiVersion` field, the chart is a standard Helm chart.
Otherwise it is a TeaChart chart, which works as described in [Install and manage charts](usage.md).
`install`, `template`, `convert` and `lint` accept `--chart-type auto|helm|teachart` (default `auto`) to specify the chart type. `show chart` and `show values` inherit this flag from `show`.
With `install`, `template`, `convert` and `lint`, forcing the wrong type fails with an error saying the chart type may be wrong. `show chart` and `show values` print the file with any valid type.

## Chart sources

``` bash
# local directory or .tgz file
teachart convert ./mychart
teachart convert ./mychart-0.1.0.tgz
# Helm repository, --version is a version constraint (latest by default)
teachart convert --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0
# OCI registry
teachart convert oci://ghcr.io/stefanprodan/charts/podinfo --version 6.5.0
# git repository added by `teachart repo add` (existing behaviour)
teachart install REPO_NAME
# chart in a subdirectory of that repository
teachart install REPO_NAME//charts/web
```

- When you name the chart in the command (`install`, `template`, `convert`, `show`),
  an existing local path is always used as a path.
  To use a git repository with the same name, write the bare name without `./`
  and make sure there is no directory with that name in the current directory.
  Likewise, `demo//charts/web` means the local directory `demo/charts/web` if it exists.
- `upgrade`, `diff` and `status --check-updates` use the source recorded at install time. A file or directory
  with the same name, such as a data directory created by the chart, does not affect them.
- `--repo` and an `oci://` address are mutually exclusive.
- `--username` and `--password` are used for both Helm repositories and OCI registries.
  For OCI, credentials saved by `helm registry login` or `docker login` are used too.
  An `oci://` address that contains credentials is rejected.
- Subchart dependencies are used from the `charts/` directory.
  Dependencies declared in `Chart.yaml` but not downloaded yet are fetched automatically,
  like `helm dependency build`. `condition` and `tags` work as in Helm.

## Commands

``` bash
# write compose.yaml and files/ to ./demo-compose (or the directory given by -o)
teachart convert ./mychart -p demo
teachart convert ./mychart -p demo -o ./out --force
# print the compose YAML, or the rendered Kubernetes manifests
teachart template ./mychart -p demo
teachart template ./mychart -p demo --show-manifests
# run and remove the chart as a compose project
teachart install ./mychart -p demo --publish-all
teachart uninstall -p demo
# convert without starting containers, and report everything that is skipped
teachart lint ./mychart -p demo
```

- `convert` writes `compose.yaml` and the config/secret files it references (in `files/`, next to `compose.yaml`),
  so the directory can be copied anywhere and used with `docker compose up`.
  The default output directory is `./<release>-compose`.
  It fails if the directory exists and is not empty, unless `--force` is set.
  Warnings are written to stderr. The last line on stdout is the output directory.
  For charts with Jobs that run only on upgrade, it also prints the commands to run them, see [Hook Jobs](#hook-jobs).
- `-p/--project-name` is both the Helm release name and the compose project name.
  `--namespace` (default `default`) and `--kube-version` set `.Release.Namespace` and `.Capabilities.KubeVersion`.
- `--strict` makes any skipped resource or field fail with a non-zero exit code. Nothing is written or started.
- `--set`, `--set-string`, `--set-file`, `--set-json`, `--set-literal` and `-f` work as usual,
  and values are validated by `values.schema.json`.
- `install` writes the result to `.teachart` and runs `docker compose up`.
  `NOTES.txt` is printed after the installation. `uninstall` works the same as for TeaChart charts.
- The converted project is validated with compose's loader before it is written or started.

## Hook Jobs

teachart runs Jobs with these `helm.sh/hook` values. An install Job is one with `pre-install` or `post-install`, an upgrade Job one with `pre-upgrade` or `post-upgrade`.

| Hook | Runs on | When |
|---|---|---|
| `pre-install` | `install` | Before the other services start. The order of several such Jobs is not fixed |
| `post-install` | `install` | Together with the other services |
| `pre-upgrade` | `upgrade` | Before the new version starts, while the old containers keep running |
| `post-upgrade` | `upgrade` | After the new version has started |

A Job with both install hooks runs once per install, before the other services. A Job with both upgrade hooks runs before and after the new version starts. Jobs without a hook start with the other services on every `install`, `upgrade` and `rollback`.

**Changes since `v0.1.0`:**

- Upgrade Jobs, which used to be skipped, now run on `teachart upgrade`.
- Jobs with only install hooks no longer rerun on upgrade and rollback.

`teachart upgrade` proceeds in this order, even if only values change:

1. Write the new files, then run the `pre-upgrade` Jobs one at a time, by `helm.sh/hook-weight` from low to high and then by name. A missing or invalid weight counts as 0.
2. When all of them have succeeded, start the other services. With `--wait`, wait until they are ready.
3. Run the `post-upgrade` Jobs in the same way. Only when all have succeeded is the upgrade recorded as successful.

If a Job fails, the upgrade stops at once and exits with a non-zero code. The error names the Job and the hook, and the exit code if the Job exited. Once an upgrade Job has started, the error of a failed upgrade also points out that changes made by upgrade Jobs are not undone.

- After a failed `pre-upgrade` Job, the old containers keep running, but mounted configuration directories already have the new content.
- After a failed `post-upgrade` Job, the new version keeps running unless you roll back.
- To return to the previous version, see [History and rollback](upgrade-rollback.md#history-and-rollback). To retry, run `upgrade` again. It starts from the first Job, so **migrations must be safe to repeat**.

Options and details:

- If you select services, on `upgrade` or earlier on `install`, all `pre-upgrade` Jobs run, but only the selected `post-upgrade` Jobs. A notice lists the others. If only hook Jobs are selected, no other services are started. `install` rejects the name of a Job with only upgrade hooks.
- `upgrade --no-start` does not run upgrade Jobs and prints a notice.
- `--wait-timeout` limits each upgrade Job separately, even without `--wait`. Pulling images and creating containers do not count. Without it, there is no limit. On a timeout or Ctrl+C, the current Job is stopped and the upgrade fails.
- Each Job is tried once, whatever its `backoffLimit`. Upgrade Jobs do not wait for other services of the project.
- If an upgrade Job also has an install hook, its init containers are retried until they succeed, unless its `restartPolicy` is `Never`. Set `--wait-timeout` for such Jobs.
- Upgrade Jobs use the existing network. A changed network configuration applies when the new version starts. If a sidecar of a hook Job still uses a network that must be recreated, teachart stops it with a warning, and it stays stopped until its Job runs again. Sidecars are also stopped when their upgrade Job fails, times out or is interrupted.
- The container of an upgrade Job is kept until its next run or the uninstall, so `teachart logs <service>` shows its output. `helm.sh/hook-delete-policy` has no effect in Compose.
- If several ConfigMaps, Secrets or PVCs have the same name, a hook Job uses the one that shares its hook, then the one without a hook, then one with another install or upgrade hook.
- Templates are always rendered as an install, so a Job that the chart renders only when `.Release.IsUpgrade` is true does not run.

In a project exported with `teachart convert`, run the Jobs with only upgrade hooks yourself. Use the printed commands in their order and stop if one fails, for example:

``` bash
docker compose run --rm pre-migrate
docker compose up -d
docker compose run --rm post-migrate
```

For a Job with several main containers, the printed command is `docker compose up --abort-on-container-failure` with all their services.
Jobs that also have an install hook are not run separately, because `docker compose up` starts them. It reruns all Jobs with an install hook every time.
As with CronJobs, `compose.yaml` contains the Secrets of Jobs with only upgrade hooks and of install Jobs saved for Helm as described below, and also every Secret with a hook. Treat it as sensitive.

Converting back to Helm restores Jobs with only upgrade hooks as their original hook Jobs. If any install Job of the chart names a ServiceAccount other than `default`, all its install Jobs are restored too, with their accounts, hooks, weights and delete policies and the ordinary ConfigMaps, Secrets and PVCs they use.

- Changes to the services of restored Jobs in the Compose project are not included.
- Helm does not delete hook resources on `helm uninstall`, so restored Jobs and hook ServiceAccounts can remain, as with the original chart.

None of the install Jobs are restored in these cases. They then become initContainers or Jobs without a hook, see the [mapping in "Convert compose to Helm"](compose-to-helm.md#mapping):

- A `pre-install` Job needs a ServiceAccount, ConfigMap, Secret or PVC that the chart contains only without a `pre-install` hook. Optional references do not count.
- A `pre-install` Job shares a PVC that the chart does not contain with an application. The converted chart creates this PVC as an ordinary resource, too late for the Job.
- An install Job is outside the release namespace.
- Restoring would put two resources of the same name from different namespaces, such as PVCs or ConfigMaps, into the chart, which the conversion rejects. If PVC names still clash without restoring, the conversion fails, see [Compose → Helm](unsupported.md#compose--helm).
- The Compose project was written by hand or generated by an older version of teachart.

Such a Job can lose its ServiceAccount or start when the account is not available. teachart warns about both, and `--strict` fails, see [Compose → Helm](unsupported.md#compose--helm) under unsupported features.
