# For Chart developer

English | [简体中文](zh-CN/chart-development.md) | [日本語](ja/chart-development.md)

[Back to the homepage](../README.md)

## Create a chart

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

## TeaChart dependencies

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
For `git+https://`, `git+ssh://` and `git+file://`, the address of the repository alone means the chart at its root. `version` selects an exact tag, and a tag that does not exist is an error. Omit it or use `latest` to select a tag by the [same rules as for repositories](repositories.md#add-and-update-git-repositories): the highest stable version, then the highest pre-release, then the tag with the latest commit time. If there are no tags, the newest commit of the default branch is used. To use a pre-release when a stable version exists, name its tag in `version`. Only tags currently on the remote are considered. Git dependencies ignore `Chart.lock`.

In this example, set `cache.enabled` to `false` to render the parent chart without the cache service.

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

For a chart in a subdirectory, add `//` and its path to the Git address. `version` then follows the [tag rules for several charts](repositories.md#several-charts-in-one-git-repository), so `1.2.0` looks for `worker-1.2.0` first here:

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

## Values and templates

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
- Mount specific files or subdirectories, never the whole temporary directory. Its mode is `0700`, so a non-root container whose user differs from the host user cannot read it.
- Use files whose names start with `_`, such as `_helpers.tpl`, for shared template definitions. These partials produce no output files.
- To save files in another project subdirectory, pass a single directory name such as `--temp-dir-name .gen`. Use the same name when uninstalling.

## Try the chart locally

Run these commands from the directory containing `demo/`. `teachart template` prints the rendered files. Add `--save` to write them to disk.
`teachart lint` renders in strict mode and checks the Compose configuration.
It checks only local charts and does not accept `--version`, `--commit` or `--private-key`. To check a particular version, check out or download that version first, then pass its path.

``` bash
teachart template --dir ./demo
teachart lint ./demo
```

Use `--dir` to install the local chart without running `teachart repo add`.
Open <http://127.0.0.1:8080/> to see `Hello from demo`, then run `teachart uninstall` from the same project directory.

``` bash
teachart install --dir ./demo
```

## Push a chart to an OCI registry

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
