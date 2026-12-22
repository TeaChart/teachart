# Real Helm chart samples

Run these commands from the repository root on Linux or WSL2 with Go and Helm on PATH.

```sh
make test-samples-roundtrip
make kind-up
make test-e2e-samples
make test-e2e-samples SAMPLES=gitea-ha,grafana
```

The first command only builds the CLI, downloads the pinned charts, converts them to Compose and back, and runs Helm checks. It needs no Docker daemon or Kubernetes cluster. Missing Helm causes an explicit skip in this mode. Set `SAMPLES` to any comma-separated selection of [gitea-default](gitea-default/), [gitea-ha](gitea-ha/), [grafana](grafana/) and [keycloak](keycloak/). An empty selection runs all four.

Full runs require Docker with Compose, kind, kubectl, Helm and the `kind-teachart` context. Allow at least 4 GB for HA, which peaked at about 2.9 GiB for the whole kind node and about 810 MiB in Compose. Use an isolated test host with free application and database ports. `--publish-all` can expose ports on all interfaces. These fixtures contain public test credentials and the Gitea dependencies use unsupported archive images. Never use them for production or expose them to untrusted networks.

Each sample runs sequentially under a unique project name. The `compose` subtest installs the original chart with `teachart install`, probes the published ports and runs `teachart uninstall --volumes`. The `roundtrip` subtest runs both conversions and `helm lint`. The `kind` subtest installs that output with `helm install --wait` and repeats the probes through loopback port forwards. It deletes its temporary namespace even on failure. A failed conversion prevents installation of invalid output. With `-v`, Go reports PASS or FAIL for each subtest. Run `make kind-down` when finished with the cluster.

If Docker Hub reports a pull rate limit, use `docker login` before pulling. Preload each affected image from the sample tables into the named cluster, for example

```sh
docker pull docker.io/bitnamilegacy/pgpool:4.6.3-debian-12-r0
kind load docker-image --name teachart docker.io/bitnamilegacy/pgpool:4.6.3-debian-12-r0
```
