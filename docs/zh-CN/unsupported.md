# 不支持的 Helm 和 Kubernetes 特性

[English](../unsupported.md) | 简体中文 | [日本語](../ja/unsupported.md)

[返回首页](../../README.zh-CN.md)

**跳过**表示该项在目标环境中不生效，并显示警告。`--strict` 会将跳过视为错误。
**提示**表示即使在严格模式下也会继续转换。往返转换只保留部分元数据，无法还原原始模板。

## Helm → Compose

| 特性 | 处理方式 |
|---|---|
| HPA、PDB、NetworkPolicy、IngressClass、ServiceAccount、Role/RoleBinding、渲染出的 CRD 及其他未知类型 | 按类型跳过。渲染出的资源保存在 `x-kubernetes.manifests` 供转回 Helm 时使用。`crds/` 中的文件不参与模板渲染 |
| 未指定 `--ingress` 时的 Ingress，或使用 `networking.k8s.io/v1` 以外 API（如 `v1beta1`）的 Ingress | 跳过并保存到 `manifests`。仅由这类 Ingress 使用的 TLS Secret 不会保存 |
| Ingress 后端是 `resource`、ExternalName Service 或钩子 Service，Service 或 TCP 端口不存在，或 Service 没有对应的工作负载（Job 和 CronJob 不算） | 跳过。该路径返回 503，因为直接去掉它可能让请求落到更短的路径上，发给错误的服务 |
| Ingress 路径中的正则表达式无法由 Go 解析 | 跳过该路径。同一主机名的其他路径可能接到它的请求。如果该路径必须返回 503，则所有以其字面前缀开头的请求都返回 503，除非匹配到更长的路径 |
| Kubernetes 不接受的 Ingress 主机名 | 跳过对应的规则或 TLS 条目 |
| 主机名、路径和类型都相同的 Ingress 规则，或多个默认后端 | 显示冲突警告，不会导致 `--strict` 失败。按命名空间和名称排序后使用第一个 |
| Ingress 路径类型 `ImplementationSpecific` | 按 `Prefix` 处理 |
| 不支持的 Ingress 注解 | 见[Ingress 注解](ingress.md#ingress-注解) |
| 仅由 `auth-secret` 或 `auth-tls-secret` 注解引用的 Secret | 不保存，因此转回 Helm 时不会还原，需要自行创建 |
| CronJob | 提示。调度服务会挂载 Docker socket，见[CronJob](cronjobs.md)。任务容器的 `livenessProbe` 会被忽略，并另外显示提示 |
| CronJob 使用 `@every`，或 `schedule`、`timeZone` 无效 | 跳过该 CronJob 并保存到 `manifests` |
| CronJob 的 `completions` 或 `parallelism` 大于 1，或使用 `status.podIP` | 跳过该字段或变量 |
| 只带升级钩子的 Job 使用 `status.podIP`，或其 sidecar 使用 `exec` 以外的 `startupProbe` | 跳过该变量或探针 |
| 含原生 sidecar 的 Job | 提示。Job 结束后 sidecar 会继续运行，需要手动停止。例外情况见[钩子 Job](helm-charts.md#钩子-job) |
| 测试钩子、`templates/tests/` 和其他带 `helm.sh/hook` 的资源，例如 `pre-delete` 和 `pre-rollback` Job 或钩子 ServiceAccount | 跳过并保存到 `manifests`。带安装或升级钩子的非测试 Job，以及这些 Job 使用的带安装或升级钩子的 ConfigMap、Secret 和 PVC 不会跳过。`lookup` 返回空结果 |
| 钩子 Job 对应多个同名但内容不同的钩子 ConfigMap、Secret 或 PVC | 只使用其中一份，优先选带升级钩子的，其余跳过 |
| 依赖 `.Release.IsUpgrade` 的模板 | 始终按安装渲染，见[钩子 Job](helm-charts.md#钩子-job) |
| ExternalName Service 或选择器未匹配到工作负载 | 跳过并保存到 `manifests`。`manifests` 中的 Service 优先于同名的生成的 Service。如果它带有钩子，则只取代自动生成的 Service，`x-kubernetes.services` 中的同名条目会与它一起保留 |
| 未声明的命名 `targetPort` | 跳过该端口。若 `port` 与解析出的目标端口不同，提示其他容器连接 `targetPort`，因为别名不能映射端口 |
| 随机宿主机端口 | 多副本 Deployment 和 ReplicaSet 使用随机宿主机端口。请使用提示中的服务名。如果多个副本属于同一个 `web` 服务，用 `docker compose port --index 2 web 8080` 查询第 2 个副本。如果拆分为 `web-0` 和 `web-1` 两个服务，用 `docker compose port web-1 8080`（等同于提示中的 `docker compose port --index 1 web-1 8080`） |
| 固定宿主机端口 | StatefulSet 只有序号为 0 的副本发布 Service 端口。固定端口和协议重复时警告冲突，启动可能失败 |
| DaemonSet、大规模 StatefulSet | 提示。DaemonSet 运行一个副本，StatefulSet 运行所有副本（超过 10 个时提示 CPU 和内存开销） |
| StatefulSet 的 `serviceName` 非空但不是 DNS-1123 标签 | 报错并停止转换 |
| 工作负载重名 | 提示并追加小写的资源类型。仍重名则报错 |
| `grpc` 存活探针 | 跳过。`httpGet` 和 `tcpSocket` 会转换，但容器中找不到指定名称的端口，或探针没有设置 `host` 且端口只由 Pod 中的其他容器声明时跳过 |
| 就绪和启动探针 | Compose 忽略这些探针，不显示警告；但 `startupProbe` 会延长 `httpGet` 和 `tcpSocket` 存活探针的 `start_period`。`httpGet`、`tcpSocket` 和 `grpc` 探针保存在 `x-kubernetes` 供转回 Helm 时使用。对于原生 sidecar，`startupProbe` 会转为 `healthcheck`（无法转换时跳过并显示警告），`exec` 探针也会保存 |
| `spec.nodeName` 等其他 downward API 字段或 `resourceFieldRef` | 在 Compose 中跳过对应变量。原始引用保存在 `x-kubernetes.container.env` 供转回 Helm 时使用 |
| 只有 `runAsGroup`，没有 `runAsUser` | 跳过组 ID |
| 渲染结果中，工作负载所在命名空间缺少 ConfigMap 或 Secret | 跳过受影响的环境变量来源、变量或卷。如果其他命名空间有同名资源，不会使用该资源，但警告会列出这些命名空间。缺少可选引用时不提示 |
| 工作负载所在命名空间的 ConfigMap 或 Secret 缺少指定键 | 跳过受影响的变量或挂载的键。警告会列出键和资源，不涉及其他命名空间，也不会到其中查找。缺少可选引用时不提示 |
| 两个 ConfigMap 或两个 Secret 会得到 `files/` 下的相同目录 | 报错，不写入任何文件 |
| 未定义的卷或不支持的卷类型 | 跳过挂载或卷 |
| `subPath` 未匹配到 ConfigMap/Secret 的键，或 PVC 的 `subPath` 是绝对路径或包含 `..` | 跳过挂载 |
| 旧版本安装的 `volumeClaimTemplates` 卷使用 `subPath` | 跳过 `subPath`，挂载整个卷。移动数据的方法见[PVC 子目录](pvc-subpaths.md) |
| PVC 使用 `subPathExpr` | 跳过该表达式，挂载整个卷 |
| 同一 `emptyDir` 既整体挂载又使用 `subPath`，或 `subPath` 相互嵌套（如 `a` 和 `a/b`） | 跳过 `subPath` 挂载，因为拆分为独立的卷后无法共享文件。`emptyDir` 的 `subPathExpr` 也会跳过 |
| 多副本 Deployment 的容器共享 `emptyDir` | 提示。Compose 无法只在单个副本内共享，因此每个服务使用独立的挂载 |
| 多副本 Deployment 的非 root 容器访问 `emptyDir` | 提示。Compose 不会调整各副本匿名卷的写权限 |
| `fsGroup` | 有容器指定非 root 用户时，应用于 PVC 卷的根目录，见[映射关系](helm-to-compose.md#映射关系)。否则仅保存在 `x-kubernetes` 中供转回 Helm 时使用 |
| 共享的 `emptyDir` 使用 `medium: Memory` | 提示并改用命名卷，因为服务之间无法共享 tmpfs。由 Compose 扩展的服务使用独立的 tmpfs 挂载 |
| Windows | 原样保留 `hostPath`，能否使用取决于 Docker Desktop。不强制执行 Secret 的 `0600` 权限 |

## Compose → Helm

| 特性 | 处理方式 |
|---|---|
| 来自不同命名空间的工作负载 | 生成的 chart 只使用一个命名空间。如果原本位于不同命名空间的工作负载在该命名空间中重名，转换会报错并退出 |
| 来自不同命名空间的 ConfigMap 和 Secret | 如果 CronJob 或还原的钩子 Job 使用的 ConfigMap、Secret，或 Ingress 的 TLS Secret，在该命名空间中与另一个已保存的 ConfigMap 或 Secret 重名，内容相同的会合并为一个资源，内容不同则转换报错并退出。`manifests` 中带钩子的 ConfigMap 和 Secret 之间，以及它们与其中其他同名资源之间，不会合并 |
| 不同的 PVC 转换后重名 | 其中的数据可能不同，因此即使不带 `--strict`，转换也会报错并退出。只有原命名空间和原名称都相同，才算同一个 PVC，可以共用。检查范围包括应用、生成的 Job，以及保存的工作负载（Job、CronJob、Pod、Deployment、StatefulSet、DaemonSet 和 ReplicaSet）使用的 PVC，`manifests` 中的 PVC（无论是否带钩子），以及 StatefulSet 当前副本的 PVC。chart 中没有这些 PVC 时也会检查；同一命名空间中的 `data.v1` 和 `data-v1` 这类名称同样会报错。如果多个命名空间中使用某个名称的，只有应用和生成的 Job 的普通 PVC，卷名中的序号会让这些 PVC 保持独立，可以正常转换。其他情况请在原 chart 中为其中一个 PVC 改名，然后重新转换。旧版生成或手写的项目见 [`x-kubernetes`](compose-to-helm.md#x-kubernetes) |
| 同一个 PVC 转换后名称不同 | 使用者将不再共用数据，因此即使不带 `--strict`，转换也会报错并退出。应用挂载 StatefulSet 的 PVC 时可能出现这种情况：应用的卷名带上了序号（例如 `data-db-0-1`），而 StatefulSet 以及保存的工作负载仍使用原名。请在原 chart 中为另一命名空间的同名 PVC 改名，然后重新转换 |
| 未设置的 `${TAG}`、无效参数 | 提示并替换为空字符串。`${TAG:?}` 缺失或为空时报错。忽略 `--publish-all`、`--kube-version` 和 `--ingress` 系列参数并提示 |
| `networks`（普通默认网络除外）、`network_mode`、`container_name`、`hostname`、`logging`、其他未映射的服务或 `deploy` 字段 | 逐项跳过并提示。网络别名和静态 IP 不会用于配置 Kubernetes 网络 |
| 不支持的嵌套选项 | 按路径逐项跳过，如 `healthcheck.start_interval`、`ports[0].host_ip`、非 ingress 的端口 `mode`、`configs` 或 `secrets` 的 `uid` 或 `gid`、`volumes[0].bind.propagation` 和 `volumes[0].volume.nocopy`。`emptyDir` 卷、使用 `volume.subpath` 的挂载或设置了 `podSecurityContext.fsGroup` 时不提示 `nocopy`，因为 Kubernetes 从不复制镜像内容 |
| `group_add` | 逐个跳过未在 `x-kubernetes.podSecurityContext` 中列出的组 |
| `depends_on.<service>.restart: true` 或 `required: false` | 即使依赖项转为 initContainer，也会逐项跳过这些选项 |
| `build` | 有 `image` 时跳过 `build`。没有 `image` 时报错 |
| 服务名不合法 | 提示并转为小写，将 `_` 等连续非法字符替换为 `-`，去掉首尾连字符，必要时加 `svc-` 前缀。超过 63 个字符时截短并附加哈希。环境变量中的引用不变。名称或 PVC 冲突时报错 |
| `root` 以外的用户名或组名 | 分别检查用户和组，跳过不支持的名称并逐项显示警告 |
| StatefulSet（例如 `my.db`）被改名，而其他工作负载仍按旧名称使用它的 PVC | 显示警告，并视为跳过，除非能确定两者来自不同的命名空间。两者不再共用该 PVC。请在原 chart 中为 StatefulSet 改名，然后重新转换 |
| 指向常驻服务的 `depends_on` | 跳过依赖，Kubernetes 不保证启动顺序；依赖的服务转为同一 Pod 中的原生 sidecar 时除外。转换阶段遇到缺失的依赖时忽略并提示。循环依赖报错 |
| 多个服务依赖同一个一次性服务或原生 sidecar | 提示。每个依赖它的 Pod 都会运行该 initContainer。跳过 initContainer 的端口（含 `expose`），忽略探针且不提示。原生 sidecar 会保留端口和探针 |
| 服务并入 Pod，但指定的 ServiceAccount 与该 Pod 的不同 | 对每个这样的 Pod，跳过该服务的 `serviceAccountName`。容器以 Pod 的账号运行，可能缺少权限。请用当前版本的 teachart 从原 chart 重新转换，或自行调整账号 |
| 生成的不带钩子的 Job 所用的 ServiceAccount 或其绑定只在钩子运行期间可用 | 显示警告，并视为跳过。该 Job 可能失败，或使安装无法完成。处理办法同上一行 |
| 无 `ports`、`expose` 或扩展端口 | 提示，不自动生成 Service |
| 匿名卷 | 提示 `<service>: mapped anonymous volume at <path> to emptyDir`。卷的生命周期与 Pod 相同。此映射可通过 `--strict` 检查 |
| `/var/run/docker.sock`、`tmpfs` 等不支持的挂载类型 | 跳过挂载。显式排除目标路径不算跳过。`excludeVolumes` 路径没有匹配的挂载时提示 |
| 外部文件或来自环境变量的文件（`configs` / `secrets`） | 跳过该文件。正常加载服务的 `env_file`。文件或生成的 ConfigMap/Secret 数据超过 1 MiB 时报错 |
| 项目外绑定路径或项目内非空目录 | 提示。前者只读挂载节点路径，后者创建 PVC 且不复制目录内容 |
| 过时的 `statefulSet` 元数据 | 提示。序号不连续时从零重新编号，忽略缺失的副本，按剩余不同序号的数量重设 `replicas` |
| 过时的 Service `selector` | 提示并忽略缺失的服务和 initContainer。原列表非空且所有目标均失效时省略该 Service |

另有两种涉及项目文件的命令行警告。`teachart init` 覆盖现有文件前会警告。
`teachart uninstall --volume` 会提示该参数已弃用，并按 `--volumes` 处理。
