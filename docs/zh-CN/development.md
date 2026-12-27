# TeaChart 开发指南

[English](../development.md) | 简体中文 | [日本語](../ja/development.md)

[返回首页](../../README.zh-CN.md)

## 搭建开发环境

建议在 [Dev Container](../../.devcontainer/devcontainer.json) 中打开本仓库。
容器提供 Go 1.27 和 Docker-in-Docker，创建后会执行 `make deps`。
涉及安装 chart 的测试需要 Docker 守护进程处于运行状态。
手动搭建环境时，请安装 Go 1.27 的最新补丁版本、Docker、GNU make 和 Git。
[go.mod](../../go.mod) 要求的最低版本是 Go 1.27.0，但如果所用版本的标准库存在已知漏洞，`make checks` 运行的 `govulncheck` 可能会失败。
使用提供 `date`、`grep` 和 `cut` 的 shell，在仓库根目录中运行 `make deps`。

## 构建和测试

| 命令 | 作用 |
| --- | --- |
| `make deps` | 下载 Go 模块并安装开发工具。 |
| `make build` | 在仓库根目录构建 `teachart` 可执行文件。运行 `./teachart version` 验证。 |
| `make test` | 运行 Go 测试。用 `TEST_TAGS` 指定构建标签，`GOTESTFLAGS` 传递额外的 `go test` 选项，例如 `make test GOTESTFLAGS='-v -count=1'`。 |
| `make lint` | 运行 `golangci-lint`。 |
| `make lint-fix` | 运行 `golangci-lint` 并自动修复可以修复的问题。 |
| `make checks` | 运行 `make tidy`，检查 `go.mod` 和 `go.sum` 是否有变动，然后运行 `misspell` 和 `govulncheck`。 |
| `make tidy` | 使用 `go.mod` 中指定的兼容版本运行 `go mod tidy`。 |

## CI

每次提交拉取请求或向 `main` 推送时，[build-tests.yml](../../.github/workflows/build-tests.yml) 都会在 Ubuntu 上执行以下命令。提交拉取请求前，请在本地依次运行这些命令。

``` bash
make deps
make checks
make lint
make build
make test
```

以上命令属于 `build` 任务。该任务还会单独运行 `TestUpgradeHooksOnDocker`，如果此测试被跳过，任务会失败。在本地运行 `make test` 时，如果没有能运行 Linux 容器的 Docker 引擎，则会跳过此测试。`e2e-kind` 任务使用 [TeaChart/gitea](https://github.com/TeaChart/gitea) 的 `main` 分支，依次运行 `make kind-tools`、`make kind-up`、`make test-e2e-kind` 和 `make test-samples-roundtrip`，其中有任何测试被跳过时也会失败。在本地运行的方法见[使用 kind 测试](#使用-kind-测试)。

推送匹配 `v*.*.*` 的标签时，[release.yml](../../.github/workflows/release.yml) 依次运行 `make deps`、`make checks`、`make lint` 和 `make test`。全部通过后，GoReleaser 才会构建并发布六个平台压缩包和 `checksums.txt`。

## 发布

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

## 代码结构

| 目录 | 内容 |
| --- | --- |
| `cmd/teachart` | 命令行命令和选项 |
| `internal/query` | Git 和 Helm 来源查询版本时共用的辅助函数 |
| `pkg/app` | 默认值和 chart 初始文件 |
| `pkg/compose` | Docker Compose 客户端 |
| `pkg/convert` | 将 Kubernetes 资源转换为 Compose 项目 |
| `pkg/diff` | 为升级预览比较生成的文件，并遮盖敏感信息 |
| `pkg/engine` | TeaChart 依赖管理、模板渲染和文件输出 |
| `pkg/helmchart` | 检测 chart 类型，定位、加载和渲染标准 Helm chart |
| `pkg/options` | 全局选项和 chart 选项 |
| `pkg/release` | 已部署 chart 的安装记录和历史版本 |
| `pkg/repo` | 用 `go-git` 管理 Git 仓库 |
| `pkg/tohelm` | 将 Compose 项目转换为 Helm chart |
| `pkg/values` | 供模板使用的 TeaChart 元数据 |
| `pkg/xkube` | `x-kubernetes` 扩展字段 |
| `tests/data` | 测试数据 |
| `tests/docs` | 文档的链接检查和语言一致性检查 |
| `tests/e2e` | 在 kind 和 Docker 上测试转换后的 chart |
| `tests/internal` | 测试共用的端口转发辅助代码 |
| `tests/kind` | kind 集群的脚本和存储配置 |
| `tests/samples` | 样本 chart 的 values 文件及其 Compose、往返转换和 kind 测试 |

## 使用 kind 测试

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
| `make test-samples-roundtrip` | 将四个[样本](../../tests/samples/README.md)转换为 Compose 再转回 Helm，运行 `helm lint`。无需 Docker 或集群，缺少 Helm 时跳过 |
| `make test-e2e-samples` | 在 Compose 中运行 `gitea-default`、`gitea-ha`、`grafana` 和 `keycloak`，检查往返转换，再到 kind 中测试生成的 chart |
| `make test-e2e-samples SAMPLES=gitea-ha` | 仅运行 HA 样本。多个名称用逗号分隔 |
| `make kind-down` | 删除 `teachart` 集群 |

请在端口空闲的隔离主机上运行样本。样本使用公开测试凭据，端口可能发布到所有网络接口。
如果 Docker Hub 限制拉取频率，请先运行 `docker login`，再对样本清单中受影响的每个镜像运行 `docker pull IMAGE:TAG` 和
`kind load docker-image --name teachart IMAGE:TAG`。
