# Command overview

English | [简体中文](zh-CN/commands.md) | [日本語](ja/commands.md)

[Back to the homepage](../README.md)

Run `teachart <command> -h` for all flags.

| Command | Description |
| --- | --- |
| `teachart init` | Initialize a teachart |
| `teachart template REPO_NAME` | Render templates locally |
| `teachart convert CHART\|COMPOSE` | Convert a standard Helm chart to Compose, or a Compose project or TeaChart chart to Helm |
| `teachart lint [PATHS]` | Lint local charts. |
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
