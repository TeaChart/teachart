# 安装和管理 chart

[English](../usage.md) | 简体中文 | [日本語](../ja/usage.md)

[返回首页](../../README.zh-CN.md)

## 查看和安装 chart

标准 Helm chart 和 TeaChart 自有格式的 chart 均支持 `show`、服务选择、安装记录、`status`、`list`、`logs`、`diff`、`upgrade`、`history` 和 `rollback`。
`show chart` 输出 `Chart.yaml`，`show values` 输出默认的 `values.yaml`。可以编辑副本，用 `--values`（`-f`）传给 `install`，也可以用 `--set` 覆盖个别值。
`show versions` 列出可以传给 `--version` 的版本，详见[检查新版本](#检查新版本)。
对于 Git 仓库中的 chart，`show chart`、`show values`、`template`、`convert`、`install`、`diff` 和 `upgrade` 都可以用 `--commit` 指定提交，其优先级高于 `--version`（`-v`）。需要认证时请再次传入认证选项。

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

## Compose 选项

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

## 管理已安装的项目

请保留临时目录（默认为工作目录下的 `.teachart`），其中存放着生成的 Docker Compose YAML 文件、安装记录和历史版本。
`install`、`upgrade` 或 `rollback` 每次成功后，都会将安装记录保存到 `<临时目录>/teachart-release.json`（默认为 `.teachart/teachart-release.json`，权限为 `0600`）。
记录包含 chart、版本或提交以及你传入的 values，不会保存通过认证选项传入的仓库凭据。

临时目录中的文件可能包含密码，因此 TeaChart 会将该目录的权限设为 `0700`。生成的文件保留各自的权限，例如 YAML 文件仍为 `0644`；阻止其他用户访问的是目录权限。
已有项目会在下一次 `install`、`upgrade` 或 `rollback` 时收紧权限。在此之前，可以自行运行 `chmod 700 .teachart`。如果使用了 `--temp-dir-name`，请改为对该选项指定的目录运行。
在 Windows 上，或在不支持 Unix 权限的挂载点上（例如默认配置下 WSL 中的 `/mnt/c`），`0700` 可能不起作用，访问由系统自身的权限控制。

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

`upgrade` 默认沿用安装记录中的 chart、版本或提交、服务选择和 values。使用 `--reset-values` 可在应用新值前丢弃已保存的 values。升级和回滚时 `--remove-orphans` 默认为 `true`。加上 `--dry-run` 只[预览变化](upgrade-rollback.md#预览升级)，不执行升级。
对于标准 Helm chart，它还会运行 chart 中的升级 Job（例如数据库迁移），见[钩子 Job](helm-charts.md#钩子-job)。

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

完整卸载时会一并删除安装记录和历史版本，加上 `--clean-temp=false` 也不例外。按服务名卸载时，两者都会保留。
省略 `-p` 时，这两种卸载都使用安装记录中的项目名。传入不同的名字会报错，且不改动任何内容。`status`、`upgrade` 和 `rollback` 等其他命令默认使用目录名。

``` bash
teachart uninstall
```

使用 `-h` 可以查看这里没有列出的其他选项。

## 检查新版本

`teachart show versions CHART` 列出 chart 的各个版本，`teachart status --check-updates` 检查已安装的 chart 有没有更新的版本。两者都只查询来源，不会执行升级，也不会改动仓库、安装记录或项目文件。

``` text
$ teachart show versions demo --devel
VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v1.0.5
v1.0.0
```

默认不显示预发布版，加上 `--devel` 才会列出。`CHART` 可以是任意一种 [chart 来源](helm-charts.md#chart-来源)，也可以改用 `--dir`。`show versions` 不接受 `--version`、`--commit` 和 `--chart-type`，传入会报错。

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

对于 Git 来源，`latest` 按[标签选择规则](repositories.md#添加和更新-git-仓库)从远端标签中选出。而不指定版本的 `install` 只看本地仓库已有的标签，要先运行 `teachart repo update` 才会选中新版本，`upgrade --version latest` 也是如此。提示的 `upgrade` 命令则不需要这一步。

对于[子目录中的 chart](repositories.md#一个-git-仓库放多个-chart)，这两个命令只考虑该 chart 的版本：有自己的标签时用自己的，没有时用仓库共用的版本标签。同一仓库中其他 chart 的新版本不会被当作更新。显示的版本不带目录名，可以原样传给 `--version`。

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
