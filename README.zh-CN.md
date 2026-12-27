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

两份文件都必须设置 `gitea.admin.password`。使用内置 PostgreSQL 服务时，还要设置 `postgresql.auth.password`。请把占位符换成自己的密码，建议只用字母和数字。

```yaml
gitea:
  admin:
    password: YOUR_ADMIN_PASSWORD
postgresql:
  enabled: true
  auth:
    password: YOUR_DATABASE_PASSWORD
```

要使用外部 PostgreSQL，请在 `gitea.config` 的数据库配置中填写数据库类型、主机地址（如 `db.example.org:5432`）、数据库名和登录凭据。以下设置只负责指定管理员密码和关闭内置服务。

```yaml
gitea:
  admin:
    password: YOUR_ADMIN_PASSWORD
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

TeaChart 使用 `go-git` 管理 Git 仓库。`REPO_NAME` 必须是有效的目录名。使用 `--force`（`-f`）可覆盖[新位置](#仓库的存放位置)中的已有仓库。

``` bash
teachart repo add REPO_NAME https://github.com/xxx/xxx
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

对于私有仓库，`repo add` 和 `repo update` 支持用 `--username`（`-u`）和 `--password` 进行 HTTPS 认证。使用 SSH 时，用 `--private-key` 指定私钥文件，必要时用 `--password` 传入私钥口令。
`repo update` 拉取指定仓库的默认分支和所有标签。省略仓库名则更新全部仓库。

``` bash
teachart repo add demo https://example.org/team/demo.git --username USER --password TOKEN
teachart repo update demo --username USER --password TOKEN
teachart repo add web git@example.org:team/web.git --private-key ~/.ssh/id_ed25519
teachart repo update web --private-key ~/.ssh/id_ed25519 --password PASSPHRASE
teachart repo update
```

未指定 `--version` 或 `--commit`，或指定 `--version latest` 时，TeaChart 按以下顺序选择标签：

1. 版本号最高的正式版。
2. 没有正式版时，选版本号最高的预发布版，例如选 `v1.0.0-rc.2` 而不是 `v1.0.0-rc.1`。
3. 没有合规版本号时，选提交时间最晚的标签。

`v` 前缀可有可无，`v2` 和 `1.4` 都算版本号。没有 `v` 前缀时，至少要写出“主版本.次版本”，因此 `20240105` 不算。带其他前缀的标签也不算，例如 `release-1.2.3`。
子目录中的 chart 另有[标签规则](#一个-git-仓库放多个-chart)。
已有正式版时，如需安装预发布版，请指定其标签，例如 `--version v2.1.0-rc.1`。

没有标签时，使用远端声明的默认分支。如果远端没有声明可用的默认分支，则在 `main` 存在时使用 `main`。
远端更换默认分支后，`repo update` 也会随之切换。旧版 TeaChart 添加的仓库在下次执行 `repo update` 之前，以 `main` 作为默认分支。

`repo update` 会保留远端已删除的本地标签。如果作者撤回了最高版本，它仍会被选中，直到出现更高的版本，或用 `teachart repo add REPO_NAME URL -f` 重新添加仓库。

TeaChart `v0.1.0` 选择提交时间最晚的标签，因此从 `v0.1.0` 升级 TeaChart 后，默认选中的版本可能变化。安装时未指定版本的项目，下次执行 `teachart upgrade` 时也会受影响：可能换到更高的版本，也可能从预发布版回到正式版。可以用 `teachart diff` [预览变化](#预览升级)，或用 `--version` 固定版本：

``` bash
teachart diff
teachart upgrade --version v1.2.3
```

#### 一个 Git 仓库放多个 chart

chart 可以放在仓库根目录，也可以放在子目录。使用子目录中的 chart 时，写成“仓库名 + `//` + 路径”。`install`、`template`、`convert` 和 `show` 都支持这种写法，TeaChart chart 和标准 Helm chart 均可使用。

``` bash
teachart repo add demo https://example.org/team/charts.git
teachart show chart demo//charts/web
teachart install demo//charts/web --version 1.2.0
```

如果仓库根目录没有 `Chart.yaml`，`repo add` 和 `repo update` 会列出默认分支中的 chart，并给出可以直接使用的写法，例如 `demo//charts/web`。此时 `repo update` 不显示 `latest tag`，因为一个标签代表不了所有 chart。只写仓库名（如 `teachart install demo`）会报错，并列出这些写法。

每个 chart 可以有自己的版本标签，格式为 `<目录名>-<版本>`。目录名是路径的最后一段，例如 `charts/web` 对应 `web-1.2.0` 或 `web-v1.2.0`。版本必须是完整的 `x.y.z`。未指定版本时，TeaChart 按以下顺序选择：

1. chart 有自己的标签时，只从中选择：先选最高的正式版，没有正式版则选最高的预发布版。
2. 没有自己的标签时，按同样的顺序从整个仓库共用的版本标签中选择，例如 `v1.2.0`。
3. 都没有时，使用默认分支的最新提交。

其他 chart 的标签会被忽略。`--version 1.2.0` 先找 `web-1.2.0`，再找 `1.2.0`。也可以写完整的标签名，或用 `--commit` 指定提交。如果选中的版本里没有该目录，命令会报错。

- 标签属于哪个 chart 由目录名决定，与 `Chart.yaml` 中的名字无关。
- 各个 chart 目录的最后一段不要重名。`stable/web` 和 `beta/web` 会共用 `web-` 标签，无法区分版本。
- 本地已有的路径优先。如果当前目录下有 `demo/charts/web`，`demo//charts/web` 指的就是这个本地目录。已安装的项目不受影响，`upgrade` 和 `diff` 使用记录的来源。

子目录中的 chart 也可以作为[依赖](#teachart-依赖)使用。

#### 仓库的存放位置

仓库和 [Git 依赖](#teachart-依赖)的缓存都保存在当前用户的目录中，没有用于更改位置的选项。

| 系统 | 仓库 | Git 依赖缓存 |
| --- | --- | --- |
| Linux | `$XDG_DATA_HOME/teachart/repos`，默认为 `~/.local/share/teachart/repos` | `$XDG_CACHE_HOME/teachart/deps`，默认为 `~/.cache/teachart/deps` |
| macOS | `~/Library/Application Support/teachart/repos` | `~/Library/Caches/teachart/deps` |
| Windows | `%LOCALAPPDATA%\teachart\repos` | `%LOCALAPPDATA%\teachart\deps` |

在 Linux 上，如果这些 XDG 变量的值是相对路径，则会被忽略。用 `sudo` 添加的仓库属于 root，普通用户看不到。

旧版本将仓库保存在可执行文件所在目录下的 `repos` 中。这些仓库可在原位置继续使用，不会被移动。同名仓库按以下规则处理。

- 如果旧位置已有同名仓库，不加 `--force` 时 `repo add` 会失败。加上 `--force` 则将仓库添加到新位置并保留旧仓库，之后 TeaChart 使用新仓库。
- 如果新旧位置都有同名仓库，`repo list` 和 `repo update` 只列出和更新新仓库，并在标准错误中显示警告，给出未使用的旧仓库的路径。
- `repo remove` 移除当前使用的仓库。新仓库移除后，旧仓库会重新生效，`repo remove` 会显示提示。

如果对旧位置没有写权限，请运行 `teachart repo add NAME URL --force`，将仓库添加到自己的目录。

#### 查看和安装 chart

标准 Helm chart 和 TeaChart 自有格式的 chart 均支持 `show`、服务选择、安装记录、`status`、`list`、`logs`、`diff`、`upgrade`、`history` 和 `rollback`。
`show chart` 输出 `Chart.yaml`，`show values` 输出默认的 `values.yaml`。可以编辑副本，用 `--values`（`-f`）传给 `install`，也可以用 `--set` 覆盖个别值。
`show versions` 列出可以传给 `--version` 的版本，详见[检查新版本](#检查新版本)。
对于 Git 仓库中的 chart，`show chart`、`show values`、`template`、`lint`、`convert`、`install`、`diff` 和 `upgrade` 都可以用 `--commit` 指定提交，其优先级高于 `--version`（`-v`）。需要认证时请再次传入认证选项。

``` bash
teachart show versions REPO_NAME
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

`install`、`upgrade` 和 `rollback` 的 `--pull` 可选 `always`、`missing`、`never` 或 `policy`（默认值，遵循各服务的 `pull_policy`）。`--quiet-pull` 隐藏拉取进度。重复使用 `--scale` 可分别指定副本数。`--wait` 等待服务进入运行或健康状态，`--wait-timeout` 以秒为单位设置等待时限。

``` bash
teachart install REPO_NAME --pull missing --quiet-pull --scale web=2 --scale worker=3 --wait --wait-timeout 90
```

用 `--scale` 指定由 Helm chart 转换来的主服务时，同一 Pod 的其他容器会跟随调整：

- 原生 sidecar 的副本数与主服务相同。副本数为 0 的普通初始化容器改为 1，在主服务启动前运行一次，主服务有多个副本时也只运行一次。主服务为 0 时，它们都为 0。
- 单独为初始化容器或 sidecar 指定的值优先，包括 0。
- 一个 Pod 有多个普通容器时，仍需分别指定，它们不会互相跟随。sidecar 取其中最大的副本数；只要有一个大于 0，初始化容器就会运行。
- CronJob 和 TeaChart 自有格式的 chart 不会跟随，只调整指定的服务。

不保存 `--scale` 的值，下次部署时需要重新传入。

`--no-start` 只创建容器，不启动。`--no-recreate` 保留已有容器，不能与 `--force-recreate`（即使没有变化也重建容器）或 `--always-recreate-deps`（重建依赖容器）一起使用。`--renew-anon-volumes`（`-V`）重新创建匿名卷。

``` bash
teachart install REPO_NAME --no-start --no-recreate
teachart install REPO_NAME --force-recreate --always-recreate-deps --renew-anon-volumes
```

在 `install`、`upgrade`、`rollback` 和 `uninstall` 中，`--timeout`（`-t`）以秒为单位设置容器停止超时，`--remove-orphans` 移除 Compose 文件中未定义的服务的容器。
卸载时，`--rmi local` 删除没有自定义标签的镜像（`all` 删除所有服务镜像）。`--volumes`（`-v`）会删除已声明的命名卷和挂载的匿名卷，**包括其中的数据**。`--clean-temp=false` 保留生成的文件。

``` bash
teachart uninstall --timeout 30 --remove-orphans --rmi local --volumes --clean-temp=false
```

#### 管理已安装的项目

请保留临时目录（默认为工作目录下的 `.teachart`），其中存放着生成的 Docker Compose YAML 文件、安装记录和历史版本。
`install`、`upgrade` 或 `rollback` 每次成功后，都会将安装记录保存到 `<临时目录>/teachart-release.json`（默认为 `.teachart/teachart-release.json`，权限为 `0600`）。
记录包含 chart、版本或提交以及你传入的 values，不会保存通过认证选项传入的仓库凭据。

`status` 读取安装记录并显示当前 chart 和容器状态。如果最近一次操作失败或中断，还会显示对应的版本。`list`（`ls`）列出本机上的 TeaChart 项目。
给 `status` 加上 `--check-updates`，可以[检查 chart 有没有新版本](#检查新版本)。
`logs` 显示全部或指定服务的日志。用 `--follow`（`-f`）持续查看输出，`--tail`（`-n`）限制每个容器的日志行数，`--since` 和 `--until` 指定时间范围。`--timestamps`（`-t`）显示时间戳，`--no-color` 禁用颜色，`--no-log-prefix` 隐藏容器前缀。

``` bash
teachart status
teachart status --check-updates
teachart list
teachart logs web --follow --tail 50 --timestamps
teachart logs --since 1h --until 10m --no-color --no-log-prefix
```

`upgrade` 默认沿用安装记录中的 chart、版本或提交、服务选择和 values。使用 `--reset-values` 可在应用新值前丢弃已保存的 values。升级和回滚时 `--remove-orphans` 默认为 `true`。加上 `--dry-run` 只[预览变化](#预览升级)，不执行升级。
对于标准 Helm chart，它还会运行 chart 中的升级 Job（例如数据库迁移），见[钩子 Job](#钩子-job)。

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

完整卸载时会一并删除安装记录和历史版本，加上 `--clean-temp=false` 也不例外。按服务名卸载时，两者都会保留。

``` bash
teachart uninstall
```

使用 `-h` 可以查看这里没有列出的其他选项。

#### 检查新版本

`teachart show versions CHART` 列出 chart 的各个版本，`teachart status --check-updates` 检查已安装的 chart 有没有更新的版本。两者都只查询来源，不会执行升级，也不会改动仓库、安装记录或项目文件。

``` text
$ teachart show versions demo --devel
VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v1.0.5
v1.0.0
```

默认不显示预发布版，加上 `--devel` 才会列出。`CHART` 可以是任意一种 [chart 来源](#chart-来源)，也可以改用 `--dir`。`show versions` 不接受 `--version`、`--commit` 和 `--chart-type`，传入会报错。

``` bash
teachart show versions demo
teachart show versions --repo https://stefanprodan.github.io/podinfo podinfo
teachart show versions oci://ghcr.io/stefanprodan/charts/podinfo --devel
```

`status --check-updates` 在安装信息之后、容器列表之前显示检查结果：

``` text
$ teachart status --check-updates
...
Chart version: 6.5.0
...
Latest version: 6.7.1
Update available: 6.5.0 -> 6.7.1, run `teachart upgrade --version 6.7.1`
```

没有更新时显示 `Up to date`，无法判断时显示 `Cannot tell whether an update is available` 和原因。加上 `--devel` 会把预发布版也算进去。

运行提示的命令后，安装记录中会写入该版本，以后不带参数的 `teachart upgrade` 会停在这个版本。要重新跟随最新版本，请运行 `teachart upgrade --version latest`。

| 来源 | `show versions` | `status --check-updates` |
| --- | --- | --- |
| Git | 远端标签中的合规版本号。一个都没有时列出全部标签，按提交时间从新到旧排列 | 用安装时指定的标签比较，未指定时用远端指向已安装提交的标签。两者都没有时无法判断，但仍会显示最新版本 |
| Helm 仓库 | 远端索引中的版本 | 用记录的 chart 版本比较 |
| OCI | 注册表中符合版本号格式的标签 | 用记录的 chart 版本比较。如果安装地址带有标签或摘要，则不给出升级命令，需要用新地址重新安装 |
| 本地目录或 `.tgz` | 只显示它自己的版本 | 与该路径现在的版本比较（包括预发布版），版本更高时提示运行 `teachart upgrade` |

对于 Git 来源，`latest` 按[标签选择规则](#添加和更新-git-仓库)从远端标签中选出。而不指定版本的 `install` 只看本地仓库已有的标签，要先运行 `teachart repo update` 才会选中新版本，`upgrade --version latest` 也是如此。提示的 `upgrade` 命令则不需要这一步。

对于[子目录中的 chart](#一个-git-仓库放多个-chart)，这两个命令只考虑该 chart 的版本：有自己的标签时用自己的，没有时用仓库共用的版本标签。同一仓库中其他 chart 的新版本不会被当作更新。显示的版本不带目录名，可以原样传给 `--version`。

``` bash
teachart show versions demo//charts/web
teachart status --check-updates
```

凭据不会写入安装记录，查询私有来源时需要重新提供：HTTPS Git、Helm 仓库和 OCI 用 `--username` 和 `--password`，SSH 用 `--private-key`。OCI 还会使用 Helm 和 Docker 已保存的登录凭据。在 `status` 上，这些选项和 `--devel` 必须与 `--check-updates` 一起使用。

``` bash
teachart show versions demo --username USER --password TOKEN
teachart status --check-updates --private-key ~/.ssh/id_ed25519
```

每次查询最多等待 30 秒。查询失败时（例如离线），命令以非零退出码结束，不会用本地旧数据代替。`status --check-updates` 仍会显示安装信息和容器。已是最新、有更新和无法判断时，退出码都是 0。

#### 预览升级

`teachart diff` 和 `teachart upgrade --dry-run` 显示升级会怎样改变生成的文件，两种写法结果相同：

``` bash
teachart diff --version 1.1.0 --set logLevel=debug
teachart upgrade --version 1.1.0 --set logLevel=debug --dry-run
```

``` text
Comparing revision 3 (demo 1.0.0) with demo 1.1.0

--- compose.yaml (revision 3)
+++ compose.yaml (upgrade)
@@ -2,6 +2,6 @@
 services:
   web:
     environment:
-      DB_PASSWORD: '*** (old)'
-      LOG_LEVEL: info
+      DB_PASSWORD: '*** (new)'
+      LOG_LEVEL: debug
     image: nginx

files/secret-web/token.txt: changed (content hidden)
```

预览将历史中保存的当前版本的全部生成文件与新的渲染结果进行比较，不写入项目目录，也不需要 Docker。无论有没有差异，退出码都是 `0`。

`diff` 支持 `upgrade` 中影响渲染的选项，但不支持服务名和容器选项。`upgrade --dry-run` 可以传入这两者，但它们不影响预览：`upgrade SERVICE... --dry-run` 仍显示全部文件的差异。预览只检查容器选项的写法，不检查指定的服务（包括 `--scale` 中的服务）是否存在。

密码等敏感信息默认会被遮盖，使用 `--show-secrets` 可显示原文（在 `upgrade` 中必须与 `--dry-run` 一起使用）。对于 Helm chart，新版本中已移除的环境变量的旧值也会被遮盖，因为已无法得知其来源。遮盖靠名称和来源判断，**不能保证找出所有敏感信息**，分享输出前请先检查。

另请注意：

- 如果项目是用没有历史功能的旧版 TeaChart 安装的，下一次成功升级之前没有可比较的内容。在此之前，可用 `teachart template` 查看新的渲染结果。
- `helm upgrade --dry-run` 输出完整的渲染结果，而 TeaChart 输出差异。要查看完整内容，请使用 `teachart template`。
- 获取 chart 时可能会访问网络，并更新项目目录以外的 chart 缓存或仓库检出。
- 预览不会运行任何 Job。
- 如果模板使用随机值或当前时间，或者 chart 来源在预览后发生了变化，实际升级可能与预览不同。

#### 历史版本与回滚

`history` 从新到旧列出 `install`、`upgrade` 和 `rollback` 产生的版本，不需要 Docker。

``` bash
teachart history
```

``` text
REVISION  UPDATED               STATUS      CHART  CHART VERSION  APP VERSION  DESCRIPTION
4         2026-12-23T10:30:00Z  deployed    demo   1.0.0          1.0          Rollback to 2
3         2026-12-23T10:20:00Z  failed      demo   1.1.0          1.1          Upgrade
2         2026-12-23T10:10:00Z  superseded  demo   1.0.0          1.0          Upgrade
1         2026-12-23T10:00:00Z  superseded  demo   1.0.0          1.0          Install
```

| 状态 | 含义 |
| --- | --- |
| `deployed` | 当前版本 |
| `superseded` | 曾经成功，已被之后的版本取代 |
| `failed` | 操作失败 |
| `pending` | 正在进行，或中途被中断 |

`rollback` 恢复之前某个成功版本的文件并启动其中的服务。回滚不需要下载 chart，结果会保存为一个新版本。
无论是 `rollback` 还是自动回滚，都不运行[钩子 Job](#钩子-job)，其他服务也不等待它们。

``` bash
teachart rollback
teachart rollback 2 --wait
```

不指定 `REVISION` 时，目标版本取决于最近一次操作：

- 操作成功：回到上一个成功的版本。因此连续执行两次 `rollback` 会切换回来，要回到更早的版本请指定 `REVISION`。
- 安装或升级失败、中断：回到最后一次成功部署的版本。
- 回滚失败、中断：重试同一个目标版本。

默认情况下，升级失败后不会自动回滚。安装记录仍为最后一次成功的版本，如果有可以回到的版本，错误信息会提示运行 `teachart rollback`。

加上 `--rollback-on-failure`（默认关闭），升级失败时会自动回到该版本：

``` bash
teachart upgrade --version 1.2.3 --wait --rollback-on-failure
```

- **怎样算失败**：开始改动项目文件之后出现的错误，例如镜像拉取失败、端口冲突、依赖的服务不健康或升级 Job 失败。在此之前的错误（例如渲染失败）不会改动项目，因此无需回滚。
- **配合 `--wait`**：容器崩溃、不健康和等待超时也算失败。不加 `--wait` 时，容器启动后才崩溃，可能不算失败。
- **不带钩子的 Job**：使用 `--wait` 时，这类 Job 如果没有被其他服务依赖，即使以退出码 `0` 结束，也可能被判为失败，从而触发回滚，还可能让回滚自身的等待也失败。
- **结果**：失败的升级在历史中记为 `failed`，历史存满后可能会被清理。回滚保存为一个新版本，命令的退出码仍为非零。如果回滚也失败，会同时显示两个错误和手动恢复的方法。
- **提前拒绝**：如果当前版本无法恢复，例如没有历史记录，则不会开始升级，直接报错。
- **不会恢复的内容**：不恢复数据卷中的数据，也不撤销已执行的数据库迁移。回滚时不保留 `--scale` 的值。
- 不能与 `--no-start` 一起使用。

`rollback` 支持与 `upgrade` 相同的部署选项，但不支持 values、chart 版本和认证选项。

历史版本保存在临时目录下的 `teachart-history` 中，最多保留 10 个。再次安装时，版本号会继续递增。
其中包含你传入的 values 和生成的文件，因此**可能含有密码**。目录权限为 `0700`，文件权限为 `0600`。通过认证选项传入的仓库凭据不会保存。
如果项目是用没有此功能的旧版 TeaChart 安装的，历史从下一次升级开始记录，无法回滚到那次升级之前的版本。

回滚有以下限制：

- 不恢复数据卷中的数据，也不撤销已执行的数据库迁移。旧版本可能无法使用改动后的数据。
- 由会跳过升级 Job 的旧版 TeaChart 保存的历史版本没有记录钩子，其中的 `post-install` Job 无法与不带钩子的 Job 区分，因此会重新运行。
- 不保存镜像。本地没有的镜像会重新拉取，`latest` 这类标签可能已指向更新的镜像。
- 不保存 `--scale` 的值，需要重新传入。
- TeaChart 自有格式的 chart 中的 `${VAR}` 使用当前环境变量的值。
- 不恢复临时目录以外的文件。
- 移动项目目录后，TeaChart 自有格式的 chart 无法回滚到移动之前的版本。

#### 命令一览

运行 `teachart <command> -h` 查看所有选项。

| 命令 | 说明 |
| --- | --- |
| `teachart init` | 初始化一个 TeaChart chart |
| `teachart template REPO_NAME` | 在本地渲染模板 |
| `teachart convert INPUT` | 将标准 Helm chart 转换为 Compose，或将 Compose 项目、TeaChart chart 转换为 Helm chart |
| `teachart lint [PATHS]` | 检查 chart |
| `teachart package CHART_DIR` | 将 chart 目录打包为 `<name>-<version>.tgz` |
| `teachart push ARCHIVE oci://HOST/PATH` | 将打包好的 TeaChart chart 推送到 OCI 注册表（`--force` 覆盖已有版本） |
| `teachart repo` | 添加、移除、列出或更新 chart 仓库 |
| `teachart repo add NAME URL` | 添加 chart 仓库 |
| `teachart repo list` | 列出所有 chart 仓库 |
| `teachart repo remove NAME` | 移除 chart 仓库 |
| `teachart repo update [NAME...]` | 拉取指定或全部仓库的默认分支和所有标签 |
| `teachart show` | 查看 chart 默认值和元数据 |
| `teachart show chart REPO_NAME` | 输出 Chart.yaml |
| `teachart show values REPO_NAME` | 输出默认的 values.yaml |
| `teachart show versions CHART` | 列出 chart 的可用版本（`--devel` 包含预发布版） |
| `teachart install REPO_NAME [SERVICE...]` | 安装 chart 或指定服务 |
| `teachart status` | 显示当前项目的 chart、版本和各服务的状态 |
| `teachart status --check-updates` | 同时检查 chart 有没有新版本（`--devel` 包含预发布版） |
| `teachart list` (`ls`) | 列出本机上由 TeaChart 部署的项目 |
| `teachart logs [SERVICE...]` | 查看全部或指定服务的 Compose 日志 |
| `teachart diff` | 预览升级会怎样改变生成的文件 |
| `teachart upgrade [SERVICE...]` | 使用新版本或新的 values 重新渲染并部署（`--dry-run` 只预览变化，`--rollback-on-failure` 在升级失败时自动回滚） |
| `teachart history` | 列出当前项目的历史版本 |
| `teachart rollback [REVISION]` | 回到之前某个成功的版本 |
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
# chart in a subdirectory of that repository
teachart install REPO_NAME//charts/web
```

- 在命令中指定 chart 时（`install`、`template`、`convert`、`lint`、`show`），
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
  如果 chart 含有只在升级时运行的 Job，还会显示运行它们的命令，见[钩子 Job](#钩子-job)。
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
| Deployment, StatefulSet, ReplicaSet, Pod | 每个容器对应一个服务。单容器时服务名为 `<workload>`，多容器时为 `<workload>-<container>`。除下文所述的副本拆分情况外，`replicas` 转为 `deploy.replicas`（为 0 时还会设置 `scale: 0`） |
| DaemonSet | 只有 1 个副本的服务，并显示警告 |
| Job，包括带安装或升级钩子的 Job | 设置了 `restart: "no"` 的服务。其他服务通过 `depends_on` 依赖 `pre-install` Job，条件为 `service_completed_successfully`。只带升级钩子的 Job 放在 `helm-upgrade` profile 中，`up` 不会启动它。见“钩子 Job” |
| 带安装或升级钩子的 ConfigMap、Secret、PersistentVolumeClaim | 以环境变量、文件或卷的形式提供给钩子 Job，见“钩子 Job”。没有钩子 Job 使用时跳过并显示警告 |
| CronJob | 一个按计划运行任务的 `<cronjob>-scheduler` 服务，以及 `up` 不会启动的任务服务，见“CronJob” |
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
| 两类 PVC 的 `subPath` | `volume.subpath`，并设置 `nocopy`，见“PVC 子目录” |
| `emptyDir` | 磁盘卷挂载多次或与权限设置服务共享时使用同一个命名卷，否则使用匿名卷。如果该 `emptyDir` 的所有挂载都使用 `subPath` 且互不嵌套，则每个 `subPath` 视为一个独立的 `emptyDir`。`medium: Memory` 在 Pod 中只挂载一次时使用 tmpfs。扩容限制见下文 |
| hostPath | 绑定挂载相同路径 |
| 所有工作负载 | 加入同一个默认网络 |
| Ingress（`networking.k8s.io/v1`） | 指定 `--ingress` 时，为所有 Ingress 生成一个反向代理服务，见“Ingress”。未指定时跳过，警告中会提示可以使用该参数 |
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
Job 的主容器结束后，Compose 无法自动停止 sidecar，它会继续运行，直到你手动停止；钩子 Job 有例外，见“钩子 Job”。teachart 会显示提示，`--strict` 仍会通过。等待 `pre-install` Job 的服务只等它的主容器。

`replicas` 为 0 时，初始化容器（如数据库迁移）和 sidecar 也不运行。teachart 生成的准备服务（设置卷权限、提供探针工具）仍可能运行。
从 0 扩容时，请使用 teachart 的 `--scale`，见“Compose 选项”。如果直接使用 `docker compose`，需要列出该 Pod 的所有服务，否则 Compose 会跳过初始化容器，且不提示。`teachart convert` 会显示完整命令，例如：

``` bash
docker compose up -d --scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1
```

未共享的 `medium: Memory` 卷使用模式为 `01777` 的 tmpfs，保留原大小限制，无需权限设置服务。
由 Compose 将同一服务扩展到多个副本时，各副本使用独立的匿名卷或 tmpfs。无法在容器间共享挂载或无法为非 root 用户调整匿名卷写权限时，teachart 会给出提示。
拆分为独立服务的副本可以各自使用权限设置服务。

#### Ingress

指定 `--ingress` 后，teachart 会在项目中添加一个 Caddy 反向代理，让你可以在本机按 chart 中 Ingress 的主机名和路径访问服务：

``` bash
teachart install ./mychart -p demo --ingress --ingress-http-port 8080 --ingress-https-port 8443
curl --resolve app.example.com:8080:127.0.0.1 http://app.example.com:8080/
```

| 参数 | 默认值 | 说明 |
|---|---|---|
| `--ingress` | `false` | 添加代理。如果 chart 中没有可用的 Ingress，会显示提示并继续，不添加代理 |
| `--ingress-http-port` | `80` | HTTP 使用的宿主机端口 |
| `--ingress-https-port` | `443` | HTTPS 使用的宿主机端口，只有 Ingress 中存在 TLS 主机名时才发布 |

- `install`、`upgrade`、`diff`、`template`、`convert` 和 `lint` 都支持这些参数。未启用代理却指定端口会报错。代理可以由 `--ingress` 启用；对于 `upgrade` 和 `diff`，已安装的版本启用了代理也可以。
- `upgrade` 和 `diff` 沿用安装记录中的选择和端口。`teachart upgrade --ingress=false` 会移除代理。
- 代理服务名为 `teachart-ingress`，重名时追加数字后缀。它处理所有 Ingress，不区分 `ingressClassName`。其他服务发布的端口不变。
- 只安装或升级指定服务时，代理也会启动。
- 请求由最具体的匹配主机名处理：先是精确主机名，再是通配主机名（只匹配一级），最后是不写主机名的规则。如果该主机名下没有匹配的路径，则交给默认后端或返回 404，不会再尝试更宽泛的主机名。
- 路径区分大小写。`Exact` 匹配完整路径，`Prefix` 按路径段匹配：`/foo` 匹配 `/foo/bar`，但不匹配 `/foobar`。最长的路径优先，长度相同时 `Exact` 优先。在使用 `use-regex` 或 `rewrite-target` 的主机名上，所有路径不论类型都按正则表达式处理，匹配的表达式中最长的优先，见“Ingress 注解”。

**主机名。** 转换时会列出可访问的地址，其中的主机名需要解析到本机。teachart 不会修改 hosts 文件，请自行添加，例如写入 `/etc/hosts`：

``` text
127.0.0.1 app.example.com api.example.com
```

hosts 文件不支持通配符。对于 `*.example.com` 这样的主机名，请逐个添加要用的名称。如果只想测试而不修改该文件，可以像上面那样使用 `curl --resolve`。

**端口。** teachart 不会预先检查端口是否空闲。端口被占用时，Docker 会报错，命令失败，换用其他端口重新运行即可。同时运行的多个项目需要使用不同的端口。

**代理返回的错误状态码：**

| 状态码 | 原因 |
|---|---|
| `400` | 路径中含有 `.` 或 `..` 段，包括经过编码的和由重写产生的。对于输入的 URL 中的这些段，包括把点写成 `%2e` 的，浏览器和较新版本的 `curl` 会在发送请求前处理掉。与编码斜杠（`%2F`）相邻的段不会被处理，`curl --path-as-is` 则完全不处理 |
| `404` | 没有匹配的规则，也没有默认后端；或通过 HTTPS 端口访问没有 TLS 的主机名 |
| `502` | 应用尚未就绪，或对应的服务没有安装。代理不等待应用启动，应用就绪后也无需重启代理 |
| `503` | teachart 无法正确处理该路径：找不到可用的后端，或有 Ingress 限制了对它的访问，见“Ingress 注解”。转换时会显示警告 |

#### Ingress 的 TLS

`spec.tls` 中列出的主机名通过 HTTPS 提供服务。如果某一项没有写 `hosts`，则适用于该 Ingress 的全部规则。对 TLS 主机名的 HTTP 请求会以 308 状态码跳转到 HTTPS 端口。

- 如果 `secretName` 指定的 Secret 包含在 chart 中，且证书和私钥有效并匹配，就使用该证书，即使证书已过期、尚未生效或不包含该主机名。这些情况会显示提示。
- 否则由 Caddy 签发自签名证书并自动续期。此时会显示提示，`--strict` 仍可通过。teachart 不会从集群读取 Secret，代理也不会申请公网证书。
- 通过 IP 地址或未知名称连接，或访问不写主机名的规则时，使用 `localhost` 的自签名证书，除非不写主机名的规则有 chart 自带的证书。
- chart 自带证书的私钥写入 `files/`，权限为 `0600`。如果 CronJob 也使用该 Secret，`compose.yaml` 中同样包含其内容。`teachart diff` 不会显示私钥。

浏览器和 `curl` 在信任 Caddy 的根证书之前，会拒绝自签名证书。请从运行中的代理导出根证书，并将 `demo` 替换为你的项目名：

``` bash
docker cp demo-teachart-ingress-1:/data/caddy/pki/authorities/local/root.crt teachart-root.crt
curl --cacert teachart-root.crt --resolve app.example.com:8443:127.0.0.1 https://app.example.com:8443/
```

在 Debian 或 Ubuntu 上让整个系统信任它：

``` bash
sudo install -m 644 teachart-root.crt /usr/local/share/ca-certificates/teachart-root.crt
sudo update-ca-certificates
```

Firefox 等自带证书库的浏览器需要在设置中导入该文件。要取消系统信任，请删除已安装的文件，再运行 `sudo update-ca-certificates --fresh`。

根证书及其私钥保存在 `teachart-ingress-data` 卷中（在 Docker 中名为 `demo_teachart-ingress-data`）。升级、重建容器和普通卸载都会保留它们。`teachart uninstall --volumes` 会将其删除，之后需要重新导出并信任新的根证书。

#### Ingress 注解

下表中没有前缀的注解，前缀都是 `nginx.ingress.kubernetes.io/`。

| 注解 | 处理方式 |
|---|---|
| `ssl-redirect` | 转换。设为 `"false"` 时不跳转到 HTTPS |
| `force-ssl-redirect` | 主机名有 TLS 时转换，否则跳过并显示警告 |
| `backend-protocol` | 转换 `HTTP`、`HTTPS`、`GRPC` 和 `GRPCS`，不校验后端证书。其他值跳过并显示警告 |
| `use-regex`、`rewrite-target` | 转换，支持 `$1` 等分组。与 ingress-nginx 一致，使用后该主机名的所有路径都按不区分大小写、从解码后的路径开头匹配的正则表达式处理：`/café` 可以匹配对 `/caf%C3%A9/x` 的请求。`rewrite-target` 含有 nginx 变量或完整 URL 时跳过并显示警告。与 nginx 一致，应用收到的重写后路径中 `%2F` 会变成 `/`。需要匹配字面 `%`、`#` 或 `?` 的路径表达式不能与 `rewrite-target` 一起使用：这类请求可能返回 503，并显示警告 |
| `proxy-body-size`、`proxy-read-timeout`、`proxy-send-timeout`、`proxy-connect-timeout`、`proxy-buffering`、`proxy-request-buffering` | 提示。使用 Caddy 的默认行为 |
| `auth-url`、`auth-type`、`whitelist-source-range`、`allowlist-source-range`、`denylist-source-range`、`traefik.ingress.kubernetes.io/router.middlewares` | 跳过并显示警告，该 Ingress 的所有路径返回 503 |
| `auth-tls-secret` | 跳过并显示警告。ingress-nginx 要求该主机名下的所有请求都提供客户端证书，因此发往该 Ingress 各主机名的所有请求都返回 503，包括其他 Ingress 在这些主机名上定义的路径。如果规则没有写主机名，或该 Ingress 只有默认后端，则所有没有自己规则的主机名都返回 503 |
| `external-dns.alpha.kubernetes.io/*` | 提示。不会创建 DNS 记录 |
| `cert-manager.io/*`、`kubernetes.io/ingress.class`、Helm 自身的注解 | 忽略，不显示警告 |
| 其他注解 | 跳过并显示警告，路由仍然可用 |

跳过的注解会导致 `--strict` 失败，提示则不会。限制访问的注解会使路径返回 503，因为去掉限制直接转发请求，会暴露 chart 原本保护的服务。

#### 健康检查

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

#### PVC 子目录

独立 PVC 或 `volumeClaimTemplates` 卷使用 `subPath` 时，挂载的是卷中对应的子目录。同一个卷可以挂载多个子目录，也可以同时挂载子目录和整个卷。

使用 PVC `subPath` 的 chart 需要 **Docker Engine 26.0 或更新版本**。如果直接用 `docker compose` 运行转换结果，还需要 **Docker Compose 2.26.0 或更新版本**。
Compose 2.25.0 会忽略子目录且不报错，直接挂载整个卷，数据会写到错误的位置。
`teachart install` 使用内置的 Compose，不受本机 Compose 版本影响。其他 chart 没有新的版本要求。

对于带 `subPath` 的 `volumeClaimTemplates`，旧版 teachart 挂载的是整个卷，因此数据位于卷的根目录。teachart 不会自动移动这些数据：

- `teachart upgrade` 会让这类已有安装继续挂载整个卷，并显示警告。使用 `--strict` 时升级失败。
- 如果卷中有数据，但此安装正在使用或曾经使用的子目录一个都没有，`teachart install` 或 `teachart upgrade` 会失败。项目卸载后留下的卷可能出现这种情况，包括对应的服务在之后升级时才首次启动的情形。应用不会启动，`teachart logs` 会显示卷名和子目录。

按以下步骤把数据移到子目录。示例中的项目名为 `demo`，声明名为 `data`，并设置了 `subPath: pgdata`。如果同一声明的多个子目录曾共用整个卷，需要自行把文件分到各自的子目录。

1. 停止项目并查出卷名。安装记录中有你的配置值，卸载时会被删除，请先复制一份。
   如果安装失败，此时还没有安装记录，请跳过 `cp` 命令。

   ``` bash
   docker compose -p demo stop
   docker volume ls --filter label=com.docker.compose.project=demo
   cp .teachart/teachart-release.json demo-release.json
   ```

2. 备份卷。

   ``` bash
   docker run --rm -v demo_data:/volume:ro -v "$PWD":/backup alpine:3.25.1 tar -czf /backup/demo_data.tar.gz -C /volume .
   ```

3. 移动数据。将 `DIR` 设为 `subPath` 的值，可以是 `a/b` 这样的多级路径。如果子目录已经存在，命令会直接停止，不做任何修改。新目录沿用卷根目录的所有者和权限，最后会列出结果。

   ``` bash
   docker run --rm -v demo_data:/volume -w /volume -e DIR=pgdata alpine:3.25.1 sh -euc '
     if [ -e "$DIR" ]; then echo "$DIR already exists"; exit 1; fi
     new=.teachart-moving/$DIR
     mkdir -p "$new"
     chown "$(stat -c %u:%g .)" "$new"
     chmod "$(stat -c %a .)" "$new"
     for item in ./* ./.[!.]* ./..?*; do
       case "$item" in ./.teachart-moving|./lost+found) continue ;; esac
       if [ -e "$item" ] || [ -L "$item" ]; then mv "$item" "$new"/; fi
     done
     mv ".teachart-moving/$(ls -A .teachart-moving)" .
     rmdir .teachart-moving
     ls -la . "$DIR"'
   ```

   如果移动失败，命令会停止，已移动的数据保留在卷中的 `.teachart-moving` 目录。解决报错的原因后，再次运行同一命令即可继续。命令成功之前，不要执行第 4 步。

4. 卸载时**不要**加 `--volumes`，否则数据会被删除。然后用相同的 chart 版本和配置值重新安装。

   ``` bash
   teachart uninstall -p demo
   teachart install ./mychart -p demo -f values.yaml
   ```

#### CronJob

CronJob 会转换为一个调度服务 `<cronjob>-scheduler`，任务的每个容器和初始化容器则各对应一个任务服务。任务服务放在专用的 Compose profile 中，`up` 不会启动它们。
每到计划时间，调度服务会新建任务容器，运行结束后将其删除。安装时不会立即运行任务，首次运行要等到下一个计划时间。
调度服务的日志包含任务的输出，以及每次运行的开始、失败的尝试和结果（时间为 UTC）。以名为 `nightly` 的 CronJob 为例：

``` bash
teachart logs nightly-scheduler
```

**调度服务会挂载 Docker socket，因此拥有相当于宿主机 root 的权限。** 每转换一个 CronJob，teachart 都会显示一条提示。该提示不会导致 `--strict` 失败。
如果 Docker 使用其他 socket 路径（例如 rootless Docker），请先运行 `teachart convert`，在 `compose.yaml` 中修改 `/var/run/docker.sock` 挂载的源路径，再用 `docker compose up -d` 启动项目。
如果挂载的 socket 路径上什么都没有，Docker 会在该处创建一个空目录。项目不再使用该路径后，可以删除这个目录。
如果调度服务启动时无法通过 socket 访问 Docker，会立即在日志中写明原因并报错退出。Docker 会不断重启它，但任务不会运行。
如果运行期间 Docker 变得无法访问，调度服务会先等待，约 5 分钟后报错退出，让 Docker 重启它并挂载当前的 socket。

| CronJob 字段 | 在 Compose 中的行为 |
|---|---|
| `schedule` | 支持五段写法（包括 `MON` 等英文缩写和 `?`）以及 `@daily` 等别名。使用 `@every` 或计划无效时，跳过整个 CronJob 并显示警告 |
| `timeZone` | 未设置时使用 UTC，与宿主机时区无关。支持夏令时：被跳过的时刻不会运行，重复出现的时刻可能运行两次。时区规则在转换时固定，规则变更后需重新转换或升级。新规则取自系统的时区数据；系统没有时区数据时，取自更新版本的 teachart。转换后的规则只覆盖到 2049 年底。时区无效时，跳过整个 CronJob 并显示警告 |
| `suspend` | 设为 `true` 时，调度服务的副本数为 0（同时设置 `scale: 0`），不会运行任务。改为 `false` 并升级后恢复运行 |
| `concurrencyPolicy` | `Allow`（默认）：即使上一次运行尚未结束，也照常开始新的运行。`Forbid`：跳过本次运行并写入日志。`Replace`：先停止上一次运行，再开始新的运行 |
| `backoffLimit` | 失败后的重试次数，默认 6 次。重试间隔从 10 秒开始翻倍，最长 6 分钟。每次重试都使用新容器，`restartPolicy: OnFailure` 也不例外 |
| `activeDeadlineSeconds` | 整次运行的时限，包括重试。超时后停止任务，本次运行记为失败 |
| `completions`、`parallelism` | 大于 1 时跳过该设置并显示警告。每次运行只执行一份任务。任意一项为 0 时，效果与 `suspend: true` 相同 |
| `env` 中的 `status.podIP` | 跳过该变量并显示警告 |
| 任务容器的 `livenessProbe` | 不起作用，会显示提示 |
| `startingDeadlineSeconds`、`successfulJobsHistoryLimit`、`failedJobsHistoryLimit` | 不起作用，不显示提示 |

- 初始化容器失败时，本次尝试即失败；按 `backoffLimit` 重试时，会从第一个初始化容器重新开始。设置了 `restartPolicy: Always` 的初始化容器与任务同时运行，退出后不会重启，也不会导致本次运行失败；如果退出码非零，会写入调度服务的日志。
- 调度服务停止期间错过的运行不会补跑。
- 停止或卸载调度服务时，正在运行的任务也会停止。升级时如果重建了调度服务，同样如此。
- 调度服务无法使用宿主机上的镜像仓库登录信息。如果任务使用私有仓库的镜像，请提前在宿主机上拉取；升级更换镜像后需重新拉取。在 `compose.yaml` 所在目录（使用 `teachart install` 时为 `.teachart`）运行 `docker compose --profile '*' pull` 即可。
- 只安装部分服务时，需要选择 `<cronjob>-scheduler`，任务才会按计划运行。如果已有同名服务，调度服务的名称会加上后缀，请以显示的提示中的名称为准。

转换回 Helm 时，会恢复原始 CronJob 及其使用的 ConfigMap、Secret 和 PVC。在 `compose.yaml` 中对调度服务或任务服务所做的修改不会体现在结果中。
为此，`compose.yaml` 会按 chart 中的写法，以明文或 base64 形式保存这些 Secret，而 base64 并不是加密。**请将该文件视为敏感文件。**

#### 钩子 Job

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
- 要回到之前的版本，见[历史版本与回滚](#历史版本与回滚)。要重试，请再次运行 `upgrade`。它会从第一个 Job 重新开始，因此**迁移必须可以安全地重复执行**。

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

遇到以下任一情况，所有安装 Job 都不会还原，而是转为 initContainer 或不带钩子的 Job，见“将 Compose 转换为 Helm chart”中的映射：

- `pre-install` Job 需要的 ServiceAccount、ConfigMap、Secret 或 PVC 在 chart 中存在，但都不带 `pre-install` 钩子。可选引用不计入。
- `pre-install` Job 与应用共用一个 chart 中没有的 PVC。转换后的 chart 会将该 PVC 作为普通资源创建，对该 Job 来说太晚。
- 有安装 Job 不在发行版所在的命名空间。
- 还原会使 chart 中出现来自不同命名空间的两个同名资源（例如 PVC 或 ConfigMap），导致转换报错。
- Compose 项目是手写的，或由旧版 teachart 生成。

这样转换的 Job 可能失去自己的 ServiceAccount，或在账号不可用时启动。teachart 会对这两种情况显示警告，`--strict` 会失败，见不支持的特性中的“Compose → Helm”。

#### 副本和环境变量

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

### 将 Compose 转换为 Helm chart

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
- 标准 Helm chart 按上文所述转换为 Compose。TeaChart chart 先在临时目录中用 `-f/--values`、`--set` 等参数渲染，再进行转换。
  可用 `--chart-type teachart` 强制指定类型。
- `-p` 设置项目名。默认输出到 `./<project>-helm`，可用 `-o/--output` 更改。目录非空时报错，`--force` 会删除并替换该目录。
  警告写入 stderr，stdout 最后一行是输出目录的绝对路径。使用 `--strict` 时，只要有跳过项就会在写入前失败。
  `--publish-all`、`--kube-version` 和 `--ingress` 系列参数在这个方向不起作用，会显示提示。

#### 生成的 chart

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

#### 映射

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
| 普通命名卷 | 将 Compose 卷的键名规范化为 DNS 标签后用作 PVC 名（`db_data` 变为 `db-data`）。默认访问模式为 `ReadWriteOnce`。两个键名规范化后得到相同的 PVC 名时，转换失败 |
| 绑定挂载项目内文件或 TeaChart 渲染目录中的文件、目录 | 只读 ConfigMap，挂载到原目标路径，每个文件一个键 |
| 项目内其他目录，包括不存在的路径 | PVC `<service>-<directory>`，同一 Pod 内相同来源共用一个 PVC。不复制已有数据 |
| 项目外的绑定挂载，如 `/etc/localtime` | 节点上的只读 `hostPath`，并显示提示。跳过 Docker 套接字挂载 |
| `configs`（`file` 或 `content`）、`secrets`（`file`） | ConfigMap 或 Secret，挂载到 `target`，分别默认为 `/<name>` 或 `/run/secrets/<name>`。优先使用显式 `mode`，否则 `.sh` 为 `0755`，其他文件为 `0444`。由 Helm 转换而来的服务改用 Kubernetes 默认值 `0644` |
| `--ingress` 添加的代理 | 连同其端口、配置和卷一起省略。还原原有的 Ingress 及其全部注解，以及来自 chart 的 TLS Secret |
| CronJob 的调度服务和任务服务 | 省略，并还原原有的 CronJob，见“CronJob” |
| 只带升级钩子的 Job | 还原原有的 Job，包括钩子、权重、删除策略，以及它使用的 ConfigMap、Secret 和 PVC。在 `compose.yaml` 中对其服务所做的修改不会体现在结果中 |
| 带安装钩子的 Job | 只要 chart 中有一个安装 Job 指定了 `default` 以外的 ServiceAccount，所有安装 Job 都会像只带升级钩子的 Job 一样还原，例外情况见“钩子 Job”。否则按上文 `restart: "no"` 的规则转为 initContainer 或不带钩子的 Job。此时，如果原来还带有升级钩子，`helm upgrade` 不再将它作为钩子运行；如果与还原的钩子 Job 同名，则改名为 `<name>-install`，并显示提示 |
| 由生成的工作负载挂载的带钩子的 PVC | 如果还原的 `pre-install` Job 也使用该 PVC，则只保留 `pre-install` 钩子，并去掉删除策略 `hook-succeeded`。其他情况下，仅当钩子只有 `pre-install` 且删除策略不含 `hook-succeeded` 时保留钩子，否则转为普通 PVC，并显示提示。如果该 PVC 仍作为钩子资源存在，`helm upgrade` 可能需要加上 `--take-ownership` |

#### `x-kubernetes`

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
| 同一服务 | `statefulSet` 必填 `name`、`ordinal`、`serviceName` 和 `replicas`。可选的 `podManagementPolicy` 和 `volumeClaimTemplates` 用于还原启动顺序和卷声明。属于同名 StatefulSet 的服务会合并，以最小序号副本的容器作为 Pod 模板 |
| 顶层 `x-kubernetes.services` | 替代自动生成的 Service。每项必填符合 DNS 标签规则的 `name`、`selector`（Compose 服务名列表）和 `ports`（同上所述的对象，还允许 `nodePort`）。`type` 可选 `ClusterIP`、`NodePort` 或 `LoadBalancer`。`headless: true` 设置 `clusterIP: None`。`publishNotReadyAddresses: true` 为未就绪的 Pod 保留 DNS 记录 |
| 顶层 `x-kubernetes.manifests` | 带 `apiVersion` 和 `kind` 的资源列表，如 Role 和 RoleBinding。每项单独生成模板。转义字面量 `{{` 并移除 `metadata.namespace`，让命名空间级资源使用发行版所在的命名空间。角色绑定中的 ServiceAccount 主体也是如此，除非其中指定的命名空间不是原发行版所在的命名空间。Helm → Compose 转换还会在此保存每个 CronJob 和每个需要还原的钩子 Job（见“钩子 Job”）、它使用的 ConfigMap 和 Secret，以及没有其他工作负载使用的 PVC。带钩子的 ConfigMap、Secret 和 PVC 无论是否被使用都会保存 |
| `services.<name>.x-kubernetes.statefulSet.volumes` | Compose 卷名不符合 `<claim>-<set>-<ordinal>` 格式时，记录卷声明模板名到 Compose 卷名的映射 |
| `volumes.<name>.x-kubernetes` | `accessModes`（列表）、`size` 和 `storageClassName` 设置 PVC 默认值。显式指定空的 `storageClassName` 表示不使用存储类 |
| 同一卷 | `emptyDir` 是可选布尔值，默认为 `false`。设为 `true` 时将卷还原为 Pod 内的 `emptyDir` |
| 同一卷 | `claimName` 可选，用于指定 PVC 名，未设置时根据卷的键名生成。如果还原的 CronJob 或钩子 Job 使用该 PVC，或服务挂载了带钩子的 PVC，teachart 会设置该字段。CronJob 被跳过、没有服务挂载该卷时也会设置 |

将项目转回 Helm 时，请使用与生成它时相同或更新版本的 teachart。旧版本不认识 `composeOnlyHealthcheck`、`tlsSecrets`、`hook` 等新字段，会报错退出。

为避免重名，teachart 在 `<workload>-<container>` 后追加 `-inherited-env-<hash>`。
哈希取工作负载名、一个 NUL 字节和容器名依次拼接后计算出的 SHA-256 的前 12 个十六进制字符。
teachart 会按需截短前缀，使 Secret 全名不超过 63 个字符，并去掉前缀末尾的连字符。

Helm 渲染该 Pod 继承环境变量所用的 Secret 清单，并将清单列表编码为 JSON。
对于 Deployment 和 StatefulSet，Pod 模板的 `checksum/inherited-env` 注解保存这段 JSON 的 SHA-256 校验和。
在 Helm 升级时修改继承值会改变校验和，触发工作负载更新，使新 Pod 读取新值。

独立 Job 的 Pod 模板不可修改，因此不添加此注解。修改继承值后，请删除并重新创建 Job，使其使用新值运行，
也可以卸载后重新安装 Helm 发行版。

### 使用 kind 测试

普通测试至少需要 2 GB 内存，Gitea HA 样本至少需要 4 GB。实测该样本的内存峰值在 kind 中约为 2.9 GiB（整个节点），在 Compose 中约为 810 MiB。WSL2 默认使用宿主机一半的内存。
如需提高上限，在 `%UserProfile%\.wslconfig` 的 `[wsl2]` 下设置 `memory=4GB` 或更大值，保存工作后在 PowerShell 中运行
`wsl --shutdown`，再重启 WSL 和 Docker。

1. 在 PowerShell 中用 `wsl --install -d Ubuntu` 安装 Ubuntu。安装 Docker Desktop，选用 WSL2 引擎，
   在 **Settings → Resources → WSL Integration** 中启用 Ubuntu 并启动 Docker Desktop。
2. 在 Ubuntu 中安装 [Go](https://go.dev/doc/install) 1.27 或更高版本，运行 `sudo apt update && sudo apt install make git curl tar`。
   在 Linux 或 WSL2（amd64 或 arm64）的仓库根目录中运行以下命令。

``` bash
docker version
docker compose version
make kind-tools
export PATH="$PWD/bin:$PATH"
make kind-up
kubectl --context kind-teachart get nodes
make test-e2e-kind
```

`make kind-tools` 将 kind v0.33.0、kubectl v1.38.0 和 Helm v4.3.3 安装到 `bin/`。
`make kind-up` 创建或复用 `teachart` 集群（固定镜像 `kindest/node:v1.37.0`），通过 local-path-provisioner v0.0.39
配置 `teachart-rwx`，用于单节点 ReadWriteMany 测试。

`make test-e2e-kind` 构建 teachart，转换并检查 chart，安装到临时命名空间，通过端口转发检查示例服务，最后删除命名空间。
如需验证管理员登录和 runner 在线状态，请在运行前将 `TEACHART_GITEA_CHART_DIR` 导出为本地 [TeaChart/gitea](https://github.com/TeaChart/gitea)
检出目录的绝对路径，否则跳过 Gitea 测试。缺少工具或上下文时也会跳过。`make test` 默认不运行 kind 测试。
健康检查测试（`TestProbe…`）只使用 Docker，不需要集群；缺少 Docker 时测试失败。

| 目标 | 测试内容 |
|---|---|
| `make test-samples-roundtrip` | 将四个[样本](tests/samples/README.md)转换为 Compose 再转回 Helm，运行 `helm lint`。无需 Docker 或集群，缺少 Helm 时跳过 |
| `make test-e2e-samples` | 在 Compose 中运行 `gitea-default`、`gitea-ha`、`grafana` 和 `keycloak`，检查往返转换，再到 kind 中测试生成的 chart |
| `make test-e2e-samples SAMPLES=gitea-ha` | 仅运行 HA 样本。多个名称用逗号分隔 |
| `make kind-down` | 删除 `teachart` 集群 |

请在端口空闲的隔离主机上运行样本。样本使用公开测试凭据，端口可能发布到所有网络接口。
如果 Docker Hub 限制拉取频率，请先运行 `docker login`，再对样本清单中受影响的每个镜像运行 `docker pull IMAGE:TAG` 和
`kind load docker-image --name teachart IMAGE:TAG`。

### 不支持的 Helm 和 Kubernetes 特性

**跳过**表示该项在目标环境中不生效，并显示警告。`--strict` 会将跳过视为错误。
**提示**表示即使在严格模式下也会继续转换。往返转换只保留部分元数据，无法还原原始模板。

#### Helm → Compose

| 特性 | 处理方式 |
|---|---|
| HPA、PDB、NetworkPolicy、IngressClass、ServiceAccount、Role/RoleBinding、渲染出的 CRD 及其他未知类型 | 按类型跳过。渲染出的资源保存在 `x-kubernetes.manifests` 供转回 Helm 时使用。`crds/` 中的文件不参与模板渲染 |
| 未指定 `--ingress` 时的 Ingress，或使用 `networking.k8s.io/v1` 以外 API（如 `v1beta1`）的 Ingress | 跳过并保存到 `manifests`。仅由这类 Ingress 使用的 TLS Secret 不会保存 |
| Ingress 后端是 `resource`、ExternalName Service 或钩子 Service，Service 或 TCP 端口不存在，或 Service 没有对应的工作负载（Job 和 CronJob 不算） | 跳过。该路径返回 503，因为直接去掉它可能让请求落到更短的路径上，发给错误的服务 |
| Ingress 路径中的正则表达式无法由 Go 解析 | 跳过该路径。同一主机名的其他路径可能接到它的请求。如果该路径必须返回 503，则所有以其字面前缀开头的请求都返回 503，除非匹配到更长的路径 |
| Kubernetes 不接受的 Ingress 主机名 | 跳过对应的规则或 TLS 条目 |
| 主机名、路径和类型都相同的 Ingress 规则，或多个默认后端 | 显示冲突警告，不会导致 `--strict` 失败。按命名空间和名称排序后使用第一个 |
| Ingress 路径类型 `ImplementationSpecific` | 按 `Prefix` 处理 |
| 不支持的 Ingress 注解 | 见“Ingress 注解” |
| 仅由 `auth-secret` 或 `auth-tls-secret` 注解引用的 Secret | 不保存，因此转回 Helm 时不会还原，需要自行创建 |
| CronJob | 提示。调度服务会挂载 Docker socket，见“CronJob”。任务容器的 `livenessProbe` 会被忽略，并另外显示提示 |
| CronJob 使用 `@every`，或 `schedule`、`timeZone` 无效 | 跳过该 CronJob 并保存到 `manifests` |
| CronJob 的 `completions` 或 `parallelism` 大于 1，或使用 `status.podIP` | 跳过该字段或变量 |
| 只带升级钩子的 Job 使用 `status.podIP`，或其 sidecar 使用 `exec` 以外的 `startupProbe` | 跳过该变量或探针 |
| 含原生 sidecar 的 Job | 提示。Job 结束后 sidecar 会继续运行，需要手动停止。例外情况见“钩子 Job” |
| 测试钩子、`templates/tests/` 和其他带 `helm.sh/hook` 的资源，例如 `pre-delete` 和 `pre-rollback` Job 或钩子 ServiceAccount | 跳过并保存到 `manifests`。带安装或升级钩子的非测试 Job，以及这些 Job 使用的带安装或升级钩子的 ConfigMap、Secret 和 PVC 不会跳过。`lookup` 返回空结果 |
| 钩子 Job 对应多个同名但内容不同的钩子 ConfigMap、Secret 或 PVC | 只使用其中一份，优先选带升级钩子的，其余跳过 |
| 依赖 `.Release.IsUpgrade` 的模板 | 始终按安装渲染，见“钩子 Job” |
| ExternalName Service 或选择器未匹配到工作负载 | 跳过并保存到 `manifests`。`manifests` 中的 Service 优先于同名的生成的 Service。如果它带有钩子，则只取代自动生成的 Service，`x-kubernetes.services` 中的同名条目会与它一起保留 |
| 未声明的命名 `targetPort` | 跳过该端口。若 `port` 与解析出的目标端口不同，提示其他容器连接 `targetPort`，因为别名不能映射端口 |
| 随机宿主机端口 | 多副本 Deployment 和 ReplicaSet 使用随机宿主机端口。请使用提示中的服务名。如果多个副本属于同一个 `web` 服务，用 `docker compose port --index 2 web 8080` 查询第 2 个副本。如果拆分为 `web-0` 和 `web-1` 两个服务，用 `docker compose port web-1 8080`（等同于提示中的 `docker compose port --index 1 web-1 8080`） |
| 固定宿主机端口 | StatefulSet 只有序号为 0 的副本发布 Service 端口。固定端口和协议重复时警告冲突，启动可能失败 |
| DaemonSet、大规模 StatefulSet | 提示。DaemonSet 运行一个副本，StatefulSet 运行所有副本（超过 10 个时提示 CPU 和内存开销） |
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
| 旧版本安装的 `volumeClaimTemplates` 卷使用 `subPath` | 跳过 `subPath`，挂载整个卷。移动数据的方法见“PVC 子目录” |
| PVC 使用 `subPathExpr` | 跳过该表达式，挂载整个卷 |
| 同一 `emptyDir` 既整体挂载又使用 `subPath`，或 `subPath` 相互嵌套（如 `a` 和 `a/b`） | 跳过 `subPath` 挂载，因为拆分为独立的卷后无法共享文件。`emptyDir` 的 `subPathExpr` 也会跳过 |
| 多副本 Deployment 的容器共享 `emptyDir` | 提示。Compose 无法只在单个副本内共享，因此每个服务使用独立的挂载 |
| 多副本 Deployment 的非 root 容器访问 `emptyDir` | 提示。Compose 不会调整各副本匿名卷的写权限 |
| `fsGroup` | 有容器指定非 root 用户时，应用于 PVC 卷的根目录，见上文的映射说明。否则仅保存在 `x-kubernetes` 中供转回 Helm 时使用 |
| 共享的 `emptyDir` 使用 `medium: Memory` | 提示并改用命名卷，因为服务之间无法共享 tmpfs。由 Compose 扩展的服务使用独立的 tmpfs 挂载 |
| Windows | 原样保留 `hostPath`，能否使用取决于 Docker Desktop。不强制执行 Secret 的 `0600` 权限 |

#### Compose → Helm

| 特性 | 处理方式 |
|---|---|
| 来自不同命名空间的工作负载 | 生成的 chart 只使用一个命名空间。如果原本位于不同命名空间的工作负载在该命名空间中重名，转换会报错并退出 |
| 来自不同命名空间的 ConfigMap、Secret 和 PVC | 如果 CronJob 或还原的钩子 Job 使用的 ConfigMap、Secret，或 Ingress 的 TLS Secret，在该命名空间中与另一个已保存的 ConfigMap 或 Secret 重名，内容相同的会合并为一个资源，内容不同则转换报错并退出。CronJob 和还原的钩子 Job 使用的 PVC 中的数据可能不同，因此不会合并：如果在该命名空间中与另一个 PVC 重名，转换会报错并退出。`manifests` 中带钩子的 ConfigMap 和 Secret 之间，以及它们与其中其他同名资源之间，也不会合并 |
| 未设置的 `${TAG}`、无效参数 | 提示并替换为空字符串。`${TAG:?}` 缺失或为空时报错。忽略 `--publish-all`、`--kube-version` 和 `--ingress` 系列参数并提示 |
| `networks`（普通默认网络除外）、`network_mode`、`container_name`、`hostname`、`logging`、其他未映射的服务或 `deploy` 字段 | 逐项跳过并提示。网络别名和静态 IP 不会用于配置 Kubernetes 网络 |
| 不支持的嵌套选项 | 按路径逐项跳过，如 `healthcheck.start_interval`、`ports[0].host_ip`、非 ingress 的端口 `mode`、`configs` 或 `secrets` 的 `uid` 或 `gid`、`volumes[0].bind.propagation` 和 `volumes[0].volume.nocopy`。`emptyDir` 卷、使用 `volume.subpath` 的挂载或设置了 `podSecurityContext.fsGroup` 时不提示 `nocopy`，因为 Kubernetes 从不复制镜像内容 |
| `group_add` | 逐个跳过未在 `x-kubernetes.podSecurityContext` 中列出的组 |
| `depends_on.<service>.restart: true` 或 `required: false` | 即使依赖项转为 initContainer，也会逐项跳过这些选项 |
| `build` | 有 `image` 时跳过 `build`。没有 `image` 时报错 |
| 服务名不合法 | 提示并转为小写，将 `_` 等连续非法字符替换为 `-`，去掉首尾连字符，必要时加 `svc-` 前缀。超过 63 个字符时截短并附加哈希。环境变量中的引用不变。名称或 PVC 冲突时报错 |
| `root` 以外的用户名或组名 | 分别检查用户和组，跳过不支持的名称并逐项显示警告 |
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
使用 `git+https://`、`git+ssh://` 或 `git+file://` 时，只写仓库地址表示使用仓库根目录的 chart。`version` 精确匹配标签名，标签不存在则报错。省略或填写 `latest` 则按[与仓库相同的规则](#添加和更新-git-仓库)选择标签：依次为最高的正式版、最高的预发布版、提交时间最晚的标签。没有标签时使用默认分支的最新提交。已有正式版时，如需使用预发布版，请在 `version` 中填写其标签。只考虑远端现有的标签。Git 依赖忽略 `Chart.lock`。

在本例中，将 `cache.enabled` 设为 `false` 即可在渲染父 chart 时排除缓存服务。

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

chart 在子目录中时，在 Git 地址后加上 `//` 和路径。此时 `version` 遵循[多 chart 仓库的标签规则](#一个-git-仓库放多个-chart)，因此下例中的 `1.2.0` 会先找 `worker-1.2.0`：

```yaml
dependencies:
  - name: worker
    repository: git+https://example.org/team/charts.git//charts/worker
    version: 1.2.0
```

`name` 必须与依赖的 `Chart.yaml` 中的名字一致。chart 可以用 `file://` 依赖同一仓库中的其他 chart：在 `charts/worker` 中写 `file://../db`，读取的是同一提交中的 `charts/db`。
Git 地址的路径中，第一个 `//` 始终是这个分隔符。如果旧地址的仓库路径中有多余的斜杠，请将其去掉。

将 TeaChart 依赖发布到 Helm 仓库时，请用 `teachart package` 打包，它会原样保留 `Chart.yaml`。不要使用 `helm package`，它会补写 `apiVersion: v1`，导致 TeaChart 将该包识别为标准 Helm chart 并拒绝加载。
打包前需将 `file://` 依赖放入 `charts/`，否则打包会失败。

``` bash
teachart package ./cache
helm repo index .
```

如需发布到 OCI 注册表，请参阅[推送 chart 到 OCI 注册表](#推送-chart-到-oci-注册表)。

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
| `.TeaChart.TempDir` | 项目目录与 `--temp-dir-name`（默认为 `.teachart`）拼接后的路径。用 `lint` 检查 TeaChart chart 或用 `convert` 将其转换为 Helm chart 时，都会渲染到系统临时目录。 |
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

#### 推送 chart 到 OCI 注册表

先打包 chart 并登录注册表，再推送压缩包。TeaChart 从压缩包中读取名字和版本，并补到地址后面，本例会生成 `ghcr.io/me/charts/demo:0.1.0`。推送成功后，`push` 会显示完整地址和摘要。

``` bash
teachart package ./demo
docker login ghcr.io
teachart push demo-0.1.0.tgz oci://ghcr.io/me/charts
```

版本必须是完整的 `x.y.z`，例如 `0.1.0`。`package` 也接受 `1.0`，但 `push` 不接受。`push` 只能推送 TeaChart chart，标准 Helm chart 请使用 `helm push`。

推送后，其他人可以用 `oci://` 地址安装：

``` bash
teachart install oci://ghcr.io/me/charts/demo --version 0.1.0
```

也可以在 `Chart.yaml` 中将它声明为依赖，此时地址中不写 chart 名：

```yaml
dependencies:
  - name: demo
    repository: oci://ghcr.io/me/charts
    version: 0.1.0
```

认证推荐使用 `docker login`。`push` 也支持 `--username`（`-u`）和 `--password`，但这样传入的密码会留在命令行历史中。使用普通 HTTP 时，账号密码只会发送给 `localhost` 和私有 IP 地址，其他注册表必须使用 HTTPS。推送、安装和依赖都不接受带有账号密码的 `oci://` 地址。

如果注册表中已有该版本，`push` 会拒绝推送。使用 `--force`（`-f`）可以覆盖：

``` bash
teachart push demo-0.1.0.tgz oci://ghcr.io/me/charts --force
```

如果无法确认该版本是否存在（例如没有读取权限），`push` 也会停止。加上 `--force` 会跳过检查。检查不会锁定版本：两个人同时推送同一版本时，其中一方可能覆盖另一方。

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

打标签前，先合并 `.github/release-notes/vX.Y.Z.md`，内容以二级标题 `Highlights` 开头。文件名必须与标签一致，预发布版本也需要该文件。缺少该文件时发布会失败。

然后为要发布的提交打上 `vX.Y.Z` 标签并推送。标签中含有 `-`（例如 `v0.1.0-rc.1`）时会发布为预发布版本。发布说明中的 PR 列表仍由 GitHub 自动生成。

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
| `internal/query` | Git 和 Helm 来源查询版本时共用的辅助函数 |
| `pkg/app` | 默认值和 chart 初始文件 |
| `pkg/compose` | Docker Compose 客户端 |
| `pkg/convert` | 将 Kubernetes 资源转换为 Compose 项目 |
| `pkg/engine` | TeaChart 依赖管理、模板渲染和文件输出 |
| `pkg/helmchart` | 检测 chart 类型，定位、加载和渲染标准 Helm chart |
| `pkg/options` | 全局选项和 chart 选项 |
| `pkg/release` | 已部署 chart 的安装记录和历史版本 |
| `pkg/repo` | 用 `go-git` 管理 Git 仓库 |
| `pkg/values` | 供模板使用的 TeaChart 元数据 |
| `tests/data` | 测试数据 |

## 许可证

TeaChart 采用 MIT 许可证，并附加了排除 Forgejo 相关方的条款。
完整条款见 [LICENSE](LICENSE)。
