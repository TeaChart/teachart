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

As project is WIP, so binary releases will not be provided now.
We recommend you using [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers), then there's no need to prepare the build environment.

Then run the command below in terminal to build the binary.

``` bash
make build
```

At last, you can add the binary `teachart` to your `PATH`, then you are ready to go.

## Usage

### For user

First, you need to add a repository. All repositories are managed by `go-git`.
They will be all saved in `repos` folder under the binary install folder.

``` bash
# add teachart repository, NAME will be the folder name. 
# So disallowed characters in folder name, can not be used here
teachart repo add REPO_NAME https://github.com/xxx/xxx
# if the repo folder already exists, you can add --force/-f flag to overwrite it.
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

Then you can install the added chart repo.
But before do that, you should notice that there are many changeable values in a chart.
All of them have default values. For most of the time, the default values should be overwritten.
For example, the database username and password. So if necessary, you can edit your own `values.yaml`.
And pass it by using `--values/-f` flag as following.

``` bash
teachart install REPO_NAME -f PATH_TO_VALUES_YAML
```

Sometimes, chart may not provide changeable values.
You can use `--set` flag to change the docker compose config file, what ever you want.

``` bash
teachart install REPO_NAME --set xxx.xxx.xxx=xxx
```

Keep the temporary directory (by default, `.teachart` in the working directory). It contains the generated Docker Compose YAML files.
On success, `install` also saves an install record at `<temp dir>/teachart-release.json` (default `.teachart/teachart-release.json`, mode `0600`).
It stores the chart, version or commit, and your values. Repository credentials passed via authentication flags are never saved.

`status` and `upgrade` use this record. For example, check the deployment and upgrade to a specific version.

``` bash
teachart status
teachart upgrade --version 1.2.3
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
| `teachart repo` | add, remove, list chart repos. |
| `teachart repo add NAME URL` | Add a chart repo. |
| `teachart repo list` | List all chart repos. |
| `teachart repo remove NAME` | Remove a chart repo. |
| `teachart install REPO_NAME` | Install a chart |
| `teachart status` | Show the current project's chart, version and service states |
| `teachart list` (`ls`) | List projects deployed by teachart on this machine |
| `teachart logs [SERVICE...]` | Show Compose logs for all or selected services. Supports `-f`, `-n`, `--since`, `--until`, `-t`, `--no-color` and `--no-log-prefix` as in `docker compose logs`. |
| `teachart upgrade [SERVICE...]` | Re-render and redeploy with a new version or values. Omitted options reuse the install record. `--reset-values` discards saved values. `--remove-orphans` defaults to `true`. |
| `teachart uninstall` (`del`, `delete`, `un`) | uninstall a deploy |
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
| `--temp-dir-name string` | temp path for the generated docker compose files. (default `".teachart"`) |
| `-h, --help` | help for teachart |

### Use standard Helm charts

Besides TeaChart's own charts, `teachart` can use standard Helm charts.
The chart is rendered with Helm's engine (the result is the same as `helm template`),
then the Kubernetes resources are converted to a docker compose project.
No `helm` binary and no Kubernetes cluster is needed, only Docker.

#### Chart type

If `Chart.yaml` has an `apiVersion` field, the chart is a standard Helm chart.
Otherwise it is a TeaChart chart, which works as described above.
`install`, `template` and `convert` accept `--chart-type auto|helm|teachart` (default `auto`) to force the type.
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

Run `teachart init -n NAME` in your project directory. Use 1 to 250 ASCII letters, digits, dots, underscores or hyphens for the name.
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

Before opening a pull request, run the same commands as [CI](.github/workflows/build-tests.yml) runs on Ubuntu for pull requests and pushes to `main`.

``` bash
make deps
make checks
make lint
make build
make test
```

#### Code structure

| Directory | Contents |
| --- | --- |
| `cmd/teachart` | CLI commands and flags |
| `pkg/app` | Defaults and starter chart files |
| `pkg/compose` | Docker Compose client |
| `pkg/convert` | Conversion of Kubernetes resources to Compose projects |
| `pkg/engine` | TeaChart template rendering and output files |
| `pkg/helmchart` | Chart type detection and standard Helm chart location, loading and rendering |
| `pkg/options` | Global and chart options |
| `pkg/repo` | Git repository management with `go-git` |
| `pkg/values` | TeaChart metadata for templates |
| `tests/data` | Test fixtures |

## License

TeaChart is released under the MIT License with additional terms that exclude
Forgejo-related parties. See [LICENSE](LICENSE) for the full text.
