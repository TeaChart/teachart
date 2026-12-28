# Unsupported Helm and Kubernetes features

English | [简体中文](zh-CN/unsupported.md) | [日本語](ja/unsupported.md)

[Back to the homepage](../README.md)

**Skip** means teachart omits the item from the target runtime and warns. `--strict` turns skips into errors.
**Notice** means conversion continues even in strict mode. A round trip preserves selected metadata. It cannot recover the original templates.

## Helm → Compose

| Feature | Result |
|---|---|
| HPA, PDB, NetworkPolicy, IngressClass, ServiceAccount, Role/RoleBinding, rendered CRD and other unknown kinds | Skip by kind. Save rendered resources in `x-kubernetes.manifests` for Helm. Files in `crds/` are outside template rendering |
| Ingress without `--ingress`, or with an API other than `networking.k8s.io/v1` such as `v1beta1` | Skip and save in `manifests`. A TLS Secret used only by such an Ingress is not saved |
| Ingress backend that is a `resource`, an ExternalName or hook Service, a missing Service or TCP port, or a Service without a workload (Jobs and CronJobs do not count) | Skip. The path returns 503, because without it a shorter path could send the request to the wrong service |
| Ingress path with a regular expression that Go cannot parse | Skip the path. Other paths of the same host may receive its requests. If the path must return 503, all requests that start with its literal prefix return 503 unless a longer path matches |
| Ingress host name that Kubernetes does not accept | Skip its rules or TLS entry |
| Ingress rules with the same host, path and type, or several default backends | Conflict warning, does not fail `--strict`. The first one by namespace and name is used |
| Ingress path type `ImplementationSpecific` | Treated as `Prefix` |
| Unsupported Ingress annotations | See [Ingress annotations](ingress.md#ingress-annotations) |
| Secrets named only by the `auth-secret` or `auth-tls-secret` annotation | Not saved, so converting back to Helm does not restore them. Create them yourself |
| CronJob | Notice. The scheduler service mounts the Docker socket, see [CronJobs](cronjobs.md). A `livenessProbe` of a task container is ignored with another notice |
| CronJob with `@every`, an invalid `schedule` or an invalid `timeZone` | Skip the CronJob and save it in `manifests` |
| `completions` or `parallelism` above 1, or `status.podIP`, in a CronJob | Skip the field or variable |
| `status.podIP`, or a sidecar's `startupProbe` other than `exec`, in a Job with only upgrade hooks | Skip the variable or probe |
| Job with a native sidecar | Notice. The sidecar keeps running after the Job finishes. Stop it yourself. For exceptions, see [Hook Jobs](helm-charts.md#hook-jobs) |
| Test hooks, `templates/tests/` and other `helm.sh/hook` resources, such as `pre-delete` and `pre-rollback` Jobs or a hook ServiceAccount | Skip and save in `manifests`. Not skipped are non-test Jobs with an install or upgrade hook and the ConfigMaps, Secrets and PVCs with such a hook that these Jobs use. `lookup` returns an empty result |
| Hook Job that matches several hook ConfigMaps, Secrets or PVCs with the same name but different content | Skip all but one, preferably one with an upgrade hook |
| Templates that depend on `.Release.IsUpgrade` | Always rendered as an install, see [Hook Jobs](helm-charts.md#hook-jobs) |
| ExternalName Service or selector matching no workload | Skip and save in `manifests`. A Service in `manifests` takes precedence over a generated Service of the same name. If it has a hook, it only replaces an automatic Service; an entry in `x-kubernetes.services` is kept next to it |
| Undeclared named `targetPort` | Skip that port. If `port` differs from the resolved target, a notice directs peers to `targetPort` because aliases cannot remap ports |
| Random host ports | Multi-replica Deployments and ReplicaSets get random host ports. Use the service name in the notice. For a scaled `web` service, find replica 2 with `docker compose port --index 2 web 8080`. For separate services `web-0` and `web-1`, use `docker compose port web-1 8080` (equivalent to `docker compose port --index 1 web-1 8080` in the notice) |
| Fixed host ports | Only StatefulSet ordinal 0 publishes the Service port. Duplicate fixed port/protocol pairs trigger a conflict warning and may fail at startup |
| DaemonSet, large StatefulSet | Notice. Run one DaemonSet replica and all StatefulSet replicas (warn above 10 about CPU and memory) |
| StatefulSet with a non-empty `serviceName` that is not a DNS-1123 label | Error. Conversion stops |
| Duplicate workload name | Notice. Append the lowercase kind. A second collision is an error |
| `grpc` liveness probe | Skip. `httpGet` and `tcpSocket` are converted, but skipped if the container has no port with the given name, or if the probe has no `host` and only another container of the pod declares the port |
| Readiness and startup probes | Compose ignores them without a warning, except that `startupProbe` extends `start_period` for `httpGet` and `tcpSocket` liveness probes. `httpGet`, `tcpSocket` and `grpc` probes are kept in `x-kubernetes` for Helm. For native sidecars, `startupProbe` becomes the `healthcheck` (skipped with a warning if it cannot be converted), and `exec` probes are kept too |
| Other downward API fields such as `spec.nodeName`, or `resourceFieldRef` | Skip the variable in Compose. Keep the original reference in `x-kubernetes.container.env` for Helm |
| `runAsGroup` without `runAsUser` | Skip the group |
| ConfigMap or Secret missing from the workload's namespace in rendered output | Skip the affected environment source, variable or volume. If other namespaces have a resource of that name, it is not used, but the warning names those namespaces. Optional missing references are silent |
| Key missing from a ConfigMap or Secret in the workload's namespace | Skip the affected variable or mounted key. The warning names the key and the resource. Other namespaces are neither searched nor named. Optional missing references are silent |
| Two ConfigMaps or two Secrets that would get the same directory under `files/` | Error. Nothing is written |
| Undefined volume or unsupported volume type | Skip the mount or volume |
| `subPath` with no matching ConfigMap/Secret key, or a PVC `subPath` that is absolute or contains `..` | Skip the mount |
| `subPath` on a `volumeClaimTemplates` volume installed by an earlier version | Skip the `subPath` and mount the whole volume. See [PVC sub-paths](pvc-subpaths.md) for moving the data |
| `subPathExpr` on a PVC | Skip the expression and mount the whole volume |
| `emptyDir` mounted both whole and by `subPath`, or with nested `subPath` values such as `a` and `a/b` | Skip the `subPath` mounts because separate volumes could not share their files. `subPathExpr` on an `emptyDir` is also skipped |
| `emptyDir` shared by containers of a replicated Deployment | Notice. Each service uses a private mount because Compose cannot share it only within each replica |
| Non-root access to an `emptyDir` of a replicated Deployment | Notice. Compose does not adjust write permissions on per-replica anonymous volumes |
| `fsGroup` | Applied to the root of PVC volumes when a container sets a non-root user, see [Mapping](helm-to-compose.md#mapping). Otherwise only kept in `x-kubernetes` for Helm |
| Shared `emptyDir` with `medium: Memory` | Notice. Use a named volume because services cannot share tmpfs. Services scaled by Compose get private tmpfs mounts |
| Windows | Keep `hostPath` as supplied. Docker Desktop determines whether it works. Secret mode `0600` is not enforced |

## Compose → Helm

| Feature | Result |
|---|---|
| Workloads from different namespaces | The generated chart uses a single namespace. Conversion fails if workloads from different original namespaces would have the same name there |
| ConfigMaps and Secrets from different namespaces | If ConfigMaps or Secrets of CronJobs or of restored hook Jobs, or Ingress TLS Secrets, would have the same name there as another saved ConfigMap or Secret, equal ones become one resource and different content makes the conversion fail. ConfigMaps and Secrets with a hook in `manifests` are not merged with each other or with others there |
| Different PVCs that would get the same name | Conversion fails, even without `--strict`, because their data can differ. PVCs are the same, and can be shared, only if both their original namespace and their original name are equal. This covers the PVCs of applications, generated Jobs and saved workloads (Jobs, CronJobs, Pods, Deployments, StatefulSets, DaemonSets and ReplicaSets), PVCs in `manifests` with or without a hook, and the PVCs of the StatefulSet replicas in use. It applies even if the chart does not contain the PVCs, and to names such as `data.v1` and `data-v1` in one namespace. If a name belongs only to ordinary PVCs of applications and generated Jobs in several namespaces, numbered volume names keep these PVCs separate and the conversion succeeds. Otherwise, rename one of the PVCs in the original chart and convert it again. For older and hand-written projects, see [`x-kubernetes`](compose-to-helm.md#x-kubernetes) |
| One PVC that would get different names | Conversion fails, even without `--strict`, because its users would no longer share data. This can happen to a PVC of a StatefulSet that an application also mounts: the application's volume name got a number, such as `data-db-0-1`, but the StatefulSet and any saved workload use the original name. In the original chart, rename the PVC of the same name from the other namespace and convert it again |
| Unset `${TAG}`, ignored flags | Notice. Substitute an empty string. `${TAG:?}` fails if missing or empty. Ignore `--publish-all`, `--kube-version` and the `--ingress` flags with a notice |
| `networks` (except plain default), `network_mode`, `container_name`, `hostname`, `logging`, other unmapped service or `deploy` fields | Skip each reported field. Network aliases and static IPs do not configure Kubernetes networking |
| Unsupported nested options | Skip each reported path, such as `healthcheck.start_interval`, `ports[0].host_ip`, non-ingress port `mode`, `uid` or `gid` in `configs` or `secrets`, `volumes[0].bind.propagation` and `volumes[0].volume.nocopy`. `nocopy` is not reported for `emptyDir` volumes, mounts with `volume.subpath` or with `podSecurityContext.fsGroup` because Kubernetes never copies image contents |
| `group_add` | Skip each group that is not listed in `x-kubernetes.podSecurityContext` |
| `depends_on.<service>.restart: true` or `required: false` | Skip each option even when the dependency becomes an initContainer |
| `build` | Skip when `image` is present. Missing `image` is an error |
| Invalid service name | Notice. Lowercase, replace invalid runs such as `_` with `-`, trim hyphens, prefix `svc-` if needed and shorten names over 63 characters with a hash. Environment references stay unchanged. Name or PVC collisions are errors |
| User or group names other than `root` | Skip each unsupported name with a warning. The user and group are checked independently |
| Renamed StatefulSet, such as `my.db`, whose PVC another workload uses by its old name | Warning that counts as a skip, unless the two are known to be from different namespaces. They no longer share the PVC. Rename the StatefulSet in the original chart and convert it again |
| `depends_on` targeting a long-running service | Skip the dependency, unless the target becomes a native sidecar in the same pod. Kubernetes provides no startup order. Missing dependencies that reach conversion are ignored with a notice. Cycles are errors |
| Shared one-shot dependency or native sidecar | Notice. The initContainer runs in each dependent pod. Skip initContainer ports (including `expose`). Probes are omitted silently. Native sidecars keep their ports and probes |
| Service merged into a pod that uses a different ServiceAccount | Skip the service's `serviceAccountName`, for each such pod. The container runs with the pod's account and can lack permissions. Convert the original chart again with this version of teachart, or adjust the account yourself |
| Generated Job without a hook whose ServiceAccount, or a binding of it, is available only during a hook | Warning that counts as a skip. The Job can fail or block the installation. The remedy is the same as in the previous row |
| No `ports`, `expose` or extension ports | Notice. No automatic Service |
| Anonymous volumes | Notice. `<service>: mapped anonymous volume at <path> to emptyDir` means the volume lasts for the lifetime of the pod. This mapping passes `--strict` |
| `/var/run/docker.sock`, unsupported mount types such as `tmpfs` | Skip the mount. Excluding its target explicitly avoids the skip. An unmatched `excludeVolumes` path gives a notice |
| External or environment-backed files (`configs` / `secrets`) | Skip the file. Ordinary service `env_file` values are loaded. Files or generated ConfigMap/Secret payloads over 1 MiB cause an error |
| Outside bind path or nonempty project directory | Notice. Mount the node path read-only or create a PVC without copying directory contents, respectively |
| Stale `statefulSet` metadata | Notice. Renumber gaps from zero, ignore missing replicas and replace `replicas` with the count of distinct remaining ordinals |
| Stale Service `selector` | Notice. Ignore missing services and initContainers. Omit the Service if a nonempty list loses all targets |

Two other CLI warnings concern project files. `teachart init` warns before overwriting existing files.
`teachart uninstall --volume` warns and uses `--volumes` instead.
