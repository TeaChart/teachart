# Chart 开发指南

[English](../chart-development.md) | 简体中文 | [日本語](../ja/chart-development.md)

[返回首页](../../README.zh-CN.md)

## 创建 chart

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

## TeaChart 依赖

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
使用 `git+https://`、`git+ssh://` 或 `git+file://` 时，只写仓库地址表示使用仓库根目录的 chart。`version` 精确匹配标签名，标签不存在则报错。省略或填写 `latest` 则按[与仓库相同的规则](repositories.md#添加和更新-git-仓库)选择标签：依次为最高的正式版、最高的预发布版、提交时间最晚的标签。没有标签时使用默认分支的最新提交。已有正式版时，如需使用预发布版，请在 `version` 中填写其标签。只考虑远端现有的标签。Git 依赖忽略 `Chart.lock`。

在本例中，将 `cache.enabled` 设为 `false` 即可在渲染父 chart 时排除缓存服务。

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

chart 在子目录中时，在 Git 地址后加上 `//` 和路径。此时 `version` 遵循[多 chart 仓库的标签规则](repositories.md#一个-git-仓库放多个-chart)，因此下例中的 `1.2.0` 会先找 `worker-1.2.0`：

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

## 配置值和模板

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
- 请挂载具体的文件或子目录，不要挂载整个临时目录。该目录的权限为 `0700`，如果容器以非 root 用户运行，且该用户与主机用户不同，就无法读取。
- 将共用模板定义放在文件名以 `_` 开头的文件中，例如 `_helpers.tpl`。这些局部模板不会单独生成文件。
- 要将文件保存到项目下的其他子目录，请指定单个目录名，例如 `--temp-dir-name .gen`。卸载时使用相同的目录名。

## 在本地试用 chart

在 `demo/` 的父目录中运行以下命令。`teachart template` 会显示渲染后的文件，加上 `--save` 即可写入磁盘。
`teachart lint` 会以严格模式渲染并检查 Compose 配置。
它只检查本地 chart，不接受 `--version`、`--commit` 和 `--private-key`。要检查某个版本，请先检出或下载该版本，再传入其路径。

``` bash
teachart template --dir ./demo
teachart lint ./demo
```

用 `--dir` 可以直接安装本地 chart，无需先运行 `teachart repo add`。
打开 <http://127.0.0.1:8080/> 即可看到 `Hello from demo`，然后在同一项目目录中运行 `teachart uninstall` 卸载。

``` bash
teachart install --dir ./demo
```

## 推送 chart 到 OCI 注册表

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
