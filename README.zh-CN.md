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
- **分发与安装。** Compose 根据你提供的项目启动服务。使用 TeaChart 时，先用 `teachart repo add` 添加 Git 仓库，用 `teachart lint` 检查本地 chart，用 `teachart template` 预览，再运行 `teachart install` 启动服务并显示 `NOTES.txt` 中的说明（如有）。用 `teachart uninstall` 即可卸载。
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
解压后，将 `teachart`（Windows 上为 `teachart.exe`）放到 `PATH` 中的某个目录。压缩包中还包含 `LICENSE`、三种语言的 README 和 `docs/`。

如果要从源码构建，建议用 [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) 打开仓库，在仓库根目录运行以下命令。

``` bash
make build
```

将生成的可执行文件所在的目录加入 `PATH`，运行 `teachart version --short` 确认安装成功。

## 快速开始

需要 Docker 正在运行，且 `teachart` 已加入 `PATH`。两个示例各用一个新的空目录。`curl` 命令会一直等到页面有响应，需要 curl 7.71 或更高版本。版本较旧时，请在浏览器中刷新页面，直到能够打开。

### 从 TeaChart 仓库安装 Gitea

此 chart 仅支持 Linux 宿主机。它的 Actions runner 会挂载 Docker socket，因此能够访问宿主机的 Docker 守护进程。端口 3000（网页）和 2222（SSH）必须空闲，并会在所有网络接口上开放。

``` bash
mkdir gitea-demo && cd gitea-demo
teachart repo add gitea https://github.com/TeaChart/gitea
```

将以下内容保存为 `my-values.yaml`。把占位符换成两个不同的随机密码，只用字母和数字，例如用 `openssl rand -hex 16` 生成。请保留引号，并妥善保管此文件。

``` yaml
gitea:
  admin:
    password: "REPLACE_WITH_RANDOM_ADMIN_PASSWORD"
postgresql:
  auth:
    password: "REPLACE_WITH_RANDOM_DATABASE_PASSWORD"
```

``` bash
teachart install gitea -f my-values.yaml
curl --retry 30 --retry-all-errors --retry-delay 2 -fsS -o /dev/null http://127.0.0.1:3000
teachart status
```

Gitea 启动期间，`curl` 可能会提示连接被重置，`runner` 也可能在几秒内显示为正在重启。初始化完成后，`gitea-init` 和 `gitea-config` 会以退出码 0 结束。

打开 <http://127.0.0.1:3000>，用 `gitea_admin` 和你设置的管理员密码登录。要卸载，请在同一目录中运行：

``` bash
teachart uninstall
```

该命令会删除容器、网络和 `.teachart/`，保留 `gitea/`、`postgresql/` 和 `runner/` 中的数据、`my-values.yaml`、镜像和 Docker 匿名卷。加上 `-v` 可一并删除这些卷。`postgresql/` 和 `runner/` 归 root 所有，删除时需要 `sudo`。

### 从 Helm 仓库安装 podinfo

TeaChart 也能运行标准 Helm chart，无需 Kubernetes 集群。端口 9898 和 9999 必须空闲。`--publish-all` 会在所有网络接口上开放这两个端口。

``` bash
mkdir podinfo-demo && cd podinfo-demo
teachart install --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0 -p podinfo --publish-all
curl --retry 30 --retry-all-errors --retry-delay 2 -fsS http://127.0.0.1:9898
teachart status -p podinfo
```

打开 <http://127.0.0.1:9898>。`teachart status` 的 `PORTS` 列会显示已开放的端口。chart 输出的 `kubectl` 说明可以忽略。要卸载，请在同一目录中运行：

``` bash
teachart uninstall -p podinfo
```

该命令会删除容器、网络和 `.teachart/`，保留镜像和 Docker 匿名卷。加上 `-v` 可一并删除这些卷。省略 `-p` 时，`uninstall` 使用安装记录中的项目名。传入不同的名字会报错，且不改动任何内容。`status`、`upgrade` 和 `rollback` 默认使用目录名，因此在这里需要 `-p podinfo`。

## 文档

| 文档 | 内容 |
| --- | --- |
| [Git 仓库](docs/zh-CN/repositories.md) | 添加和更新 Git 仓库、版本的选择规则、一个仓库放多个 chart，以及仓库的存放位置。 |
| [安装和管理 chart](docs/zh-CN/usage.md) | 查看和安装 chart、Compose 选项、查看状态和日志、卸载，以及检查新版本。 |
| [升级与回滚](docs/zh-CN/upgrade-rollback.md) | 预览升级、查看历史版本，以及手动或自动回滚。 |
| [命令一览](docs/zh-CN/commands.md) | 全部命令和全局参数。 |
| [使用标准 Helm chart](docs/zh-CN/helm-charts.md) | chart 的类型和来源、用于 Helm chart 的命令，以及安装和升级 Job 的运行方式。 |
| [Helm 到 Compose 的转换](docs/zh-CN/helm-to-compose.md) | 端口、工作负载、卷、健康检查、副本和环境变量如何转换。 |
| [Ingress](docs/zh-CN/ingress.md) | 通过本机代理访问 Ingress 中的域名和路径，以及 TLS 和支持的注解。 |
| [PVC 子目录](docs/zh-CN/pvc-subpaths.md) | 使用 PVC `subPath` 的要求，以及把已有的旧数据移入子目录的步骤。 |
| [CronJob](docs/zh-CN/cronjobs.md) | CronJob 在 Compose 中如何按时运行，以及支持哪些字段。 |
| [将 Compose 转换为 Helm chart](docs/zh-CN/compose-to-helm.md) | 用 Compose 项目或 TeaChart chart 生成 Helm chart，以及 `x-kubernetes` 扩展字段。 |
| [不支持的 Helm 和 Kubernetes 特性](docs/zh-CN/unsupported.md) | 两个方向的转换中会跳过或改变的内容。 |
| [Chart 开发指南](docs/zh-CN/chart-development.md) | 创建 TeaChart chart、使用依赖和模板、在本地试用，以及推送到 OCI 注册表。 |
| [TeaChart 开发指南](docs/zh-CN/development.md) | 搭建开发环境，构建、测试（包括使用 kind 测试）和发布 TeaChart，以及代码结构。 |

## 许可证

TeaChart 采用 MIT 许可证，并附加了排除 Forgejo 相关方的条款。
完整条款见 [LICENSE](LICENSE)。
