# Git repositories

English | [简体中文](zh-CN/repositories.md) | [日本語](ja/repositories.md)

[Back to the homepage](../README.md)

## Add and update Git repositories

TeaChart manages Git repositories with `go-git`. Choose a valid directory name for `REPO_NAME`. Use `--force` (`-f`) to overwrite a repository in the [new location](#where-repositories-are-stored).

``` bash
teachart repo add REPO_NAME https://github.com/xxx/xxx
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

For private repositories, `repo add` and `repo update` accept `--username` (`-u`) and `--password` for HTTPS. For SSH, pass the key file with `--private-key` and its passphrase with `--password` if needed.
`repo update` fetches the default branch and all tags for the named repositories. Omit the names to update all repositories.

``` bash
teachart repo add demo https://example.org/team/demo.git --username USER --password TOKEN
teachart repo update demo --username USER --password TOKEN
teachart repo add web git@example.org:team/web.git --private-key ~/.ssh/id_ed25519
teachart repo update web --private-key ~/.ssh/id_ed25519 --password PASSPHRASE
teachart repo update
```

Without `--version` or `--commit`, or with `--version latest`, TeaChart selects a tag in this order:

1. The highest stable version.
2. If there is no stable version, the highest pre-release. For example, `v1.0.0-rc.2` is selected over `v1.0.0-rc.1`.
3. If no tag is a valid version, the tag with the latest commit time.

The `v` prefix is optional, and `v2` and `1.4` count as versions. Without `v`, a tag needs at least `major.minor`, so `20240105` does not count. Tags with other prefixes, such as `release-1.2.3`, do not count either.
Charts in subdirectories have [their own tag rules](#several-charts-in-one-git-repository).
To install a pre-release when a stable version exists, name its tag, for example `--version v2.1.0-rc.1`.

If there are no tags, TeaChart uses the default branch declared by the remote. If the remote declares no usable default branch, TeaChart uses `main` when it exists.
`repo update` also follows a change of the remote's default branch. Repositories added by older versions of TeaChart use `main` as the default branch until the next `repo update`.

`repo update` keeps local tags that were deleted on the remote. If the author withdraws the highest version, it stays selected until a higher one appears or you add the repository again with `teachart repo add REPO_NAME URL -f`.

TeaChart `v0.1.0` selected the tag with the latest commit time, so the default version may change after you upgrade TeaChart from `v0.1.0`. Projects installed without a version are affected at their next `teachart upgrade` too: they may move to a higher version, or from a pre-release back to a stable version. [Preview the change](upgrade-rollback.md#preview-an-upgrade) with `teachart diff`, or pin a version with `--version`:

``` bash
teachart diff
teachart upgrade --version v1.2.3
```

## Several charts in one Git repository

A chart can be at the repository root or in a subdirectory. For a subdirectory, write the repository name, `//` and the path. This works for TeaChart charts and standard Helm charts with `install`, `template`, `convert` and `show`.

``` bash
teachart repo add demo https://example.org/team/charts.git
teachart show chart demo//charts/web
teachart install demo//charts/web --version 1.2.0
```

If the repository root has no `Chart.yaml`, `repo add` and `repo update` list the charts found on the default branch in the form you can use, such as `demo//charts/web`. `repo update` then shows no `latest tag`, because one tag cannot stand for all charts. Using only the repository name, as in `teachart install demo`, fails and lists the same forms.

Each chart can have its own version tags, named `<directory name>-<version>`. The directory name is the last segment of the path: for `charts/web`, use `web-1.2.0` or `web-v1.2.0`. The version must be a full `x.y.z`. Without a version, TeaChart selects in this order:

1. The chart's own tags, if it has any: the highest stable version, then the highest pre-release.
2. Otherwise, version tags shared by the whole repository, such as `v1.2.0`, in the same order.
3. Otherwise, the latest commit of the default branch.

Tags of other charts are ignored. `--version 1.2.0` looks for `web-1.2.0` first, then `1.2.0`. You can also give the full tag, or select a commit with `--commit`. If the selected version does not contain the directory, the command fails.

- The directory name decides which tags belong to a chart, not the name in `Chart.yaml`.
- Give each chart directory a different last segment. `stable/web` and `beta/web` would share the `web-` tags, so their versions could not be told apart.
- An existing local path takes precedence. If the current directory contains `demo/charts/web`, `demo//charts/web` means that local directory. Installed projects are not affected: `upgrade` and `diff` use the recorded source.

Charts in subdirectories can also be used as [dependencies](chart-development.md#teachart-dependencies).

## Where repositories are stored

Repositories and the cache for [Git dependencies](chart-development.md#teachart-dependencies) are stored in the current user's directories. The location cannot be changed with a flag.

| System | Repositories | Git dependency cache |
| --- | --- | --- |
| Linux | `$XDG_DATA_HOME/teachart/repos`, by default `~/.local/share/teachart/repos` | `$XDG_CACHE_HOME/teachart/deps`, by default `~/.cache/teachart/deps` |
| macOS | `~/Library/Application Support/teachart/repos` | `~/Library/Caches/teachart/deps` |
| Windows | `%LOCALAPPDATA%\teachart\repos` | `%LOCALAPPDATA%\teachart\deps` |

On Linux, relative paths in these XDG variables are ignored. A repository added with `sudo` belongs to root, and ordinary users do not see it.

Older versions stored repositories in `repos` next to the executable. Those repositories keep working there and are not moved. These rules apply to repositories with the same name.

- `repo add` fails without `--force` if the old location has a repository with that name. With `--force`, it adds the repository to the new location and keeps the old one. TeaChart then uses the new one.
- If both locations have a repository with that name, `repo list` and `repo update` list and update only the new one, and print a warning with the path of the unused old one to standard error.
- `repo remove` removes the repository in use. After the new one is removed, the old one becomes active again and `repo remove` prints a notice.

If you cannot write to the old location, run `teachart repo add NAME URL --force` to add the repository to your own directory.
