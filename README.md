# TeaChart

English | [简体中文](README.zh-CN.md) | [日本語](README.ja.md)

TeaChart packages applications as reusable charts for [Docker Compose](https://github.com/docker/compose).

This project is WIP. May have breaking changes in the future.

## Why TeaChart?

Kubernetes manifests describe resources in YAML. A [Helm](https://github.com/helm/helm) chart lets many teams generate those manifests for their own environments.
TeaChart does for Docker Compose what Helm does for Kubernetes. A Compose file describes one deployment, and a chart packages the templates and defaults that generate it.

- **Parameterization.** Compose supports `${VAR}`, `${VAR:-default}`, `profiles`, `include` and `extends`, but lacks general template logic. TeaChart uses Helm conditions, loops and reusable template helpers to switch entire services on or off and generate repeated configuration.
- **Local settings.** Editing a copied Compose file makes upstream changes harder to merge. With TeaChart, the author maintains the templates and you can use `-f` to reuse your own `values.yaml` when reinstalling a compatible chart.
- **Input validation.** Compose environment variables have no built-in schema for application settings. A chart lists defaults in `values.yaml` and can use `values.schema.json` to catch type errors before rendering.
- **Supporting files.** Compose can mount configuration files and scripts. TeaChart renders those files, including initialization scripts, from the same values as the Compose file.
- **Distribution and installation.** Compose starts services from a project you supply. With TeaChart, add a Git repository with `teachart repo add`, check the chart with `teachart lint`, preview it with `teachart template`, then run `teachart install` to start it and print any `NOTES.txt` instructions. Use `teachart uninstall` to remove the deployment.
- **Helm charts.** Compose cannot read a Helm chart directly. Use `teachart convert` to generate a Compose project or `teachart install` to run it without a Kubernetes cluster.

| Docker Compose | TeaChart |
| --- | --- |
| Variable substitution, profiles and file reuse | Conditions, loops and template helpers |
| Local edits or override files | Shared templates and separate user values |
| Environment variables | Documented defaults and optional schema validation |
| Mount existing files | Render configuration and scripts together |
| Start a supplied project | Fetch, check, preview, install and uninstall charts |
| Compose project as input | Standard Helm charts also accepted |

### Example: one Gitea chart, two databases

With Compose, you might use an override file to switch databases. With the same `gitea` chart, choose between two `values.yaml` files.

Both files must set `gitea.admin.password`. For a bundled PostgreSQL service, also set `postgresql.auth.password`. Replace the placeholders with your own passwords, preferably using only letters and digits.

```yaml
gitea:
  admin:
    password: YOUR_ADMIN_PASSWORD
postgresql:
  enabled: true
  auth:
    password: YOUR_DATABASE_PASSWORD
```

For external PostgreSQL, use the database section of `gitea.config` to specify the database type, host (for example, `db.example.org:5432`), database name and credentials. The following settings only set the admin password and disable the bundled service.

```yaml
gitea:
  admin:
    password: YOUR_ADMIN_PASSWORD
postgresql:
  enabled: false
```

**When you don't need TeaChart.** If you run one or two services only on your own machine and don't plan to share the setup, plain Compose is simpler.

## Install

Download `checksums.txt` and the archive for your platform from [GitHub Releases](https://github.com/TeaChart/teachart/releases).
Choose `teachart_<version>_<os>_<arch>.tar.gz` for Linux (`linux`) or macOS (`darwin`), or `teachart_<version>_windows_<arch>.zip` for Windows.
The version omits the leading `v`. All three platforms support `amd64` and `arm64`.

Verify the SHA-256 checksum before extracting. On Linux, run this in the download directory and check that your archive reports `OK`.

``` bash
sha256sum -c checksums.txt --ignore-missing
```

On macOS, run `shasum -a 256 ARCHIVE`. In Windows PowerShell, run `Get-FileHash ARCHIVE -Algorithm SHA256`. Compare the hash with the entry for that filename in `checksums.txt`.
Extract the archive and put `teachart` (`teachart.exe` on Windows) in a directory on your `PATH`. The archive also contains `LICENSE` and `README.md`.

To build from source, open the repository in a [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) (recommended) and run this in the repository root.

``` bash
make build
```

Put the resulting executable on your `PATH` and run `teachart version --short` to check the installation.

## Usage

### For user

#### Add and update Git repositories

TeaChart manages Git repositories with `go-git`. Choose a valid directory name for `REPO_NAME`. Use `--force` (`-f`) to overwrite a repository in the [new location](#where-repositories-are-stored).

``` bash
teachart repo add REPO_NAME https://github.com/xxx/xxx
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

For private repositories, `repo add` and `repo update` accept `--username` (`-u`) and `--password` for HTTPS. For SSH, pass the key file with `--private-key` and its passphrase with `--password` if needed.
`repo update` fetches the default branch and all tags for the named repositories. Omit the names to update all repositories.

``` bash
teachart repo add demo https://example.org/team/demo.git --username USER --password TOKEN
teachart repo update demo --username USER --password TOKEN
teachart repo add web git@example.org:team/web.git --private-key ~/.ssh/id_ed25519
teachart repo update web --private-key ~/.ssh/id_ed25519 --password PASSPHRASE
teachart repo update
```

Without `--version` or `--commit`, or with `--version latest`, TeaChart selects a tag in this order:

1. The highest stable version.
2. If there is no stable version, the highest pre-release. For example, `v1.0.0-rc.2` is selected over `v1.0.0-rc.1`.
3. If no tag is a valid version, the tag with the latest commit time.

The `v` prefix is optional, and `v2` and `1.4` count as versions. Without `v`, a tag needs at least `major.minor`, so `20240105` does not count. Tags with other prefixes, such as `release-1.2.3`, do not count either.
Charts in subdirectories have [their own tag rules](#several-charts-in-one-git-repository).
To install a pre-release when a stable version exists, name its tag, for example `--version v2.1.0-rc.1`.

If there are no tags, TeaChart uses the default branch declared by the remote. If the remote declares no usable default branch, TeaChart uses `main` when it exists.
`repo update` also follows a change of the remote's default branch. Repositories added by older versions of TeaChart use `main` as the default branch until the next `repo update`.

`repo update` keeps local tags that were deleted on the remote. If the author withdraws the highest version, it stays selected until a higher one appears or you add the repository again with `teachart repo add REPO_NAME URL -f`.

TeaChart `v0.1.0` selected the tag with the latest commit time, so the default version may change after you upgrade TeaChart from `v0.1.0`. Projects installed without a version are affected at their next `teachart upgrade` too: they may move to a higher version, or from a pre-release back to a stable version. [Preview the change](#preview-an-upgrade) with `teachart diff`, or pin a version with `--version`:

``` bash
teachart diff
teachart upgrade --version v1.2.3
```

#### Several charts in one Git repository

A chart can be at the repository root or in a subdirectory. For a subdirectory, write the repository name, `//` and the path. This works for TeaChart charts and standard Helm charts with `install`, `template`, `convert` and `show`.

``` bash
teachart repo add demo https://example.org/team/charts.git
teachart show chart demo//charts/web
teachart install demo//charts/web --version 1.2.0
```

If the repository root has no `Chart.yaml`, `repo add` and `repo update` list the charts found on the default branch in the form you can use, such as `demo//charts/web`. `repo update` then shows no `latest tag`, because one tag cannot stand for all charts. Using only the repository name, as in `teachart install demo`, fails and lists the same forms.

Each chart can have its own version tags, named `<directory name>-<version>`. The directory name is the last segment of the path: for `charts/web`, use `web-1.2.0` or `web-v1.2.0`. The version must be a full `x.y.z`. Without a version, TeaChart selects in this order:

1. The chart's own tags, if it has any: the highest stable version, then the highest pre-release.
2. Otherwise, version tags shared by the whole repository, such as `v1.2.0`, in the same order.
3. Otherwise, the latest commit of the default branch.

Tags of other charts are ignored. `--version 1.2.0` looks for `web-1.2.0` first, then `1.2.0`. You can also give the full tag, or select a commit with `--commit`. If the selected version does not contain the directory, the command fails.

- The directory name decides which tags belong to a chart, not the name in `Chart.yaml`.
- Give each chart directory a different last segment. `stable/web` and `beta/web` would share the `web-` tags, so their versions could not be told apart.
- An existing local path takes precedence. If the current directory contains `demo/charts/web`, `demo//charts/web` means that local directory. Installed projects are not affected: `upgrade` and `diff` use the recorded source.

Charts in subdirectories can also be used as [dependencies](#teachart-dependencies).

#### Where repositories are stored

Repositories and the cache for [Git dependencies](#teachart-dependencies) are stored in the current user's directories. The location cannot be changed with a flag.

| System | Repositories | Git dependency cache |
| --- | --- | --- |
| Linux | `$XDG_DATA_HOME/teachart/repos`, by default `~/.local/share/teachart/repos` | `$XDG_CACHE_HOME/teachart/deps`, by default `~/.cache/teachart/deps` |
| macOS | `~/Library/Application Support/teachart/repos` | `~/Library/Caches/teachart/deps` |
| Windows | `%LOCALAPPDATA%\teachart\repos` | `%LOCALAPPDATA%\teachart\deps` |

On Linux, relative paths in these XDG variables are ignored. A repository added with `sudo` belongs to root, and ordinary users do not see it.

Older versions stored repositories in `repos` next to the executable. Those repositories keep working there and are not moved. These rules apply to repositories with the same name.

- `repo add` fails without `--force` if the old location has a repository with that name. With `--force`, it adds the repository to the new location and keeps the old one. TeaChart then uses the new one.
- If both locations have a repository with that name, `repo list` and `repo update` list and update only the new one, and print a warning with the path of the unused old one to standard error.
- `repo remove` removes the repository in use. After the new one is removed, the old one becomes active again and `repo remove` prints a notice.

If you cannot write to the old location, run `teachart repo add NAME URL --force` to add the repository to your own directory.

#### Inspect and install a chart

Both standard Helm charts and TeaChart charts support `show`, service selection, install records, `status`, `list`, `logs`, `diff`, `upgrade`, `history` and `rollback`.
`show chart` prints `Chart.yaml` and `show values` prints the default `values.yaml`. Edit a copy and pass it to `install` with `--values` (`-f`), or override individual values with `--set`.
`show versions` lists the versions you can pass to `--version`, see [Check for new versions](#check-for-new-versions).
For Git charts, `--commit` selects a commit and takes precedence over `--version` (`-v`) on `show chart`, `show values`, `template`, `lint`, `convert`, `install`, `diff` and `upgrade`. Supply authentication flags again when needed.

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

#### Compose options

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

#### Manage an installation

Keep the temporary directory (by default, `.teachart` in the working directory). It contains the generated Docker Compose YAML files, the install record and the revision history.
Each successful `install`, `upgrade` or `rollback` saves the install record at `<temp dir>/teachart-release.json` (default `.teachart/teachart-release.json`, mode `0600`).
It stores the chart, version or commit, and your values. Repository credentials passed via authentication flags are never saved.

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

`upgrade` reuses the recorded chart, version or commit, service selection and values unless overridden. Use `--reset-values` to discard saved values before applying new ones. Orphan removal defaults to `true` on upgrade and rollback. Add `--dry-run` to [preview the changes](#preview-an-upgrade) without upgrading.
For standard Helm charts, it also runs the chart's upgrade Jobs, such as database migrations, see [Hook Jobs](#hook-jobs).

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

A full uninstall also deletes the install record and the history, even with `--clean-temp=false`. Uninstalling services by name keeps both.

``` bash
teachart uninstall
```

You can use `-h` flag to check more optional flags which are not mentioned here.

#### Check for new versions

`teachart show versions CHART` lists the versions of a chart, and `teachart status --check-updates` checks whether the installed chart has a newer one. Both only query the source: they never upgrade anything or change your repositories, install record or project files.

``` text
$ teachart show versions demo --devel
VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v1.0.5
v1.0.0
```

Pre-releases are hidden by default, and `--devel` includes them. `CHART` takes any [chart source](#chart-sources), and `--dir` works too. `show versions` rejects `--version`, `--commit` and `--chart-type`.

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

For Git, `latest` follows the [tag selection rules](#add-and-update-git-repositories), applied to the remote tags. `install` without a version uses the tags already in the local repository, so run `teachart repo update` first to have it select a new version. The same applies to `upgrade --version latest`. The suggested `upgrade` command does not need this.

For a [chart in a subdirectory](#several-charts-in-one-git-repository), both commands consider only that chart's versions: its own tags, or the shared version tags if it has none. New versions of other charts in the repository are not reported as updates. Versions are shown without the directory name, and you can pass them to `--version` as shown.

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

#### Preview an upgrade

`teachart diff` and `teachart upgrade --dry-run` show how an upgrade would change the generated files. Both give the same result:

``` bash
teachart diff --version 1.1.0 --set logLevel=debug
teachart upgrade --version 1.1.0 --set logLevel=debug --dry-run
```

``` text
Comparing revision 3 (demo 1.0.0) with demo 1.1.0

--- compose.yaml (revision 3)
+++ compose.yaml (upgrade)
@@ -2,6 +2,6 @@
 services:
   web:
     environment:
-      DB_PASSWORD: '*** (old)'
-      LOG_LEVEL: info
+      DB_PASSWORD: '*** (new)'
+      LOG_LEVEL: debug
     image: nginx

files/secret-web/token.txt: changed (content hidden)
```

The preview compares all generated files of the installed revision, as saved in the history, with a new render. It does not write to the project directory or need Docker. The exit code is `0` whether or not there are differences.

`diff` accepts the `upgrade` flags that affect rendering, but no service names or container flags. `upgrade --dry-run` accepts both, but they do not affect the preview: `upgrade SERVICE... --dry-run` still shows all files. Only the syntax of container flags is checked, not whether the services you name, including in `--scale`, exist.

Secrets are masked by default. Use `--show-secrets` to show them (on `upgrade`, only together with `--dry-run`). For Helm charts, the old values of environment variables that the new version removes are masked too, because their origin is no longer known. Masking relies on names and origins and **cannot find every secret**, so check the output before sharing it.

Also note:

- For projects installed by a TeaChart version without the history feature, there is nothing to compare with until the next successful upgrade. Until then, use `teachart template` to see the new output.
- `helm upgrade --dry-run` prints the full rendered output, while TeaChart prints the differences. Use `teachart template` for the full output.
- Fetching a chart may use the network and update the chart cache or repository checkout outside the project directory.
- A preview does not run any Jobs.
- The real upgrade can differ from the preview if templates use random values or the current time, or if the chart source changes in between.

#### History and rollback

`history` lists the revisions created by `install`, `upgrade` and `rollback`, newest first. It does not need Docker.

``` bash
teachart history
```

``` text
REVISION  UPDATED               STATUS      CHART  CHART VERSION  APP VERSION  DESCRIPTION
4         2026-12-23T10:30:00Z  deployed    demo   1.0.0          1.0          Rollback to 2
3         2026-12-23T10:20:00Z  failed      demo   1.1.0          1.1          Upgrade
2         2026-12-23T10:10:00Z  superseded  demo   1.0.0          1.0          Upgrade
1         2026-12-23T10:00:00Z  superseded  demo   1.0.0          1.0          Install
```

| Status | Meaning |
| --- | --- |
| `deployed` | The current revision |
| `superseded` | Succeeded, then replaced by a later revision |
| `failed` | The operation failed |
| `pending` | In progress, or interrupted before it finished |

`rollback` restores the files of an earlier successful revision and starts its services. It does not download the chart, and it saves the result as a new revision.
Neither `rollback` nor an automatic rollback runs [hook Jobs](#hook-jobs), and the other services do not wait for them.

``` bash
teachart rollback
teachart rollback 2 --wait
```

Without `REVISION`, the target depends on the latest operation:

- After a success, it is the previous successful revision. Running `rollback` twice therefore switches back again. Pass `REVISION` to go further back.
- After a failed or interrupted install or upgrade, it is the last deployed revision.
- After a failed or interrupted rollback, it is the same target again.

By default, a failed upgrade is not rolled back automatically. The install record stays at the last successful revision, and the error suggests `teachart rollback` if there is a revision to return to.

Add `--rollback-on-failure` (off by default) to return to that revision automatically when an upgrade fails:

``` bash
teachart upgrade --version 1.2.3 --wait --rollback-on-failure
```

- **What counts as a failure:** an error after the upgrade starts changing project files, such as a failed image pull, a port conflict, an unhealthy dependency or a failed upgrade Job. Earlier errors, such as a render error, leave the project unchanged, so no rollback is needed.
- **With `--wait`:** crashes, unhealthy containers and wait timeouts also count. Without it, a container that crashes after starting may not count as a failure.
- **Jobs without a hook:** with `--wait`, such a Job can be treated as failed even when it exits with `0`, if no other service depends on it. This triggers the rollback and can also make the rollback's own wait fail.
- **Result:** the failed upgrade is recorded in the history as `failed`, and may be removed once the history is full. The rollback is saved as a new revision, and the command still exits with a non-zero code. If the rollback fails too, both errors are shown together with how to recover manually.
- **Refused up front:** the upgrade does not start if the current revision cannot be restored, for example because it has no history.
- **Not restored:** data in volumes is not restored and database migrations are not undone. `--scale` values are not kept in the rollback.
- It cannot be combined with `--no-start`.

`rollback` accepts the same deployment flags as `upgrade`, but no values, chart version or authentication flags.

The history is stored in `teachart-history` in the temporary directory and keeps up to 10 revisions. Installing again continues the revision numbers.
It contains your values and the generated files, so **it may contain passwords**. The directory has mode `0700` and its files `0600`. Repository credentials passed via authentication flags are not saved.
For projects installed by a TeaChart version without this feature, the history starts at the next upgrade. You cannot roll back to the revision before it.

A rollback has these limits:

- Data in volumes is not restored, and database migrations are not undone. The older version may not work with the changed data.
- Revisions saved by a TeaChart version that skipped upgrade Jobs do not record hooks. Their `post-install` Jobs cannot be told apart from Jobs without a hook, so they run again.
- Images are not stored. A missing image is pulled, and a tag such as `latest` may now point to a newer image.
- `--scale` values are not saved. Pass them again.
- `${VAR}` in TeaChart charts uses the current environment.
- Files outside the temporary directory are not restored.
- A TeaChart chart cannot be rolled back to a revision from before the project directory was moved.

#### Command overview

Run `teachart <command> -h` for all flags.

| Command | Description |
| --- | --- |
| `teachart init` | Initialize a teachart |
| `teachart template REPO_NAME` | Render templates locally |
| `teachart convert INPUT` | Convert a standard Helm chart to Compose, or a Compose project or TeaChart chart to Helm |
| `teachart lint [PATHS]` | Lint charts. |
| `teachart package CHART_DIR` | Package a chart directory as `<name>-<version>.tgz` |
| `teachart push ARCHIVE oci://HOST/PATH` | Push a packaged TeaChart chart to an OCI registry (`--force` overwrites an existing version) |
| `teachart repo` | Add, remove, list or update chart repositories |
| `teachart repo add NAME URL` | Add a chart repo. |
| `teachart repo list` | List all chart repos. |
| `teachart repo remove NAME` | Remove a chart repo. |
| `teachart repo update [NAME...]` | Fetch the default branch and all tags for selected or all repositories |
| `teachart show` | Inspect chart defaults and metadata |
| `teachart show chart REPO_NAME` | Print Chart.yaml |
| `teachart show values REPO_NAME` | Print the default values.yaml |
| `teachart show versions CHART` | List the available versions of a chart (`--devel` includes pre-releases) |
| `teachart install REPO_NAME [SERVICE...]` | Install a chart or selected services |
| `teachart status` | Show the current project's chart, version and service states |
| `teachart status --check-updates` | Also check whether a newer chart version is available (`--devel` includes pre-releases) |
| `teachart list` (`ls`) | List projects deployed by teachart on this machine |
| `teachart logs [SERVICE...]` | Show Compose logs for all or selected services |
| `teachart diff` | Preview how an upgrade would change the generated files |
| `teachart upgrade [SERVICE...]` | Re-render and redeploy with a new version or values (`--dry-run` only previews the changes, `--rollback-on-failure` rolls back if the upgrade fails) |
| `teachart history` | List the revisions of the current project |
| `teachart rollback [REVISION]` | Return to an earlier successful revision |
| `teachart uninstall [SERVICE...]` (`del`, `delete`, `un`) | Remove the project or selected services |
| `teachart version` | print the version information |
| `teachart help [command]` | Help about any command |
| `teachart completion` | Generate the autocompletion script for the specified shell |
| `teachart completion bash` | Generate the autocompletion script for bash |
| `teachart completion fish` | Generate the autocompletion script for fish |
| `teachart completion powershell` | Generate the autocompletion script for powershell |
| `teachart completion zsh` | Generate the autocompletion script for zsh |

| Global flag | Description |
| --- | --- |
| `-q, --quiet` | Set log-level to warn. |
| `--debug` | Set log-level to debug, this disables --quiet/-q. |
| `--log-level string` | Set log level, default is "info". Will be ignored when --debug or --quiet/-q is set. |
| `--project-directory string` | project directory for the docker compose. |
| `-p, --project-name string` | Docker Compose project name (also the Helm release name) |
| `--temp-dir-name string` | Directory name for generated Compose files within the project (default `.teachart`) |
| `-h, --help` | help for teachart |

### Use standard Helm charts

Besides TeaChart's own charts, `teachart` can use standard Helm charts.
The chart is rendered with Helm's engine (the result is the same as `helm template`),
then the Kubernetes resources are converted to a docker compose project.
No `helm` binary and no Kubernetes cluster is needed, only Docker.

#### Chart type

If `Chart.yaml` has an `apiVersion` field, the chart is a standard Helm chart.
Otherwise it is a TeaChart chart, which works as described above.
`install`, `template`, `convert` and `lint` accept `--chart-type auto|helm|teachart` (default `auto`) to specify the chart type. `show chart` and `show values` inherit this flag from `show`.
Forcing the wrong type fails with an error saying the chart type may be wrong.

#### Chart sources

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

- When you name the chart in the command (`install`, `template`, `convert`, `lint`, `show`),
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

#### Commands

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

#### Port publishing

- `NodePort` and `LoadBalancer` services are published to the host.
  The host port is `nodePort` if set, otherwise `port`. The container port is `targetPort`.
- `ClusterIP` services are not published, unless `--publish-all` is set.
  Then they are published as `port:targetPort`.
- Headless services (`clusterIP: None`) only add network aliases.
- Every service adds the aliases `<svc>`, `<svc>.<namespace>`, `<svc>.<namespace>.svc` and
  `<svc>.<namespace>.svc.cluster.local` to the compose service of the workload it selects,
  so Kubernetes service addresses written in the chart can be resolved in the compose network.
- Aliases cannot change ports. If `port` differs from `targetPort`,
  other containers must connect to `targetPort`. A warning is printed for this case.
- If several services publish the same host port, a warning lists the conflicting ports.
  Whether it fails is decided by `docker compose up`.

#### Mapping

| Kubernetes resource / field | Compose result |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | One service per container, named `<workload>` or `<workload>-<container>`. `replicas` becomes `deploy.replicas` (0 also sets `scale: 0`) unless replicas are split as described below |
| DaemonSet | A service with 1 replica, with a warning |
| Job, including Jobs with an install or upgrade hook | A service with `restart: "no"`. A `pre-install` Job becomes a `depends_on` of the other services with condition `service_completed_successfully`. A Job with only upgrade hooks is in the `helm-upgrade` profile, so `up` does not start it. See "Hook Jobs" |
| ConfigMap, Secret or PersistentVolumeClaim with an install or upgrade hook | Available to hook Jobs as environment variables, files or volumes, see "Hook Jobs". Skipped with a warning if no hook Job uses it |
| CronJob | A service `<cronjob>-scheduler` that runs the task on schedule, and task services that `up` does not start, see "CronJobs" |
| initContainers | A separate service `<workload>-init-<container>`. The main container depends on it with condition `service_completed_successfully`. It uses `restart: on-failure`, or `"no"` if the pod's `restartPolicy` is `Never` and in CronJobs and Jobs with only upgrade hooks. The first one also waits for services with a `healthcheck`, see below |
| initContainers with `restartPolicy: Always` (native sidecars) | A service with the same naming, but with `restart: always` and the same number of replicas as the main container. Later containers depend on it with condition `service_started`, or `service_healthy` if its `startupProbe` is converted, see below. CronJobs have their own rules |
| image, command/args, env (including `valueFrom` of ConfigMap/Secret and `envFrom`), workingDir, securityContext runAsUser/runAsGroup, privileged, readOnlyRootFilesystem, capabilities | The matching compose fields. Values referenced by env are resolved during conversion and written in plain text |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe (`exec`, `httpGet`, `tcpSocket`) | `healthcheck`, see "Health checks". `grpc` is skipped with a warning. A native sidecar uses its `startupProbe` first |
| Service | Network aliases on the selected workload, see "Port publishing" |
| Service ports | Published as described in "Port publishing" |
| ConfigMap mounted as volume | Mounted read-only at the original path as one directory under `files/`, with the symbolic links Kubernetes creates. With `subPath`, only that key is mounted, as a Compose `configs` entry. See below for exceptions |
| Secret mounted as volume | Decoded and mounted like a ConfigMap, with Compose `secrets` for `subPath`. Per-item `mode` overrides `defaultMode`. Host files use that mode or fall back to `0600`. Only on the host, teachart ensures owner read access and adds owner execute access if any execute bit is set |
| PersistentVolumeClaim, StatefulSet `volumeClaimTemplates` | Named volumes use the PVC name for standalone claims. StatefulSet ordinal 0 keeps the single-replica name `<claim>` (or `<claim>-<set>` if taken). Later replicas use `<claim>-<set>-<ordinal>`. Further collisions add `-1`, `-2`, etc. |
| `subPath` on either kind of PVC | `volume.subpath` with `nocopy`, see "PVC sub-paths" |
| `emptyDir` | Disk-backed mounts use one named volume when mounted more than once or shared with the permissions helper, otherwise an anonymous volume. When every mount of the `emptyDir` uses a `subPath` and none contains another, each `subPath` is treated as a separate `emptyDir`. `medium: Memory` uses tmpfs unless mounted more than once in the pod. See scaling limits below |
| hostPath | Bind mount of the same path |
| All workloads | Joined to the same default network |
| Ingress (`networking.k8s.io/v1`) | With `--ingress`, one reverse proxy service for all Ingresses, see "Ingress". Otherwise skipped with a warning that suggests the flag |
| HPA, PDB, NetworkPolicy, ServiceAccount, Role/RoleBinding, CRD and other unknown kinds | Skipped. One warning per kind tells how many resources were skipped |

For `emptyDir` volumes and `fsGroup` claims that need non-root access, teachart adds a one-shot Compose service. Any regular or init
container with a nonzero `runAsUser` or `runAsNonRoot: true` qualifies. Container settings override pod defaults.
An explicit UID of 0 takes precedence, and `fsGroup` alone does not trigger the helper. teachart cannot see a user set only in the image.
The helper `<service>-volume-permissions` uses the first regular container's service name, with a numeric suffix
if needed to avoid a collision. It runs `chmod 0777` as root in `alpine:3.25.1` on each `emptyDir` volume at `/teachart-volumes/<n>`
to emulate Kubernetes permissions. If the pod sets `fsGroup`, the helper also gives that group ownership of each PVC volume
and runs `chmod g+rwxs`. It changes only the volume root, never existing files or `hostPath`. Containers join the group through
`group_add`. These volumes are mounted with `nocopy` because Docker would otherwise reset the permissions to those of the image directory. All containers in the pod wait for it to succeed.
The helper carries `x-kubernetes.composeOnly: true`.

Pods that mount a PVC by `subPath` also get this helper, whatever their user. It creates the missing sub-directories, because Docker does not. New ones get mode `0777`, or the group and
`g+rwxs` if the pod sets `fsGroup` and a container needs non-root access. Existing files and directories keep their owner and mode.

Workloads, including CronJobs, read ConfigMaps and Secrets only from their own namespace. A resource without a namespace belongs to the release namespace (`--namespace`).
If the resource is missing there, the reference is skipped with a warning that names the other namespaces with a resource of that name, and `--strict` fails. `optional` references are skipped silently.
Files are written to `files/configmap-<name>` and `files/secret-<name>`. Only when several namespaces have a resource of the same kind and name, the one in the release namespace keeps that name
and the others use `<kind>-<namespace>_<name>`, for example `files/secret-team-a_token/`. If two resources would still get the same directory, such as ConfigMap `a` mounted with mode `0400` and ConfigMap `a-0400`,
conversion fails and writes nothing.

ConfigMap and Secret directories contain relative links such as `app.conf -> ..data/app.conf`. Copy the output with links preserved, for example
with `cp -r` or `tar`. If the host cannot create symbolic links, as on Windows without Developer Mode or administrator rights, teachart prints a
warning and mounts each file separately as `configs` or `secrets`. Programs that expect the links may then not work.
A directory is also mounted file by file, with a warning, if another file is mounted inside it.
After `install`, `upgrade`, `rollback` or `convert --force`, running containers see changed files in these directories as in Kubernetes, but programs that read their configuration only at start-up, and files mounted one by one, still need a container restart.
After `convert --force`, also run `docker compose up -d`, because a changed mount can get a new directory name and the old directory is removed immediately.

Except in CronJobs and Jobs with only upgrade hooks, a failed init container is retried until it succeeds, as in Kubernetes. While it keeps failing, `teachart install` waits. Press Ctrl+C to stop waiting,
read the reason with `teachart logs` and clean up with `teachart uninstall`. To avoid failed attempts, the first init container of each workload except
`pre-install` Jobs and Jobs with only upgrade hooks waits for all services with a converted `healthcheck`. It does not wait for Jobs, workloads that have init containers themselves,
workloads with zero replicas or Pods whose `restartPolicy` is not `Always`. The added `depends_on` entries use `service_healthy` with
`required: false`, so if a service becomes unhealthy or exits, Compose prints a warning and continues.
Installing only selected services also starts the services that their init containers wait for.
`x-kubernetes.composeOnlyDependsOn` lists these entries so that they are left out when converting back to Helm.

Except in CronJobs, a native sidecar (an init container with `restartPolicy: Always`) keeps running next to the main container. It uses `restart: always` whatever the pod's `restartPolicy` is,
so Docker restarts it whenever it exits, without restarting the main container. The order of the init containers is kept: a sidecar waits for the regular init containers before it to succeed,
and later init containers and the main container wait only until it has started, or until it is healthy if its `startupProbe` is converted, see "Health checks".
It has as many replicas as the main container.
Compose cannot stop a sidecar when the main container of a Job finishes. The sidecar keeps running until you stop it, with exceptions for hook Jobs, see "Hook Jobs". teachart prints a notice, and `--strict` still passes. Services that wait for a `pre-install` Job wait only for its main container.

With `replicas: 0`, init containers (such as migrations) and sidecars do not run either. Services that teachart generates for preparation (volume permissions, probe tools) may still run.
To scale up from 0, use teachart's `--scale`, see "Compose options". If you use `docker compose` directly, list all services of the pod, otherwise Compose silently skips the init container. `teachart convert` prints the full command, for example:

``` bash
docker compose up -d --scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1
```

An unshared `medium: Memory` mount uses tmpfs with mode `01777` and the original size limit, without a helper.
When Compose scales one service to multiple replicas, each replica gets private anonymous volumes or tmpfs.
Containers cannot share these mounts. teachart warns when sharing is lost or non-root write permissions on
anonymous volumes cannot be adjusted. Replicas split into separate services can each use their own helper.

#### Ingress

With `--ingress`, teachart adds a Caddy reverse proxy to the project, so that you can open the hosts and paths of the chart's Ingresses on this machine:

``` bash
teachart install ./mychart -p demo --ingress --ingress-http-port 8080 --ingress-https-port 8443
curl --resolve app.example.com:8080:127.0.0.1 http://app.example.com:8080/
```

| Flag | Default | Description |
|---|---|---|
| `--ingress` | `false` | Add the proxy. If the chart has no usable Ingress, teachart prints a notice and continues without it |
| `--ingress-http-port` | `80` | Host port for HTTP |
| `--ingress-https-port` | `443` | Host port for HTTPS, published only if an Ingress has a TLS host |

- `install`, `upgrade`, `diff`, `template`, `convert` and `lint` accept these flags. A port flag is an error unless the proxy is enabled, either by `--ingress` or, for `upgrade` and `diff`, by the installed release.
- `upgrade` and `diff` keep the recorded choice and ports. `teachart upgrade --ingress=false` removes the proxy.
- The proxy service is named `teachart-ingress`, with a numeric suffix if the name is taken. It handles all Ingresses, whatever their `ingressClassName`. Published ports of other services do not change.
- It also starts when you install or upgrade only selected services.
- A request belongs to its most specific host: an exact name, then a wildcard (one level only), then rules without a host. If no path of that host matches, the request goes to the default backend or gets 404, not to a less specific host.
- Paths are case-sensitive. `Exact` matches the whole path and `Prefix` matches by segment: `/foo` matches `/foo/bar` but not `/foobar`. The longest path wins, and `Exact` wins a tie. On hosts with `use-regex` or `rewrite-target`, all paths are regular expressions whatever their type, and the longest expression that matches wins, see "Ingress annotations".

**Host names.** The conversion prints the addresses. Their host names must resolve to this machine. teachart never edits the hosts file, so add the names yourself, for example to `/etc/hosts`:

``` text
127.0.0.1 app.example.com api.example.com
```

The hosts file has no wildcards. For a host such as `*.example.com`, add each name you use. To test without editing the file, use `curl --resolve` as above.

**Ports.** teachart does not check whether the ports are free. If one is in use, Docker reports it and the command fails. Run it again with other ports. Projects that run at the same time each need their own ports.

**Error responses** from the proxy:

| Status | Reason |
|---|---|
| `400` | The path has a `.` or `..` segment, also if it is encoded or a rewrite creates it. Browsers and recent versions of `curl` resolve these segments in the URL you enter, also if the dots are written as `%2e`, before they send the request. They do not resolve segments next to an encoded slash (`%2F`), and `curl --path-as-is` resolves none |
| `404` | No rule matches and there is no default backend, or the host has no TLS and was requested on the HTTPS port |
| `502` | The application is not ready yet, or its service is not installed. The proxy does not wait for applications and needs no restart once they are ready |
| `503` | teachart cannot serve this path correctly: its backend cannot be resolved, or an Ingress restricts access to it, see "Ingress annotations". The conversion prints a warning |

#### Ingress TLS

Hosts listed in `spec.tls` are served over HTTPS. If an entry has no `hosts`, it applies to all rules of that Ingress. HTTP requests to TLS hosts are redirected to the HTTPS port with status 308.

- If the Secret named by `secretName` is part of the chart and has a valid certificate and key pair, it is used, even if the certificate has expired, is not valid yet or is for another host. teachart prints a notice in these cases.
- Otherwise Caddy issues a self-signed certificate and renews it. teachart prints a notice, and `--strict` still passes. It does not read Secrets from a cluster or request public certificates.
- Connections by IP address, with an unknown name or to a rule without a host get a self-signed certificate for `localhost`, unless the rule without a host has a certificate from the chart.
- The private keys of chart certificates are written under `files/` with mode `0600`. If a CronJob uses the same Secret, `compose.yaml` contains it too. `teachart diff` does not show the keys.

Browsers and `curl` reject self-signed certificates until they trust Caddy's root certificate. Export it from the running proxy. Replace `demo` with your project name:

``` bash
docker cp demo-teachart-ingress-1:/data/caddy/pki/authorities/local/root.crt teachart-root.crt
curl --cacert teachart-root.crt --resolve app.example.com:8443:127.0.0.1 https://app.example.com:8443/
```

To trust it system-wide on Debian or Ubuntu:

``` bash
sudo install -m 644 teachart-root.crt /usr/local/share/ca-certificates/teachart-root.crt
sudo update-ca-certificates
```

Browsers with their own certificate store, such as Firefox, need the file imported in their settings. To undo the system-wide trust, delete the installed file and run `sudo update-ca-certificates --fresh`.

The root certificate and its private key are stored in the `teachart-ingress-data` volume (`demo_teachart-ingress-data` in Docker). They survive upgrades, recreated containers and a normal uninstall. `teachart uninstall --volumes` deletes them, and you then have to export and trust a new root certificate.

#### Ingress annotations

Names without a prefix start with `nginx.ingress.kubernetes.io/`.

| Annotation | Result |
|---|---|
| `ssl-redirect` | Converted. `"false"` turns off the redirect to HTTPS |
| `force-ssl-redirect` | Converted if the host has TLS, otherwise skipped with a warning |
| `backend-protocol` | `HTTP`, `HTTPS`, `GRPC` and `GRPCS` are converted, without verifying the backend's certificate. Other values are skipped with a warning |
| `use-regex`, `rewrite-target` | Converted, including groups such as `$1`. As in ingress-nginx, all paths of the host then become case-insensitive regular expressions matched from the start of the decoded path: `/café` matches a request for `/caf%C3%A9/x`. A `rewrite-target` with nginx variables or a full URL is skipped with a warning. As in nginx, the application receives a rewritten path in which `%2F` has become `/`. A path expression that must match a literal `%`, `#` or `?` cannot be combined with `rewrite-target`: such requests can return 503, with a warning |
| `proxy-body-size`, `proxy-read-timeout`, `proxy-send-timeout`, `proxy-connect-timeout`, `proxy-buffering`, `proxy-request-buffering` | Notice. Caddy's defaults apply |
| `auth-url`, `auth-type`, `whitelist-source-range`, `allowlist-source-range`, `denylist-source-range`, `traefik.ingress.kubernetes.io/router.middlewares` | Skipped with a warning. All paths of the Ingress return 503 |
| `auth-tls-secret` | Skipped with a warning. ingress-nginx requires the client certificate for whole hosts, so every request to the hosts of this Ingress returns 503, including paths that other Ingresses define on them. A rule without a host, or an Ingress with only a default backend, blocks every host that has no rules of its own |
| `external-dns.alpha.kubernetes.io/*` | Notice. No DNS records are created |
| `cert-manager.io/*`, `kubernetes.io/ingress.class`, Helm's own annotations | Ignored without a warning |
| Any other annotation | Skipped with a warning. The routes still work |

Skipped annotations fail `--strict`, notices do not. Annotations that restrict access give 503 because forwarding the requests without the restriction would expose a service that the chart protects.

#### Health checks

`httpGet` and `tcpSocket` liveness probes, and the same types of startup probe on native sidecars, run inside the application container, but the image does not need `curl` or a shell.
A one-shot service named `teachart-probe` (with a numeric suffix if the name is taken) copies `curl`, `busybox` and their libraries from `curlimages/curl:8.17.0`
into a small named volume. Services with such a probe mount it read-only at `/.teachart-probe` and wait for the copy to finish. Projects without these probes do not get the service.

- By default, the check connects to the container's own IP address, as Kubernetes does with the pod IP, and not to `127.0.0.1`. If the probe sets `host`, that address is used, even if it is a loopback address.
- In Compose, each container of a pod has its own IP address. A probe without `host` is therefore skipped with a warning if only another container of the pod declares its port.
- For `httpGet`, status codes 200 to 399 are healthy. Redirects are not followed, and the response body does not have to end. HTTPS certificates are not verified.
- For `tcpSocket`, an accepted connection is healthy.
- Every replica checks itself. Proxy and `LD_*` variables of the container do not affect the check.
- **Docker does not restart a container when its health check fails**, unlike Kubernetes. The container is only shown as `unhealthy`, and `--wait` fails.

| Compose | Value for `httpGet` and `tcpSocket` |
|---|---|
| `interval` | `periodSeconds`, 10 seconds by default |
| `retries` | `failureThreshold`, 3 by default |
| `timeout` | `timeoutSeconds` (1 second by default), which limits the request itself, plus 5 seconds for Docker to start the check |
| `start_period` | `initialDelaySeconds`. With a `startupProbe`, its `initialDelaySeconds` and `periodSeconds` × `failureThreshold` are added |

For `exec` probes, `timeout` is `timeoutSeconds` and `startupProbe` does not extend `start_period`.

Outside CronJobs, the `healthcheck` of a native sidecar comes from its `startupProbe` (`exec`, `httpGet` or `tcpSocket`) if it has one. The interval, timeout and retries are derived from that probe as described above, and `start_period` is its `initialDelaySeconds`. Later containers wait until the sidecar is healthy.

- With only a `livenessProbe`, the sidecar gets a `healthcheck` from it, but later containers do not wait for it to be healthy, as in Kubernetes.
- A `startupProbe` that cannot be converted, such as `grpc`, is skipped with a warning. Later containers then wait only until the sidecar has started, and the `healthcheck` comes from the `livenessProbe` if that can be converted.
- If the `startupProbe` keeps failing, `up` reports an unhealthy dependency and fails, and the main container does not start. Kubernetes would restart the sidecar and try again.

#### PVC sub-paths

A `subPath` on a standalone PVC or a `volumeClaimTemplates` volume mounts that sub-directory of the volume. Several sub-paths, or a sub-path and the whole volume, can be mounted from the same volume.

Charts that use a PVC `subPath` need **Docker Engine 26.0 or later**. To run the converted project with `docker compose` directly, you also need **Docker Compose 2.26.0 or later**.
Compose 2.25.0 ignores the sub-path without an error and mounts the whole volume, so data ends up in the wrong place.
`teachart install` includes its own Compose, so the installed Compose version does not matter. Other charts have no new requirements.

Earlier versions of teachart mounted the whole volume for `volumeClaimTemplates` with a `subPath`, so the data is at the root of the volume. teachart never moves it:

- `teachart upgrade` keeps mounting the whole volume of such an installation and prints a warning. With `--strict` it fails.
- `teachart install` or `teachart upgrade` fails if a volume has data but none of the sub-directories that this release uses or used before. This can happen with a volume left by an uninstalled project, also when its service first starts in a later upgrade. The application does not start, and `teachart logs` shows the volume and the sub-directories.

To move the data into the sub-directory, follow these steps. The example uses project `demo`, claim `data` and `subPath: pgdata`. If several sub-paths of one claim shared the volume, sort the files into their sub-directories yourself.

1. Stop the project and find the volume name. Keep a copy of the install record, which contains your values, because uninstalling deletes it.
   Skip the `cp` command if the installation failed, because there is no record yet.

   ``` bash
   docker compose -p demo stop
   docker volume ls --filter label=com.docker.compose.project=demo
   cp .teachart/teachart-release.json demo-release.json
   ```

2. Back up the volume.

   ``` bash
   docker run --rm -v demo_data:/volume:ro -v "$PWD":/backup alpine:3.25.1 tar -czf /backup/demo_data.tar.gz -C /volume .
   ```

3. Move the data. Set `DIR` to the `subPath`, which can be nested, such as `a/b`. The command stops without changes if the sub-directory already exists. It gives the new directory the owner and mode of the volume root and lists the result.

   ``` bash
   docker run --rm -v demo_data:/volume -w /volume -e DIR=pgdata alpine:3.25.1 sh -euc '
     if [ -e "$DIR" ]; then echo "$DIR already exists"; exit 1; fi
     new=.teachart-moving/$DIR
     mkdir -p "$new"
     chown "$(stat -c %u:%g .)" "$new"
     chmod "$(stat -c %a .)" "$new"
     for item in ./* ./.[!.]* ./..?*; do
       case "$item" in ./.teachart-moving|./lost+found) continue ;; esac
       if [ -e "$item" ] || [ -L "$item" ]; then mv "$item" "$new"/; fi
     done
     mv ".teachart-moving/$(ls -A .teachart-moving)" .
     rmdir .teachart-moving
     ls -la . "$DIR"'
   ```

   If a move fails, the command stops and the data moved so far stays in `.teachart-moving` on the volume. Fix the reported cause and run the same command again to continue. Do not go on to step 4 before it succeeds.

4. Uninstall **without** `--volumes`, which would delete the data, and install again with the same chart version and values.

   ``` bash
   teachart uninstall -p demo
   teachart install ./mychart -p demo -f values.yaml
   ```

#### CronJobs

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

#### Hook Jobs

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
- To return to the previous version, see [History and rollback](#history-and-rollback). To retry, run `upgrade` again. It starts from the first Job, so **migrations must be safe to repeat**.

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

None of the install Jobs are restored in these cases. They then become initContainers or Jobs without a hook, see the mapping in "Convert compose to Helm":

- A `pre-install` Job needs a ServiceAccount, ConfigMap, Secret or PVC that the chart contains only without a `pre-install` hook. Optional references do not count.
- A `pre-install` Job shares a PVC that the chart does not contain with an application. The converted chart creates this PVC as an ordinary resource, too late for the Job.
- An install Job is outside the release namespace.
- Restoring would put two resources of the same name from different namespaces, such as PVCs or ConfigMaps, into the chart, which the conversion rejects.
- The Compose project was written by hand or generated by an older version of teachart.

Such a Job can lose its ServiceAccount or start when the account is not available. teachart warns about both, and `--strict` fails, see "Compose → Helm" under unsupported features.

#### Replicas and environment variables

A multi-replica StatefulSet expands into `db-0`, `db-1`, etc. Each replica gets its own hostname,
named volumes for `volumeClaimTemplates` and aliases such as `db-0.headless` with the namespace and DNS suffixes above.
Only ordinal 0 publishes fixed host ports. Unless `podManagementPolicy` is `Parallel`, each replica waits for
the previous one via `depends_on` (`service_healthy` with a health check, otherwise `service_started`).

The downward API supplies `metadata.name` (pod name), `metadata.namespace` and `status.podIP`.
Requesting a pod name or IP also splits multiple Deployment or ReplicaSet replicas, even for init containers.
For `status.podIP`, the first regular container owns the pod's fixed `ipv4_address` on `10.213.0.0/16`. If Docker reports an
overlap at startup, edit the subnet, addresses and matching values in `compose.yaml` together before retrying.
CronJobs and Jobs with only upgrade hooks do not support `status.podIP`.
After loading `envFrom`, teachart expands `$(VAR)` in `env` in declaration order, then in `command` and `args`.
Unknown references stay literal. `$$` means a literal dollar sign.

### Convert compose to Helm

Run one of these examples from the repository root. The last example uses a local TeaChart checkout and values file.
In that example, `local.yaml` must set `gitea.admin.password` and, unless `postgresql.enabled` is `false`, `postgresql.auth.password`.

``` bash
teachart convert tests/data/compose -p demo
teachart convert tests/data/compose/compose.yaml -p demo -o ./out
teachart convert --dir ../gitea -p gitea -f local.yaml --set gitea.admin.username=kindadmin
```

- In `auto` mode a `.yaml` or `.yml` file must contain `services`. Compose resolves variables using the environment and `.env`.
- In a directory, `Chart.yaml` wins even if `compose.yaml` exists. Pass the file directly to select Compose.
  Otherwise teachart checks `compose.yaml`, `compose.yml`, `docker-compose.yaml`, then `docker-compose.yml`.
- A standard Helm chart produces Compose as above. A TeaChart chart is rendered in a temporary directory with
  `-f/--values`, `--set` and other chart overrides before conversion. Use `--chart-type teachart` to force that type.
- `-p` sets the project name. Output defaults to `./<project>-helm`. Use `-o/--output` to change it.
  A nonempty directory causes an error unless `--force` removes and replaces it. Warnings go to stderr.
  The last stdout line gives the absolute output path. `--strict` fails before writing on any skip.
  `--publish-all`, `--kube-version` and the `--ingress` flags have no effect and produce notices.

#### Generated chart

`Chart.yaml` uses the project name, `apiVersion: v2` and `version: 0.1.0`. `templates/` contains service templates,
`_helpers.tpl` for names and labels, and a new `NOTES.txt` listing Services and `kubectl port-forward` examples.
**Install only one release per namespace.** Resource names use Compose service names without a release prefix
so that addresses like `http://backend:9000` keep working. A second release can fail on existing resources.

Edit `values.yaml` or override these keys with Helm. Protect the chart because `env` can include plain text passwords.

| Key | Settings |
|---|---|
| `services.<name>` | `image.repository`, `image.tag`, `image.pullPolicy`, `replicas`, `env`, `service.type`, `service.ports`, `resources` |
| `persistence.<volume>` | `size` (default `1Gi`), `storageClass` (cluster default unless a class was specified) |

After running the first conversion example above, use these commands with `./demo-helm`.
The upgrade changes `services.web.env.MESSAGE`, the `MESSAGE` variable on the demo fixture's `web` service.

``` bash
helm lint ./demo-helm
helm template demo ./demo-helm
helm install demo ./demo-helm -n demo --create-namespace --wait
helm upgrade demo ./demo-helm -n demo --set services.web.env.MESSAGE=changed --wait
```

#### Mapping

| Compose | Kubernetes result |
|---|---|
| `restart` omitted, `always` or `unless-stopped` | Deployment with `deploy.replicas` or `scale` (default 1). Uses `Recreate` with a PVC |
| `restart: "no"` or `on-failure` | A one-shot service becomes an initContainer in each long-running service that depends on it directly or through other one-shot services. teachart adds initContainers and their volumes in dependency order and stops at another long-running service. A one-shot service never used as an initContainer becomes a Job with `Never` or `OnFailure` respectively |
| `x-kubernetes.container.sidecar: true` | The service becomes an initContainer with `restartPolicy: Always` in each long-running service that depends on it directly or through one-shot or other marked services. It keeps its ports and probes. Kubernetes waits only for its `startupProbe`, so without a saved one, the `service_healthy` condition of services that depend on it is skipped with a warning. If no long-running service depends on it, for example because only a Job uses it, it stays a separate workload |
| `image`, `pull_policy`, `entrypoint`, `command`, `working_dir` | Image, pull policy (`Always`, `Never`, otherwise `IfNotPresent`), `command`, `args`, `workingDir` |
| `environment`, `env_file` | In explicit `env` entries, teachart escapes `$` as `$$` in literal Compose values and Helm overrides so Kubernetes keeps them literal |
| `user` (`uid` or `uid:gid`) | Numeric IDs set `securityContext.runAsUser` and, if supplied, `runAsGroup`. `root` sets UID 0 and leaves `runAsGroup` unset. `root:root` sets both UID and GID to 0 |
| `privileged`, `read_only`, `cap_add`, `cap_drop` | `securityContext` settings for privilege, read-only root filesystem and capabilities |
| `ports`, `expose` | Same-name ClusterIP Service using container ports. A host port in 30000–32767 sets `nodePort` and switches to NodePort. Other host ports are discarded |
| `healthcheck` (`CMD` or `CMD-SHELL`) | Exec liveness and readiness probes, using `/bin/sh -c` for shell commands. Interval, timeout, start period and retries set period, timeout, initial delay and failure threshold |
| `deploy.resources.limits` / `reservations` | CPU and memory `resources.limits` / `requests` |
| Anonymous volume | A separate `emptyDir` for each mount, with a notice |
| Named volume with `x-kubernetes.emptyDir: true` | Restored as an `emptyDir` shared within the pod. Compose-only services and their dependencies do not determine storage type |
| Ordinary named volume | PVC with the Compose volume key normalized to a DNS label (`db_data` becomes `db-data`). The default access mode is `ReadWriteOnce`. Conversion fails if two keys produce the same PVC name |
| Bind mount of a project file or a TeaChart render file or directory | Read-only ConfigMap at the same target, one key per file |
| Other project directories, including missing paths | PVC `<service>-<directory>`, shared for the same source within a pod. Existing data is not copied |
| Outside bind source such as `/etc/localtime` | Read-only `hostPath` on the node, with a notice. Docker socket mounts are skipped |
| `configs` (`file` or `content`), `secrets` (`file`) | ConfigMap or Secret at `target`, default `/<name>` or `/run/secrets/<name>` respectively. Explicit `mode` wins, otherwise `0755` for `.sh` and `0444` for other files. Services converted from Helm use the Kubernetes default `0644` instead |
| Proxy added by `--ingress` | Omitted with its ports, configuration and volume. The original Ingresses return with all their annotations, together with the TLS Secrets that came from the chart |
| Scheduler and task services of a CronJob | Omitted. The original CronJob returns, see "CronJobs" |
| Job with only upgrade hooks | The original Job returns with its hooks, weight, delete policy, ConfigMaps, Secrets and PVCs. Changes to its service in `compose.yaml` are not included |
| Job with an install hook | If any install Job of the chart names a ServiceAccount other than `default`, all of them return as the original Jobs, like Jobs with only upgrade hooks. For exceptions, see "Hook Jobs". Otherwise the Job follows the rule for `restart: "no"` above and becomes an initContainer or a Job without a hook. If it also had an upgrade hook, `helm upgrade` then no longer runs it as one. If it has the same name as a restored hook Job, it is renamed `<name>-install`, with a notice |
| PVC with a hook that a generated workload mounts | If a restored `pre-install` Job also uses it, keeps only the `pre-install` hook, without the delete policy `hook-succeeded`. In other cases, keeps its hook only if that is `pre-install` alone and the delete policy does not include `hook-succeeded`. Otherwise it becomes an ordinary PVC, with a notice. If the PVC still exists as a hook, `helm upgrade` may need `--take-ownership` |

#### `x-kubernetes`

Docker Compose ignores these extensions. Use them for Kubernetes settings or keep the metadata written by
Helm → Compose for a round trip. Unknown extension fields and invalid types cause errors with the field path.

``` yaml
services:
  worker:
    image: busybox:1.37.0
    command: [httpd, -f, -p, "8080"]
    volumes: ["/var/run/docker.sock:/var/run/docker.sock"]
    x-kubernetes:
      serviceAccountName: worker
      environment: {BACKEND: "kubernetes"}
      excludeVolumes: [/var/run/docker.sock]
      files: {"/etc/worker.conf": "mode=cluster"}
      ports: [8080]
x-kubernetes:
  manifests:
    - apiVersion: v1
      kind: ServiceAccount
      metadata: {name: worker}
```

| Location | Fields and behavior |
|---|---|
| `services.<name>.x-kubernetes` | `serviceAccountName` selects the pod account. `environment` merges string values and wins on duplicate keys. `excludeVolumes` omits listed container paths without counting a skip. `files` maps extra target paths to ConfigMap contents |
| Same service | `composeOnly` is an optional boolean (default `false`). When `true`, teachart omits this service and all `depends_on` entries pointing to it from the chart. Neither omission counts as a skip |
| Same service | `composeOnlyDependsOn` lists `depends_on` entries that only set the startup order in Compose. teachart omits them from the chart without counting a skip, prints a notice if the service was deleted and ignores names that are not in `depends_on` |
| Same service | `hook` marks every service of a hook Job, including init containers and helpers, so that `upgrade` and `rollback` recognize them. Helm → Compose sets `job` (`<namespace>/<name>`), `types` (list of `pre-install`, `post-install`, `pre-upgrade` and `post-upgrade`) and `weight` (default 0) |
| Same service | `composeOnlyHealthcheck` is an optional boolean (default `false`). When `true`, teachart ignores the Compose `healthcheck` and restores only the saved probes. It is set on health checks converted from `httpGet` and `tcpSocket`, and on all health checks of native sidecars, including `exec`. Without a saved `livenessProbe`, the health check counts as skipped, unless the service is a sidecar with a saved `startupProbe` |
| Same service | `ports` adds numbers or objects with `port`, optional `name`, `targetPort` (number or name) and `protocol` (`TCP`, `UDP` or `SCTP`). `livenessProbe`, `readinessProbe` and `startupProbe` supply Kubernetes probes and override generated ones |
| Same service | `tlsSecrets` on the `--ingress` proxy lists the chart's Secrets named in `spec.tls`. Each entry has a `name`, `data` (Secret key to the name of a top-level Compose secret, `{}` for a Secret without data) and an optional `type` (default `kubernetes.io/tls`). teachart restores these Secrets with the current content of the files. An entry with `{}` is not restored; it only makes the conversion fail if another Secret has the same name and different content. `manifest: true` marks a Secret that is also in `x-kubernetes.manifests`, for example for a CronJob: changed files then update the Secret there. Without this mark, the conversion fails if `manifests` has a Secret of the same name with different content, unless that Secret has a Helm hook and comes from the namespace of the Ingress. Both are then kept |
| Same service | `podSecurityContext` restores the pod-level `fsGroup`, `fsGroupChangePolicy` (`Always` or `OnRootMismatch`) and `supplementalGroups`. Matching `group_add` entries do not count as skips |
| Same service | `fileDirectories` lists container directories that were whole ConfigMap or Secret volumes, each with `path` and optional `secret: true`, `defaultMode` and `modes` (file path to mode). The directory mounted there and all files mounted below it (`configs`, `secrets`, `x-kubernetes.files` and single-file bind mounts) return to one volume with the symbolic links Kubernetes creates. If they come from both ConfigMaps and Secrets, it is a `projected` volume. A bind-mounted file from outside the project is skipped |
| `services.<name>.x-kubernetes.container` | `pod` identifies the original pod. On conversion back to Helm, teachart groups long-running Compose services with the same `pod` into one multi-container workload. `index` restores the original container order, starting at zero |
| Same `container` | `ports` records `containerPort`, `name` and `protocol`. `primary: true` marks the first regular container. Services target the restored pod. For older projects without `pod`, teachart uses the primary container's service when no container declares a numeric target port |
| Same `container` | `sidecar` is an optional boolean (default `false`) that marks a native sidecar. Helm → Compose sets it, and you can set it in your own Compose files. See the mapping above for the result |
| Same `container` | To preserve `$(VAR)` expressions or downward API references, teachart saves the original `command`, `args` and explicit `env` entries in declaration order, including duplicate names. It stores resolved `configMapKeyRef` and `secretKeyRef` values as literals. Overrides from `x-kubernetes.environment` or Helm values replace only the last definition of each name |
| Same `container` | `envFrom` stores inherited values as resolved name/value pairs. On conversion back, teachart writes them to a Secret referenced through `envFrom.secretRef`. Explicit `env` entries take precedence over inherited values |
| Same service | `statefulSet` requires `name`, `ordinal`, `serviceName` and `replicas`. Optional `podManagementPolicy` and `volumeClaimTemplates` restore ordering and claims. Services with the same set name merge into one StatefulSet using the lowest ordinal's containers as the pod template |
| Top-level `x-kubernetes.services` | Replaces automatic Services. Each entry needs a DNS label `name`, `selector` (list of Compose service names) and `ports` (objects as above, also allowing `nodePort`). Optional `type` is `ClusterIP`, `NodePort` or `LoadBalancer`. `headless: true` sets `clusterIP: None`. `publishNotReadyAddresses: true` keeps DNS records for pods that are not ready |
| Top-level `x-kubernetes.manifests` | List of resources with `apiVersion` and `kind`, such as Role and RoleBinding. Each gets a separate template. Literal `{{` is escaped and `metadata.namespace` removed so namespaced resources use the release namespace. So do ServiceAccount subjects of role bindings, unless they name a namespace other than that of the original release. Helm → Compose also saves each CronJob and each hook Job to be restored (see "Hook Jobs") here, with the ConfigMaps and Secrets it uses and the PVCs that no other workload uses. ConfigMaps, Secrets and PVCs with a hook are always saved, whether used or not |
| `services.<name>.x-kubernetes.statefulSet.volumes` | Maps claim template names to Compose volume names when they differ from `<claim>-<set>-<ordinal>` |
| `volumes.<name>.x-kubernetes` | `accessModes` (list), `size` and `storageClassName` set PVC defaults. An explicit empty `storageClassName` requests no class |
| Same volume | `emptyDir` is an optional boolean (default `false`). Set it to `true` to restore the volume as a pod-local `emptyDir` |
| Same volume | `claimName` is optional and sets the name of the PVC, which otherwise comes from the volume key. teachart sets it when a restored CronJob or hook Job uses the PVC, or when a service mounts a PVC that has a hook. It is also set on a volume that no service mounts because the CronJob was skipped |

Convert a project back to Helm with the same or a newer version of teachart than the one that generated it. Older versions report newer fields such as `composeOnlyHealthcheck`, `tlsSecrets` and `hook` as unknown and fail.

To avoid name collisions, teachart appends `-inherited-env-<hash>` to `<workload>-<container>`.
The hash is the first 12 hex digits of SHA-256 over the workload name, a NUL byte and the container name.
To keep the Secret name within 63 characters, teachart shortens the prefix as needed, then trims any trailing hyphens.

Helm renders the Secret manifests for the pod's inherited variables and encodes the list as JSON.
For Deployments and StatefulSets, the pod template's `checksum/inherited-env` annotation holds the SHA-256 checksum of that JSON.
Changing an inherited value during a Helm upgrade changes the checksum,
triggering a rollout so new pods pick up the value.

Standalone Jobs omit this annotation because their pod templates are immutable. After changing an inherited value,
delete and re-create the Job to run it with the new value, or uninstall and reinstall the Helm release.

### Testing with kind

Allow at least 2 GB for normal tests and 4 GB for the Gitea HA sample. In our measurements, that sample peaked at about 2.9 GiB
for the whole kind node and about 810 MiB in Compose. WSL2 defaults to half of host RAM.
To raise the limit, set `memory=4GB` or more under `[wsl2]` in `%UserProfile%\.wslconfig`, run `wsl --shutdown`
in PowerShell after saving your work, then restart WSL and Docker.

1. Install Ubuntu with `wsl --install -d Ubuntu` in PowerShell. Install Docker Desktop with the WSL2 engine,
   enable Ubuntu under **Settings → Resources → WSL Integration** and start Docker Desktop.
2. In Ubuntu install [Go](https://go.dev/doc/install) 1.27 or later and run `sudo apt update && sudo apt install make git curl tar`.
   From the repository root on Linux or WSL2 (amd64 or arm64), run the following commands.

``` bash
docker version
docker compose version
make kind-tools
export PATH="$PWD/bin:$PATH"
make kind-up
kubectl --context kind-teachart get nodes
make test-e2e-kind
```

`make kind-tools` installs kind v0.33.0, kubectl v1.38.0 and Helm v4.3.3 into `bin/`.
`make kind-up` creates or reuses `teachart` (pinned `kindest/node:v1.37.0`) and sets up `teachart-rwx`
for single-node ReadWriteMany tests with local-path-provisioner v0.0.39.

`make test-e2e-kind` builds teachart, converts, lints and installs charts in temporary namespaces, checks the
demo over port forwarding and deletes the namespaces. Export `TEACHART_GITEA_CHART_DIR` with the absolute path
to a [TeaChart/gitea](https://github.com/TeaChart/gitea) checkout before running to include admin login and runner
status checks. Otherwise Gitea is skipped. Missing tools or context also cause skips. `make test` excludes kind by default.
The health check tests (`TestProbe…`) run in Docker only, do not need the cluster and fail if Docker is missing.

| Target | What it runs |
|---|---|
| `make test-samples-roundtrip` | Converts the four [samples](tests/samples/README.md) to Compose and back, then runs `helm lint`. No Docker or cluster required. Skips without Helm |
| `make test-e2e-samples` | Runs `gitea-default`, `gitea-ha`, `grafana` and `keycloak` in Compose, checks the round trip and tests the resulting charts on kind |
| `make test-e2e-samples SAMPLES=gitea-ha` | Runs just HA. Use comma-separated names for a subset |
| `make kind-down` | Deletes the `teachart` cluster |

Run samples on an isolated host with free ports. They use public test credentials and can publish ports on all interfaces.
If Docker Hub limits pulls, run `docker login`, then `docker pull IMAGE:TAG` and `kind load docker-image --name teachart IMAGE:TAG`
for each affected image from the sample tables.

### Unsupported Helm and Kubernetes features

**Skip** means teachart omits the item from the target runtime and warns. `--strict` turns skips into errors.
**Notice** means conversion continues even in strict mode. A round trip preserves selected metadata. It cannot recover the original templates.

#### Helm → Compose

| Feature | Result |
|---|---|
| HPA, PDB, NetworkPolicy, IngressClass, ServiceAccount, Role/RoleBinding, rendered CRD and other unknown kinds | Skip by kind. Save rendered resources in `x-kubernetes.manifests` for Helm. Files in `crds/` are outside template rendering |
| Ingress without `--ingress`, or with an API other than `networking.k8s.io/v1` such as `v1beta1` | Skip and save in `manifests`. A TLS Secret used only by such an Ingress is not saved |
| Ingress backend that is a `resource`, an ExternalName or hook Service, a missing Service or TCP port, or a Service without a workload (Jobs and CronJobs do not count) | Skip. The path returns 503, because without it a shorter path could send the request to the wrong service |
| Ingress path with a regular expression that Go cannot parse | Skip the path. Other paths of the same host may receive its requests. If the path must return 503, all requests that start with its literal prefix return 503 unless a longer path matches |
| Ingress host name that Kubernetes does not accept | Skip its rules or TLS entry |
| Ingress rules with the same host, path and type, or several default backends | Conflict warning, does not fail `--strict`. The first one by namespace and name is used |
| Ingress path type `ImplementationSpecific` | Treated as `Prefix` |
| Unsupported Ingress annotations | See "Ingress annotations" |
| Secrets named only by the `auth-secret` or `auth-tls-secret` annotation | Not saved, so converting back to Helm does not restore them. Create them yourself |
| CronJob | Notice. The scheduler service mounts the Docker socket, see "CronJobs". A `livenessProbe` of a task container is ignored with another notice |
| CronJob with `@every`, an invalid `schedule` or an invalid `timeZone` | Skip the CronJob and save it in `manifests` |
| `completions` or `parallelism` above 1, or `status.podIP`, in a CronJob | Skip the field or variable |
| `status.podIP`, or a sidecar's `startupProbe` other than `exec`, in a Job with only upgrade hooks | Skip the variable or probe |
| Job with a native sidecar | Notice. The sidecar keeps running after the Job finishes. Stop it yourself. For exceptions, see "Hook Jobs" |
| Test hooks, `templates/tests/` and other `helm.sh/hook` resources, such as `pre-delete` and `pre-rollback` Jobs or a hook ServiceAccount | Skip and save in `manifests`. Not skipped are non-test Jobs with an install or upgrade hook and the ConfigMaps, Secrets and PVCs with such a hook that these Jobs use. `lookup` returns an empty result |
| Hook Job that matches several hook ConfigMaps, Secrets or PVCs with the same name but different content | Skip all but one, preferably one with an upgrade hook |
| Templates that depend on `.Release.IsUpgrade` | Always rendered as an install, see "Hook Jobs" |
| ExternalName Service or selector matching no workload | Skip and save in `manifests`. A Service in `manifests` takes precedence over a generated Service of the same name. If it has a hook, it only replaces an automatic Service; an entry in `x-kubernetes.services` is kept next to it |
| Undeclared named `targetPort` | Skip that port. If `port` differs from the resolved target, a notice directs peers to `targetPort` because aliases cannot remap ports |
| Random host ports | Multi-replica Deployments and ReplicaSets get random host ports. Use the service name in the notice. For a scaled `web` service, find replica 2 with `docker compose port --index 2 web 8080`. For separate services `web-0` and `web-1`, use `docker compose port web-1 8080` (equivalent to `docker compose port --index 1 web-1 8080` in the notice) |
| Fixed host ports | Only StatefulSet ordinal 0 publishes the Service port. Duplicate fixed port/protocol pairs trigger a conflict warning and may fail at startup |
| DaemonSet, large StatefulSet | Notice. Run one DaemonSet replica and all StatefulSet replicas (warn above 10 about CPU and memory) |
| Duplicate workload name | Notice. Append the lowercase kind. A second collision is an error |
| `grpc` liveness probe | Skip. `httpGet` and `tcpSocket` are converted, but skipped if the container has no port with the given name, or if the probe has no `host` and only another container of the pod declares the port |
| Readiness and startup probes | Compose ignores them without a warning, except that `startupProbe` extends `start_period` for `httpGet` and `tcpSocket` liveness probes. `httpGet`, `tcpSocket` and `grpc` probes are kept in `x-kubernetes` for Helm. For native sidecars, `startupProbe` becomes the `healthcheck` (skipped with a warning if it cannot be converted), and `exec` probes are kept too |
| Other downward API fields such as `spec.nodeName`, or `resourceFieldRef` | Skip the variable in Compose. Keep the original reference in `x-kubernetes.container.env` for Helm |
| `runAsGroup` without `runAsUser` | Skip the group |
| ConfigMap or Secret missing from the workload's namespace in rendered output | Skip the affected environment source, variable or volume. If other namespaces have a resource of that name, it is not used, but the warning names those namespaces. Optional missing references are silent |
| Key missing from a ConfigMap or Secret in the workload's namespace | Skip the affected variable or mounted key. The warning names the key and the resource. Other namespaces are neither searched nor named. Optional missing references are silent |
| Two ConfigMaps or two Secrets that would get the same directory under `files/` | Error. Nothing is written |
| Undefined volume or unsupported volume type | Skip the mount or volume |
| `subPath` with no matching ConfigMap/Secret key, or a PVC `subPath` that is absolute or contains `..` | Skip the mount |
| `subPath` on a `volumeClaimTemplates` volume installed by an earlier version | Skip the `subPath` and mount the whole volume. See "PVC sub-paths" for moving the data |
| `subPathExpr` on a PVC | Skip the expression and mount the whole volume |
| `emptyDir` mounted both whole and by `subPath`, or with nested `subPath` values such as `a` and `a/b` | Skip the `subPath` mounts because separate volumes could not share their files. `subPathExpr` on an `emptyDir` is also skipped |
| `emptyDir` shared by containers of a replicated Deployment | Notice. Each service uses a private mount because Compose cannot share it only within each replica |
| Non-root access to an `emptyDir` of a replicated Deployment | Notice. Compose does not adjust write permissions on per-replica anonymous volumes |
| `fsGroup` | Applied to the root of PVC volumes when a container sets a non-root user, see "Mapping". Otherwise only kept in `x-kubernetes` for Helm |
| Shared `emptyDir` with `medium: Memory` | Notice. Use a named volume because services cannot share tmpfs. Services scaled by Compose get private tmpfs mounts |
| Windows | Keep `hostPath` as supplied. Docker Desktop determines whether it works. Secret mode `0600` is not enforced |

#### Compose → Helm

| Feature | Result |
|---|---|
| Workloads from different namespaces | The generated chart uses a single namespace. Conversion fails if workloads from different original namespaces would have the same name there |
| ConfigMaps, Secrets and PVCs from different namespaces | If ConfigMaps or Secrets of CronJobs or of restored hook Jobs, or Ingress TLS Secrets, would have the same name there as another saved ConfigMap or Secret, equal ones become one resource and different content makes the conversion fail. PVCs of CronJobs and of restored hook Jobs are never merged, because their data can differ: conversion fails if another PVC would have the same name there. ConfigMaps and Secrets with a hook in `manifests` are not merged with each other or with others there either |
| Unset `${TAG}`, ignored flags | Notice. Substitute an empty string. `${TAG:?}` fails if missing or empty. Ignore `--publish-all`, `--kube-version` and the `--ingress` flags with a notice |
| `networks` (except plain default), `network_mode`, `container_name`, `hostname`, `logging`, other unmapped service or `deploy` fields | Skip each reported field. Network aliases and static IPs do not configure Kubernetes networking |
| Unsupported nested options | Skip each reported path, such as `healthcheck.start_interval`, `ports[0].host_ip`, non-ingress port `mode`, `uid` or `gid` in `configs` or `secrets`, `volumes[0].bind.propagation` and `volumes[0].volume.nocopy`. `nocopy` is not reported for `emptyDir` volumes, mounts with `volume.subpath` or with `podSecurityContext.fsGroup` because Kubernetes never copies image contents |
| `group_add` | Skip each group that is not listed in `x-kubernetes.podSecurityContext` |
| `depends_on.<service>.restart: true` or `required: false` | Skip each option even when the dependency becomes an initContainer |
| `build` | Skip when `image` is present. Missing `image` is an error |
| Invalid service name | Notice. Lowercase, replace invalid runs such as `_` with `-`, trim hyphens, prefix `svc-` if needed and shorten names over 63 characters with a hash. Environment references stay unchanged. Name or PVC collisions are errors |
| User or group names other than `root` | Skip each unsupported name with a warning. The user and group are checked independently |
| `depends_on` targeting a long-running service | Skip the dependency, unless the target becomes a native sidecar in the same pod. Kubernetes provides no startup order. Missing dependencies that reach conversion are ignored with a notice. Cycles are errors |
| Shared one-shot dependency or native sidecar | Notice. The initContainer runs in each dependent pod. Skip initContainer ports (including `expose`). Probes are omitted silently. Native sidecars keep their ports and probes |
| Service merged into a pod that uses a different ServiceAccount | Skip the service's `serviceAccountName`, for each such pod. The container runs with the pod's account and can lack permissions. Convert the original chart again with this version of teachart, or adjust the account yourself |
| Generated Job without a hook whose ServiceAccount, or a binding of it, is available only during a hook | Warning that counts as a skip. The Job can fail or block the installation. The remedy is the same as in the previous row |
| No `ports`, `expose` or extension ports | Notice. No automatic Service |
| Anonymous volumes | Notice. `<service>: mapped anonymous volume at <path> to emptyDir` means the volume lasts for the lifetime of the pod. This mapping passes `--strict` |
| `/var/run/docker.sock`, unsupported mount types such as `tmpfs` | Skip the mount. Excluding its target explicitly avoids the skip. An unmatched `excludeVolumes` path gives a notice |
| External or environment-backed files (`configs` / `secrets`) | Skip the file. Ordinary service `env_file` values are loaded. Files or generated ConfigMap/Secret payloads over 1 MiB cause an error |
| Outside bind path or nonempty project directory | Notice. Mount the node path read-only or create a PVC without copying directory contents, respectively |
| Stale `statefulSet` metadata | Notice. Renumber gaps from zero, ignore missing replicas and replace `replicas` with the count of distinct remaining ordinals |
| Stale Service `selector` | Notice. Ignore missing services and initContainers. Omit the Service if a nonempty list loses all targets |

Two other CLI warnings concern project files. `teachart init` warns before overwriting existing files.
`teachart uninstall --volume` warns and uses `--volumes` instead.

### For Chart developer

#### Create a chart

Run `teachart init -n NAME` (`--name NAME`) in your project directory. Use 1 to 250 ASCII letters, digits, dots, underscores or hyphens for the name.
If any of the generated files already exist, TeaChart prints a warning and overwrites them.

``` bash
teachart init -n demo
```

| Path | What to put here |
| --- | --- |
| `demo/Chart.yaml` | Chart metadata. `init` sets the name and description and starts both `version` and `appVersion` at `0.0.1`. Leave out `apiVersion` for automatic detection as a TeaChart chart. |
| `demo/values.yaml` | Default values for your templates. `image` defaults to `nginx:alpine`. |
| `demo/templates/NOTES.txt` | Instructions that TeaChart renders and displays after a successful installation. |
| `demo/templates/compose.yaml` | A Compose template that uses `.Values.image` for the `web` service. |

#### TeaChart dependencies

Declare other TeaChart charts in `Chart.yaml`. TeaChart uses copies in `charts/` first and loads missing dependencies in memory.

```yaml
dependencies:
  - name: cache
    repository: file://../cache
    condition: cache.enabled
  - name: worker
    repository: git+https://example.org/team/worker.git
    version: v1
```

`file://` paths are relative to the declaring chart. Helm repositories (`http://`, `https://`) and `oci://` use semver constraints.
For `git+https://`, `git+ssh://` and `git+file://`, the address of the repository alone means the chart at its root. `version` selects an exact tag, and a tag that does not exist is an error. Omit it or use `latest` to select a tag by the [same rules as for repositories](#add-and-update-git-repositories): the highest stable version, then the highest pre-release, then the tag with the latest commit time. If there are no tags, the newest commit of the default branch is used. To use a pre-release when a stable version exists, name its tag in `version`. Only tags currently on the remote are considered. Git dependencies ignore `Chart.lock`.

In this example, set `cache.enabled` to `false` to render the parent chart without the cache service.

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

For a chart in a subdirectory, add `//` and its path to the Git address. `version` then follows the [tag rules for several charts](#several-charts-in-one-git-repository), so `1.2.0` looks for `worker-1.2.0` first here:

```yaml
dependencies:
  - name: worker
    repository: git+https://example.org/team/charts.git//charts/worker
    version: 1.2.0
```

`name` must match the name in the dependency's `Chart.yaml`. A chart can use `file://` to depend on another chart in the same repository: `file://../db` in `charts/worker` reads `charts/db` from the same commit.
The first `//` in the path of a Git address is always this separator. If an older address has extra slashes in the repository path, remove them.

To publish a TeaChart dependency in a Helm repository, package it with `teachart package`, which keeps `Chart.yaml` as it is. Do not use `helm package`: it adds `apiVersion: v1`, so TeaChart rejects the package as a standard Helm chart.
Place `file://` dependencies in `charts/` before packaging, otherwise packaging fails.

``` bash
teachart package ./cache
helm repo index .
```

To publish it in an OCI registry instead, see [Push a chart to an OCI registry](#push-a-chart-to-an-oci-registry).

#### Values and templates

To serve a page with BusyBox, change the existing `image` setting in `demo/values.yaml` to the following value.

``` yaml
image: busybox:1.37
```

Users can override defaults with `-f` or `--set`. To check the merged values before rendering, add a JSON schema in `demo/values.schema.json`.
For example, with the following schema, `--set image=123` fails because `image` must be a string.

``` json
{"type": "object", "properties": {"image": {"type": "string"}}}
```

TeaChart uses Helm's template engine. Use `.TeaChart` in place of `.Chart`.

| Field | Value |
| --- | --- |
| `.TeaChart.Name`, `.TeaChart.Version`, `.TeaChart.AppVersion`, `.TeaChart.Description` | Fields from `Chart.yaml`, available through Helm's `chart.Metadata`. |
| `.TeaChart.ProjectName` | Compose project name, by default the last component of the project directory. |
| `.TeaChart.ProjectDir` | Project directory, by default the current working directory. |
| `.TeaChart.TempDir` | Project directory joined with `--temp-dir-name` (default `.teachart`). Rendering uses a system temporary directory for `lint` and for `convert` when converting a TeaChart chart to Helm. |
| `.TeaChart.IsRoot` | `true` for the root chart. |

Use `.Values` for merged values, `.Files` for extra files bundled with the chart and `.Template` for the current template's name and base path.
The renderer also defines `.Release`, `.Capabilities` and `.Subcharts`. TeaChart leaves `.Release` and `.Capabilities` unset, and support for subcharts is incomplete.

From the project directory, create the directory for the startup script.

``` bash
mkdir -p demo/templates/scripts
```

Save the startup script as `demo/templates/scripts/start.sh`.

``` sh
#!/bin/sh
set -eu
mkdir -p /www
echo 'Hello from {{ .TeaChart.Name }}' > /www/index.html
exec httpd -f -p 8080 -h /www
```

Update the generated `demo/templates/compose.yaml` as shown below to mount and run the script and publish port 8080.
Use `printf` to build the full volume specification from `.TeaChart.TempDir`.
Pass the result to `quote` so YAML preserves backslashes, double quotes and apostrophes in the path.

``` yaml
services:
  web:
    image: {{ .Values.image | quote }}
    volumes:
      - {{ printf "%s/scripts/start.sh:/start.sh:ro" .TeaChart.TempDir | quote }}
    command: ["/start.sh"]
    ports:
      - "127.0.0.1:8080:8080"
```

TeaChart saves each non-empty result under `.teachart/` in the project directory, keeping the path relative to `templates/`.
For example, `templates/scripts/start.sh` becomes `.teachart/scripts/start.sh`.

- TeaChart passes all rendered `.yaml` and `.yml` files with content to Docker Compose as configuration files.
- It creates `.sh` files with mode `0755` and other files with mode `0644`.
- Use files whose names start with `_`, such as `_helpers.tpl`, for shared template definitions. These partials produce no output files.
- To save files in another project subdirectory, pass a single directory name such as `--temp-dir-name .gen`. Use the same name when uninstalling.

#### Try the chart locally

Run these commands from the directory containing `demo/`. `teachart template` prints the rendered files. Add `--save` to write them to disk.
`teachart lint` renders in strict mode and checks the Compose configuration.

``` bash
teachart template --dir ./demo
teachart lint ./demo
```

Use `--dir` to install the local chart without running `teachart repo add`.
Open <http://127.0.0.1:8080/> to see `Hello from demo`, then run `teachart uninstall` from the same project directory.

``` bash
teachart install --dir ./demo
```

#### Push a chart to an OCI registry

Package the chart, log in to the registry and push the archive. TeaChart reads the name and version from the archive and adds them to the address. This example creates `ghcr.io/me/charts/demo:0.1.0`. On success, `push` prints the full address and the digest.

``` bash
teachart package ./demo
docker login ghcr.io
teachart push demo-0.1.0.tgz oci://ghcr.io/me/charts
```

The version must be a full `x.y.z`, such as `0.1.0`. `package` also accepts `1.0`, but `push` does not. `push` only takes TeaChart charts. For a standard Helm chart, use `helm push`.

Others can then install the chart from its `oci://` address:

``` bash
teachart install oci://ghcr.io/me/charts/demo --version 0.1.0
```

They can also declare it as a dependency in `Chart.yaml`. Here the address does not include the chart name:

```yaml
dependencies:
  - name: demo
    repository: oci://ghcr.io/me/charts
    version: 0.1.0
```

We recommend `docker login` for authentication. `push` also accepts `--username` (`-u`) and `--password`, but a password given this way stays in your shell history. Over plain HTTP, credentials are only sent to `localhost` and private IP addresses, and any other registry needs HTTPS. `push`, `install` and dependencies reject `oci://` addresses that contain credentials.

If the version already exists in the registry, `push` refuses to replace it. Use `--force` (`-f`) to overwrite it:

``` bash
teachart push demo-0.1.0.tgz oci://ghcr.io/me/charts --force
```

`push` also stops if it cannot check whether the version exists, for example because you have no read permission. `--force` skips the check. The check does not lock the version: if two people push the same version at the same time, one can overwrite the other.

### For TeaChart developer

#### Set up the development environment

We recommend opening this repository in the [Dev Container](.devcontainer/devcontainer.json).
It provides Go 1.27 and Docker-in-Docker and runs `make deps` after creation.
Tests that install charts require a running Docker daemon.
For a manual setup, install the latest Go 1.27 patch release, Docker, GNU make and Git.
[go.mod](go.mod) requires Go 1.27.0, but `make checks` runs `govulncheck`, which can fail on patch releases with known standard library vulnerabilities.
Use a shell with `date`, `grep` and `cut`, then run `make deps` in the repository root.

#### Build and test

| Command | What it does |
| --- | --- |
| `make deps` | Download Go modules and install the development tools. |
| `make build` | Build the `teachart` executable in the repository root. Run `./teachart version` to check it. |
| `make test` | Run Go tests. Use `TEST_TAGS` for build tags and `GOTESTFLAGS` for extra `go test` flags, e.g. `make test TEST_TAGS=integration GOTESTFLAGS='-v -count=1'`. |
| `make lint` | Run `golangci-lint`. |
| `make lint-fix` | Run `golangci-lint` and apply available fixes. |
| `make checks` | Run `make tidy`, check for changes to `go.mod` and `go.sum`, then run `misspell` and `govulncheck`. |
| `make tidy` | Run `go mod tidy` with the compatibility version from `go.mod`. |

#### CI

[build-tests.yml](.github/workflows/build-tests.yml) runs these commands on Ubuntu for pull requests and pushes to `main`. Run them locally before opening a pull request.

``` bash
make deps
make checks
make lint
make build
make test
```

[release.yml](.github/workflows/release.yml) runs `make deps`, `make checks`, `make lint` and `make test` on pushes of tags matching `v*.*.*`. Only after they pass does GoReleaser build and publish the six archives and `checksums.txt`.

#### Release

Before tagging, merge `.github/release-notes/vX.Y.Z.md`, whose content starts with the level-2 heading `Highlights`. The file name must match the tag, and pre-releases need a file too. The release fails if it is missing.

Then tag the commit with `vX.Y.Z` and push the tag. A tag containing `-`, such as `v0.1.0-rc.1`, creates a pre-release. GitHub still generates the list of pull requests in the release notes.

``` bash
git tag v0.1.0-rc.1
git push origin v0.1.0-rc.1
```

Publishing the same tag again fails. To publish it again, first delete the GitHub Release and the tag, then recreate and push the tag.

`teachart version` starts with `teachart version <tag>` (including `v`), followed by commit, build date, commit date, Go version and platform on separate lines.
`--format` accepts `text` (default), `json` or `yaml`. `--short` prints just the version even when a format is specified.
`make build` uses `git describe --tags --always --dirty`. With no reachable tag it shows the short commit hash, with `-dirty` for local changes.
If you run `go build` without the Makefile's linker flags, `teachart version` shows `(devel)`.

``` bash
teachart version
teachart version --short
teachart version --format json
teachart version --format yaml
```

#### Code structure

| Directory | Contents |
| --- | --- |
| `cmd/teachart` | CLI commands and flags |
| `internal/query` | Helpers shared by the version queries of Git and Helm sources |
| `pkg/app` | Defaults and starter chart files |
| `pkg/compose` | Docker Compose client |
| `pkg/convert` | Conversion of Kubernetes resources to Compose projects |
| `pkg/engine` | TeaChart dependencies, template rendering and output files |
| `pkg/helmchart` | Chart type detection and standard Helm chart location, loading and rendering |
| `pkg/options` | Global and chart options |
| `pkg/release` | Install records and revision history for deployed charts |
| `pkg/repo` | Git repository management with `go-git` |
| `pkg/values` | TeaChart metadata for templates |
| `tests/data` | Test fixtures |

## License

TeaChart is released under the MIT License with additional terms that exclude
Forgejo-related parties. See [LICENSE](LICENSE) for the full text.
