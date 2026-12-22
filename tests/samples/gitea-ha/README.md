# Gitea HA

Use the official [Gitea chart repository](https://dl.gitea.com/charts/) with `gitea` **12.7.0** and [values.yaml](values.yaml). The configuration follows `docs/ha-setup.md` in the [chart archive](https://dl.gitea.com/charts/gitea-12.7.0.tgz). Two Gitea replicas share a `ReadWriteMany` claim on `persistence.storageClass: teachart-rwx`. The provisioner must allow writes by UID and GID 1000. PostgreSQL HA 16.3.2 runs three database nodes behind Pgpool. Valkey Cluster 3.0.24 runs three primaries with one replica each. Gitea uses the database issue indexer and disables repository indexing.

The HTTP Service uses a regular ClusterIP so `--publish-all` assigns separate host ports. Gitea's router log on the console makes each request observable. The chart turns configuration keys into environment variables, so it cannot set dotted keys such as `logger.access.MODE`. The fixture creates a ServiceAccount and adds `SAMPLE_POD_IP` to the PostgreSQL environment to exercise manifest preservation and the downward API. It disables the Helm test hook and overrides the chart's 1.27.0 application version with the current [Gitea release](https://github.com/go-gitea/gitea/releases/tag/v28.4.0). The chart adds the rootless suffix for both init and web containers.

PostgreSQL and Pgpool both use port 5432. A headless Pgpool Service keeps its internal DNS name while avoiding a second host binding for that port.

| Image and tag source | Version | Checked |
| --- | --- | --- |
| [docker.gitea.com/gitea](https://docker.gitea.com/v2/gitea/manifests/28.4.0-rootless) | `28.4.0-rootless` | 2026-12-16 |
| [docker.io/bitnamilegacy/postgresql-repmgr](https://hub.docker.com/v2/repositories/bitnamilegacy/postgresql-repmgr/tags) | `17.6.0-debian-12-r2` | 2026-12-16 |
| [docker.io/bitnamilegacy/pgpool](https://hub.docker.com/v2/repositories/bitnamilegacy/pgpool/tags) | `4.6.3-debian-12-r0` | 2026-12-16 |
| [docker.io/bitnamilegacy/valkey-cluster](https://hub.docker.com/v2/repositories/bitnamilegacy/valkey-cluster/tags) | `8.1.3-debian-12-r3` | 2026-12-16 |

[Bitnami archived the free Debian tags](https://github.com/bitnami/containers/issues/83267). The three `bitnami` repositories had no public tags. Gitea already selects the `bitnamilegacy` replacements. We pin their final builds and allow these alternate repositories with `global.security.allowInsecureImages`. They receive no security updates.

Run `make test-e2e-samples SAMPLES=gitea-ha` after [setup](../). The round trip checks per-node DNS, IPs, data volumes and pod environment, ephemeral HTTP ports, both StatefulSet replica counts and every original Service name. In Compose and kind the test opens each home page, authenticates the administrator and checks both request logs. It requires two streaming standbys in `pg_stat_replication` on the primary and `cluster_state:ok` from Valkey. It stops one container or deletes one pod and requests the page from the surviving replica. On kind it also requires a bound shared claim.
