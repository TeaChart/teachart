# Gitea defaults

Use the official [Gitea chart repository](https://dl.gitea.com/charts/) with `gitea` **12.7.0** and [values.yaml](values.yaml). The [pinned chart](https://dl.gitea.com/charts/gitea-12.7.0.tgz) enables PostgreSQL HA 16.3.2 and Valkey Cluster 3.0.24 by default, even for a single Gitea replica. It runs three PostgreSQL nodes and three Valkey primaries. The standalone database and cache are disabled upstream.

The fixture keeps that topology, sets a test password and clears `service.http.clusterIP` so `--publish-all` publishes HTTP. It disables the optional Helm test hook. The chart appends `-rootless` to the [Gitea release](https://github.com/go-gitea/gitea/releases/tag/v28.4.0) tag and uses the same image for initialization. The chart's application default is 1.27.0.

PostgreSQL and Pgpool both use port 5432. A headless Pgpool Service keeps its internal DNS name while avoiding a second host binding for that port.

| Image and tag source | Version | Checked |
| --- | --- | --- |
| [docker.gitea.com/gitea](https://docker.gitea.com/v2/gitea/manifests/28.4.0-rootless) | `28.4.0-rootless` | 2026-12-16 |
| [docker.io/bitnamilegacy/postgresql-repmgr](https://hub.docker.com/v2/repositories/bitnamilegacy/postgresql-repmgr/tags) | `17.6.0-debian-12-r2` | 2026-12-16 |
| [docker.io/bitnamilegacy/pgpool](https://hub.docker.com/v2/repositories/bitnamilegacy/pgpool/tags) | `4.6.3-debian-12-r0` | 2026-12-16 |
| [docker.io/bitnamilegacy/valkey-cluster](https://hub.docker.com/v2/repositories/bitnamilegacy/valkey-cluster/tags) | `8.1.3-debian-12-r3` | 2026-12-16 |

[Bitnami moved versioned Debian images to its legacy archive](https://github.com/bitnami/containers/issues/83267). The three original `bitnami` repositories returned no public tags. Gitea already selects `bitnamilegacy` for these dependencies. We pin the last available builds and permit the alternate repositories through `global.security.allowInsecureImages`. The archive receives no security fixes.

Run `make test-e2e-samples SAMPLES=gitea-default` after [setup](../). Both deployments must serve the Gitea home page and return the authenticated administrator identity from `/api/v1/user`.
