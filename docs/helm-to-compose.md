# Helm to Compose conversion

English | [简体中文](zh-CN/helm-to-compose.md) | [日本語](ja/helm-to-compose.md)

[Back to the homepage](../README.md)

## Port publishing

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

## Mapping

| Kubernetes resource / field | Compose result |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | One service per container, named `<workload>` or `<workload>-<container>`. `replicas` becomes `deploy.replicas` (0 also sets `scale: 0`) unless replicas are split as described below |
| DaemonSet | A service with 1 replica, with a warning |
| Job, including Jobs with an install or upgrade hook | A service with `restart: "no"`. A `pre-install` Job becomes a `depends_on` of the other services with condition `service_completed_successfully`. A Job with only upgrade hooks is in the `helm-upgrade` profile, so `up` does not start it. See [Hook Jobs](helm-charts.md#hook-jobs) |
| ConfigMap, Secret or PersistentVolumeClaim with an install or upgrade hook | Available to hook Jobs as environment variables, files or volumes, see [Hook Jobs](helm-charts.md#hook-jobs). Skipped with a warning if no hook Job uses it |
| CronJob | A service `<cronjob>-scheduler` that runs the task on schedule, and task services that `up` does not start, see [CronJobs](cronjobs.md) |
| initContainers | A separate service `<workload>-init-<container>`. The main container depends on it with condition `service_completed_successfully`. It uses `restart: on-failure`, or `"no"` if the pod's `restartPolicy` is `Never` and in CronJobs and Jobs with only upgrade hooks. The first one also waits for services with a `healthcheck`, see below |
| initContainers with `restartPolicy: Always` (native sidecars) | A service with the same naming, but with `restart: always` and the same number of replicas as the main container. Later containers depend on it with condition `service_started`, or `service_healthy` if its `startupProbe` is converted, see below. CronJobs have their own rules |
| image, command/args, env (including `valueFrom` of ConfigMap/Secret and `envFrom`), workingDir, securityContext runAsUser/runAsGroup, privileged, readOnlyRootFilesystem, capabilities | The matching compose fields. Values referenced by env are resolved during conversion and written in plain text |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe (`exec`, `httpGet`, `tcpSocket`) | `healthcheck`, see "Health checks". `grpc` is skipped with a warning. A native sidecar uses its `startupProbe` first |
| Service | Network aliases on the selected workload, see "Port publishing" |
| Service ports | Published as described in "Port publishing" |
| ConfigMap mounted as volume | Mounted read-only at the original path as one directory under `files/`, with the symbolic links Kubernetes creates. With `subPath`, only that key is mounted, as a Compose `configs` entry. See below for exceptions |
| Secret mounted as volume | Decoded and mounted like a ConfigMap, with Compose `secrets` for `subPath`. Per-item `mode` overrides `defaultMode`. Host files use that mode or fall back to `0600`. Only on the host, teachart ensures owner read access and adds owner execute access if any execute bit is set |
| PersistentVolumeClaim, StatefulSet `volumeClaimTemplates` | Named volumes use the PVC name for standalone claims. StatefulSet ordinal 0 keeps the single-replica name `<claim>` (or `<claim>-<set>` if taken). Later replicas use `<claim>-<set>-<ordinal>`. Further collisions add `-1`, `-2`, etc. |
| `subPath` on either kind of PVC | `volume.subpath` with `nocopy`, see [PVC sub-paths](pvc-subpaths.md) |
| `emptyDir` | Disk-backed mounts use one named volume when mounted more than once or shared with the permissions helper, otherwise an anonymous volume. When every mount of the `emptyDir` uses a `subPath` and none contains another, each `subPath` is treated as a separate `emptyDir`. `medium: Memory` uses tmpfs unless mounted more than once in the pod. See scaling limits below |
| hostPath | Bind mount of the same path |
| All workloads | Joined to the same default network |
| Ingress (`networking.k8s.io/v1`) | With `--ingress`, one reverse proxy service for all Ingresses, see [Ingress](ingress.md). Otherwise skipped with a warning that suggests the flag |
| HPA, PDB, NetworkPolicy, ServiceAccount, Role/RoleBinding, CRD and other unknown kinds | Skipped. One warning per kind tells how many resources were skipped |

For `emptyDir` volumes and `fsGroup` claims that need non-root access, teachart adds a one-shot Compose service. Any regular or init
container with a nonzero `runAsUser` or `runAsNonRoot: true` qualifies. Container settings override pod defaults.
An explicit UID of 0 takes precedence, and `fsGroup` alone does not trigger the helper. teachart cannot see a user set only in the image.
The helper `<service>-volume-permissions` uses the first regular container's service name, with a numeric suffix
if needed to avoid a collision. It runs `chmod 0777` as root in `alpine:3.25.1` on each `emptyDir` volume at `/teachart-volumes/<n>`
to emulate Kubernetes permissions. If the pod sets `fsGroup`, the helper also gives that group ownership of each PVC volume
and runs `chmod g+rwxs`. It changes only the volume root, never existing files or `hostPath`. Containers join the group through
`group_add`. These volumes are mounted with `nocopy` because Docker would otherwise reset the permissions to those of the image directory. All containers in the pod wait for it to succeed.
The helper carries `x-kubernetes.composeOnly: true`.

Pods that mount a PVC by `subPath` also get this helper, whatever their user. It creates the missing sub-directories, because Docker does not. New ones get mode `0777`, or the group and
`g+rwxs` if the pod sets `fsGroup` and a container needs non-root access. Existing files and directories keep their owner and mode.

Workloads, including CronJobs, read ConfigMaps and Secrets only from their own namespace. A resource without a namespace belongs to the release namespace (`--namespace`).
If the resource is missing there, the reference is skipped with a warning that names the other namespaces with a resource of that name, and `--strict` fails. `optional` references are skipped silently.
Files are written to `files/configmap-<name>` and `files/secret-<name>`. Only when several namespaces have a resource of the same kind and name, the one in the release namespace keeps that name
and the others use `<kind>-<namespace>_<name>`, for example `files/secret-team-a_token/`. If two resources would still get the same directory, such as ConfigMap `a` mounted with mode `0400` and ConfigMap `a-0400`,
conversion fails and writes nothing.

ConfigMap and Secret directories contain relative links such as `app.conf -> ..data/app.conf`. Copy the output with links preserved, for example
with `cp -r` or `tar`. If the host cannot create symbolic links, as on Windows without Developer Mode or administrator rights, teachart prints a
warning and mounts each file separately as `configs` or `secrets`. Programs that expect the links may then not work.
A directory is also mounted file by file, with a warning, if another file is mounted inside it.
After `install`, `upgrade`, `rollback` or `convert --force`, running containers see changed files in these directories as in Kubernetes, but programs that read their configuration only at start-up, and files mounted one by one, still need a container restart.
After `convert --force`, also run `docker compose up -d`, because a changed mount can get a new directory name and the old directory is removed immediately.

Except in CronJobs and Jobs with only upgrade hooks, a failed init container is retried until it succeeds, as in Kubernetes. While it keeps failing, `teachart install` waits. Press Ctrl+C to stop waiting,
read the reason with `teachart logs` and clean up with `teachart uninstall`. To avoid failed attempts, the first init container of each workload except
`pre-install` Jobs and Jobs with only upgrade hooks waits for all services with a converted `healthcheck`. It does not wait for Jobs, workloads that have init containers themselves,
workloads with zero replicas or Pods whose `restartPolicy` is not `Always`. The added `depends_on` entries use `service_healthy` with
`required: false`, so if a service becomes unhealthy or exits, Compose prints a warning and continues.
Installing only selected services also starts the services that their init containers wait for.
`x-kubernetes.composeOnlyDependsOn` lists these entries so that they are left out when converting back to Helm.

Except in CronJobs, a native sidecar (an init container with `restartPolicy: Always`) keeps running next to the main container. It uses `restart: always` whatever the pod's `restartPolicy` is,
so Docker restarts it whenever it exits, without restarting the main container. The order of the init containers is kept: a sidecar waits for the regular init containers before it to succeed,
and later init containers and the main container wait only until it has started, or until it is healthy if its `startupProbe` is converted, see "Health checks".
It has as many replicas as the main container.
Compose cannot stop a sidecar when the main container of a Job finishes. The sidecar keeps running until you stop it, with exceptions for hook Jobs, see [Hook Jobs](helm-charts.md#hook-jobs). teachart prints a notice, and `--strict` still passes. Services that wait for a `pre-install` Job wait only for its main container.

With `replicas: 0`, init containers (such as migrations) and sidecars do not run either. Services that teachart generates for preparation (volume permissions, probe tools) may still run.
To scale up from 0, use teachart's `--scale`, see [Compose options](usage.md#compose-options). If you use `docker compose` directly, list all services of the pod, otherwise Compose silently skips the init container. `teachart convert` prints the full command, for example:

``` bash
docker compose up -d --scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1
```

An unshared `medium: Memory` mount uses tmpfs with mode `01777` and the original size limit, without a helper.
When Compose scales one service to multiple replicas, each replica gets private anonymous volumes or tmpfs.
Containers cannot share these mounts. teachart warns when sharing is lost or non-root write permissions on
anonymous volumes cannot be adjusted. Replicas split into separate services can each use their own helper.

## Health checks

`httpGet` and `tcpSocket` liveness probes, and the same types of startup probe on native sidecars, run inside the application container, but the image does not need `curl` or a shell.
A one-shot service named `teachart-probe` (with a numeric suffix if the name is taken) copies `curl`, `busybox` and their libraries from `curlimages/curl:8.17.0`
into a small named volume. Services with such a probe mount it read-only at `/.teachart-probe` and wait for the copy to finish. Projects without these probes do not get the service.

- By default, the check connects to the container's own IP address, as Kubernetes does with the pod IP, and not to `127.0.0.1`. If the probe sets `host`, that address is used, even if it is a loopback address.
- In Compose, each container of a pod has its own IP address. A probe without `host` is therefore skipped with a warning if only another container of the pod declares its port.
- For `httpGet`, status codes 200 to 399 are healthy. Redirects are not followed, and the response body does not have to end. HTTPS certificates are not verified.
- For `tcpSocket`, an accepted connection is healthy.
- Every replica checks itself. Proxy and `LD_*` variables of the container do not affect the check.
- **Docker does not restart a container when its health check fails**, unlike Kubernetes. The container is only shown as `unhealthy`, and `--wait` fails.

| Compose | Value for `httpGet` and `tcpSocket` |
|---|---|
| `interval` | `periodSeconds`, 10 seconds by default |
| `retries` | `failureThreshold`, 3 by default |
| `timeout` | `timeoutSeconds` (1 second by default), which limits the request itself, plus 5 seconds for Docker to start the check |
| `start_period` | `initialDelaySeconds`. With a `startupProbe`, its `initialDelaySeconds` and `periodSeconds` × `failureThreshold` are added |

For `exec` probes, `timeout` is `timeoutSeconds` and `startupProbe` does not extend `start_period`.

Outside CronJobs, the `healthcheck` of a native sidecar comes from its `startupProbe` (`exec`, `httpGet` or `tcpSocket`) if it has one. The interval, timeout and retries are derived from that probe as described above, and `start_period` is its `initialDelaySeconds`. Later containers wait until the sidecar is healthy.

- With only a `livenessProbe`, the sidecar gets a `healthcheck` from it, but later containers do not wait for it to be healthy, as in Kubernetes.
- A `startupProbe` that cannot be converted, such as `grpc`, is skipped with a warning. Later containers then wait only until the sidecar has started, and the `healthcheck` comes from the `livenessProbe` if that can be converted.
- If the `startupProbe` keeps failing, `up` reports an unhealthy dependency and fails, and the main container does not start. Kubernetes would restart the sidecar and try again.

## Replicas and environment variables

A multi-replica StatefulSet expands into `db-0`, `db-1`, etc. Each replica gets its own hostname,
named volumes for `volumeClaimTemplates` and aliases such as `db-0.headless` with the namespace and DNS suffixes above.
Only ordinal 0 publishes fixed host ports. Unless `podManagementPolicy` is `Parallel`, each replica waits for
the previous one via `depends_on` (`service_healthy` with a health check, otherwise `service_started`).

The downward API supplies `metadata.name` (pod name), `metadata.namespace` and `status.podIP`.
Requesting a pod name or IP also splits multiple Deployment or ReplicaSet replicas, even for init containers.
For `status.podIP`, the first regular container owns the pod's fixed `ipv4_address` on `10.213.0.0/16`. If Docker reports an
overlap at startup, edit the subnet, addresses and matching values in `compose.yaml` together before retrying.
CronJobs and Jobs with only upgrade hooks do not support `status.podIP`.
After loading `envFrom`, teachart expands `$(VAR)` in `env` in declaration order, then in `command` and `args`.
Unknown references stay literal. `$$` means a literal dollar sign.
