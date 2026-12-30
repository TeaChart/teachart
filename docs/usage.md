# Install and manage charts

English | [简体中文](zh-CN/usage.md) | [日本語](ja/usage.md)

[Back to the homepage](../README.md)

## Inspect and install a chart

Both standard Helm charts and TeaChart charts support `show`, service selection, install records, `status`, `list`, `logs`, `diff`, `upgrade`, `history` and `rollback`.
`show chart` prints `Chart.yaml` and `show values` prints the default `values.yaml`. Edit a copy and pass it to `install` with `--values` (`-f`), or override individual values with `--set`.
`show versions` lists the versions you can pass to `--version`, see [Check for new versions](#check-for-new-versions).
For Git charts, `--commit` selects a commit and takes precedence over `--version` (`-v`) on `show chart`, `show values`, `template`, `convert`, `install`, `diff` and `upgrade`. Supply authentication flags again when needed.

``` bash
teachart show versions REPO_NAME
teachart show chart REPO_NAME --version v1.2.3
teachart show values REPO_NAME --commit COMMIT_SHA > values.yaml
teachart install REPO_NAME --commit COMMIT_SHA -f values.yaml
teachart install REPO_NAME --set image=nginx:alpine
```

Use `install REPO_NAME [SERVICE...]` to start selected Compose services and their dependencies. With `--dir`, all positional arguments are service names. `uninstall [SERVICE...]` removes the named services. Omit service names to install or uninstall the whole project.

``` bash
teachart install REPO_NAME web worker
teachart install --dir ./demo web
teachart uninstall worker
```

## Compose options

For `install`, `upgrade` and `rollback`, `--pull` accepts `always`, `missing`, `never` or `policy` (default, respect each service's `pull_policy`). `--quiet-pull` hides progress. Repeat `--scale` to set replica counts. `--wait` waits for running or healthy services, with `--wait-timeout` in seconds.

``` bash
teachart install REPO_NAME --pull missing --quiet-pull --scale web=2 --scale worker=3 --wait --wait-timeout 90
```

When `--scale` names a main service converted from a Helm chart, the other containers of its pod follow:

- Native sidecars get the same count. A regular init container at 0 is raised to 1 and runs once before the main service starts, even with several replicas. With the main service at 0, all of them are 0.
- A value given explicitly for an init container or sidecar wins, including 0.
- In a pod with several regular containers, name each one, as they do not follow each other. Sidecars take the highest count among them, and init containers run if any is above 0.
- CronJobs and TeaChart charts have no following: only the named services change.

`--scale` values are not saved. Pass them again on the next deployment.

Use `--no-start` to create containers without starting them. `--no-recreate` keeps existing containers and conflicts with both `--force-recreate` (replace unchanged containers too) and `--always-recreate-deps` (replace dependencies). `--renew-anon-volumes` (`-V`) creates fresh anonymous volumes.

``` bash
teachart install REPO_NAME --no-start --no-recreate
teachart install REPO_NAME --force-recreate --always-recreate-deps --renew-anon-volumes
```

On `install`, `upgrade`, `rollback` and `uninstall`, `--timeout` (`-t`) sets the shutdown timeout in seconds and `--remove-orphans` removes containers for services absent from the Compose file.
On uninstall, `--rmi local` removes images without custom tags (`all` removes all service images). `--volumes` (`-v`) deletes declared named volumes and attached anonymous volumes **including their data**. `--clean-temp=false` keeps the generated files.

``` bash
teachart uninstall --timeout 30 --remove-orphans --rmi local --volumes --clean-temp=false
```

## Manage an installation

Keep the temporary directory (by default, `.teachart` in the working directory). It contains the generated Docker Compose YAML files, the install record and the revision history.
Each successful `install`, `upgrade` or `rollback` saves the install record at `<temp dir>/teachart-release.json` (default `.teachart/teachart-release.json`, mode `0600`).
It stores the chart, version or commit, and your values. Repository credentials passed via authentication flags are never saved.

Files in the temporary directory may contain passwords, so TeaChart sets the directory to mode `0700`. Generated files keep their own modes, such as `0644` for YAML files; the directory is what keeps other users out.
An existing project is tightened at its next `install`, `upgrade` or `rollback`. Until then, you can run `chmod 700 .teachart` yourself. If you use `--temp-dir-name`, run it on that directory instead.
On Windows, or on mounts without Unix permissions such as `/mnt/c` in WSL by default, mode `0700` may have no effect and the system's own permissions apply.

`status` reads the record and shows the current chart and container states. If the latest operation failed or was interrupted, it also shows that revision. `list` (`ls`) shows TeaChart projects on this machine.
Add `--check-updates` to `status` to [check for a newer chart version](#check-for-new-versions).
`logs` shows all services or just the ones you name. Follow output with `--follow` (`-f`), limit lines per container with `--tail` (`-n`) or select a time range with `--since` and `--until`. Use `--timestamps` (`-t`) for timestamps, `--no-color` for plain output and `--no-log-prefix` to hide container prefixes.

``` bash
teachart status
teachart status --check-updates
teachart list
teachart logs web --follow --tail 50 --timestamps
teachart logs --since 1h --until 10m --no-color --no-log-prefix
```

`upgrade` reuses the recorded chart, version or commit, service selection and values unless overridden. Use `--reset-values` to discard saved values before applying new ones. Orphan removal defaults to `true` on upgrade and rollback. Add `--dry-run` to [preview the changes](upgrade-rollback.md#preview-an-upgrade) without upgrading.
For standard Helm charts, it also runs the chart's upgrade Jobs, such as database migrations, see [Hook Jobs](helm-charts.md#hook-jobs).

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

A full uninstall also deletes the install record and the history, even with `--clean-temp=false`. Uninstalling services by name keeps both.
Without `-p`, both kinds of uninstall use the project name in the install record. A different name is an error and changes nothing. Other commands, such as `status`, `upgrade` and `rollback`, default to the directory name.

``` bash
teachart uninstall
```

You can use `-h` flag to check more optional flags which are not mentioned here.

## Check for new versions

`teachart show versions CHART` lists the versions of a chart, and `teachart status --check-updates` checks whether the installed chart has a newer one. Both only query the source: they never upgrade anything or change your repositories, install record or project files.

``` text
$ teachart show versions demo --devel
VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v1.0.5
v1.0.0
```

Pre-releases are hidden by default, and `--devel` includes them. `CHART` takes any [chart source](helm-charts.md#chart-sources), and `--dir` works too. `show versions` rejects `--version`, `--commit` and `--chart-type`.

``` bash
teachart show versions demo
teachart show versions --repo https://stefanprodan.github.io/podinfo podinfo
teachart show versions oci://ghcr.io/stefanprodan/charts/podinfo --devel
```

`status --check-updates` adds the result after the installation details, before the containers:

``` text
$ teachart status --check-updates
...
Chart version: 6.5.0
...
Latest version: 6.7.1
Update available: 6.5.0 -> 6.7.1, run `teachart upgrade --version 6.7.1`
```

Otherwise it prints `Up to date`, or `Cannot tell whether an update is available` with the reason. Add `--devel` to consider pre-releases as well.

The suggested command records that version, so a later plain `teachart upgrade` stays on it. To follow the newest version again, run `teachart upgrade --version latest`.

| Source | `show versions` | `status --check-updates` |
| --- | --- | --- |
| Git | Remote tags that are valid versions. If there are none, all tags, newest commit first | Compares the installed tag, or the remote tag that points to the installed commit. Without such a tag, it cannot tell, but still shows the latest version |
| Helm repository | Versions in the remote index | Compares the recorded chart version |
| OCI | Tags in the registry that are valid versions | Compares the recorded chart version. If the installed address contains a tag or digest, no upgrade command is given: install again with the new address |
| Local directory or `.tgz` | Only its own version | Compares the version now at that path, including pre-releases, and suggests `teachart upgrade` if it is higher |

For Git, `latest` follows the [tag selection rules](repositories.md#add-and-update-git-repositories), applied to the remote tags. `install` without a version uses the tags already in the local repository, so run `teachart repo update` first to have it select a new version. The same applies to `upgrade --version latest`. The suggested `upgrade` command does not need this.

For a [chart in a subdirectory](repositories.md#several-charts-in-one-git-repository), both commands consider only that chart's versions: its own tags, or the shared version tags if it has none. New versions of other charts in the repository are not reported as updates. Versions are shown without the directory name, and you can pass them to `--version` as shown.

``` bash
teachart show versions demo//charts/web
teachart status --check-updates
```

Credentials are not recorded, so give them again for private sources: `--username` and `--password` for HTTPS Git, Helm repositories and OCI, or `--private-key` for SSH. OCI also uses saved Helm and Docker logins. On `status`, these flags and `--devel` require `--check-updates`.

``` bash
teachart show versions demo --username USER --password TOKEN
teachart status --check-updates --private-key ~/.ssh/id_ed25519
```

Each query takes at most 30 seconds. If it fails, for example when you are offline, the command exits with a non-zero code instead of using old local data. `status --check-updates` still prints the installation and containers. Up to date, update available and cannot tell all exit with 0.
