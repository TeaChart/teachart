# Helm 到 Compose 的转换

[English](../helm-to-compose.md) | 简体中文 | [日本語](../ja/helm-to-compose.md)

[返回首页](../../README.zh-CN.md)

## 端口发布

- `NodePort` 和 `LoadBalancer` 服务的端口会发布到宿主机。
  宿主机端口优先使用 `nodePort`，未设置时使用 `port`。容器端口为 `targetPort`。
- `ClusterIP` 服务默认不发布端口。指定 `--publish-all` 后，
  会按 `port:targetPort` 发布。
- 无头服务（`clusterIP: None`）只添加网络别名。
- 每个服务都会为其选中的工作负载对应的 Compose 服务添加 `<svc>`、`<svc>.<namespace>`、`<svc>.<namespace>.svc` 和
  `<svc>.<namespace>.svc.cluster.local` 这几个别名，
  让 chart 中使用的 Kubernetes 服务地址能在 Compose 网络内解析。
- 别名无法改变端口。如果 `port` 与 `targetPort` 不同，
  其他容器必须连接到 `targetPort`。此时会显示警告。
- 如果多个服务发布了相同的宿主机端口，警告会列出冲突的端口。
  启动是否失败取决于 `docker compose up`。

## 映射关系

| Kubernetes 资源或字段 | Compose 转换结果 |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | 每个容器对应一个服务。单容器时服务名为 `<workload>`，多容器时为 `<workload>-<container>`。除下文所述的副本拆分情况外，`replicas` 转为 `deploy.replicas`（为 0 时还会设置 `scale: 0`） |
| DaemonSet | 只有 1 个副本的服务，并显示警告 |
| Job，包括带安装或升级钩子的 Job | 设置了 `restart: "no"` 的服务。其他服务通过 `depends_on` 依赖 `pre-install` Job，条件为 `service_completed_successfully`。只带升级钩子的 Job 放在 `helm-upgrade` profile 中，`up` 不会启动它。见[钩子 Job](helm-charts.md#钩子-job) |
| 带安装或升级钩子的 ConfigMap、Secret、PersistentVolumeClaim | 以环境变量、文件或卷的形式提供给钩子 Job，见[钩子 Job](helm-charts.md#钩子-job)。没有钩子 Job 使用时跳过并显示警告 |
| CronJob | 一个按计划运行任务的 `<cronjob>-scheduler` 服务，以及 `up` 不会启动的任务服务，见[CronJob](cronjobs.md) |
| initContainers | 独立服务 `<workload>-init-<container>`。主容器依赖此服务，条件为 `service_completed_successfully`。使用 `restart: on-failure`；Pod 的 `restartPolicy` 为 `Never` 时，以及在 CronJob 和只带升级钩子的 Job 中，使用 `"no"`。第一个初始化容器还会等待带有 `healthcheck` 的服务，见下文 |
| `restartPolicy: Always` 的 initContainers（原生 sidecar） | 服务命名方式相同，但使用 `restart: always`，副本数与主容器相同。后续容器依赖它的条件为 `service_started`；如果它的 `startupProbe` 已转换，则为 `service_healthy`，见下文。CronJob 另有规则 |
| image、command/args、env（包括 ConfigMap/Secret 的 `valueFrom` 和 `envFrom`）、workingDir、securityContext runAsUser/runAsGroup、privileged、readOnlyRootFilesystem、capabilities | 对应的 Compose 字段。env 引用的值在转换时解析并以明文写入 |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe（`exec`、`httpGet`、`tcpSocket`） | `healthcheck`，见“健康检查”。`grpc` 会跳过并显示警告。原生 sidecar 优先使用 `startupProbe` |
| Service | 为选中的工作负载添加网络别名，见“端口发布” |
| Service 端口 | 按“端口发布”一节的规则发布 |
| 作为卷挂载的 ConfigMap | 以只读方式将 `files/` 下的整个目录挂载到原路径，并保留 Kubernetes 创建的符号链接。指定 `subPath` 时只通过 Compose `configs` 挂载对应的键。例外情况见下文 |
| 作为卷挂载的 Secret | 解码后按与 ConfigMap 相同的方式挂载，指定 `subPath` 时使用 Compose `secrets`。每项的 `mode` 优先于 `defaultMode`。宿主机文件使用该权限，两者均未指定时使用 `0600`。仅在宿主机上，teachart 确保所有者可读，任一执行位已设置时也允许所有者执行 |
| PersistentVolumeClaim, StatefulSet `volumeClaimTemplates` | 独立 PVC 的命名卷使用 PVC 名。StatefulSet 序号为 0 的副本沿用单副本卷名 `<claim>`（已占用时用 `<claim>-<set>`），后续副本使用 `<claim>-<set>-<ordinal>`。仍有重名时依次追加 `-1`、`-2` 等后缀 |
| 两类 PVC 的 `subPath` | `volume.subpath`，并设置 `nocopy`，见[PVC 子目录](pvc-subpaths.md) |
| `emptyDir` | 磁盘卷挂载多次或与权限设置服务共享时使用同一个命名卷，否则使用匿名卷。如果该 `emptyDir` 的所有挂载都使用 `subPath` 且互不嵌套，则每个 `subPath` 视为一个独立的 `emptyDir`。`medium: Memory` 在 Pod 中只挂载一次时使用 tmpfs。扩容限制见下文 |
| hostPath | 绑定挂载相同路径 |
| 所有工作负载 | 加入同一个默认网络 |
| Ingress（`networking.k8s.io/v1`） | 指定 `--ingress` 时，为所有 Ingress 生成一个反向代理服务，见[Ingress](ingress.md)。未指定时跳过，警告中会提示可以使用该参数 |
| HPA、PDB、NetworkPolicy、ServiceAccount、Role/RoleBinding、CRD 及其他未知类型 | 跳过。每种类型显示一条警告，说明跳过的资源数量 |

对于挂载了 `emptyDir`，或设置了 `fsGroup` 并挂载 PVC 的 Pod，如果任一普通容器或初始化容器的 `runAsUser` 非零或 `runAsNonRoot` 为 `true`，
teachart 会添加一个一次性 Compose 服务 `<service>-volume-permissions`。其中 `<service>` 是第一个普通容器的服务名，重名时会追加数字后缀。
容器设置覆盖 Pod 默认值。显式指定 UID 为 0 时以该值为准，仅设置 `fsGroup` 不会触发该服务。teachart 无法得知仅在镜像中指定的用户。
该服务使用 `alpine:3.25.1` 镜像，以 root 身份在 `/teachart-volumes/<n>` 对每个 `emptyDir` 卷执行 `chmod 0777`，模拟 Kubernetes 的目录权限。
如果 Pod 设置了 `fsGroup`，该服务还会将每个 PVC 卷的所属组设为该组，并执行 `chmod g+rwxs`。它只修改卷的根目录，不修改已有文件和 `hostPath`。
容器通过 `group_add` 加入该组。这些卷使用 `nocopy` 挂载，否则 Docker 会将权限重置为镜像中对应目录的权限。
Pod 中的所有容器都会等它成功执行后再启动。该服务带有 `x-kubernetes.composeOnly: true` 标记。

通过 `subPath` 挂载 PVC 的 Pod，无论使用什么用户，也都会有这个服务。Docker 不会自动创建子目录，因此由它创建缺少的子目录。新目录的权限为 `0777`；如果 Pod 设置了 `fsGroup` 且有容器以非 root 用户运行，
则改为归该组所有并加上 `g+rwxs`。已有文件和目录的所有者和权限保持不变。

工作负载（包括 CronJob）只从自己的命名空间读取 ConfigMap 和 Secret。未指定命名空间的资源属于发行版所在的命名空间（`--namespace`）。
如果该命名空间中没有对应资源，则跳过该引用并显示警告，警告会列出有同名资源的其他命名空间，`--strict` 会失败。`optional` 引用直接跳过，不提示。
文件写入 `files/configmap-<name>` 和 `files/secret-<name>`。只有多个命名空间中存在同类型的同名资源时，发行版所在命名空间的那一份保留该名称，其余使用 `<kind>-<namespace>_<name>`，例如 `files/secret-team-a_token/`。
如果两个资源仍会得到相同的目录（例如以 `0400` 权限挂载的 ConfigMap `a` 和 ConfigMap `a-0400`），转换会报错并退出，不写入任何文件。

ConfigMap 和 Secret 目录中包含相对链接，例如 `app.conf -> ..data/app.conf`。复制输出目录时需保留链接，例如使用 `cp -r` 或 `tar`。
如果宿主机无法创建符号链接（例如 Windows 未启用开发者模式且没有管理员权限），teachart 会显示警告，并通过 `configs` 或 `secrets` 逐个挂载文件。此时依赖这些链接的程序可能无法工作。
如果目录内还挂载了其他文件，该目录也会改为逐个文件挂载，并显示警告。
执行 `install`、`upgrade`、`rollback` 或 `convert --force` 后，运行中的容器会像在 Kubernetes 中一样看到这些目录中已更改的文件；但只在启动时读取配置的程序，以及逐个挂载的文件，仍需重启容器才能生效。
执行 `convert --force` 后还需运行 `docker compose up -d`，因为挂载更改后目录名可能改变，而旧目录会立即被删除。

除 CronJob 和只带升级钩子的 Job 外，失败的初始化容器会像在 Kubernetes 中一样一直重试，直到成功。如果一直失败，`teachart install` 会持续等待。按 Ctrl+C 可停止等待，然后用 `teachart logs` 查看原因，用 `teachart uninstall` 清理。
为减少失败的尝试，除 `pre-install` Job 和只带升级钩子的 Job 外，每个工作负载的第一个初始化容器都会等待所有带有转换后 `healthcheck` 的服务。
不等待的对象包括 Job、自身带有初始化容器的工作负载、副本数为 0 的工作负载，以及 `restartPolicy` 不是 `Always` 的 Pod。
添加的 `depends_on` 条目使用 `service_healthy` 和 `required: false`，如果被等待的服务变为不健康或退出，Compose 会显示警告并继续。
只安装指定服务时，也会启动其初始化容器所等待的服务。
这些条目记录在 `x-kubernetes.composeOnlyDependsOn` 中，转换回 Helm 时会省略。

除 CronJob 外，原生 sidecar（`restartPolicy: Always` 的初始化容器）会与主容器同时运行。无论 Pod 的 `restartPolicy` 是什么，它都使用 `restart: always`，因此只要退出就会被 Docker 重启，主容器不会随之重启。
初始化容器的顺序保持不变：sidecar 等待它前面的普通初始化容器成功结束；后续初始化容器和主容器只等它启动，如果它的 `startupProbe` 已转换，则等它变为健康，见“健康检查”。
它的副本数与主容器相同。
Job 的主容器结束后，Compose 无法自动停止 sidecar，它会继续运行，直到你手动停止；钩子 Job 有例外，见[钩子 Job](helm-charts.md#钩子-job)。teachart 会显示提示，`--strict` 仍会通过。等待 `pre-install` Job 的服务只等它的主容器。

`replicas` 为 0 时，初始化容器（如数据库迁移）和 sidecar 也不运行。teachart 生成的准备服务（设置卷权限、提供探针工具）仍可能运行。
从 0 扩容时，请使用 teachart 的 `--scale`，见[Compose 选项](usage.md#compose-选项)。如果直接使用 `docker compose`，需要列出该 Pod 的所有服务，否则 Compose 会跳过初始化容器，且不提示。`teachart convert` 会显示完整命令，例如：

``` bash
docker compose up -d --scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1
```

未共享的 `medium: Memory` 卷使用模式为 `01777` 的 tmpfs，保留原大小限制，无需权限设置服务。
由 Compose 将同一服务扩展到多个副本时，各副本使用独立的匿名卷或 tmpfs。无法在容器间共享挂载或无法为非 root 用户调整匿名卷写权限时，teachart 会给出提示。
拆分为独立服务的副本可以各自使用权限设置服务。

## 健康检查

`httpGet` 和 `tcpSocket` 存活探针，以及原生 sidecar 的这两类启动探针，在应用容器内部执行，但镜像不需要自带 `curl` 或 shell。
一次性服务 `teachart-probe`（重名时追加数字后缀）会从 `curlimages/curl:8.17.0` 中把 `curl`、`busybox` 及其依赖库复制到一个很小的命名卷。
带有这类探针的服务以只读方式将该卷挂载到 `/.teachart-probe`，并等待复制完成后再启动。没有这类探针的项目不会添加此服务。

- 检查默认连接容器自己的 IP 地址，而不是 `127.0.0.1`，与 Kubernetes 访问 Pod IP 一致。如果探针设置了 `host`，则使用该地址，回环地址也不例外。
- 在 Compose 中，Pod 的每个容器都有自己的 IP 地址。因此，如果探针没有设置 `host`，且端口只由 Pod 中的其他容器声明，则跳过该探针并显示警告。
- `httpGet` 的状态码在 200 到 399 之间即为健康。不跟随重定向，响应体没有结束也不影响结果，也不校验 HTTPS 证书。
- `tcpSocket` 能建立连接即为健康。
- 每个副本各自检查自己。容器中的代理变量和 `LD_*` 变量不影响检查。
- **与 Kubernetes 不同，健康检查失败时 Docker 不会重启容器**，只会将其显示为 `unhealthy`，并使 `--wait` 失败。

| Compose | `httpGet` 和 `tcpSocket` 的取值 |
|---|---|
| `interval` | `periodSeconds`，默认 10 秒 |
| `retries` | `failureThreshold`，默认 3 |
| `timeout` | `timeoutSeconds`（默认 1 秒，即请求本身的时限）再加 5 秒，留给 Docker 启动检查进程 |
| `start_period` | `initialDelaySeconds`。有 `startupProbe` 时，再加上它的 `initialDelaySeconds` 和 `periodSeconds` × `failureThreshold` |

对于 `exec` 探针，`timeout` 就是 `timeoutSeconds`，`startupProbe` 也不会延长 `start_period`。

除 CronJob 外，原生 sidecar 如果有 `startupProbe`（`exec`、`httpGet` 或 `tcpSocket`），就用它生成 `healthcheck`。间隔、超时和重试次数按上述规则取自该探针，`start_period` 为它的 `initialDelaySeconds`。后续容器会等 sidecar 变为健康。

- 只有 `livenessProbe` 时，用它为 sidecar 生成 `healthcheck`，但后续容器不等它变为健康，与 Kubernetes 一致。
- 无法转换的 `startupProbe`（如 `grpc`）会跳过并显示警告。此时后续容器只等 sidecar 启动；如果 `livenessProbe` 可以转换，则用它生成 `healthcheck`。
- 如果 `startupProbe` 一直失败，`up` 会报告依赖不健康并失败，主容器不会启动。Kubernetes 则会重启 sidecar 再试。

## 副本和环境变量

多副本 StatefulSet 会拆分为 `db-0`、`db-1` 等服务。每个副本都有自己的主机名、与 `volumeClaimTemplates` 对应的命名卷，
以及 `db-0.headless` 和带上述命名空间及 DNS 后缀的别名。只有序号为 0 的副本发布固定宿主机端口。
除非 `podManagementPolicy` 为 `Parallel`，每个后续副本都会通过 `depends_on` 等待上一个副本，
有健康检查时使用 `service_healthy`，否则使用 `service_started`。

downward API 支持 `metadata.name`（Pod 名）、`metadata.namespace` 和 `status.podIP`。
容器（包括初始化容器）请求 Pod 名或 IP 时，多副本 Deployment 或 ReplicaSet 也会拆分。使用 `status.podIP` 时，第一个普通容器持有 Pod 在 `10.213.0.0/16` 子网上的固定 `ipv4_address`。
如果 Docker 启动时报告网段冲突，请在 `compose.yaml` 中一起修改子网、地址和引用这些地址的值后重试。
CronJob 和只带升级钩子的 Job 不支持 `status.podIP`。
teachart 先加载 `envFrom`，再按声明顺序展开 `env` 中的 `$(VAR)`，最后展开 `command` 和 `args` 中的引用。
未知引用保留原文，`$$` 表示一个美元符号。
