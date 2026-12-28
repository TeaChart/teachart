# Convert compose to Helm

English | [简体中文](zh-CN/compose-to-helm.md) | [日本語](ja/compose-to-helm.md)

[Back to the homepage](../README.md)

Run one of these examples from the repository root. The last example uses a local TeaChart checkout and values file.
In that example, `local.yaml` must set `gitea.admin.password` and, unless `postgresql.enabled` is `false`, `postgresql.auth.password`.

``` bash
teachart convert tests/data/compose -p demo
teachart convert tests/data/compose/compose.yaml -p demo -o ./out
teachart convert --dir ../gitea -p gitea -f local.yaml --set gitea.admin.username=kindadmin
```

- In `auto` mode a `.yaml` or `.yml` file must contain `services`. Compose resolves variables using the environment and `.env`.
- In a directory, `Chart.yaml` wins even if `compose.yaml` exists. Pass the file directly to select Compose.
  Otherwise teachart checks `compose.yaml`, `compose.yml`, `docker-compose.yaml`, then `docker-compose.yml`.
- A standard Helm chart produces Compose as described in [Helm to Compose conversion](helm-to-compose.md). A TeaChart chart is rendered in a temporary directory with
  `-f/--values`, `--set` and other chart overrides before conversion. Use `--chart-type teachart` to force that type.
- `-p` sets the project name. Output defaults to `./<project>-helm`. Use `-o/--output` to change it.
  A nonempty directory causes an error unless `--force` removes and replaces it. Warnings go to stderr.
  The last stdout line gives the absolute output path. `--strict` fails before writing on any skip.
  `--publish-all`, `--kube-version` and the `--ingress` flags have no effect and produce notices.

## Generated chart

`Chart.yaml` uses the project name, `apiVersion: v2` and `version: 0.1.0`. `templates/` contains service templates,
`_helpers.tpl` for names and labels, and a new `NOTES.txt` listing Services and `kubectl port-forward` examples.
**Install only one release per namespace.** Resource names use Compose service names without a release prefix
so that addresses like `http://backend:9000` keep working. A second release can fail on existing resources.

Edit `values.yaml` or override these keys with Helm. Protect the chart because `env` can include plain text passwords.

| Key | Settings |
|---|---|
| `services.<name>` | `image.repository`, `image.tag`, `image.pullPolicy`, `replicas`, `env`, `service.type`, `service.ports`, `resources` |
| `persistence.<volume>` | `size` (default `1Gi`), `storageClass` (cluster default unless a class was specified) |

After running the first conversion example above, use these commands with `./demo-helm`.
The upgrade changes `services.web.env.MESSAGE`, the `MESSAGE` variable on the demo fixture's `web` service.

``` bash
helm lint ./demo-helm
helm template demo ./demo-helm
helm install demo ./demo-helm -n demo --create-namespace --wait
helm upgrade demo ./demo-helm -n demo --set services.web.env.MESSAGE=changed --wait
```

## Mapping

| Compose | Kubernetes result |
|---|---|
| `restart` omitted, `always` or `unless-stopped` | Deployment with `deploy.replicas` or `scale` (default 1). Uses `Recreate` with a PVC |
| `restart: "no"` or `on-failure` | A one-shot service becomes an initContainer in each long-running service that depends on it directly or through other one-shot services. teachart adds initContainers and their volumes in dependency order and stops at another long-running service. A one-shot service never used as an initContainer becomes a Job with `Never` or `OnFailure` respectively |
| `x-kubernetes.container.sidecar: true` | The service becomes an initContainer with `restartPolicy: Always` in each long-running service that depends on it directly or through one-shot or other marked services. It keeps its ports and probes. Kubernetes waits only for its `startupProbe`, so without a saved one, the `service_healthy` condition of services that depend on it is skipped with a warning. If no long-running service depends on it, for example because only a Job uses it, it stays a separate workload |
| `image`, `pull_policy`, `entrypoint`, `command`, `working_dir` | Image, pull policy (`Always`, `Never`, otherwise `IfNotPresent`), `command`, `args`, `workingDir` |
| `environment`, `env_file` | In explicit `env` entries, teachart escapes `$` as `$$` in literal Compose values and Helm overrides so Kubernetes keeps them literal |
| `user` (`uid` or `uid:gid`) | Numeric IDs set `securityContext.runAsUser` and, if supplied, `runAsGroup`. `root` sets UID 0 and leaves `runAsGroup` unset. `root:root` sets both UID and GID to 0 |
| `privileged`, `read_only`, `cap_add`, `cap_drop` | `securityContext` settings for privilege, read-only root filesystem and capabilities |
| `ports`, `expose` | Same-name ClusterIP Service using container ports. A host port in 30000–32767 sets `nodePort` and switches to NodePort. Other host ports are discarded |
| `healthcheck` (`CMD` or `CMD-SHELL`) | Exec liveness and readiness probes, using `/bin/sh -c` for shell commands. Interval, timeout, start period and retries set period, timeout, initial delay and failure threshold |
| `deploy.resources.limits` / `reservations` | CPU and memory `resources.limits` / `requests` |
| Anonymous volume | A separate `emptyDir` for each mount, with a notice |
| Named volume with `x-kubernetes.emptyDir: true` | Restored as an `emptyDir` shared within the pod. Compose-only services and their dependencies do not determine storage type |
| Ordinary named volume | PVC with the Compose volume key normalized to a DNS label (`db_data` becomes `db-data`). The default access mode is `ReadWriteOnce`. Conversion fails if two keys produce the same PVC name, unless the volumes share a PVC through [`claimName`](#x-kubernetes) |
| Bind mount of a project file or a TeaChart render file or directory | Read-only ConfigMap at the same target, one key per file |
| Other project directories, including missing paths | PVC `<service>-<directory>`, shared for the same source within a pod. Existing data is not copied |
| Outside bind source such as `/etc/localtime` | Read-only `hostPath` on the node, with a notice. Docker socket mounts are skipped |
| `configs` (`file` or `content`), `secrets` (`file`) | ConfigMap or Secret at `target`, default `/<name>` or `/run/secrets/<name>` respectively. Explicit `mode` wins, otherwise `0755` for `.sh` and `0444` for other files. Services converted from Helm use the Kubernetes default `0644` instead |
| Proxy added by `--ingress` | Omitted with its ports, configuration and volume. The original Ingresses return with all their annotations, together with the TLS Secrets that came from the chart |
| Scheduler and task services of a CronJob | Omitted. The original CronJob returns, see [CronJobs](cronjobs.md) |
| Job with only upgrade hooks | The original Job returns with its hooks, weight, delete policy, ConfigMaps, Secrets and PVCs. Changes to its service in `compose.yaml` are not included |
| Job with an install hook | If any install Job of the chart names a ServiceAccount other than `default`, all of them return as the original Jobs, like Jobs with only upgrade hooks. For exceptions, see [Hook Jobs](helm-charts.md#hook-jobs). Otherwise the Job follows the rule for `restart: "no"` above and becomes an initContainer or a Job without a hook. If it also had an upgrade hook, `helm upgrade` then no longer runs it as one. If it has the same name as a restored hook Job, it is renamed `<name>-install`, with a notice |
| PVC with a hook that a generated workload mounts | If a restored `pre-install` Job also uses it, keeps only the `pre-install` hook, without the delete policy `hook-succeeded`. In other cases, keeps its hook only if that is `pre-install` alone and the delete policy does not include `hook-succeeded`. Otherwise it becomes an ordinary PVC, with a notice. If the PVC still exists as a hook, `helm upgrade` may need `--take-ownership`. Conversion fails if a different PVC would get the same name, see [Compose → Helm](unsupported.md#compose--helm) |

## `x-kubernetes`

Docker Compose ignores these extensions. Use them for Kubernetes settings or keep the metadata written by
Helm → Compose for a round trip. Unknown extension fields and invalid types cause errors with the field path.

``` yaml
services:
  worker:
    image: busybox:1.37.0
    command: [httpd, -f, -p, "8080"]
    volumes: ["/var/run/docker.sock:/var/run/docker.sock"]
    x-kubernetes:
      serviceAccountName: worker
      environment: {BACKEND: "kubernetes"}
      excludeVolumes: [/var/run/docker.sock]
      files: {"/etc/worker.conf": "mode=cluster"}
      ports: [8080]
x-kubernetes:
  manifests:
    - apiVersion: v1
      kind: ServiceAccount
      metadata: {name: worker}
```

| Location | Fields and behavior |
|---|---|
| `services.<name>.x-kubernetes` | `serviceAccountName` selects the pod account. `environment` merges string values and wins on duplicate keys. `excludeVolumes` omits listed container paths without counting a skip. `files` maps extra target paths to ConfigMap contents |
| Same service | `composeOnly` is an optional boolean (default `false`). When `true`, teachart omits this service and all `depends_on` entries pointing to it from the chart. Neither omission counts as a skip |
| Same service | `composeOnlyDependsOn` lists `depends_on` entries that only set the startup order in Compose. teachart omits them from the chart without counting a skip, prints a notice if the service was deleted and ignores names that are not in `depends_on` |
| Same service | `hook` marks every service of a hook Job, including init containers and helpers, so that `upgrade` and `rollback` recognize them. Helm → Compose sets `job` (`<namespace>/<name>`), `types` (list of `pre-install`, `post-install`, `pre-upgrade` and `post-upgrade`) and `weight` (default 0) |
| Same service | `composeOnlyHealthcheck` is an optional boolean (default `false`). When `true`, teachart ignores the Compose `healthcheck` and restores only the saved probes. It is set on health checks converted from `httpGet` and `tcpSocket`, and on all health checks of native sidecars, including `exec`. Without a saved `livenessProbe`, the health check counts as skipped, unless the service is a sidecar with a saved `startupProbe` |
| Same service | `ports` adds numbers or objects with `port`, optional `name`, `targetPort` (number or name) and `protocol` (`TCP`, `UDP` or `SCTP`). `livenessProbe`, `readinessProbe` and `startupProbe` supply Kubernetes probes and override generated ones |
| Same service | `tlsSecrets` on the `--ingress` proxy lists the chart's Secrets named in `spec.tls`. Each entry has a `name`, `data` (Secret key to the name of a top-level Compose secret, `{}` for a Secret without data) and an optional `type` (default `kubernetes.io/tls`). teachart restores these Secrets with the current content of the files. An entry with `{}` is not restored; it only makes the conversion fail if another Secret has the same name and different content. `manifest: true` marks a Secret that is also in `x-kubernetes.manifests`, for example for a CronJob: changed files then update the Secret there. Without this mark, the conversion fails if `manifests` has a Secret of the same name with different content, unless that Secret has a Helm hook and comes from the namespace of the Ingress. Both are then kept |
| Same service | `podSecurityContext` restores the pod-level `fsGroup`, `fsGroupChangePolicy` (`Always` or `OnRootMismatch`) and `supplementalGroups`. Matching `group_add` entries do not count as skips |
| Same service | `fileDirectories` lists container directories that were whole ConfigMap or Secret volumes, each with `path` and optional `secret: true`, `defaultMode` and `modes` (file path to mode). The directory mounted there and all files mounted below it (`configs`, `secrets`, `x-kubernetes.files` and single-file bind mounts) return to one volume with the symbolic links Kubernetes creates. If they come from both ConfigMaps and Secrets, it is a `projected` volume. A bind-mounted file from outside the project is skipped |
| `services.<name>.x-kubernetes.container` | `pod` identifies the original pod. On conversion back to Helm, teachart groups long-running Compose services with the same `pod` into one multi-container workload. `index` restores the original container order, starting at zero |
| Same `container` | `ports` records `containerPort`, `name` and `protocol`. `primary: true` marks the first regular container. Services target the restored pod. For older projects without `pod`, teachart uses the primary container's service when no container declares a numeric target port |
| Same `container` | `sidecar` is an optional boolean (default `false`) that marks a native sidecar. Helm → Compose sets it, and you can set it in your own Compose files. See the mapping above for the result |
| Same `container` | To preserve `$(VAR)` expressions or downward API references, teachart saves the original `command`, `args` and explicit `env` entries in declaration order, including duplicate names. It stores resolved `configMapKeyRef` and `secretKeyRef` values as literals. Overrides from `x-kubernetes.environment` or Helm values replace only the last definition of each name |
| Same `container` | `envFrom` stores inherited values as resolved name/value pairs. On conversion back, teachart writes them to a Secret referenced through `envFrom.secretRef`. Explicit `env` entries take precedence over inherited values |
| Same service | `statefulSet` requires `name`, `ordinal` and `replicas`. `serviceName` is optional and, if not empty, must be a DNS-1123 label: at most 63 lowercase letters, digits or `-`, starting and ending with a letter or digit. Optional `podManagementPolicy` and `volumeClaimTemplates` restore ordering and claims. Services with the same set name merge into one StatefulSet using the lowest ordinal's containers as the pod template |
| Top-level `x-kubernetes.services` | Replaces automatic Services. Each entry needs a DNS label `name`, `selector` (list of Compose service names) and `ports` (objects as above, also allowing `nodePort`). Optional `type` is `ClusterIP`, `NodePort` or `LoadBalancer`. `headless: true` sets `clusterIP: None`. `publishNotReadyAddresses: true` keeps DNS records for pods that are not ready |
| Top-level `x-kubernetes.manifests` | List of resources with `apiVersion` and `kind`, such as Role and RoleBinding. Each gets a separate template. Literal `{{` is escaped and `metadata.namespace` removed so namespaced resources use the release namespace. So do ServiceAccount subjects of role bindings, unless they name a namespace other than that of the original release. Helm → Compose also saves each CronJob and each hook Job to be restored (see [Hook Jobs](helm-charts.md#hook-jobs)) here, with the ConfigMaps and Secrets it uses and the PVCs that no other workload uses. ConfigMaps, Secrets and PVCs with a hook are always saved, whether used or not |
| `services.<name>.x-kubernetes.statefulSet.volumes` | Maps claim template names to Compose volume names when they differ from `<claim>-<set>-<ordinal>` |
| `volumes.<name>.x-kubernetes` | `accessModes` (list), `size` and `storageClassName` set PVC defaults. An explicit empty `storageClassName` requests no class |
| Same volume | `emptyDir` is an optional boolean (default `false`). Set it to `true` to restore the volume as a pod-local `emptyDir` |
| Same volume | `claimName` is optional and sets the name of the PVC, which otherwise comes from the volume key. teachart sets it when a restored CronJob or hook Job uses the PVC, or when a service mounts a PVC that has a hook. It is also set when another saved workload, such as a `pre-delete` Job, a test Pod or a Deployment with a hook, shares the PVC with an application in the same namespace, unless the PVC belongs to a StatefulSet, and on a volume that no service mounts because the CronJob was skipped. Volumes with the same `claimName` share one PVC if they have the same `claim` or no namespace information. The size and access modes of the first volume apply |
| Same volume | `claim` records the original PVC as `namespace` and `name`, both required, for example `claim: {namespace: other, name: data-db-0}`. Helm → Compose writes it for every volume that comes from a PVC, except those from `volumeClaimTemplates`. teachart uses it to tell PVCs apart. It does not set the PVC name |
| Top-level `x-kubernetes.namespace` | Namespace of the original release, which resources in `manifests` without a namespace belong to. Helm → Compose writes it if the project has PVC volumes, `volumeClaimTemplates` or `manifests`. It does not set the namespace of the generated chart |

Convert a project back to Helm with the same or a newer version of teachart than the one that generated it. Older versions report newer fields such as `composeOnlyHealthcheck`, `tlsSecrets`, `hook`, `claim` and the top-level `namespace` as unknown and fail.
After you update teachart, the first diff or upgrade preview shows the added `claim`, `claimName` and `namespace` fields once. Volumes are not recreated.

Projects from older versions and hand-written projects can lack `claim` and the top-level `namespace`. If PVC names then coincide, teachart decides as follows. The first rule wins over the others:

- The conversion fails if a volume without `claim` and `claimName` would get the same PVC name as another volume's `claimName`, or as a PVC with a hook in `manifests`. It also fails if the `claimName` of a volume without `claim` that no generated workload mounts equals the name of a StatefulSet's PVC. In older projects, these are signs of PVCs from different namespaces.
- It compares the pod namespaces recorded in the services. PVCs from the same namespace are shared as before, and different namespaces make the conversion fail.
- If all pods are in one namespace and `manifests` does not name it explicitly, teachart takes it as the release namespace. Older projects with a single namespace therefore usually still convert. The guess is wrong if only saved resources, such as a `pre-delete` Job, are in the release namespace. In that case, convert the original chart again.
- If a volume has no namespace information, a `claimName` that you set to the same name states that it is the same PVC.
- In all other cases, the conversion fails if teachart cannot tell whether the PVCs are the same, for example if a volume and a saved Job in a hand-written project use the same PVC name and nothing records a namespace.

If the conversion fails because the namespaces are not recorded, convert the original chart again with this version of teachart, or add the fields that the error names by hand.
A resource in `manifests` without a namespace can be compared with `claim` only if the release namespace is known, so you may need both `claim` on the volume and the top-level `namespace`.
For a volume without namespace information, you can set `claimName` to the PVC name instead. If two volumes stand for the same PVC, set `claimName` on both.
With either `claim` or `claimName`, if `manifests` contains the same PVC without a hook, also remove it from `manifests` and set its `size`, `accessModes` and `storageClassName` on the volume, because the volume generates the PVC. If several volumes stand for the PVC, set these values on every one of them, because teachart uses those of only one.
If normalization changes the PVC name of a volume without `claim` and `claimName`, such as `data.v1` to `data-v1`, while a saved workload or a PVC in `manifests` keeps the original name, teachart warns that they may no longer share data, and `--strict` fails.

To avoid name collisions, teachart appends `-inherited-env-<hash>` to `<workload>-<container>`.
The hash is the first 12 hex digits of SHA-256 over the workload name, a NUL byte and the container name.
To keep the Secret name within 63 characters, teachart shortens the prefix as needed, then trims any trailing hyphens.

Helm renders the Secret manifests for the pod's inherited variables and encodes the list as JSON.
For Deployments and StatefulSets, the pod template's `checksum/inherited-env` annotation holds the SHA-256 checksum of that JSON.
Changing an inherited value during a Helm upgrade changes the checksum,
triggering a rollout so new pods pick up the value.

Standalone Jobs omit this annotation because their pod templates are immutable. After changing an inherited value,
delete and re-create the Job to run it with the new value, or uninstall and reinstall the Helm release.
