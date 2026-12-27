# CronJob

[English](../cronjobs.md) | 简体中文 | [日本語](../ja/cronjobs.md)

[返回首页](../../README.zh-CN.md)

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
