# PVC sub-paths

English | [简体中文](zh-CN/pvc-subpaths.md) | [日本語](ja/pvc-subpaths.md)

[Back to the homepage](../README.md)

A `subPath` on a standalone PVC or a `volumeClaimTemplates` volume mounts that sub-directory of the volume. Several sub-paths, or a sub-path and the whole volume, can be mounted from the same volume.

Charts that use a PVC `subPath` need **Docker Engine 26.0 or later**. To run the converted project with `docker compose` directly, you also need **Docker Compose 2.26.0 or later**.
Compose 2.25.0 ignores the sub-path without an error and mounts the whole volume, so data ends up in the wrong place.
`teachart install` includes its own Compose, so the installed Compose version does not matter. Other charts have no new requirements.

Earlier versions of teachart mounted the whole volume for `volumeClaimTemplates` with a `subPath`, so the data is at the root of the volume. teachart never moves it:

- `teachart upgrade` keeps mounting the whole volume of such an installation and prints a warning. With `--strict` it fails.
- `teachart install` or `teachart upgrade` fails if a volume has data but none of the sub-directories that this release uses or used before. This can happen with a volume left by an uninstalled project, also when its service first starts in a later upgrade. The application does not start, and `teachart logs` shows the volume and the sub-directories.

To move the data into the sub-directory, follow these steps. The example uses project `demo`, claim `data` and `subPath: pgdata`. If several sub-paths of one claim shared the volume, sort the files into their sub-directories yourself.

1. Stop the project and find the volume name. Keep a copy of the install record, which contains your values, because uninstalling deletes it.
   Skip the `cp` command if the installation failed, because there is no record yet.

   ``` bash
   docker compose -p demo stop
   docker volume ls --filter label=com.docker.compose.project=demo
   cp .teachart/teachart-release.json demo-release.json
   ```

2. Back up the volume.

   ``` bash
   docker run --rm -v demo_data:/volume:ro -v "$PWD":/backup alpine:3.25.1 tar -czf /backup/demo_data.tar.gz -C /volume .
   ```

3. Move the data. Set `DIR` to the `subPath`, which can be nested, such as `a/b`. The command stops without changes if the sub-directory already exists. It gives the new directory the owner and mode of the volume root and lists the result.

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

   If a move fails, the command stops and the data moved so far stays in `.teachart-moving` on the volume. Fix the reported cause and run the same command again to continue. Do not go on to step 4 before it succeeds.

4. Uninstall **without** `--volumes`, which would delete the data, and install again with the same chart version and values.

   ``` bash
   teachart uninstall -p demo
   teachart install ./mychart -p demo -f values.yaml
   ```
