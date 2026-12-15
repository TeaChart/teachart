# TeaChart

[English](README.md) | 简体中文 | [日本語](README.ja.md)

TeaChart 把应用打包成可在 [Docker Compose](https://github.com/docker/compose) 上复用的 chart。

本项目仍在开发中，未来可能会有不兼容的变更。

## 为什么需要 TeaChart？

Kubernetes 用 YAML 清单描述资源。不同团队可以用同一个 [Helm](https://github.com/helm/helm) chart 生成适合各自环境的清单。
TeaChart 之于 Docker Compose，就像 Helm 之于 Kubernetes。Compose 文件描述一次部署，chart 则把生成这份文件的模板和默认值打包在一起。

- **参数化。** Compose 支持 `${VAR}`、`${VAR:-default}`、`profiles`、`include` 和 `extends`，但缺少通用的模板逻辑。TeaChart 利用 Helm 的条件、循环和可复用的辅助模板，按需决定生成的配置中是否包含某个服务，或生成多份相似的配置。
- **本地配置。** 直接修改复制来的 Compose 文件，日后就很难合并上游的改动。使用 TeaChart 时，作者维护模板，你在重新安装兼容的 chart 时可以用 `-f` 沿用自己的 `values.yaml`。
- **输入校验。** Compose 的环境变量没有内置的应用配置校验规则。chart 在 `values.yaml` 中列出默认值，还可以用 `values.schema.json` 在渲染前检查类型错误。
- **配套文件。** Compose 可以挂载配置文件和脚本。TeaChart 用同一组参数渲染 Compose 文件、应用配置和初始化脚本。
- **分发与安装。** Compose 根据你提供的项目启动服务。使用 TeaChart 时，先用 `teachart repo add` 添加 Git 仓库，用 `teachart lint` 检查 chart，用 `teachart template` 预览，再运行 `teachart install` 启动服务并显示 `NOTES.txt` 中的说明（如有）。用 `teachart uninstall` 即可卸载。
- **复用 Helm chart。** Compose 无法直接读取 Helm chart。用 `teachart convert` 可以生成 Compose 项目，也可以用 `teachart install` 直接运行，无需 Kubernetes 集群。

| Docker Compose | TeaChart |
| --- | --- |
| 变量替换、profiles 和文件复用 | 条件、循环和辅助模板 |
| 本地修改或使用覆盖文件 | 共享模板与用户配置分开维护 |
| 环境变量 | 明确的默认值和可选的 schema 校验 |
| 挂载已有文件 | 一起渲染配置文件和脚本 |
| 启动已有项目 | 获取、检查、预览、安装和卸载 chart |
| 以 Compose 项目作为输入 | 也支持标准 Helm chart |

### 示例：一个 Gitea chart，两种数据库配置

用 Compose 切换数据库时，可以另写一份覆盖文件。用同一个 `gitea` chart 时，只需在两份 `values.yaml` 之间选择。

要使用内置 PostgreSQL 服务，请启用以下设置。

```yaml
postgresql:
  enabled: true
```

要使用外部 PostgreSQL，请在 `gitea.config` 的数据库配置中填写数据库类型、主机地址（如 `db.example.org:5432`）、数据库名和登录凭据。以下设置只负责关闭内置服务。

```yaml
postgresql:
  enabled: false
```

**什么时候不需要 TeaChart？** 如果只在自己的机器上跑一两个服务，也不打算把部署配置分享给别人，直接用 Compose 更简单。

## 安装

从 [GitHub Releases](https://github.com/TeaChart/teachart/releases) 下载 `checksums.txt` 和对应平台的压缩包。
Linux（`linux`）和 macOS（`darwin`）请选择 `teachart_<version>_<os>_<arch>.tar.gz`，Windows 请选择 `teachart_<version>_windows_<arch>.zip`。
文件名中的版本号省略开头的 `v`。三个平台均支持 `amd64` 和 `arm64`。

解压前请校验 SHA-256。在 Linux 上，在下载目录中运行以下命令，确认所下载的压缩包显示 `OK`。

``` bash
sha256sum -c checksums.txt --ignore-missing
```

在 macOS 上运行 `shasum -a 256 ARCHIVE`，在 Windows PowerShell 中运行 `Get-FileHash ARCHIVE -Algorithm SHA256`。将结果与 `checksums.txt` 中对应文件名的校验值进行比对。
解压后，将 `teachart`（Windows 上为 `teachart.exe`）放到 `PATH` 中的某个目录。压缩包中还包含 `LICENSE` 和 `README.md`。

如果要从源码构建，建议用 [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) 打开仓库，在仓库根目录运行以下命令。

``` bash
make build
```

将生成的可执行文件所在的目录加入 `PATH`，运行 `teachart version --short` 确认安装成功。

## 使用方法

### 用户指南

#### 添加和更新 Git 仓库

TeaChart 使用 `go-git` 管理 Git 仓库，仓库保存在可执行文件所在目录下的 `repos` 中。`REPO_NAME` 必须是有效的目录名。使用 `--force`（`-f`）可覆盖已有仓库。

``` bash
teachart repo add REPO_NAME https://github.com/xxx/xxx
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

对于私有仓库，`repo add` 和 `repo update` 支持用 `--username`（`-u`）和 `--password` 进行 HTTPS 认证。使用 SSH 时，用 `--private-key` 指定私钥文件，必要时用 `--password` 传入私钥口令。
`repo update` 拉取指定仓库的 `main` 分支和所有标签。省略仓库名则更新全部仓库。

``` bash
teachart repo add demo https://example.org/team/demo.git --username USER --password TOKEN
teachart repo update demo --username USER --password TOKEN
teachart repo add web git@example.org:team/web.git --private-key ~/.ssh/id_ed25519
teachart repo update web --private-key ~/.ssh/id_ed25519 --password PASSPHRASE
teachart repo update
```

#### 查看和安装 chart

标准 Helm chart 和 TeaChart 自有格式的 chart 均支持 `show`、服务选择、安装记录、`status`、`list`、`logs` 和 `upgrade`。
`show chart` 输出 `Chart.yaml`，`show values` 输出默认的 `values.yaml`。可以编辑副本，用 `--values`（`-f`）传给 `install`，也可以用 `--set` 覆盖个别值。
对于 Git 仓库中的 chart，`show`、`template`、`lint`、`convert`、`install` 和 `upgrade` 都可以用 `--commit` 指定提交，其优先级高于 `--version`（`-v`）。需要认证时请再次传入认证选项。

``` bash
teachart show chart REPO_NAME --version v1.2.3
teachart show values REPO_NAME --commit COMMIT_SHA > values.yaml
teachart install REPO_NAME --commit COMMIT_SHA -f values.yaml
teachart install REPO_NAME --set image=nginx:alpine
```

用 `install REPO_NAME [SERVICE...]` 启动指定的 Compose 服务及其依赖。使用 `--dir` 时，所有位置参数都是服务名。`uninstall [SERVICE...]` 移除指定的服务。省略服务名则安装或卸载整个项目。

``` bash
teachart install REPO_NAME web worker
teachart install --dir ./demo web
teachart uninstall worker
```

#### Compose 选项

`install` 和 `upgrade` 的 `--pull` 可选 `always`、`missing`、`never` 或 `policy`（默认值，遵循各服务的 `pull_policy`）。`--quiet-pull` 隐藏拉取进度。重复使用 `--scale` 可分别指定副本数。`--wait` 等待服务进入运行或健康状态，`--wait-timeout` 以秒为单位设置等待时限。

``` bash
teachart install REPO_NAME --pull missing --quiet-pull --scale web=2 --scale worker=3 --wait --wait-timeout 90
```

`--no-start` 只创建容器，不启动。`--no-recreate` 保留已有容器，不能与 `--force-recreate`（即使没有变化也重建容器）或 `--always-recreate-deps`（重建依赖容器）一起使用。`--renew-anon-volumes`（`-V`）重新创建匿名卷。

``` bash
teachart install REPO_NAME --no-start --no-recreate
teachart install REPO_NAME --force-recreate --always-recreate-deps --renew-anon-volumes
```

在 `install`、`upgrade` 和 `uninstall` 中，`--timeout`（`-t`）以秒为单位设置容器停止超时，`--remove-orphans` 移除 Compose 文件中未定义的服务的容器。
卸载时，`--rmi local` 删除没有自定义标签的镜像（`all` 删除所有服务镜像）。`--volumes`（`-v`）会删除已声明的命名卷和挂载的匿名卷，**包括其中的数据**。`--clean-temp=false` 保留生成的文件。

``` bash
teachart uninstall --timeout 30 --remove-orphans --rmi local --volumes --clean-temp=false
```

#### 管理已安装的项目

请保留临时目录（默认为工作目录下的 `.teachart`），其中存放着生成的 Docker Compose YAML 文件。
`install` 成功后还会将安装记录保存到 `<临时目录>/teachart-release.json`（默认为 `.teachart/teachart-release.json`，权限为 `0600`）。
记录包含 chart、版本或提交以及你传入的 values，不会保存通过认证选项传入的仓库凭据。

`status` 读取安装记录并显示当前 chart 和容器状态。`list`（`ls`）列出本机上的 TeaChart 项目。
`logs` 显示全部或指定服务的日志。用 `--follow`（`-f`）持续查看输出，`--tail`（`-n`）限制每个容器的日志行数，`--since` 和 `--until` 指定时间范围。`--timestamps`（`-t`）显示时间戳，`--no-color` 禁用颜色，`--no-log-prefix` 隐藏容器前缀。

``` bash
teachart status
teachart list
teachart logs web --follow --tail 50 --timestamps
teachart logs --since 1h --until 10m --no-color --no-log-prefix
```

`upgrade` 默认沿用安装记录中的 chart、版本或提交、服务选择和 values。使用 `--reset-values` 可在应用新值前丢弃已保存的 values。升级时 `--remove-orphans` 默认为 `true`。

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

完整卸载时会一并删除安装记录。

``` bash
teachart uninstall
```

使用 `-h` 可以查看这里没有列出的其他选项。

#### 命令一览

运行 `teachart <command> -h` 查看所有选项。

| 命令 | 说明 |
| --- | --- |
| `teachart init` | 初始化一个 TeaChart chart |
| `teachart template REPO_NAME` | 在本地渲染模板 |
| `teachart convert CHART` | 将标准 Helm chart 转换为 Docker Compose 项目 |
| `teachart lint [PATHS]` | 检查 chart |
| `teachart repo` | 添加、移除、列出或更新 chart 仓库 |
| `teachart repo add NAME URL` | 添加 chart 仓库 |
| `teachart repo list` | 列出所有 chart 仓库 |
| `teachart repo remove NAME` | 移除 chart 仓库 |
| `teachart repo update [NAME...]` | 拉取指定或全部仓库的 main 分支和所有标签 |
| `teachart show` | 查看 chart 默认值和元数据 |
| `teachart show chart REPO_NAME` | 输出 Chart.yaml |
| `teachart show values REPO_NAME` | 输出默认的 values.yaml |
| `teachart install REPO_NAME [SERVICE...]` | 安装 chart 或指定服务 |
| `teachart status` | 显示当前项目的 chart、版本和各服务的状态 |
| `teachart list` (`ls`) | 列出本机上由 TeaChart 部署的项目 |
| `teachart logs [SERVICE...]` | 查看全部或指定服务的 Compose 日志 |
| `teachart upgrade [SERVICE...]` | 使用新版本或新的 values 重新渲染并部署 |
| `teachart uninstall [SERVICE...]` (`del`, `delete`, `un`) | 卸载整个项目或指定服务 |
| `teachart version` | 显示版本信息 |
| `teachart help [command]` | 查看指定命令的帮助 |
| `teachart completion` | 为指定的 shell 生成自动补全脚本 |
| `teachart completion bash` | 为 bash 生成自动补全脚本 |
| `teachart completion fish` | 为 fish 生成自动补全脚本 |
| `teachart completion powershell` | 为 PowerShell 生成自动补全脚本 |
| `teachart completion zsh` | 为 zsh 生成自动补全脚本 |

| 全局选项 | 说明 |
| --- | --- |
| `-q, --quiet` | 将日志级别设为 warn。 |
| `--debug` | 将日志级别设为 debug，同时禁用 --quiet/-q。 |
| `--log-level string` | 设置日志级别，默认为 "info"。指定 --debug 或 --quiet/-q 时忽略此选项。 |
| `--project-directory string` | Docker Compose 项目目录。 |
| `-p, --project-name string` | Docker Compose 项目名称，同时也是 Helm 发布名称。 |
| `--temp-dir-name string` | 项目内用于存放生成的 Compose 文件的目录名，默认为 `.teachart`。 |
| `-h, --help` | 显示 teachart 的帮助信息。 |

### 使用标准 Helm chart

除了 TeaChart 自己的 chart，`teachart` 也能使用标准 Helm chart。
它先用 Helm 引擎渲染 chart，结果与 `helm template` 相同，
然后将 Kubernetes 资源转换为 Docker Compose 项目。
只需 Docker，无需安装 `helm` 可执行文件或搭建 Kubernetes 集群。

#### Chart 类型

如果 `Chart.yaml` 包含 `apiVersion` 字段，就会被识别为标准 Helm chart。
否则会被识别为 TeaChart chart，用法见上文。
`install`、`template`、`convert` 和 `lint` 支持用 `--chart-type auto|helm|teachart` 指定类型，默认为 `auto`。`show chart` 和 `show values` 从 `show` 继承此选项。
强制指定了错误的类型时，命令会失败并提示 chart 类型可能有误。

#### Chart 来源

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
```

- 如果参数指向本地已有的路径，TeaChart 始终优先使用该路径。
  要使用同名 Git 仓库，请直接写仓库名，省略 `./`，
  并确保当前目录下没有同名目录。
- `--repo` 和 `oci://` 地址不能同时使用。
- Helm 仓库和 OCI 注册表都可使用 `--username` 和 `--password`。
  对于 OCI，也会使用 `helm registry login` 或 `docker login` 保存的凭据。
- 子 chart 依赖从 `charts/` 目录加载。
  TeaChart 会自动获取已在 `Chart.yaml` 声明但尚未下载的依赖，
  行为与 `helm dependency build` 相同。`condition` 和 `tags` 的行为与 Helm 相同。

#### 命令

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
- `-p/--project-name` 同时指定 Helm 发布名称和 Compose 项目名称。
  `--namespace`（默认为 `default`）和 `--kube-version` 分别设置 `.Release.Namespace` 和 `.Capabilities.KubeVersion`。
- 使用 `--strict` 时，只要有资源或字段被跳过，命令就会以非零状态码退出，不会写入文件或启动服务。
- `--set`、`--set-string`、`--set-file`、`--set-json`、`--set-literal` 和 `-f` 用法不变，
  配置值会按 `values.schema.json` 校验。
- `install` 将结果写入 `.teachart` 并运行 `docker compose up`。
  安装完成后会显示 `NOTES.txt`。`uninstall` 的用法与 TeaChart chart 相同。
- 写入或启动前，TeaChart 会用 Compose 加载器校验转换后的项目。

#### 端口发布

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

#### 映射关系

| Kubernetes 资源或字段 | Compose 转换结果 |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | 每个容器对应一个服务。单容器时服务名为 `<workload>`，多容器时为 `<workload>-<container>`。`replicas` 转为 `deploy.replicas`（多副本 StatefulSet 只启动 1 个副本并显示警告） |
| DaemonSet | 只有 1 个副本的服务，并显示警告 |
| Job, `pre-install` / `post-install` 钩子 Job | 设置了 `restart: "no"` 的服务。其他服务通过 `depends_on` 依赖 `pre-install` Job，条件为 `service_completed_successfully` |
| CronJob | 跳过并显示警告 |
| initContainers | 独立服务 `<workload>-init-<container>`。主容器依赖此服务，条件为 `service_completed_successfully` |
| image、command/args、env（包括 ConfigMap/Secret 的 `valueFrom` 和 `envFrom`）、workingDir、securityContext runAsUser/runAsGroup、privileged、capabilities | 对应的 Compose 字段。env 引用的值在转换时解析并以明文写入 |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe (exec) | `healthcheck`。由于镜像中可能没有 curl 或 nc，`httpGet` 和 `tcpSocket` 探针会被跳过并显示警告 |
| Service | 为选中的工作负载添加网络别名，见“端口发布” |
| Service 端口 | 按“端口发布”一节的规则发布 |
| 作为卷挂载的 ConfigMap | Compose `configs`。每个键写入 `files/` 下的一个文件，挂载到原路径（指定 `subPath` 时只挂载对应的键） |
| 作为卷挂载的 Secret | Compose `secrets`。解码后以 0600 权限写入 `files/`，挂载到原路径 |
| PersistentVolumeClaim, StatefulSet volumeClaimTemplates | 命名卷 `<pvc name>` |
| emptyDir | 匿名卷（`medium: Memory` 时为 tmpfs） |
| hostPath | 绑定挂载相同路径 |
| 所有工作负载 | 加入同一个默认网络 |
| Ingress、HPA、PDB、NetworkPolicy、ServiceAccount、Role/RoleBinding、CRD 及其他未知类型 | 跳过。每种类型显示一条警告，说明跳过的资源数量 |

#### 限制

- Helm 测试钩子（`templates/tests/`）和所有带 `helm.sh/hook` 注解的资源都会被跳过并显示警告，
  `pre-install` 和 `post-install` Job 除外。
- CronJob 和选择器没有匹配到任何工作负载的 Service 会被跳过。
- 只转换 `exec` 存活探针，不转换 `httpGet` 和 `tcpSocket` 探针。
- StatefulSet 和 DaemonSet 始终只运行一个副本。
- 如果两个不同类型的工作负载同名，第二个会加上类型后缀（例如 `-statefulset`）并显示警告。
- `lookup` 与 `helm template` 一样返回空结果。
- 在 Windows 上，`hostPath` 按原样写入，能否使用取决于 Docker Desktop。
  Windows 上不强制执行 Secret 文件的 0600 权限。

### Chart 开发指南

#### 创建 chart

在项目目录中运行 `teachart init -n NAME`（也可用 `--name NAME`）。名称长度为 1 到 250 个字符，可用 ASCII 字母、数字、点、下划线和连字符。
如果要生成的文件已存在，TeaChart 会显示警告并覆盖文件。

``` bash
teachart init -n demo
```

| 路径 | 用途 |
| --- | --- |
| `demo/Chart.yaml` | Chart 元数据。`init` 会设置名称和说明，并将 `version` 和 `appVersion` 都初始化为 `0.0.1`。省略 `apiVersion` 即可自动识别为 TeaChart chart。 |
| `demo/values.yaml` | 模板的默认值。`image` 默认为 `nginx:alpine`。 |
| `demo/templates/NOTES.txt` | 给用户的使用说明。安装成功后，TeaChart 会显示渲染后的内容。 |
| `demo/templates/compose.yaml` | Compose 模板，使用 `.Values.image` 指定 `web` 服务的镜像。 |

#### TeaChart 依赖

在 `Chart.yaml` 中声明其他 TeaChart chart。TeaChart 优先使用 `charts/` 中的副本，缺少的依赖只在内存中补齐。

```yaml
dependencies:
  - name: cache
    repository: file://../cache
    condition: cache.enabled
  - name: worker
    repository: git+https://example.org/team/worker.git
    version: v1
```

`file://` 路径相对于声明依赖的 chart 目录。Helm 仓库（`http://`、`https://`）和 `oci://` 使用语义化版本约束。
使用 `git+https://`、`git+ssh://` 或 `git+file://` 时，需将 chart 放在仓库根目录。`version` 精确匹配标签名，省略或填写 `latest` 则使用最新标签。Git 依赖忽略 `Chart.lock`。

在本例中，将 `cache.enabled` 设为 `false` 即可在渲染父 chart 时排除缓存服务。

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

将 TeaChart 依赖发布到 Helm 仓库时，请用 `tar` 打包，确保 `Chart.yaml` 中不含 `apiVersion`。`helm package` 会补写 `apiVersion: v1`，导致 TeaChart 将该包识别为标准 Helm chart 并拒绝加载。

``` bash
tar -czf cache-0.1.0.tgz cache
helm repo index .
```

#### 配置值和模板

例如，要用 BusyBox 提供一个网页，请将 `demo/values.yaml` 中已有的 `image` 设置改为以下内容。

``` yaml
image: busybox:1.37
```

用户可以用 `-f` 或 `--set` 覆盖默认值。要在渲染前校验合并后的值，请在 `demo/values.schema.json` 中编写 JSON Schema。
例如，下面的规则要求 `image` 是字符串，因此传入 `--set image=123` 会导致校验失败。

``` json
{"type": "object", "properties": {"image": {"type": "string"}}}
```

TeaChart 使用 Helm 模板引擎。请用 `.TeaChart` 代替 `.Chart`。

| 字段 | 值 |
| --- | --- |
| `.TeaChart.Name`, `.TeaChart.Version`, `.TeaChart.AppVersion`, `.TeaChart.Description` | 来自 `Chart.yaml` 的字段，通过 Helm 的 `chart.Metadata` 提供。 |
| `.TeaChart.ProjectName` | Compose 项目名称，默认取项目目录路径的最后一段。 |
| `.TeaChart.ProjectDir` | 项目目录，默认为当前工作目录。 |
| `.TeaChart.TempDir` | 项目目录与 `--temp-dir-name`（默认为 `.teachart`）拼接后的路径。`lint` 使用系统临时目录。 |
| `.TeaChart.IsRoot` | 对于根 chart，值为 `true`。 |

用 `.Values` 读取合并后的值，用 `.Files` 访问 chart 附带的其他文件，用 `.Template` 获取当前模板的名称和基础路径。
渲染器还定义了 `.Release`、`.Capabilities` 和 `.Subcharts`。TeaChart 没有为 `.Release` 和 `.Capabilities` 赋值，对子 chart 的支持也不完整。

在项目目录中创建存放启动脚本的目录。

``` bash
mkdir -p demo/templates/scripts
```

将启动脚本保存为 `demo/templates/scripts/start.sh`。

``` sh
#!/bin/sh
set -eu
mkdir -p /www
echo 'Hello from {{ .TeaChart.Name }}' > /www/index.html
exec httpd -f -p 8080 -h /www
```

按以下示例修改生成的 `demo/templates/compose.yaml`，挂载并运行脚本，同时映射端口 8080。
用 `printf` 将 `.TeaChart.TempDir` 拼入完整的卷挂载配置。
将结果传给 `quote`，这样 YAML 解析后就能保留路径中的反斜杠、双引号和单引号。

``` yaml
services:
  web:
    image: {{ .Values.image | quote }}
    volumes:
      - {{ printf "%s/scripts/start.sh:/start.sh:ro" .TeaChart.TempDir | quote }}
    command: ["/start.sh"]
    ports:
      - "127.0.0.1:8080:8080"
```

TeaChart 将每个非空的渲染结果保存到项目目录下的 `.teachart/` 中，保留相对于 `templates/` 的路径。
例如，`templates/scripts/start.sh` 会生成 `.teachart/scripts/start.sh`。

- 所有渲染后非空的 `.yaml` 和 `.yml` 文件都会作为配置文件传给 Docker Compose。
- 创建 `.sh` 文件时权限为 `0755`，其他文件为 `0644`。
- 将共用模板定义放在文件名以 `_` 开头的文件中，例如 `_helpers.tpl`。这些局部模板不会单独生成文件。
- 要将文件保存到项目下的其他子目录，请指定单个目录名，例如 `--temp-dir-name .gen`。卸载时使用相同的目录名。

#### 在本地试用 chart

在 `demo/` 的父目录中运行以下命令。`teachart template` 会显示渲染后的文件，加上 `--save` 即可写入磁盘。
`teachart lint` 会以严格模式渲染并检查 Compose 配置。

``` bash
teachart template --dir ./demo
teachart lint ./demo
```

用 `--dir` 可以直接安装本地 chart，无需先运行 `teachart repo add`。
打开 <http://127.0.0.1:8080/> 即可看到 `Hello from demo`，然后在同一项目目录中运行 `teachart uninstall` 卸载。

``` bash
teachart install --dir ./demo
```

### TeaChart 开发指南

#### 搭建开发环境

建议在 [Dev Container](.devcontainer/devcontainer.json) 中打开本仓库。
容器提供 Go 1.27 和 Docker-in-Docker，创建后会执行 `make deps`。
涉及安装 chart 的测试需要 Docker 守护进程处于运行状态。
手动搭建环境时，请安装 Go 1.27 的最新补丁版本、Docker、GNU make 和 Git。
[go.mod](go.mod) 要求的最低版本是 Go 1.27.0，但如果所用版本的标准库存在已知漏洞，`make checks` 运行的 `govulncheck` 可能会失败。
使用提供 `date`、`grep` 和 `cut` 的 shell，在仓库根目录中运行 `make deps`。

#### 构建和测试

| 命令 | 作用 |
| --- | --- |
| `make deps` | 下载 Go 模块并安装开发工具。 |
| `make build` | 在仓库根目录构建 `teachart` 可执行文件。运行 `./teachart version` 验证。 |
| `make test` | 运行 Go 测试。用 `TEST_TAGS` 指定构建标签，`GOTESTFLAGS` 传递额外的 `go test` 选项，例如 `make test TEST_TAGS=integration GOTESTFLAGS='-v -count=1'`。 |
| `make lint` | 运行 `golangci-lint`。 |
| `make lint-fix` | 运行 `golangci-lint` 并自动修复可以修复的问题。 |
| `make checks` | 运行 `make tidy`，检查 `go.mod` 和 `go.sum` 是否有变动，然后运行 `misspell` 和 `govulncheck`。 |
| `make tidy` | 使用 `go.mod` 中指定的兼容版本运行 `go mod tidy`。 |

#### CI

每次提交拉取请求或向 `main` 推送时，[build-tests.yml](.github/workflows/build-tests.yml) 都会在 Ubuntu 上执行以下命令。提交拉取请求前，请在本地依次运行这些命令。

``` bash
make deps
make checks
make lint
make build
make test
```

推送匹配 `v*.*.*` 的标签时，[release.yml](.github/workflows/release.yml) 依次运行 `make deps`、`make checks`、`make lint` 和 `make test`。全部通过后，GoReleaser 才会构建并发布六个平台压缩包和 `checksums.txt`。

#### 发布

为要发布的提交打上 `vX.Y.Z` 标签并推送。标签中含有 `-`（例如 `v0.1.0-rc.1`）时会发布为预发布版本。GitHub 自动生成发布说明。

``` bash
git tag v0.1.0-rc.1
git push origin v0.1.0-rc.1
```

重复发布同一标签会失败。如需重新发布，请先删除 GitHub Release 和标签，再重新创建并推送标签。

`teachart version` 首行显示 `teachart version <tag>`（保留开头的 `v`），随后逐行显示提交、构建日期、提交日期、Go 版本和平台。
`--format` 支持 `text`（默认）、`json` 和 `yaml`。即使指定了格式，`--short` 也只输出版本号。
`make build` 使用 `git describe --tags --always --dirty`。没有可达的标签时显示提交的短哈希，本地有改动时附加 `-dirty`。
直接运行 `go build`，不传入 Makefile 中的链接器参数时，`teachart version` 显示 `(devel)`。

``` bash
teachart version
teachart version --short
teachart version --format json
teachart version --format yaml
```

#### 代码结构

| 目录 | 内容 |
| --- | --- |
| `cmd/teachart` | 命令行命令和选项 |
| `pkg/app` | 默认值和 chart 初始文件 |
| `pkg/compose` | Docker Compose 客户端 |
| `pkg/convert` | 将 Kubernetes 资源转换为 Compose 项目 |
| `pkg/engine` | TeaChart 依赖管理、模板渲染和文件输出 |
| `pkg/helmchart` | 检测 chart 类型，定位、加载和渲染标准 Helm chart |
| `pkg/options` | 全局选项和 chart 选项 |
| `pkg/release` | 已部署 chart 的安装记录 |
| `pkg/repo` | 用 `go-git` 管理 Git 仓库 |
| `pkg/values` | 供模板使用的 TeaChart 元数据 |
| `tests/data` | 测试数据 |

## 许可证

TeaChart 采用 MIT 许可证，并附加了排除 Forgejo 相关方的条款。
完整条款见 [LICENSE](LICENSE)。
