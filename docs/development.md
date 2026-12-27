# For TeaChart developer

English | [简体中文](zh-CN/development.md) | [日本語](ja/development.md)

[Back to the homepage](../README.md)

## Set up the development environment

We recommend opening this repository in the [Dev Container](../.devcontainer/devcontainer.json).
It provides Go 1.27 and Docker-in-Docker and runs `make deps` after creation.
Tests that install charts require a running Docker daemon.
For a manual setup, install the latest Go 1.27 patch release, Docker, GNU make and Git.
[go.mod](../go.mod) requires Go 1.27.0, but `make checks` runs `govulncheck`, which can fail on patch releases with known standard library vulnerabilities.
Use a shell with `date`, `grep` and `cut`, then run `make deps` in the repository root.

## Build and test

| Command | What it does |
| --- | --- |
| `make deps` | Download Go modules and install the development tools. |
| `make build` | Build the `teachart` executable in the repository root. Run `./teachart version` to check it. |
| `make test` | Run Go tests. Use `TEST_TAGS` for build tags and `GOTESTFLAGS` for extra `go test` flags, e.g. `make test GOTESTFLAGS='-v -count=1'`. |
| `make lint` | Run `golangci-lint`. |
| `make lint-fix` | Run `golangci-lint` and apply available fixes. |
| `make checks` | Run `make tidy`, check for changes to `go.mod` and `go.sum`, then run `misspell` and `govulncheck`. |
| `make tidy` | Run `go mod tidy` with the compatibility version from `go.mod`. |

## CI

[build-tests.yml](../.github/workflows/build-tests.yml) runs these commands on Ubuntu for pull requests and pushes to `main`. Run them locally before opening a pull request.

``` bash
make deps
make checks
make lint
make build
make test
```

These commands form the `build` job, which also runs `TestUpgradeHooksOnDocker` on its own and fails if that test is skipped. Locally, `make test` skips it without a Docker engine that runs Linux containers. The `e2e-kind` job runs `make kind-tools`, `make kind-up`, `make test-e2e-kind` and `make test-samples-roundtrip`, using the `main` branch of [TeaChart/gitea](https://github.com/TeaChart/gitea). It fails if any of these tests is skipped. To run them locally, see [Testing with kind](#testing-with-kind).

[release.yml](../.github/workflows/release.yml) runs `make deps`, `make checks`, `make lint` and `make test` on pushes of tags matching `v*.*.*`. Only after they pass does GoReleaser build and publish the six archives and `checksums.txt`.

## Release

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

## Code structure

| Directory | Contents |
| --- | --- |
| `cmd/teachart` | CLI commands and flags |
| `internal/query` | Helpers shared by the version queries of Git and Helm sources |
| `pkg/app` | Defaults and starter chart files |
| `pkg/compose` | Docker Compose client |
| `pkg/convert` | Conversion of Kubernetes resources to Compose projects |
| `pkg/diff` | Comparison of generated files for upgrade previews, with secrets masked |
| `pkg/engine` | TeaChart dependencies, template rendering and output files |
| `pkg/helmchart` | Chart type detection and standard Helm chart location, loading and rendering |
| `pkg/options` | Global and chart options |
| `pkg/release` | Install records and revision history for deployed charts |
| `pkg/repo` | Git repository management with `go-git` |
| `pkg/tohelm` | Conversion of Compose projects to Helm charts |
| `pkg/values` | TeaChart metadata for templates |
| `pkg/xkube` | The `x-kubernetes` extension fields |
| `tests/data` | Test fixtures |
| `tests/docs` | Link and language checks for the documentation |
| `tests/e2e` | Tests of converted charts on kind and Docker |
| `tests/internal` | Port forwarding helper shared by the tests |
| `tests/kind` | Scripts and storage configuration for the kind cluster |
| `tests/samples` | Values for the sample charts and their Compose, round-trip and kind tests |

## Testing with kind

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
| `make test-samples-roundtrip` | Converts the four [samples](../tests/samples/README.md) to Compose and back, then runs `helm lint`. No Docker or cluster required. Skips without Helm |
| `make test-e2e-samples` | Runs `gitea-default`, `gitea-ha`, `grafana` and `keycloak` in Compose, checks the round trip and tests the resulting charts on kind |
| `make test-e2e-samples SAMPLES=gitea-ha` | Runs just HA. Use comma-separated names for a subset |
| `make kind-down` | Deletes the `teachart` cluster |

Run samples on an isolated host with free ports. They use public test credentials and can publish ports on all interfaces.
If Docker Hub limits pulls, run `docker login`, then `docker pull IMAGE:TAG` and `kind load docker-image --name teachart IMAGE:TAG`
for each affected image from the sample tables.
