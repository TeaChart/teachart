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
Extract the archive and put `teachart` (`teachart.exe` on Windows) in a directory on your `PATH`. The archive also contains `LICENSE`, the READMEs in three languages and `docs/`.

To build from source, open the repository in a [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) (recommended) and run this in the repository root.

``` bash
make build
```

Put the resulting executable on your `PATH` and run `teachart version --short` to check the installation.

## Quick start

Both examples need a running Docker. Run each one in its own new, empty directory.

### A TeaChart chart: Gitea

This chart supports Linux hosts only. It includes PostgreSQL and a runner for Gitea Actions. The runner uses the Docker socket (`/var/run/docker.sock`), which gives it access to Docker on the host.

Create a directory and add the chart repository:

``` bash
mkdir gitea-demo
cd gitea-demo
teachart repo add gitea https://github.com/TeaChart/gitea
```

Save the following as `my-values.yaml` in that directory. Replace both placeholders with your own passwords, using only letters and digits, and keep the quotes:

```yaml
gitea:
  admin:
    password: "YOUR_ADMIN_PASSWORD"
postgresql:
  auth:
    password: "YOUR_DATABASE_PASSWORD"
```

Install the chart:

``` bash
teachart install gitea -f my-values.yaml
```

Once Gitea is ready, open <http://127.0.0.1:3000> and sign in as `gitea_admin` with your admin password. To see the chart and its services, run:

``` bash
teachart status
```

To remove the containers, run the following in the same directory. The data volumes are kept unless you add `--volumes`:

``` bash
teachart uninstall
```

### A standard Helm chart: podinfo

This installs a chart from a Helm repository without a Kubernetes cluster. `--publish-all` publishes its ports on the host:

``` bash
mkdir podinfo-demo
cd podinfo-demo
teachart install --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0 -p podinfo --publish-all
```

Open <http://127.0.0.1:9898> to see the podinfo page. To remove it, run this in the same directory:

``` bash
teachart uninstall -p podinfo
```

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
