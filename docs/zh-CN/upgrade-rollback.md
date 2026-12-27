# 升级与回滚

[English](../upgrade-rollback.md) | 简体中文 | [日本語](../ja/upgrade-rollback.md)

[返回首页](../../README.zh-CN.md)

## 预览升级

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

## 历史版本与回滚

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
无论是 `rollback` 还是自动回滚，都不运行[钩子 Job](helm-charts.md#钩子-job)，其他服务也不等待它们。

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
