# PVC のサブディレクトリ

[English](../pvc-subpaths.md) | [简体中文](../zh-CN/pvc-subpaths.md) | 日本語

[ホームページに戻る](../../README.ja.md)

単独の PVC や `volumeClaimTemplates` のボリュームで `subPath` を使うと、ボリューム内の該当するサブディレクトリをマウントします。同じボリュームから複数のサブディレクトリをマウントすることも、サブディレクトリとボリューム全体を併用することもできます。

PVC の `subPath` を使うチャートには **Docker Engine 26.0 以降**が必要です。変換後のプロジェクトを `docker compose` で直接実行する場合は、**Docker Compose 2.26.0 以降**も必要です。
Compose 2.25.0 はエラーを出さずにサブディレクトリの指定を無視し、ボリューム全体をマウントするため、データが誤った場所に書き込まれます。
`teachart install` は内蔵の Compose を使うので、インストール済みの Compose のバージョンは影響しません。その他のチャートに新しい要件はありません。

以前のバージョンの teachart は、`subPath` のある `volumeClaimTemplates` でもボリューム全体をマウントしていたため、データはボリュームのルートにあります。teachart がデータを自動で移動することはありません。

- `teachart upgrade` は、このような既存のインストールではボリューム全体のマウントを続け、警告を表示します。`--strict` を付けると失敗します。
- ボリュームにデータがあるのに、このリリースが現在使用しているサブディレクトリも以前使用していたサブディレクトリも一つもない場合、`teachart install` や `teachart upgrade` は失敗します。アンインストールしたプロジェクトのボリュームが残っていると起こることがあり、そのサービスが後のアップグレードで初めて起動する場合も同様です。アプリケーションは起動せず、`teachart logs` にボリューム名とサブディレクトリが表示されます。

データをサブディレクトリに移すには、次の手順に従います。例ではプロジェクト名を `demo`、クレーム名を `data`、`subPath` を `pgdata` としています。同じクレームの複数の `subPath` がボリューム全体を共有していた場合は、ファイルを各サブディレクトリに手作業で振り分けてください。

1. プロジェクトを停止し、ボリューム名を調べます。設定値を含むインストール記録はアンインストール時に削除されるため、コピーしておきます。
   インストールに失敗した場合は、まだ記録がないので `cp` コマンドは不要です。

   ``` bash
   docker compose -p demo stop
   docker volume ls --filter label=com.docker.compose.project=demo
   cp .teachart/teachart-release.json demo-release.json
   ```

2. ボリュームをバックアップします。

   ``` bash
   docker run --rm -v demo_data:/volume:ro -v "$PWD":/backup alpine:3.25.1 tar -czf /backup/demo_data.tar.gz -C /volume .
   ```

3. データを移動します。`DIR` には `subPath` の値を指定します。`a/b` のような入れ子のパスも使えます。サブディレクトリがすでに存在する場合は、何も変更せずに停止します。新しいディレクトリにはボリュームのルートと同じ所有者とモードを設定し、最後に結果を一覧表示します。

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

   移動に失敗するとコマンドは停止し、移動済みのデータはボリューム内の `.teachart-moving` に残ります。表示された原因を解消してから同じコマンドを再実行すると、続きから処理します。成功するまで手順 4 に進まないでください。

4. `--volumes` を**付けずに**アンインストールします。付けるとデータが削除されます。その後、同じバージョンのチャートと同じ設定値で再インストールします。

   ``` bash
   teachart uninstall -p demo
   teachart install ./mychart -p demo -f values.yaml
   ```
