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
- **Distribution and installation.** Compose starts services from a project you supply. With TeaChart, add a Git repository with `teachart repo add`, check a local chart with `teachart lint`, preview it with `teachart template`, then run `teachart install` to start it and print any `NOTES.txt` instructions. Use `teachart uninstall` to remove the deployment.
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
Extract the archive and put `teachart` (`teachart.exe` on Windows) in a directory on your `PATH`. The archive also contains `LICENSE`, the READMEs in three languages and `docs/`.

To build from source, open the repository in a [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) (recommended) and run this in the repository root.

``` bash
make build
```

Put the resulting executable on your `PATH` and run `teachart version --short` to check the installation.

## Quick start

You need a running Docker and `teachart` on your `PATH`. Run each example in its own new, empty directory. The `curl` commands wait until the page answers and need curl 7.71 or later. With an older version, reload the page in your browser until it answers.

### Gitea from a TeaChart repository

This chart supports only Linux hosts. Its Actions runner mounts the Docker socket, which grants access to the host's Docker daemon. Ports 3000 (web) and 2222 (SSH) must be free and are published on all network interfaces.

``` bash
mkdir gitea-demo && cd gitea-demo
teachart repo add gitea https://github.com/TeaChart/gitea
```

Save the following as `my-values.yaml`. Replace the placeholders with two different random passwords of only letters and digits, for example from `openssl rand -hex 16`. Keep the quotes and keep the file private.

``` yaml
gitea:
  admin:
    password: "REPLACE_WITH_RANDOM_ADMIN_PASSWORD"
postgresql:
  auth:
    password: "REPLACE_WITH_RANDOM_DATABASE_PASSWORD"
```

``` bash
teachart install gitea -f my-values.yaml
curl --retry 30 --retry-all-errors --retry-delay 2 -fsS -o /dev/null http://127.0.0.1:3000
teachart status
```

While Gitea starts, `curl` may report connection resets and `runner` may show as restarting for a few seconds. `gitea-init` and `gitea-config` exit with code 0 when setup is done.

Open <http://127.0.0.1:3000> and sign in as `gitea_admin` with your admin password. To uninstall, run this in the same directory:

``` bash
teachart uninstall
```

This removes the containers, the network and `.teachart/`. It keeps your data in `gitea/`, `postgresql/` and `runner/`, `my-values.yaml`, the images and anonymous Docker volumes. Add `-v` to remove those volumes too. `postgresql/` and `runner/` belong to root, so deleting them needs `sudo`.

### podinfo from a Helm repository

TeaChart also runs standard Helm charts, without a Kubernetes cluster. Ports 9898 and 9999 must be free. `--publish-all` publishes both on all network interfaces.

``` bash
mkdir podinfo-demo && cd podinfo-demo
teachart install --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0 -p podinfo --publish-all
curl --retry 30 --retry-all-errors --retry-delay 2 -fsS http://127.0.0.1:9898
teachart status -p podinfo
```

Open <http://127.0.0.1:9898>. The `PORTS` column of `teachart status` lists the published ports. Ignore the `kubectl` instructions printed by the chart. To uninstall, run this in the same directory:

``` bash
teachart uninstall -p podinfo
```

This removes the container, the network and `.teachart/`, and keeps the image and anonymous Docker volumes. Add `-v` to remove those volumes too. Without `-p`, `uninstall` uses the project name in the install record. A different name is an error and changes nothing. `status`, `upgrade` and `rollback` default to the directory name, so they need `-p podinfo` here.

## Documentation

| Document | Contents |
| --- | --- |
| [Git repositories](docs/repositories.md) | Add and update Git repositories, how versions are selected, several charts in one repository and where repositories are stored. |
| [Install and manage charts](docs/usage.md) | Inspect and install charts, Compose options, status and logs, uninstalling and checking for new versions. |
| [Upgrades and rollback](docs/upgrade-rollback.md) | Preview an upgrade, view the history and roll back manually or automatically. |
| [Command overview](docs/commands.md) | All commands and global flags. |
| [Use standard Helm charts](docs/helm-charts.md) | Chart types and sources, commands for Helm charts and how install and upgrade Jobs run. |
| [Helm to Compose conversion](docs/helm-to-compose.md) | How ports, workloads, volumes, health checks, replicas and environment variables are converted. |
| [Ingress](docs/ingress.md) | Open the hosts and paths of Ingresses through a local proxy, with TLS and supported annotations. |
| [PVC sub-paths](docs/pvc-subpaths.md) | Requirements for a PVC `subPath`, and the steps for moving existing (old) data into the sub-directory. |
| [CronJobs](docs/cronjobs.md) | How CronJobs run on schedule in Compose, and which fields are supported. |
| [Convert compose to Helm](docs/compose-to-helm.md) | Generate a Helm chart from a Compose project or TeaChart chart, and the `x-kubernetes` extensions. |
| [Unsupported Helm and Kubernetes features](docs/unsupported.md) | What is skipped or changed when converting in either direction. |
| [For Chart developer](docs/chart-development.md) | Create a TeaChart chart, use dependencies and templates, try it locally and push it to an OCI registry. |
| [For TeaChart developer](docs/development.md) | Set up a development environment, build, test (including with kind) and release TeaChart, and find your way around the code. |

## License

TeaChart is released under the MIT License with additional terms that exclude
Forgejo-related parties. See [LICENSE](LICENSE) for the full text.
