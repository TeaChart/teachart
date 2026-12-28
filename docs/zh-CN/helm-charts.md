# 使用标准 Helm chart

[English](../helm-charts.md) | 简体中文 | [日本語](../ja/helm-charts.md)

[返回首页](../../README.zh-CN.md)

除了 TeaChart 自己的 chart，`teachart` 也能使用标准 Helm chart。
它先用 Helm 引擎渲染 chart，结果与 `helm template` 相同，
然后将 Kubernetes 资源转换为 Docker Compose 项目。
只需 Docker，无需安装 `helm` 可执行文件或搭建 Kubernetes 集群。

## Chart 类型

如果 `Chart.yaml` 包含 `apiVersion` 字段，就会被识别为标准 Helm chart。
否则会被识别为 TeaChart chart，用法见[安装和管理 chart](usage.md)。
`install`、`template`、`convert` 和 `lint` 支持用 `--chart-type auto|helm|teachart` 指定类型，默认为 `auto`。`show chart` 和 `show values` 从 `show` 继承此选项。
强制指定了错误的类型时，`install`、`template`、`convert` 和 `lint` 会失败并提示 chart 类型可能有误。`show chart` 和 `show values` 则无论指定哪种有效类型，都会输出文件内容。

## Chart 来源

``` bash
# local directory or .tgz file
teachart convert ./mychart
teachart convert ./mychart-0.1.0.tgz
# Helm repository, --version is a version constraint (latest by default)
teachart convert --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0
# OCI registry
teachart convert oci://ghcr.io/stefanprodan/charts/podinfo --version 6.5.0
# git repository added by `teachart repo add` (existing behaviour)
teachart install REPO_NAME
# chart in a subdirectory of that repository
teachart install REPO_NAME//charts/web
```

- 在命令中指定 chart 时（`install`、`template`、`convert`、`show`），
  如果参数指向本地已有的路径，TeaChart 始终优先使用该路径。
  要使用同名 Git 仓库，请直接写仓库名，省略 `./`，
  并确保当前目录下没有同名目录。
  同样，如果本地有 `demo/charts/web` 目录，`demo//charts/web` 指的就是它。
- `upgrade`、`diff` 和 `status --check-updates` 使用安装时记录的来源，
  不受同名文件或目录（例如 chart 创建的数据目录）影响。
- `--repo` 和 `oci://` 地址不能同时使用。
- Helm 仓库和 OCI 注册表都可使用 `--username` 和 `--password`。
  对于 OCI，也会使用 `helm registry login` 或 `docker login` 保存的凭据。
  带有账号密码的 `oci://` 地址会被拒绝。
- 子 chart 依赖从 `charts/` 目录加载。
  TeaChart 会自动获取已在 `Chart.yaml` 声明但尚未下载的依赖，
  行为与 `helm dependency build` 相同。`condition` 和 `tags` 的行为与 Helm 相同。

## 命令

``` bash
# write compose.yaml and files/ to ./demo-compose (or the directory given by -o)
teachart convert ./mychart -p demo
teachart convert ./mychart -p demo -o ./out --force
# print the compose YAML, or the rendered Kubernetes manifests
teachart template ./mychart -p demo
teachart template ./mychart -p demo --show-manifests
# run and remove the chart as a compose project
teachart install ./mychart -p demo --publish-all
teachart uninstall -p demo
# convert without starting containers, and report everything that is skipped
teachart lint ./mychart -p demo
```

- `convert` 会写出 `compose.yaml`，并将其引用的配置和密钥文件写到与 `compose.yaml` 同级的 `files/` 目录中。
  你可以把整个目录复制到任意位置，运行 `docker compose up` 启动项目。
  默认输出目录为 `./<release>-compose`。
  如果目录已存在且非空，命令会失败，除非指定 `--force`。
  警告写入标准错误，标准输出的最后一行是输出目录。
  如果 chart 含有只在升级时运行的 Job，还会显示运行它们的命令，见[钩子 Job](#钩子-job)。
- `-p/--project-name` 同时指定 Helm 发布名称和 Compose 项目名称。
  `--namespace`（默认为 `default`）和 `--kube-version` 分别设置 `.Release.Namespace` 和 `.Capabilities.KubeVersion`。
- 使用 `--strict` 时，只要有资源或字段被跳过，命令就会以非零状态码退出，不会写入文件或启动服务。
- `--set`、`--set-string`、`--set-file`、`--set-json`、`--set-literal` 和 `-f` 用法不变，
  配置值会按 `values.schema.json` 校验。
- `install` 将结果写入 `.teachart` 并运行 `docker compose up`。
  安装完成后会显示 `NOTES.txt`。`uninstall` 的用法与 TeaChart chart 相同。
- 写入或启动前，TeaChart 会用 Compose 加载器校验转换后的项目。

## 钩子 Job

teachart 会运行带有以下 `helm.sh/hook` 值的 Job。安装 Job 指带有 `pre-install` 或 `post-install` 的 Job，升级 Job 指带有 `pre-upgrade` 或 `post-upgrade` 的 Job。

| 钩子 | 在哪个命令中运行 | 运行时机 |
|---|---|---|
| `pre-install` | `install` | 其他服务启动之前。有多个这类 Job 时，先后顺序不固定 |
| `post-install` | `install` | 与其他服务一起启动 |
| `pre-upgrade` | `upgrade` | 新版本启动之前，此时旧容器继续运行 |
| `post-upgrade` | `upgrade` | 新版本启动之后 |

同时带有两种安装钩子的 Job，每次安装只运行一次，在其他服务启动之前运行。同时带有两种升级钩子的 Job，在新版本启动前后各运行一次。不带钩子的 Job 在每次 `install`、`upgrade` 和 `rollback` 时随其他服务启动。

**自 `v0.1.0` 以来的变化：**

- 升级 Job 以前会被跳过，现在会在 `teachart upgrade` 时运行。
- 只带安装钩子的 Job 不再随升级和回滚重新运行。

`teachart upgrade` 按以下顺序执行，只修改 values 时也一样：

1. 写入新文件，然后逐个运行 `pre-upgrade` Job，按 `helm.sh/hook-weight` 从小到大排列，权重相同时按名称排列。没有权重或权重无效时按 0 处理。
2. 全部成功后，启动其他服务。使用 `--wait` 时，等待这些服务就绪。
3. 以同样的方式运行 `post-upgrade` Job。全部成功后，才将本次升级记录为成功。

任何一个 Job 失败，升级都会立即停止，并以非零状态码退出。错误信息包含 Job 名称和钩子，如果 Job 已退出，还包含退出码。只要有升级 Job 启动过，升级失败时的错误信息还会说明升级 Job 所做的修改不会撤销。

- `pre-upgrade` Job 失败后，旧容器继续运行，但挂载的配置目录已经是新内容。
- `post-upgrade` Job 失败后，除非回滚，否则新版本继续运行。
- 要回到之前的版本，见[历史版本与回滚](upgrade-rollback.md#历史版本与回滚)。要重试，请再次运行 `upgrade`。它会从第一个 Job 重新开始，因此**迁移必须可以安全地重复执行**。

选项和细节：

- 如果在 `upgrade` 时或之前 `install` 时选择了部分服务，所有 `pre-upgrade` Job 都会运行，但 `post-upgrade` Job 只运行选中的，其余的会在提示中列出。如果只选择了钩子 Job，则不启动其他服务。`install` 不接受只带升级钩子的 Job 的名称，会报错。
- `upgrade --no-start` 不运行升级 Job，并显示提示。
- `--wait-timeout` 分别限制每个升级 Job 的运行时间，不加 `--wait` 时也有效，拉取镜像和创建容器的时间不计入。未设置时不限时。超时或按下 Ctrl+C 时，当前 Job 会停止，升级失败。
- 无论 `backoffLimit` 是多少，每个 Job 都只尝试一次。升级 Job 不等待项目中的其他服务。
- 如果升级 Job 还带有安装钩子，它的初始化容器会一直重试，直到成功，除非 `restartPolicy` 为 `Never`。对于这类 Job，建议设置 `--wait-timeout`。
- 升级 Job 使用现有网络。网络配置的变化在新版本启动时生效。如果需要重建的网络仍被钩子 Job 的 sidecar 使用，teachart 会停止该 sidecar 并显示警告，直到其 Job 再次运行时才会重新启动。升级 Job 失败、超时或被中断时，它的 sidecar 也会停止。
- 升级 Job 的容器会保留到下次运行或卸载，因此可用 `teachart logs <service>` 查看输出。`helm.sh/hook-delete-policy` 在 Compose 中不起作用。
- 有多个同名的 ConfigMap、Secret 或 PVC 时，钩子 Job 优先使用与自己钩子相同的一份，其次是不带钩子的一份，最后是带其他安装或升级钩子的一份。
- 模板始终按安装渲染，因此 chart 中只在 `.Release.IsUpgrade` 为 true 时才渲染的 Job 不会运行。

对于用 `teachart convert` 导出的项目，只带升级钩子的 Job 需要自行运行。请按顺序执行显示的命令，任何一条失败就停止，例如：

``` bash
docker compose run --rm pre-migrate
docker compose up -d
docker compose run --rm post-migrate
```

如果 Job 有多个主容器，显示的命令是 `docker compose up --abort-on-container-failure` 加上这些容器的所有服务。
同时带有安装钩子的 Job 不需要单独运行，因为 `docker compose up` 会启动它们。每次执行该命令，都会重新运行所有带安装钩子的 Job。
与 CronJob 一样，`compose.yaml` 中包含只带升级钩子的 Job 所用的 Secret，以及下文所述为转回 Helm 而保存的安装 Job 所用的 Secret，此外还包含所有带钩子的 Secret，请将其视为敏感文件。

转换回 Helm 时，只带升级钩子的 Job 会还原为原有的钩子 Job。只要 chart 中有一个安装 Job 指定了 `default` 以外的 ServiceAccount，该 chart 的所有安装 Job 也会一并还原，包括账号、钩子、权重、删除策略，以及它们使用的普通 ConfigMap、Secret 和 PVC。

- 在 Compose 项目中对这些 Job 的服务所做的修改不会体现在结果中。
- `helm uninstall` 不会删除钩子资源，因此还原的 Job 和带钩子的 ServiceAccount 在卸载后可能仍然存在，与原 chart 相同。

遇到以下任一情况，所有安装 Job 都不会还原，而是转为 initContainer 或不带钩子的 Job，见[“将 Compose 转换为 Helm chart”中的映射](compose-to-helm.md#映射)：

- `pre-install` Job 需要的 ServiceAccount、ConfigMap、Secret 或 PVC 在 chart 中存在，但都不带 `pre-install` 钩子。可选引用不计入。
- `pre-install` Job 与应用共用一个 chart 中没有的 PVC。转换后的 chart 会将该 PVC 作为普通资源创建，对该 Job 来说太晚。
- 有安装 Job 不在发行版所在的命名空间。
- 还原会使 chart 中出现来自不同命名空间的两个同名资源（例如 PVC 或 ConfigMap），导致转换报错。如果不还原时 PVC 仍然重名，转换会报错并退出，见[Compose → Helm](unsupported.md#compose--helm)。
- Compose 项目是手写的，或由旧版 teachart 生成。

这样转换的 Job 可能失去自己的 ServiceAccount，或在账号不可用时启动。teachart 会对这两种情况显示警告，`--strict` 会失败，见不支持的特性中的[Compose → Helm](unsupported.md#compose--helm)。
