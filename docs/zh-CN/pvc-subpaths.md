# PVC 子目录

[English](../pvc-subpaths.md) | 简体中文 | [日本語](../ja/pvc-subpaths.md)

[返回首页](../../README.zh-CN.md)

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
