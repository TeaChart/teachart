# 将 Compose 转换为 Helm chart

[English](../compose-to-helm.md) | 简体中文 | [日本語](../ja/compose-to-helm.md)

[返回首页](../../README.zh-CN.md)

在仓库根目录选择一个示例运行。最后一个示例使用本地检出的 TeaChart chart 和 values 文件。
其中的 `local.yaml` 必须设置 `gitea.admin.password`。除非 `postgresql.enabled` 为 `false`，还必须设置 `postgresql.auth.password`。

``` bash
teachart convert tests/data/compose -p demo
teachart convert tests/data/compose/compose.yaml -p demo -o ./out
teachart convert --dir ../gitea -p gitea -f local.yaml --set gitea.admin.username=kindadmin
```

- 在 `auto` 模式下，`.yaml` 或 `.yml` 文件必须含有 `services`。Compose 从环境变量和 `.env` 取值进行插值。
- 输入目录时，即使有 `compose.yaml`，也优先读取 `Chart.yaml`。要选用 Compose，请直接传入文件路径。
  没有 `Chart.yaml` 时，依次查找 `compose.yaml`、`compose.yml`、`docker-compose.yaml`、`docker-compose.yml`。
- 标准 Helm chart 按[Helm 到 Compose 的转换](helm-to-compose.md)所述转换为 Compose。TeaChart chart 先在临时目录中用 `-f/--values`、`--set` 等参数渲染，再进行转换。
  可用 `--chart-type teachart` 强制指定类型。
- `-p` 设置项目名。默认输出到 `./<project>-helm`，可用 `-o/--output` 更改。目录非空时报错，`--force` 会删除并替换该目录。
  警告写入 stderr，stdout 最后一行是输出目录的绝对路径。使用 `--strict` 时，只要有跳过项就会在写入前失败。
  `--publish-all`、`--kube-version` 和 `--ingress` 系列参数在这个方向不起作用，会显示提示。

## 生成的 chart

`Chart.yaml` 使用项目名、`apiVersion: v2` 和 `version: 0.1.0`。`templates/` 包含各服务的模板、定义名称和标签的 `_helpers.tpl`，
以及新生成的 `NOTES.txt`，其中列出 Service 和 `kubectl port-forward` 示例。
**同一命名空间只能安装一份。** 资源直接使用 Compose 服务名，不加发行版名前缀，以便继续使用 `http://backend:9000` 等地址。
再次安装时，Helm 可能因资源已存在而报错。

可编辑 `values.yaml` 或用 Helm 覆盖以下设置。`env` 可能含有明文密码，请妥善保管 chart。

| 键 | 设置 |
|---|---|
| `services.<name>` | `image.repository`、`image.tag`、`image.pullPolicy`、`replicas`、`env`、`service.type`、`service.ports`、`resources` |
| `persistence.<volume>` | `size`（默认 `1Gi`）、`storageClass`（未指定存储类时使用集群默认值） |

运行上面的第一个转换示例后，可对生成的 `./demo-helm` 执行以下命令。
升级命令修改的 `services.web.env.MESSAGE` 对应示例项目中 `web` 服务的 `MESSAGE` 环境变量。

``` bash
helm lint ./demo-helm
helm template demo ./demo-helm
helm install demo ./demo-helm -n demo --create-namespace --wait
helm upgrade demo ./demo-helm -n demo --set services.web.env.MESSAGE=changed --wait
```

## 映射

| Compose | Kubernetes 结果 |
|---|---|
| `restart` 省略、`always` 或 `unless-stopped` | Deployment，副本数取 `deploy.replicas` 或 `scale`（默认 1）。挂载 PVC 时使用 `Recreate` |
| `restart: "no"` 或 `on-failure` | 一次性服务。常驻服务直接依赖它，或仅通过其他一次性服务依赖它时，teachart 会按依赖顺序将对应的 initContainer 和卷加入 Pod。遇到另一个常驻服务时停止追踪该分支。未被任何 Pod 用作 initContainer 的一次性服务会转为 Job，重启策略分别为 `Never` 或 `OnFailure` |
| `x-kubernetes.container.sidecar: true` | 常驻服务直接依赖该服务，或通过一次性服务或其他带此标记的服务依赖它时，它会成为该常驻服务中 `restartPolicy: Always` 的 initContainer，并保留端口和探针。Kubernetes 只等待它的 `startupProbe`，因此如果没有保存该探针，依赖它的服务所用的 `service_healthy` 条件会跳过并显示警告。如果没有常驻服务依赖它，例如只有 Job 使用它，则仍是独立的工作负载 |
| `image`、`pull_policy`、`entrypoint`、`command`、`working_dir` | 镜像、拉取策略（`Always`、`Never`，其余为 `IfNotPresent`）、`command`、`args`、`workingDir` |
| `environment`、`env_file` | 写入显式 `env` 条目时，teachart 将 Compose 字面值和 Helm 覆盖值中的 `$` 转义为 `$$`，使 Kubernetes 保留其原值 |
| `user`（`uid` 或 `uid:gid`） | 数字 UID 写入 `securityContext.runAsUser`，提供数字 GID 时写入 `runAsGroup`。`root` 将 UID 设为 0，不设置 `runAsGroup`。`root:root` 将 UID 和 GID 都设为 0 |
| `privileged`、`read_only`、`cap_add`、`cap_drop` | `securityContext` 中的特权模式、只读根文件系统和 Linux 权能 |
| `ports`、`expose` | 同名 ClusterIP Service，使用容器端口。宿主机端口在 30000–32767 时写入 `nodePort` 并改用 NodePort。其他宿主机端口丢弃 |
| `healthcheck`（`CMD` 或 `CMD-SHELL`） | 生成 exec 存活和就绪探针，Shell 命令使用 `/bin/sh -c`。间隔、超时、启动期和重试次数分别设置探测周期、超时、初始延迟和失败阈值 |
| `deploy.resources.limits` / `reservations` | CPU 和内存的 `resources.limits` / `requests` |
| 匿名卷 | 每个挂载点生成一个独立的 `emptyDir`，并显示提示 |
| 带有 `x-kubernetes.emptyDir: true` 的命名卷 | 还原为 Pod 内共享的 `emptyDir`。仅用于 Compose 的服务及其依赖关系不影响存储类型 |
| 普通命名卷 | 将 Compose 卷的键名规范化为 DNS 标签后用作 PVC 名（`db_data` 变为 `db-data`）。默认访问模式为 `ReadWriteOnce`。两个键名规范化后得到相同的 PVC 名时，转换失败，除非这些卷通过 [`claimName`](#x-kubernetes) 共用一个 PVC |
| 绑定挂载项目内文件或 TeaChart 渲染目录中的文件、目录 | 只读 ConfigMap，挂载到原目标路径，每个文件一个键 |
| 项目内其他目录，包括不存在的路径 | PVC `<service>-<directory>`，同一 Pod 内相同来源共用一个 PVC。不复制已有数据 |
| 项目外的绑定挂载，如 `/etc/localtime` | 节点上的只读 `hostPath`，并显示提示。跳过 Docker 套接字挂载 |
| `configs`（`file` 或 `content`）、`secrets`（`file`） | ConfigMap 或 Secret，挂载到 `target`，分别默认为 `/<name>` 或 `/run/secrets/<name>`。优先使用显式 `mode`，否则 `.sh` 为 `0755`，其他文件为 `0444`。由 Helm 转换而来的服务改用 Kubernetes 默认值 `0644` |
| `--ingress` 添加的代理 | 连同其端口、配置和卷一起省略。还原原有的 Ingress 及其全部注解，以及来自 chart 的 TLS Secret |
| CronJob 的调度服务和任务服务 | 省略，并还原原有的 CronJob，见[CronJob](cronjobs.md) |
| 只带升级钩子的 Job | 还原原有的 Job，包括钩子、权重、删除策略，以及它使用的 ConfigMap、Secret 和 PVC。在 `compose.yaml` 中对其服务所做的修改不会体现在结果中 |
| 带安装钩子的 Job | 只要 chart 中有一个安装 Job 指定了 `default` 以外的 ServiceAccount，所有安装 Job 都会像只带升级钩子的 Job 一样还原，例外情况见[钩子 Job](helm-charts.md#钩子-job)。否则按上文 `restart: "no"` 的规则转为 initContainer 或不带钩子的 Job。此时，如果原来还带有升级钩子，`helm upgrade` 不再将它作为钩子运行；如果与还原的钩子 Job 同名，则改名为 `<name>-install`，并显示提示 |
| 由生成的工作负载挂载的带钩子的 PVC | 如果还原的 `pre-install` Job 也使用该 PVC，则只保留 `pre-install` 钩子，并去掉删除策略 `hook-succeeded`。其他情况下，仅当钩子只有 `pre-install` 且删除策略不含 `hook-succeeded` 时保留钩子，否则转为普通 PVC，并显示提示。如果该 PVC 仍作为钩子资源存在，`helm upgrade` 可能需要加上 `--take-ownership`。如果转换后与另一个不同的 PVC 重名，转换会报错并退出，见[Compose → Helm](unsupported.md#compose--helm) |

## `x-kubernetes`

Docker Compose 忽略这些扩展。可以用它们添加 Kubernetes 专用设置，也可以保留 Helm → Compose 写入的元数据以便往返转换。
扩展字段名未知或类型错误时，报错信息会指出字段路径。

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

| 位置 | 字段及行为 |
|---|---|
| `services.<name>.x-kubernetes` | `serviceAccountName` 指定 Pod 账号。`environment` 合并字符串环境变量并覆盖同名值。`excludeVolumes` 按容器内路径排除挂载，不算跳过。`files` 将额外目标路径映射到 ConfigMap 文件内容 |
| 同一服务 | `composeOnly` 是可选布尔值，默认为 `false`。设为 `true` 时，生成的 chart 会省略此服务和所有指向它的 `depends_on` 条目，两者都不算跳过 |
| 同一服务 | `composeOnlyDependsOn` 列出仅用于控制 Compose 启动顺序的 `depends_on` 条目。生成的 chart 会省略这些条目，不算跳过；如果对应的服务已被删除，会显示提示。不在 `depends_on` 中的名称会被忽略 |
| 同一服务 | `hook` 标记属于钩子 Job 的所有服务，包括初始化容器和辅助服务，供 `upgrade` 和 `rollback` 识别。由 Helm → Compose 转换写入，包含 `job`（`<namespace>/<name>`）、`types`（`pre-install`、`post-install`、`pre-upgrade`、`post-upgrade` 的列表）和 `weight`（默认为 0） |
| 同一服务 | `composeOnlyHealthcheck` 是可选布尔值，默认为 `false`。设为 `true` 时，teachart 会忽略 Compose 的 `healthcheck`，只恢复保存的探针。由 `httpGet` 和 `tcpSocket` 转换来的健康检查，以及原生 sidecar 的所有健康检查（包括 `exec`）带有此标记。如果没有保存 `livenessProbe`，该健康检查按跳过处理，但保存了 `startupProbe` 的 sidecar 除外 |
| 同一服务 | `tlsSecrets` 用于 `--ingress` 生成的代理，列出 `spec.tls` 引用的 chart 中的 Secret。每项包含 `name`、`data`（Secret 的键到顶层 Compose secret 名称的映射，Secret 没有数据时为 `{}`）和可选的 `type`（默认为 `kubernetes.io/tls`）。teachart 按文件的当前内容还原这些 Secret。`data` 为 `{}` 的项不会还原，仅用于在另一个 Secret 与其同名但内容不同时让转换报错并退出。`manifest: true` 表示该 Secret 也保存在 `x-kubernetes.manifests` 中（例如 CronJob 使用的 Secret），文件有改动时会更新其中的 Secret。没有此标记时，如果 `manifests` 中同名 Secret 的内容不同，转换会报错并退出；但如果该 Secret 带有 Helm 钩子且来自 Ingress 所在的命名空间，则两者都会保留 |
| 同一服务 | `ports` 可补充端口号或对象。对象包含 `port` 和可选的 `name`、`targetPort`（数字或名称）、`protocol`（`TCP`、`UDP` 或 `SCTP`）。`livenessProbe`、`readinessProbe` 和 `startupProbe` 指定 Kubernetes 探针并覆盖自动生成的同类探针 |
| 同一服务 | `podSecurityContext` 还原 Pod 级别的 `fsGroup`、`fsGroupChangePolicy`（`Always` 或 `OnRootMismatch`）和 `supplementalGroups`。与之对应的 `group_add` 条目不算跳过 |
| 同一服务 | `fileDirectories` 列出原本由整个 ConfigMap 或 Secret 卷挂载的容器内目录。每项包含 `path`，以及可选的 `secret: true`、`defaultMode` 和 `modes`（文件路径到权限的映射）。挂载在该路径的目录，以及挂载在其下的所有文件（`configs`、`secrets`、`x-kubernetes.files` 和单文件绑定挂载）会还原为同一个卷，并带有 Kubernetes 创建的符号链接。如果同时来自 ConfigMap 和 Secret，则使用 `projected` 卷。来自项目目录之外的绑定挂载文件会被跳过 |
| `services.<name>.x-kubernetes.container` | `pod` 标识原始 Pod。转回 Helm 时，teachart 将 `pod` 相同的常驻 Compose 服务合并为一个多容器工作负载，按从零开始的 `index` 恢复容器的原始顺序 |
| 同一 `container` | `ports` 记录 `containerPort`、`name` 和 `protocol`。`primary: true` 标记第一个普通容器。Service 将流量转发到还原后的 Pod。对于没有 `pod` 的旧项目，如果没有容器声明以数字指定的目标端口，teachart 会选用主容器对应的服务 |
| 同一 `container` | `sidecar` 是可选布尔值，默认为 `false`，用于标记原生 sidecar。Helm → Compose 会写入此字段，也可以在自己编写的 Compose 文件中设置。转换结果见上文的映射表 |
| 同一 `container` | 为保留 `$(VAR)` 表达式或 downward API 引用，teachart 保存原始 `command`、`args` 和显式声明的 `env` 条目，保留声明顺序和同名条目。`configMapKeyRef` 和 `secretKeyRef` 解析后的值以字面量保存。`x-kubernetes.environment` 或 Helm values 中的覆盖值只替换同名变量的最后一次定义 |
| 同一 `container` | `envFrom` 将解析后的继承值保存为键值对。转回时，teachart 将这些值写入新生成的 Secret，并通过 `envFrom.secretRef` 引用它。显式 `env` 条目优先于同名继承值 |
| 同一服务 | `statefulSet` 必填 `name`、`ordinal` 和 `replicas`。`serviceName` 可选，非空时必须是 DNS-1123 标签：最多 63 个字符，只含小写字母、数字和 `-`，首尾为字母或数字。可选的 `podManagementPolicy` 和 `volumeClaimTemplates` 用于还原启动顺序和卷声明。属于同名 StatefulSet 的服务会合并，以最小序号副本的容器作为 Pod 模板 |
| 顶层 `x-kubernetes.services` | 替代自动生成的 Service。每项必填符合 DNS 标签规则的 `name`、`selector`（Compose 服务名列表）和 `ports`（同上所述的对象，还允许 `nodePort`）。`type` 可选 `ClusterIP`、`NodePort` 或 `LoadBalancer`。`headless: true` 设置 `clusterIP: None`。`publishNotReadyAddresses: true` 为未就绪的 Pod 保留 DNS 记录 |
| 顶层 `x-kubernetes.manifests` | 带 `apiVersion` 和 `kind` 的资源列表，如 Role 和 RoleBinding。每项单独生成模板。转义字面量 `{{` 并移除 `metadata.namespace`，让命名空间级资源使用发行版所在的命名空间。角色绑定中的 ServiceAccount 主体也是如此，除非其中指定的命名空间不是原发行版所在的命名空间。Helm → Compose 转换还会在此保存每个 CronJob 和每个需要还原的钩子 Job（见[钩子 Job](helm-charts.md#钩子-job)）、它使用的 ConfigMap 和 Secret，以及没有其他工作负载使用的 PVC。带钩子的 ConfigMap、Secret 和 PVC 无论是否被使用都会保存 |
| `services.<name>.x-kubernetes.statefulSet.volumes` | Compose 卷名不符合 `<claim>-<set>-<ordinal>` 格式时，记录卷声明模板名到 Compose 卷名的映射 |
| `volumes.<name>.x-kubernetes` | `accessModes`（列表）、`size` 和 `storageClassName` 设置 PVC 默认值。显式指定空的 `storageClassName` 表示不使用存储类 |
| 同一卷 | `emptyDir` 是可选布尔值，默认为 `false`。设为 `true` 时将卷还原为 Pod 内的 `emptyDir` |
| 同一卷 | `claimName` 可选，用于指定 PVC 名，未设置时根据卷的键名生成。如果还原的 CronJob 或钩子 Job 使用该 PVC，或服务挂载了带钩子的 PVC，teachart 会设置该字段。其他保存的工作负载（例如 `pre-delete` Job、测试 Pod 或带钩子的 Deployment）与同一命名空间的应用共用该 PVC 时也会设置，但属于 StatefulSet 的 PVC 除外。CronJob 被跳过、没有服务挂载该卷时同样会设置。`claimName` 相同的卷，如果 `claim` 也相同，或都没有命名空间信息，则共用一个 PVC，大小和访问模式以第一个卷为准 |
| 同一卷 | `claim` 用 `namespace` 和 `name`（均为必填）记录原 PVC，例如 `claim: {namespace: other, name: data-db-0}`。Helm → Compose 会为每个来自 PVC 的卷写入该字段，由 `volumeClaimTemplates` 生成的卷除外。teachart 用它区分不同的 PVC，它不会设置 PVC 名 |
| 顶层 `x-kubernetes.namespace` | 原发行版所在的命名空间，`manifests` 中未写命名空间的资源属于该命名空间。项目含有 PVC 卷、`volumeClaimTemplates` 或 `manifests` 时，Helm → Compose 会写入该字段。它不会设置生成的 chart 的命名空间 |

将项目转回 Helm 时，请使用与生成它时相同或更新版本的 teachart。旧版本不认识 `composeOnlyHealthcheck`、`tlsSecrets`、`hook`、`claim` 和顶层 `namespace` 等新字段，会报错退出。
更新 teachart 后，首次查看差异或预览升级时，会显示一次新增的 `claim`、`claimName` 和 `namespace` 字段，卷不会重建。

旧版本生成的项目和手写的项目可能没有 `claim` 和顶层 `namespace`。此时如果 PVC 重名，teachart 按以下规则处理，其中第一条优先于其他规则：

- 如果卷没有 `claim` 和 `claimName`，而它的 PVC 名与另一个卷的 `claimName` 或 `manifests` 中带钩子的 PVC 重名，转换会报错并退出。如果没有 `claim` 的卷未被任何生成的工作负载挂载，而它的 `claimName` 与 StatefulSet 的 PVC 重名，同样会报错。在旧项目中，这些情况说明 PVC 可能来自不同的命名空间。
- 比较服务中记录的 Pod 命名空间。命名空间相同的 PVC 照常共用，不同则转换报错并退出。
- 如果所有 Pod 都在同一个命名空间，且 `manifests` 没有明确写出它，teachart 会将其视为发行版所在的命名空间。因此，只有一个命名空间的旧项目通常仍能转换。如果发行版所在的命名空间中只有保存的资源（例如 `pre-delete` Job），这一判断会出错，请重新转换原 chart。
- 如果卷没有任何命名空间信息，而你为它设置了相同名称的 `claimName`，则视为你已指明这是同一个 PVC。
- 除此之外，如果无法判断是否为同一个 PVC，转换会报错并退出。例如在手写的项目中，卷和保存的 Job 使用相同的 PVC 名，但没有任何地方记录命名空间。

如果因为没有记录命名空间而转换失败，请用当前版本的 teachart 重新转换原 chart，或手动添加报错信息中指出的字段。
`manifests` 中未写命名空间的资源，只有在已知发行版的命名空间时才能与 `claim` 比较，因此可能需要同时设置卷的 `claim` 和顶层 `namespace`。
如果卷没有任何命名空间信息，也可以改为将 `claimName` 设为该 PVC 名。如果两个卷对应同一个 PVC，请为两个卷都设置 `claimName`。
无论使用 `claim` 还是 `claimName`，如果 `manifests` 中有同一个 PVC 且不带钩子，还需将它从 `manifests` 中删除，并在卷上设置它的 `size`、`accessModes` 和 `storageClassName`，因为该 PVC 会由卷生成。如果多个卷对应该 PVC，请为每个卷都设置这些值，因为 teachart 只采用其中一个卷的值。
如果没有 `claim` 和 `claimName` 的卷因名称规范化而改变了 PVC 名（例如 `data.v1` 变为 `data-v1`），而保存的工作负载或 `manifests` 中的 PVC 仍使用原名，teachart 会警告它们可能不再共用数据；带 `--strict` 时转换失败。

为避免重名，teachart 在 `<workload>-<container>` 后追加 `-inherited-env-<hash>`。
哈希取工作负载名、一个 NUL 字节和容器名依次拼接后计算出的 SHA-256 的前 12 个十六进制字符。
teachart 会按需截短前缀，使 Secret 全名不超过 63 个字符，并去掉前缀末尾的连字符。

Helm 渲染该 Pod 继承环境变量所用的 Secret 清单，并将清单列表编码为 JSON。
对于 Deployment 和 StatefulSet，Pod 模板的 `checksum/inherited-env` 注解保存这段 JSON 的 SHA-256 校验和。
在 Helm 升级时修改继承值会改变校验和，触发工作负载更新，使新 Pod 读取新值。

独立 Job 的 Pod 模板不可修改，因此不添加此注解。修改继承值后，请删除并重新创建 Job，使其使用新值运行，
也可以卸载后重新安装 Helm 发行版。
