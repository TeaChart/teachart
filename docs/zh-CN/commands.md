# 命令一览

[English](../commands.md) | 简体中文 | [日本語](../ja/commands.md)

[返回首页](../../README.zh-CN.md)

运行 `teachart <command> -h` 查看所有选项。

| 命令 | 说明 |
| --- | --- |
| `teachart init` | 初始化一个 TeaChart chart |
| `teachart template REPO_NAME` | 在本地渲染模板 |
| `teachart convert CHART\|COMPOSE` | 将标准 Helm chart 转换为 Compose，或将 Compose 项目、TeaChart chart 转换为 Helm chart |
| `teachart lint [PATHS]` | 检查本地 chart |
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
