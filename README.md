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

For a bundled PostgreSQL service, use this setting.

```yaml
postgresql:
  enabled: true
```

For external PostgreSQL, use the database section of `gitea.config` to specify the database type, host (for example, `db.example.org:5432`), database name and credentials. The following setting only disables the bundled service.

```yaml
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

TeaChart manages Git repositories with `go-git` under `repos` next to the executable. Choose a valid directory name for `REPO_NAME`. Use `--force` (`-f`) to overwrite an existing repository.

``` bash
teachart repo add REPO_NAME https://github.com/xxx/xxx
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

For private repositories, `repo add` and `repo update` accept `--username` (`-u`) and `--password` for HTTPS. For SSH, pass the key file with `--private-key` and its passphrase with `--password` if needed.
`repo update` fetches `main` and all tags for the named repositories. Omit the names to update all repositories.

``` bash
teachart repo add demo https://example.org/team/demo.git --username USER --password TOKEN
teachart repo update demo --username USER --password TOKEN
teachart repo add web git@example.org:team/web.git --private-key ~/.ssh/id_ed25519
teachart repo update web --private-key ~/.ssh/id_ed25519 --password PASSPHRASE
teachart repo update
```

#### Inspect and install a chart

Both standard Helm charts and TeaChart charts support `show`, service selection, install records, `status`, `list`, `logs` and `upgrade`.
`show chart` prints `Chart.yaml` and `show values` prints the default `values.yaml`. Edit a copy and pass it to `install` with `--values` (`-f`), or override individual values with `--set`.
For Git charts, `--commit` selects a commit and takes precedence over `--version` (`-v`) on `show`, `template`, `lint`, `convert`, `install` and `upgrade`. Supply authentication flags again when needed.

``` bash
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

For `install` and `upgrade`, `--pull` accepts `always`, `missing`, `never` or `policy` (default, respect each service's `pull_policy`). `--quiet-pull` hides progress. Repeat `--scale` to set replica counts. `--wait` waits for running or healthy services, with `--wait-timeout` in seconds.

``` bash
teachart install REPO_NAME --pull missing --quiet-pull --scale web=2 --scale worker=3 --wait --wait-timeout 90
```

Use `--no-start` to create containers without starting them. `--no-recreate` keeps existing containers and conflicts with both `--force-recreate` (replace unchanged containers too) and `--always-recreate-deps` (replace dependencies). `--renew-anon-volumes` (`-V`) creates fresh anonymous volumes.

``` bash
teachart install REPO_NAME --no-start --no-recreate
teachart install REPO_NAME --force-recreate --always-recreate-deps --renew-anon-volumes
```

On `install`, `upgrade` and `uninstall`, `--timeout` (`-t`) sets the shutdown timeout in seconds and `--remove-orphans` removes containers for services absent from the Compose file.
On uninstall, `--rmi local` removes images without custom tags (`all` removes all service images). `--volumes` (`-v`) deletes declared named volumes and attached anonymous volumes **including their data**. `--clean-temp=false` keeps the generated files.

``` bash
teachart uninstall --timeout 30 --remove-orphans --rmi local --volumes --clean-temp=false
```

#### Manage an installation

Keep the temporary directory (by default, `.teachart` in the working directory). It contains the generated Docker Compose YAML files.
On success, `install` also saves an install record at `<temp dir>/teachart-release.json` (default `.teachart/teachart-release.json`, mode `0600`).
It stores the chart, version or commit, and your values. Repository credentials passed via authentication flags are never saved.

`status` reads the record and shows the current chart and container states. `list` (`ls`) shows TeaChart projects on this machine.
`logs` shows all services or just the ones you name. Follow output with `--follow` (`-f`), limit lines per container with `--tail` (`-n`) or select a time range with `--since` and `--until`. Use `--timestamps` (`-t`) for timestamps, `--no-color` for plain output and `--no-log-prefix` to hide container prefixes.

``` bash
teachart status
teachart list
teachart logs web --follow --tail 50 --timestamps
teachart logs --since 1h --until 10m --no-color --no-log-prefix
```

`upgrade` reuses the recorded chart, version or commit, service selection and values unless overridden. Use `--reset-values` to discard saved values before applying new ones. Orphan removal defaults to `true` on upgrade.

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

A full uninstall also deletes the install record.

``` bash
teachart uninstall
```

You can use `-h` flag to check more optional flags which are not mentioned here.

#### Command overview

Run `teachart <command> -h` for all flags.

| Command | Description |
| --- | --- |
| `teachart init` | Initialize a teachart |
| `teachart template REPO_NAME` | Render templates locally |
| `teachart convert CHART` | Convert a standard Helm chart to a docker compose project |
| `teachart lint [PATHS]` | Lint charts. |
| `teachart repo` | Add, remove, list or update chart repositories |
| `teachart repo add NAME URL` | Add a chart repo. |
| `teachart repo list` | List all chart repos. |
| `teachart repo remove NAME` | Remove a chart repo. |
| `teachart repo update [NAME...]` | Fetch main and all tags for selected or all repositories |
| `teachart show` | Inspect chart defaults and metadata |
| `teachart show chart REPO_NAME` | Print Chart.yaml |
| `teachart show values REPO_NAME` | Print the default values.yaml |
| `teachart install REPO_NAME [SERVICE...]` | Install a chart or selected services |
| `teachart status` | Show the current project's chart, version and service states |
| `teachart list` (`ls`) | List projects deployed by teachart on this machine |
| `teachart logs [SERVICE...]` | Show Compose logs for all or selected services |
| `teachart upgrade [SERVICE...]` | Re-render and redeploy with a new version or values |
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
```

- If the argument is an existing local path, it is always used as a path.
  To use a git repository with the same name, write the bare name without `./`
  and make sure there is no directory with that name in the current directory.
- `--repo` and an `oci://` address are mutually exclusive.
- `--username` and `--password` are used for both Helm repositories and OCI registries.
  For OCI, credentials saved by `helm registry login` or `docker login` are used too.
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
| Deployment, StatefulSet, ReplicaSet, Pod | One service per container. The service name is `<workload>`, or `<workload>-<container>` for several containers. `replicas` becomes `deploy.replicas` (a StatefulSet with several replicas starts only 1, with a warning) |
| DaemonSet | A service with 1 replica, with a warning |
| Job, `pre-install` / `post-install` hook Job | A service with `restart: "no"`. A `pre-install` Job becomes a `depends_on` of the other services with condition `service_completed_successfully` |
| CronJob | Skipped with a warning |
| initContainers | A separate service `<workload>-init-<container>`. The main container depends on it with condition `service_completed_successfully` |
| image, command/args, env (including `valueFrom` of ConfigMap/Secret and `envFrom`), workingDir, securityContext runAsUser/runAsGroup, privileged, capabilities | The matching compose fields. Values referenced by env are resolved during conversion and written in plain text |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe (exec) | `healthcheck`. `httpGet` and `tcpSocket` probes are skipped with a warning, because the image may not have curl or nc |
| Service | Network aliases on the selected workload, see "Port publishing" |
| Service ports | Published as described in "Port publishing" |
| ConfigMap mounted as volume | compose `configs`, one file per key, written under `files/` and mounted at the original path (with `subPath`, only that key is mounted) |
| Secret mounted as volume | compose `secrets`, decoded and written under `files/` with mode 0600, mounted at the original path |
| PersistentVolumeClaim, StatefulSet volumeClaimTemplates | Named volume `<pvc name>` |
| emptyDir | Anonymous volume (tmpfs if `medium: Memory`) |
| hostPath | Bind mount of the same path |
| All workloads | Joined to the same default network |
| Ingress, HPA, PDB, NetworkPolicy, ServiceAccount, Role/RoleBinding, CRD and other unknown kinds | Skipped. One warning per kind tells how many resources were skipped |

#### Limitations

- Helm test hooks (`templates/tests/`) and every resource with a `helm.sh/hook` annotation
  are skipped with a warning, except `pre-install` and `post-install` Jobs.
- CronJobs are skipped. Services whose selector matches no workload are skipped.
- `httpGet` and `tcpSocket` probes are not converted; only `exec` liveness probes are.
- A StatefulSet or DaemonSet always runs as a single replica.
- If two workloads of different kinds have the same name, the second one gets a kind suffix (for example `-statefulset`) with a warning.
- `lookup` returns an empty result, like `helm template`.
- On Windows `hostPath` is written as is, and whether it works is up to Docker Desktop.
  Secret file mode 0600 is not enforced on Windows.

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
For `git+https://`, `git+ssh://` and `git+file://`, put the chart at the repository root. `version` selects an exact tag. Omit it or use `latest` for the latest tag. Git dependencies ignore `Chart.lock`.

In this example, set `cache.enabled` to `false` to render the parent chart without the cache service.

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

To publish a TeaChart dependency in a Helm repository, use `tar` to preserve `Chart.yaml` without `apiVersion`. `helm package` adds `apiVersion: v1`, so TeaChart rejects the package as a standard Helm chart.

``` bash
tar -czf cache-0.1.0.tgz cache
helm repo index .
```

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
| `.TeaChart.TempDir` | Project directory joined with `--temp-dir-name` (default `.teachart`). `lint` uses a system temporary directory. |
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

Tag the commit with `vX.Y.Z` and push the tag. A tag containing `-`, such as `v0.1.0-rc.1`, creates a pre-release. GitHub generates the release notes.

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
| `pkg/app` | Defaults and starter chart files |
| `pkg/compose` | Docker Compose client |
| `pkg/convert` | Conversion of Kubernetes resources to Compose projects |
| `pkg/engine` | TeaChart dependencies, template rendering and output files |
| `pkg/helmchart` | Chart type detection and standard Helm chart location, loading and rendering |
| `pkg/options` | Global and chart options |
| `pkg/release` | Install records for deployed charts |
| `pkg/repo` | Git repository management with `go-git` |
| `pkg/values` | TeaChart metadata for templates |
| `tests/data` | Test fixtures |

## License

TeaChart is released under the MIT License with additional terms that exclude
Forgejo-related parties. See [LICENSE](LICENSE) for the full text.
