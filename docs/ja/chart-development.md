# チャート開発者向けガイド

[English](../chart-development.md) | [简体中文](../zh-CN/chart-development.md) | 日本語

[ホームページに戻る](../../README.ja.md)

## チャートを作成する

プロジェクトディレクトリで `teachart init -n NAME`（または `--name NAME`）を実行します。名前には ASCII の英数字、ピリオド、アンダースコア、ハイフンを 1～250 文字使えます。
生成先に同名のファイルがある場合、TeaChart は警告を表示して上書きします。

``` bash
teachart init -n demo
```

| パス | 用途 |
| --- | --- |
| `demo/Chart.yaml` | チャートのメタデータ。`init` が名前と説明を設定し、`version` と `appVersion` の初期値を `0.0.1` にします。TeaChart チャートとして自動判定させるには `apiVersion` を省略してください。 |
| `demo/values.yaml` | テンプレートのデフォルト値。`image` の初期値は `nginx:alpine` です。 |
| `demo/templates/NOTES.txt` | ユーザー向けの案内。インストールに成功すると、レンダリングした内容が表示されます。 |
| `demo/templates/compose.yaml` | `web` サービスのイメージに `.Values.image` を使う Compose テンプレート。 |

## TeaChart の依存関係

依存先の TeaChart チャートを `Chart.yaml` に記述します。TeaChart は `charts/` 内のコピーを優先し、不足している依存関係をメモリ上で補います。

```yaml
dependencies:
  - name: cache
    repository: file://../cache
    condition: cache.enabled
  - name: worker
    repository: git+https://example.org/team/worker.git
    version: v1
```

`file://` のパスは依存関係を宣言したチャートのディレクトリを基準にします。Helm リポジトリ（`http://`、`https://`）と `oci://` ではセマンティックバージョンの制約を使えます。
`git+https://`、`git+ssh://`、`git+file://` でリポジトリのアドレスだけを書くと、ルートにあるチャートを使います。`version` には正確なタグ名を指定し、存在しないタグはエラーになります。省略するか `latest` を指定すると、[リポジトリと同じ規則](repositories.md#git-リポジトリの追加と更新)でタグを選びます。優先順は、最も高い安定版、最も高いプレリリース、コミット日時が最も新しいタグです。タグがなければデフォルトブランチの最新コミットを使います。安定版がある場合にプレリリースを使うには、`version` にそのタグを指定します。対象になるのは、リモートに現在あるタグだけです。Git の依存関係では `Chart.lock` を無視します。

この例では `cache.enabled` を `false` にすると、キャッシュサービスを除いて親チャートをレンダリングできます。

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

サブディレクトリのチャートを使うには、Git アドレスの後ろに `//` とパスを付けます。この場合の `version` は[複数のチャートを置く場合のタグ規則](repositories.md#1-つの-git-リポジトリに複数のチャートを置く)に従うため、次の例の `1.2.0` では、まず `worker-1.2.0` を探します。

```yaml
dependencies:
  - name: worker
    repository: git+https://example.org/team/charts.git//charts/worker
    version: 1.2.0
```

`name` は依存先の `Chart.yaml` にある名前と一致させてください。同じリポジトリのチャート同士は `file://` で依存できます。`charts/worker` に `file://../db` と書くと、同じコミットの `charts/db` を読み込みます。
Git アドレスのパスに最初に現れる `//` は、常にこの区切りとして扱われます。以前から使っているアドレスのリポジトリパスに余分なスラッシュがあれば、取り除いてください。

依存先の TeaChart チャートを Helm リポジトリで公開する場合は、`Chart.yaml` をそのまま保持する `teachart package` でパッケージ化します。`helm package` は使わないでください。`apiVersion: v1` を追加するため、TeaChart はそのパッケージを標準の Helm チャートとみなし、読み込みを拒否します。
`file://` の依存関係は、パッケージ化する前に `charts/` に置いてください。置かないとパッケージ化に失敗します。

``` bash
teachart package ./cache
helm repo index .
```

OCI レジストリで公開する場合は、[OCI レジストリへのプッシュ](#oci-レジストリへのプッシュ)を参照してください。

## 設定値とテンプレート

例として、BusyBox でページを配信してみます。`demo/values.yaml` の既存の `image` の値を次のように変更します。

``` yaml
image: busybox:1.37
```

ユーザーは `-f` や `--set` でデフォルト値を上書きできます。レンダリング前にマージ後の値を検証するには、`demo/values.schema.json` に JSON スキーマを記述します。
たとえば、次のスキーマでは `image` が文字列である必要があるため、`--set image=123` を指定すると検証に失敗します。

``` json
{"type": "object", "properties": {"image": {"type": "string"}}}
```

TeaChart は Helm のテンプレートエンジンを使います。`.Chart` の代わりに `.TeaChart` を使ってください。

| フィールド | 値 |
| --- | --- |
| `.TeaChart.Name`, `.TeaChart.Version`, `.TeaChart.AppVersion`, `.TeaChart.Description` | Helm の `chart.Metadata` を通して参照できる `Chart.yaml` のフィールド。 |
| `.TeaChart.ProjectName` | Compose のプロジェクト名。デフォルトはプロジェクトディレクトリのパスの最後の要素です。 |
| `.TeaChart.ProjectDir` | プロジェクトディレクトリ。デフォルトは現在の作業ディレクトリです。 |
| `.TeaChart.TempDir` | プロジェクトディレクトリに `--temp-dir-name`（デフォルトは `.teachart`）を連結したパス。`lint` で TeaChart チャートを検査するときと、`convert` で Helm チャートに変換するときは、システムの一時ディレクトリにレンダリングします。 |
| `.TeaChart.IsRoot` | ルートチャートの場合は `true`。 |

マージ後の値は `.Values`、チャートに同梱した追加ファイルは `.Files`、現在のテンプレートの名前とベースパスは `.Template` で参照できます。
レンダラーは `.Release`、`.Capabilities`、`.Subcharts` も定義します。TeaChart では `.Release` と `.Capabilities` は未設定で、サブチャートのサポートも限定的です。

プロジェクトディレクトリから、起動スクリプト用のディレクトリを作成します。

``` bash
mkdir -p demo/templates/scripts
```

起動スクリプトを `demo/templates/scripts/start.sh` として保存します。

``` sh
#!/bin/sh
set -eu
mkdir -p /www
echo 'Hello from {{ .TeaChart.Name }}' > /www/index.html
exec httpd -f -p 8080 -h /www
```

生成された `demo/templates/compose.yaml` を次のように編集して、スクリプトをマウントして実行し、ポート 8080 を公開します。
`printf` を使って `.TeaChart.TempDir` からボリュームのマウント指定全体を組み立てます。
その結果を `quote` に渡すと、YAML の解析後もパス内のバックスラッシュ、二重引用符、アポストロフィが保持されます。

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

TeaChart は空でないレンダリング結果を、`templates/` からの相対パスを保ったまま、プロジェクトディレクトリの `.teachart/` に保存します。
たとえば、`templates/scripts/start.sh` は `.teachart/scripts/start.sh` になります。

- レンダリング後に内容のある `.yaml` と `.yml` ファイルはすべて、設定ファイルとして Docker Compose に渡されます。
- `.sh` ファイルはモード `0755`、その他のファイルは `0644` で作成します。
- 一時ディレクトリ全体ではなく、特定のファイルまたはサブディレクトリをマウントしてください。一時ディレクトリのモードは `0700` なので、ホストのユーザーと異なる非 root ユーザーで動くコンテナからは読み取れません。
- 共通のテンプレート定義には `_helpers.tpl` など、名前が `_` で始まるファイルを使います。これらの部分テンプレートは個別のファイルとして出力されません。
- プロジェクト内の別のサブディレクトリに保存するには、`--temp-dir-name .gen` のように単一のディレクトリ名を指定します。アンインストール時にも同じ名前を指定してください。

## ローカルでチャートを試す

`demo/` の親ディレクトリで次のコマンドを実行します。`teachart template` はレンダリング結果を表示します。ディスクに保存するには `--save` を追加します。
`teachart lint` は厳格モードでレンダリングし、Compose の設定を検査します。
検査の対象はローカルのチャートだけで、`--version`、`--commit`、`--private-key` は指定できません。特定のバージョンを検査するには、先にそのバージョンをチェックアウトまたはダウンロードしてから、そのパスを渡します。

``` bash
teachart template --dir ./demo
teachart lint ./demo
```

`--dir` を使うと、`teachart repo add` を実行せずにローカルのチャートをインストールできます。
<http://127.0.0.1:8080/> を開いて `Hello from demo` と表示されることを確認し、同じプロジェクトディレクトリで `teachart uninstall` を実行します。

``` bash
teachart install --dir ./demo
```

## OCI レジストリへのプッシュ

チャートをパッケージ化し、レジストリにログインしてからアーカイブをプッシュします。TeaChart はアーカイブから名前とバージョンを読み取り、アドレスに付け加えます。この例では `ghcr.io/me/charts/demo:0.1.0` が作成されます。成功すると、`push` は完全なアドレスとダイジェストを表示します。

``` bash
teachart package ./demo
docker login ghcr.io
teachart push demo-0.1.0.tgz oci://ghcr.io/me/charts
```

バージョンは `0.1.0` のように `x.y.z` の形で省略せずに指定する必要があります。`package` は `1.0` も受け付けますが、`push` は受け付けません。`push` の対象は TeaChart チャートだけです。標準の Helm チャートには `helm push` を使ってください。

プッシュしたチャートは、`oci://` アドレスからインストールできます。

``` bash
teachart install oci://ghcr.io/me/charts/demo --version 0.1.0
```

`Chart.yaml` で依存関係として宣言することもできます。この場合、アドレスにチャート名は含めません。

```yaml
dependencies:
  - name: demo
    repository: oci://ghcr.io/me/charts
    version: 0.1.0
```

認証には `docker login` を推奨します。`push` では `--username`（`-u`）と `--password` も使えますが、指定したパスワードがシェルの履歴に残ります。暗号化されていない HTTP では、認証情報は `localhost` とプライベート IP アドレスにのみ送信されます。それ以外のレジストリには HTTPS が必要です。認証情報を含む `oci://` アドレスは、プッシュ、インストール、依存関係のいずれでも拒否されます。

同じバージョンがすでにレジストリにある場合、`push` はプッシュを拒否します。上書きするには `--force`（`-f`）を指定します。

``` bash
teachart push demo-0.1.0.tgz oci://ghcr.io/me/charts --force
```

読み取り権限がないなどの理由でバージョンの有無を確認できない場合も、`push` は中止します。`--force` を付けると確認を省略します。この確認はバージョンをロックするものではありません。2 人が同じバージョンを同時にプッシュすると、一方が他方を上書きすることがあります。
