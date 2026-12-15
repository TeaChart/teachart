# TeaChart

[English](README.md) | [简体中文](README.zh-CN.md) | 日本語

TeaChart は、アプリケーションを [Docker Compose](https://github.com/docker/compose) で再利用できるチャートにまとめるツールです。

本プロジェクトは開発中のため、今後、互換性のない変更が入ることがあります。

## なぜ TeaChart が必要か

Kubernetes では、リソースを YAML マニフェストで記述します。各チームは同じ [Helm](https://github.com/helm/helm) チャートから、それぞれの環境に合ったマニフェストを生成できます。
Docker Compose にとっての TeaChart は、Kubernetes にとっての Helm に相当します。Compose ファイルは個々のデプロイの構成を記述し、チャートはそのファイルを生成するテンプレートとデフォルト値をひとまとめにします。

- **パラメーター化。** Compose は `${VAR}`、`${VAR:-default}`、`profiles`、`include`、`extends` に対応していますが、汎用的なテンプレート機能はありません。TeaChart では Helm の条件分岐、ループ、再利用可能なヘルパーテンプレートで、サービスを丸ごと構成に含めるかどうかを切り替えたり、似た設定を繰り返し生成したりできます。
- **環境ごとの設定。** コピーした Compose ファイルを直接編集すると、配布元の変更を取り込みにくくなります。TeaChart では作者がテンプレートを管理し、利用者は互換性のあるチャートを再インストールするときに `-f` で自分の `values.yaml` を再利用できます。
- **入力の検証。** Compose の環境変数には、アプリケーション設定を検証するスキーマが組み込まれていません。チャートでは `values.yaml` にデフォルト値を記載し、必要に応じて `values.schema.json` でレンダリング前に型の誤りを検出できます。
- **関連ファイル。** Compose は設定ファイルやスクリプトをマウントできます。TeaChart は同じ値を使って Compose ファイル、アプリケーションの設定ファイル、初期化スクリプトをレンダリングします。
- **配布とインストール。** Compose は利用者が用意したプロジェクトからサービスを起動します。TeaChart では `teachart repo add` で Git リポジトリを追加し、`teachart lint` でチャートを検査し、`teachart template` で結果をプレビューできます。`teachart install` でサービスを起動すると、`NOTES.txt` があれば案内が表示されます。削除には `teachart uninstall` を使います。
- **Helm チャートの再利用。** Compose は Helm チャートを直接読み込めません。Kubernetes クラスターがなくても、`teachart convert` で Compose プロジェクトを生成したり、`teachart install` で直接起動したりできます。

| Docker Compose | TeaChart |
| --- | --- |
| 変数の展開、プロファイル、ファイルの再利用 | 条件分岐、ループ、ヘルパーテンプレート |
| 直接編集または上書き用ファイル | 共有テンプレートと利用者の設定を分離 |
| 環境変数 | 明示されたデフォルト値と任意のスキーマ検証 |
| 既存のファイルをマウント | 設定ファイルとスクリプトをまとめてレンダリング |
| 用意したプロジェクトを起動 | チャートの取得、検査、プレビュー、インストール、アンインストール |
| Compose プロジェクトを入力に使用 | 標準の Helm チャートにも対応 |

### 例：1 つの Gitea チャートで 2 通りのデータベース構成を使う

Compose でデータベースを切り替える方法の一つは、上書き用のファイルを用意することです。同じ `gitea` チャートを使う場合は、2 つの `values.yaml` を使い分けます。

付属の PostgreSQL サービスを使う場合は、次のように設定します。

```yaml
postgresql:
  enabled: true
```

外部の PostgreSQL を使う場合は、`gitea.config` のデータベース設定に種類、ホスト（例 `db.example.org:5432`）、データベース名、認証情報を指定します。次の設定は付属のサービスを無効にするだけです。

```yaml
postgresql:
  enabled: false
```

**TeaChart が不要な場合** 自分のマシンだけで 1 つか 2 つのサービスを動かし、構成をほかの人と共有する予定がなければ、Compose だけを使うほうが簡単です。

## インストール

現在は開発中のため、ビルド済みのバイナリは配布していません。
ビルド環境を自分で用意せずに済む [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) の利用をおすすめします。

ターミナルで次のコマンドを実行して、バイナリをビルドします。

``` bash
make build
```

最後に、実行ファイル `teachart` があるディレクトリを `PATH` に追加すれば準備完了です。

## 使い方

### ユーザー向けガイド

まずリポジトリを追加します。すべてのリポジトリは `go-git` で管理され、
実行ファイルのインストール先にある `repos` フォルダーに保存されます。

``` bash
# add teachart repository, NAME will be the folder name.
# So disallowed characters in folder name, can not be used here
teachart repo add REPO_NAME https://github.com/xxx/xxx
# if the repo folder already exists, you can add --force/-f flag to overwrite it.
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

これで、追加したリポジトリのチャートをインストールできます。
インストールの前に、チャートで変更できる設定値を確認してください。
各項目にはデフォルト値がありますが、多くの場合、一部を上書きする必要があります。
たとえば、データベースのユーザー名やパスワードです。必要に応じて独自の `values.yaml` を作成し、
次のように `--values/-f` で指定します。

``` bash
teachart install REPO_NAME -f PATH_TO_VALUES_YAML
```

チャートに変更したい設定項目が用意されていない場合もあります。
`--set` を使うと Docker Compose の設定を変更できます。

``` bash
teachart install REPO_NAME --set xxx.xxx.xxx=xxx
```

生成された Docker Compose の YAML ファイルが入っている一時ディレクトリ（デフォルトは作業ディレクトリの `.teachart`）は削除しないでください。
`install` が成功すると、インストール記録も `<一時ディレクトリ>/teachart-release.json`（デフォルトは `.teachart/teachart-release.json`、パーミッションは `0600`）に保存されます。
記録にはチャート、バージョンまたはコミット、ユーザーが指定した values が含まれます。認証オプションで渡したリポジトリの認証情報は保存されません。

`status` と `upgrade` はこの記録を参照します。次の例では、デプロイの状態を確認してから指定したバージョンにアップグレードします。

``` bash
teachart status
teachart upgrade --version 1.2.3
```

すべてのサービスをアンインストールすると、インストール記録も削除されます。

``` bash
teachart uninstall
```

ここで紹介していないオプションは `-h` で確認できます。

#### コマンド一覧

すべてのオプションを確認するには `teachart <command> -h` を実行します。

| コマンド | 説明 |
| --- | --- |
| `teachart init` | TeaChart チャートを初期化します。 |
| `teachart template REPO_NAME` | テンプレートをローカルでレンダリングします。 |
| `teachart convert CHART` | 標準の Helm チャートを Docker Compose プロジェクトに変換します。 |
| `teachart lint [PATHS]` | チャートを検査します。 |
| `teachart repo` | チャートリポジトリの追加、削除、一覧表示を行います。 |
| `teachart repo add NAME URL` | チャートリポジトリを追加します。 |
| `teachart repo list` | すべてのチャートリポジトリを一覧表示します。 |
| `teachart repo remove NAME` | チャートリポジトリを削除します。 |
| `teachart install REPO_NAME` | チャートをインストールします。 |
| `teachart status` | 現在のプロジェクトのチャート、バージョン、各サービスの状態を表示します。 |
| `teachart list` (`ls`) | このマシンで TeaChart がデプロイしたプロジェクトを一覧表示します。 |
| `teachart logs [SERVICE...]` | すべてのサービスまたは指定したサービスの Compose ログを表示します。`-f`、`-n`、`--since`、`--until`、`-t`、`--no-color`、`--no-log-prefix` は `docker compose logs` と同じように使えます。 |
| `teachart upgrade [SERVICE...]` | 新しいバージョンまたは values で再レンダリングして再デプロイします。省略したオプションはインストール記録の設定を引き継ぎます。`--reset-values` で保存済みの values を破棄できます。`--remove-orphans` のデフォルトは `true` です。 |
| `teachart uninstall` (`del`, `delete`, `un`) | デプロイしたアプリケーションをアンインストールします。 |
| `teachart version` | バージョン情報を表示します。 |
| `teachart help [command]` | 指定したコマンドのヘルプを表示します。 |
| `teachart completion` | 指定したシェルの補完スクリプトを生成します。 |
| `teachart completion bash` | bash の補完スクリプトを生成します。 |
| `teachart completion fish` | fish の補完スクリプトを生成します。 |
| `teachart completion powershell` | PowerShell の補完スクリプトを生成します。 |
| `teachart completion zsh` | zsh の補完スクリプトを生成します。 |

| グローバルオプション | 説明 |
| --- | --- |
| `-q, --quiet` | ログレベルを warn に設定します。 |
| `--debug` | ログレベルを debug に設定し、--quiet/-q を無効にします。 |
| `--log-level string` | ログレベルを設定します。デフォルトは "info" です。--debug または --quiet/-q を指定すると無視されます。 |
| `--project-directory string` | Docker Compose のプロジェクトディレクトリです。 |
| `-p, --project-name string` | Docker Compose のプロジェクト名です。Helm のリリース名にも使います。 |
| `--temp-dir-name string` | 生成した Docker Compose ファイルの一時保存先です。デフォルトは `".teachart"` です。 |
| `-h, --help` | teachart のヘルプを表示します。 |

### 標準の Helm チャートを使う

`teachart` では、TeaChart 独自のチャートに加えて、標準の Helm チャートも使えます。
Helm のエンジンでチャートをレンダリングし（結果は `helm template` と同じです）、
Kubernetes リソースを Docker Compose プロジェクトに変換します。
必要なのは Docker だけで、`helm` の実行ファイルや Kubernetes クラスターは不要です。

#### チャートの種類

`Chart.yaml` に `apiVersion` フィールドがあれば、標準の Helm チャートとして扱います。
それ以外は、上で説明した TeaChart チャートとして扱います。
`install`、`template`、`convert` では、`--chart-type auto|helm|teachart`（デフォルトは `auto`）で種類を指定できます。
誤った種類を指定すると、チャートの種類を確認するよう促すエラーが表示され、コマンドが失敗します。

#### チャートの取得元

``` bash
# local directory or .tgz file
teachart convert ./mychart
teachart convert ./mychart-0.1.0.tgz
# Helm repository, --version is a version constraint (latest by default)
teachart convert --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0
# OCI registry
teachart convert oci://ghcr.io/stefanprodan/charts/podinfo --version 6.5.0
# git repository added by `teachart repo add` (existing behaviour)
teachart install REPO_NAME
```

- 引数がローカルに存在するパスなら、常にそのパスを使います。
  同名の Git リポジトリを使うには、`./` を付けずにリポジトリ名だけを指定し、
  現在のディレクトリに同名のディレクトリがないことを確認してください。
- `--repo` と `oci://` アドレスは併用できません。
- `--username` と `--password` は、Helm リポジトリと OCI レジストリのどちらにも使えます。
  OCI では、`helm registry login` や `docker login` で保存した認証情報も使います。
- 依存するサブチャートは `charts/` ディレクトリから読み込みます。
  `Chart.yaml` に宣言されている未取得の依存関係は、
  `helm dependency build` と同様に自動で取得します。`condition` と `tags` の動作は Helm と同じです。

#### コマンド

``` bash
# write compose.yaml and files/ to ./demo-compose (or the directory given by -o)
teachart convert ./mychart -p demo
teachart convert ./mychart -p demo -o ./out --force
# print the compose YAML, or the rendered Kubernetes manifests
teachart template ./mychart -p demo
teachart template ./mychart -p demo --show-manifests
# run and remove the chart as a compose project
teachart install ./mychart -p demo --publish-all
teachart uninstall -p demo
# convert without starting containers, and report everything that is skipped
teachart lint ./mychart -p demo
```

- `convert` は `compose.yaml` を書き出し、そこから参照する設定ファイルやシークレットを `compose.yaml` と同じ階層の `files/` ディレクトリに保存します。
  ディレクトリごと任意の場所にコピーし、`docker compose up` で起動できます。
  デフォルトの出力先は `./<release>-compose` です。
  出力先がすでに存在し、空でない場合は、`--force` を指定しない限り失敗します。
  警告は標準エラー出力に、出力先のディレクトリは標準出力の最終行に表示されます。
- `-p/--project-name` は Helm のリリース名と Compose のプロジェクト名の両方を指定します。
  `--namespace`（デフォルトは `default`）と `--kube-version` は、それぞれ `.Release.Namespace` と `.Capabilities.KubeVersion` を設定します。
- `--strict` を指定すると、リソースやフィールドが一つでもスキップされた場合にゼロ以外の終了コードで終了します。ファイルの書き込みやサービスの起動は行いません。
- `--set`、`--set-string`、`--set-file`、`--set-json`、`--set-literal`、`-f` は通常どおり使えます。
  設定値は `values.schema.json` に従って検証されます。
- `install` は結果を `.teachart` に書き込み、`docker compose up` を実行します。
  インストール後に `NOTES.txt` が表示されます。`uninstall` の使い方は TeaChart チャートと同じです。
- 変換後のプロジェクトは、書き込みや起動の前に Compose のローダーで検証されます。

#### ポートの公開

- `NodePort` と `LoadBalancer` のサービスはホストにポートを公開します。
  ホスト側のポートには `nodePort` があればその値を、なければ `port` を使います。コンテナ側のポートは `targetPort` です。
- `ClusterIP` サービスのポートはデフォルトでは公開されません。`--publish-all` を指定すると、
  `port:targetPort` の形式で公開されます。
- ヘッドレスサービス（`clusterIP: None`）はネットワークエイリアスだけを追加します。
- 各サービスは、選択したワークロードに対応する Compose サービスに `<svc>`、`<svc>.<namespace>`、`<svc>.<namespace>.svc`、
  `<svc>.<namespace>.svc.cluster.local` の各エイリアスを追加します。
  これにより、チャート内の Kubernetes サービスのアドレスを Compose ネットワーク内で名前解決できます。
- エイリアスではポートを変更できません。`port` と `targetPort` が異なる場合、
  他のコンテナは `targetPort` に接続する必要があります。この場合は警告が表示されます。
- 複数のサービスが同じホストポートを公開すると、競合するポートの一覧が警告として表示されます。
  起動に失敗するかどうかは `docker compose up` が判断します。

#### 対応関係

| Kubernetes のリソースまたはフィールド | Compose への変換結果 |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | コンテナごとに 1 サービス。サービス名はコンテナが一つなら `<workload>`、複数なら `<workload>-<container>`。`replicas` は `deploy.replicas` に変換（複数レプリカの StatefulSet は 1 レプリカだけ起動し、警告を表示） |
| DaemonSet | 1 レプリカのサービス。警告を表示 |
| Job, `pre-install` / `post-install` フックの Job | `restart: "no"` を設定したサービス。ほかのサービスは `depends_on` で `pre-install` Job に依存し、条件は `service_completed_successfully` |
| CronJob | 警告を表示してスキップ |
| initContainers | 独立したサービス `<workload>-init-<container>`。メインコンテナは `service_completed_successfully` を条件にこのサービスに依存 |
| image、command/args、env（ConfigMap/Secret の `valueFrom` と `envFrom` を含む）、workingDir、securityContext runAsUser/runAsGroup、privileged、capabilities | 対応する Compose フィールド。env が参照する値は変換時に解決し、平文で書き込み |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe (exec) | `healthcheck`。イメージに curl や nc が含まれない場合があるため、`httpGet` と `tcpSocket` のプローブは警告を表示してスキップ |
| Service | 選択したワークロードのネットワークエイリアス。「ポートの公開」を参照 |
| Service のポート | 「ポートの公開」の規則に従って公開 |
| ボリュームとしてマウントする ConfigMap | Compose の `configs`。キーごとに `files/` 配下にファイルを書き込み、元のパスにマウント（`subPath` があれば該当キーのみ） |
| ボリュームとしてマウントする Secret | Compose の `secrets`。デコードして `files/` 配下にモード 0600 で書き込み、元のパスにマウント |
| PersistentVolumeClaim, StatefulSet volumeClaimTemplates | 名前付きボリューム `<pvc name>` |
| emptyDir | 匿名ボリューム（`medium: Memory` の場合は tmpfs） |
| hostPath | 同じパスをバインドマウント |
| すべてのワークロード | 同じデフォルトネットワークに参加 |
| Ingress、HPA、PDB、NetworkPolicy、ServiceAccount、Role/RoleBinding、CRD など、その他の未知の種類 | スキップ。種類ごとに 1 件の警告を表示し、スキップしたリソース数を通知 |

#### 制限事項

- Helm のテストフック（`templates/tests/`）と `helm.sh/hook` アノテーションが付いたすべてのリソースは、警告を表示してスキップします。
  ただし、`pre-install` と `post-install` の Job は例外です。
- CronJob と、セレクターに一致するワークロードがない Service はスキップします。
- 変換するのは `exec` の生存確認プローブだけです。`httpGet` と `tcpSocket` のプローブは変換しません。
- StatefulSet と DaemonSet は常に 1 レプリカで実行します。
- 種類の異なる二つのワークロードが同名の場合、二つ目の名前に種類を示す接尾辞（例 `-statefulset`）を付け、警告を表示します。
- `lookup` は `helm template` と同様に空の結果を返します。
- Windows では `hostPath` をそのまま書き出します。動作するかどうかは Docker Desktop に依存します。
  Windows では Secret ファイルのモード 0600 は強制されません。

### チャート開発者向けガイド

#### チャートを作成する

プロジェクトディレクトリで `teachart init -n NAME` を実行します。名前には ASCII の英数字、ピリオド、アンダースコア、ハイフンを 1～250 文字使えます。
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

#### TeaChart の依存関係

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
`git+https://`、`git+ssh://`、`git+file://` の場合はチャートをリポジトリのルートに置きます。`version` には正確なタグ名を指定します。省略するか `latest` を指定すると最新のタグを使います。Git の依存関係では `Chart.lock` を無視します。

#### 設定値とテンプレート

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
| `.TeaChart.TempDir` | プロジェクトディレクトリに `--temp-dir-name`（デフォルトは `.teachart`）を連結したパス。`lint` はシステムの一時ディレクトリを使用します。 |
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
- 共通のテンプレート定義には `_helpers.tpl` など、名前が `_` で始まるファイルを使います。これらの部分テンプレートは個別のファイルとして出力されません。
- プロジェクト内の別のサブディレクトリに保存するには、`--temp-dir-name .gen` のように単一のディレクトリ名を指定します。アンインストール時にも同じ名前を指定してください。

#### ローカルでチャートを試す

`demo/` の親ディレクトリで次のコマンドを実行します。`teachart template` はレンダリング結果を表示します。ディスクに保存するには `--save` を追加します。
`teachart lint` は厳格モードでレンダリングし、Compose の設定を検査します。

``` bash
teachart template --dir ./demo
teachart lint ./demo
```

`--dir` を使うと、`teachart repo add` を実行せずにローカルのチャートをインストールできます。
<http://127.0.0.1:8080/> を開いて `Hello from demo` と表示されることを確認し、同じプロジェクトディレクトリで `teachart uninstall` を実行します。

``` bash
teachart install --dir ./demo
```

### TeaChart 開発者向けガイド

#### 開発環境を準備する

このリポジトリを [Dev Container](.devcontainer/devcontainer.json) で開くことをおすすめします。
Go 1.27 と Docker-in-Docker が用意され、コンテナの作成後に `make deps` が実行されます。
手動で準備する場合は、Go 1.27 の最新パッチ版、Docker、GNU make、Git をインストールしてください。
[go.mod](go.mod) が要求する最低バージョンは Go 1.27.0 ですが、標準ライブラリに既知の脆弱性があるバージョンでは `make checks` が実行する `govulncheck` が失敗することがあります。
`date`、`grep`、`cut` が使えるシェルで、リポジトリのルートから `make deps` を実行します。

#### ビルドとテスト

| コマンド | 動作 |
| --- | --- |
| `make deps` | Go モジュールをダウンロードし、開発ツールをインストールします。 |
| `make build` | リポジトリのルートに実行ファイル `teachart` をビルドします。`./teachart version` で確認できます。 |
| `make test` | Go のテストを実行します。`TEST_TAGS` でビルドタグを、`GOTESTFLAGS` で `go test` の追加オプションを指定できます。例は `make test TEST_TAGS=integration GOTESTFLAGS='-v -count=1'` です。 |
| `make lint` | `golangci-lint` を実行します。 |
| `make lint-fix` | `golangci-lint` を実行し、自動修正できる箇所を修正します。 |
| `make checks` | `make tidy` を実行して `go.mod` と `go.sum` の変更を確認し、続いて `misspell` と `govulncheck` を実行します。 |
| `make tidy` | `go.mod` の互換バージョンを指定して `go mod tidy` を実行します。 |

プルリクエストを作成する前に、次のコマンドを順番に実行してください。プルリクエストと `main` へのプッシュの際に、[CI](.github/workflows/build-tests.yml) が Ubuntu 上で実行するものと同じです。

``` bash
make deps
make checks
make lint
make build
make test
```

#### コードの構成

| ディレクトリ | 内容 |
| --- | --- |
| `cmd/teachart` | CLI コマンドとオプション |
| `pkg/app` | デフォルト値とチャートの初期ファイル |
| `pkg/compose` | Docker Compose クライアント |
| `pkg/convert` | Kubernetes リソースから Compose プロジェクトへの変換 |
| `pkg/engine` | TeaChart テンプレートのレンダリングとファイル出力 |
| `pkg/helmchart` | チャートの種類の判定と、標準の Helm チャートの検索、読み込み、レンダリング |
| `pkg/options` | グローバルオプションとチャートのオプション |
| `pkg/repo` | `go-git` による Git リポジトリ管理 |
| `pkg/values` | テンプレートで使う TeaChart のメタデータ |
| `tests/data` | テスト用データ |

## ライセンス

TeaChart は、Forgejo 関係者を適用対象から除外する追加条項を設けた MIT ライセンスの下で公開されています。
全文は [LICENSE](LICENSE) を参照してください。
