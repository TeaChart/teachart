# Git 仓库

[English](../repositories.md) | 简体中文 | [日本語](../ja/repositories.md)

[返回首页](../../README.zh-CN.md)

## 添加和更新 Git 仓库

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

TeaChart `v0.1.0` 选择提交时间最晚的标签，因此从 `v0.1.0` 升级 TeaChart 后，默认选中的版本可能变化。安装时未指定版本的项目，下次执行 `teachart upgrade` 时也会受影响：可能换到更高的版本，也可能从预发布版回到正式版。可以用 `teachart diff` [预览变化](upgrade-rollback.md#预览升级)，或用 `--version` 固定版本：

``` bash
teachart diff
teachart upgrade --version v1.2.3
```

## 一个 Git 仓库放多个 chart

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

子目录中的 chart 也可以作为[依赖](chart-development.md#teachart-依赖)使用。

## 仓库的存放位置

仓库和 [Git 依赖](chart-development.md#teachart-依赖)的缓存都保存在当前用户的目录中，没有用于更改位置的选项。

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
