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

どちらのファイルでも `gitea.admin.password` の設定が必要です。付属の PostgreSQL サービスを使う場合は、`postgresql.auth.password` も設定します。プレースホルダーは自分のパスワードに置き換えてください。英数字だけを使うことをおすすめします。

```yaml
gitea:
  admin:
    password: YOUR_ADMIN_PASSWORD
postgresql:
  enabled: true
  auth:
    password: YOUR_DATABASE_PASSWORD
```

外部の PostgreSQL を使う場合は、`gitea.config` のデータベース設定に種類、ホスト（例 `db.example.org:5432`）、データベース名、認証情報を指定します。次の設定は、管理者パスワードを指定し、付属のサービスを無効にするだけです。

```yaml
gitea:
  admin:
    password: YOUR_ADMIN_PASSWORD
postgresql:
  enabled: false
```

**TeaChart が不要な場合** 自分のマシンだけで 1 つか 2 つのサービスを動かし、構成をほかの人と共有する予定がなければ、Compose だけを使うほうが簡単です。

## インストール

[GitHub Releases](https://github.com/TeaChart/teachart/releases) から `checksums.txt` とお使いの環境に合うアーカイブをダウンロードします。
Linux（`linux`）と macOS（`darwin`）では `teachart_<version>_<os>_<arch>.tar.gz`、Windows では `teachart_<version>_windows_<arch>.zip` を選びます。
ファイル名のバージョンには先頭の `v` が付きません。どの OS でも `amd64` と `arm64` をサポートしています。

展開する前に SHA-256 チェックサムを検証します。Linux ではダウンロード先で次のコマンドを実行し、対象のアーカイブに `OK` と表示されることを確認します。

``` bash
sha256sum -c checksums.txt --ignore-missing
```

macOS では `shasum -a 256 ARCHIVE`、Windows PowerShell では `Get-FileHash ARCHIVE -Algorithm SHA256` を実行し、結果を `checksums.txt` の該当ファイルの値と照合します。
アーカイブを展開し、`teachart`（Windows では `teachart.exe`）を `PATH` の通ったディレクトリに置きます。アーカイブには `LICENSE` と `README.md` も含まれます。

ソースからビルドする場合は、[Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) でリポジトリを開き、ルートディレクトリで次のコマンドを実行することをおすすめします。

``` bash
make build
```

生成された実行ファイルのあるディレクトリを `PATH` に追加し、`teachart version --short` でインストールを確認します。

## 使い方

### ユーザー向けガイド

#### Git リポジトリの追加と更新

TeaChart は Git リポジトリを `go-git` で管理します。`REPO_NAME` には有効なディレクトリ名を指定します。`--force`（`-f`）で[新しい場所](#リポジトリの保存場所)にある既存のリポジトリを上書きできます。

``` bash
teachart repo add REPO_NAME https://github.com/xxx/xxx
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

非公開リポジトリに HTTPS で接続する場合、`repo add` と `repo update` に `--username`（`-u`）と `--password` を指定します。SSH の場合は `--private-key` で秘密鍵ファイルを指定し、必要に応じて `--password` でパスフレーズを渡します。
`repo update` は指定したリポジトリのデフォルトブランチとすべてのタグを取得します。名前を省略すると全リポジトリを更新します。

``` bash
teachart repo add demo https://example.org/team/demo.git --username USER --password TOKEN
teachart repo update demo --username USER --password TOKEN
teachart repo add web git@example.org:team/web.git --private-key ~/.ssh/id_ed25519
teachart repo update web --private-key ~/.ssh/id_ed25519 --password PASSPHRASE
teachart repo update
```

`--version` も `--commit` も指定しない場合や `--version latest` を指定した場合は、次の順序でタグを選びます。

1. 最も高い安定版。
2. 安定版がない場合は、最も高いプレリリース。例えば `v1.0.0-rc.1` ではなく `v1.0.0-rc.2` を選びます。
3. 有効なバージョンのタグがない場合は、コミット日時が最も新しいタグ。

`v` は省略でき、`v2` や `1.4` もバージョンとして扱います。`v` がない場合は少なくとも「メジャー.マイナー」が必要なため、`20240105` は対象外です。`release-1.2.3` のように他の接頭辞が付いたタグも対象外です。
サブディレクトリのチャートには[専用のタグ規則](#1-つの-git-リポジトリに複数のチャートを置く)があります。
安定版がある場合にプレリリースをインストールするには、`--version v2.1.0-rc.1` のようにタグを指定します。

タグがなければ、リモートが宣言するデフォルトブランチを使います。リモートが有効なデフォルトブランチを宣言していない場合は、`main` があればそれを使います。
リモートのデフォルトブランチが変わった場合も、`repo update` で追従します。旧バージョンの TeaChart で追加したリポジトリでは、次に `repo update` を実行するまで `main` をデフォルトブランチとして使います。

`repo update` は、リモートで削除されたタグもローカルに残します。作者が最も高いバージョンを取り下げた場合も、より高いバージョンが公開されるか、`teachart repo add REPO_NAME URL -f` でリポジトリを追加し直すまで、そのタグが選ばれます。

TeaChart `v0.1.0` はコミット日時が最も新しいタグを選んでいたため、`v0.1.0` から TeaChart をアップグレードすると、デフォルトで選ばれるバージョンが変わることがあります。バージョンを指定せずにインストールしたプロジェクトも、次の `teachart upgrade` で影響を受けます。より高いバージョンに変わることも、プレリリースから安定版に戻ることもあります。`teachart diff` で[変更をプレビュー](#アップグレードのプレビュー)するか、`--version` でバージョンを固定できます。

``` bash
teachart diff
teachart upgrade --version v1.2.3
```

#### 1 つの Git リポジトリに複数のチャートを置く

チャートはリポジトリのルートにもサブディレクトリにも置けます。サブディレクトリのチャートは、リポジトリ名、`//`、パスの順につなげて指定します。この書き方は `install`、`template`、`convert`、`show` で使え、TeaChart チャートと標準の Helm チャートの両方に対応しています。

``` bash
teachart repo add demo https://example.org/team/charts.git
teachart show chart demo//charts/web
teachart install demo//charts/web --version 1.2.0
```

リポジトリのルートに `Chart.yaml` がない場合、`repo add` と `repo update` はデフォルトブランチにあるチャートを、`demo//charts/web` のようにそのまま指定できる形で一覧表示します。1 つのタグですべてのチャートを表すことはできないため、このとき `repo update` は `latest tag` を表示しません。`teachart install demo` のようにリポジトリ名だけを指定するとエラーになり、同じ一覧が表示されます。

チャートごとに `<ディレクトリ名>-<バージョン>` という形式のバージョンタグを付けられます。ディレクトリ名はパスの末尾の部分です。例えば `charts/web` なら `web-1.2.0` または `web-v1.2.0` です。バージョンは `x.y.z` の形で省略せずに書きます。バージョンを指定しない場合は、次の順序で選びます。

1. チャート専用のタグがあれば、その中から最も高い安定版、安定版がなければ最も高いプレリリース。
2. 専用のタグがなければ、`v1.2.0` のようなリポジトリ共通のバージョンタグから同じ順序で選択。
3. どちらもなければ、デフォルトブランチの最新コミット。

他のチャートのタグは無視します。`--version 1.2.0` を指定すると、まず `web-1.2.0`、次に `1.2.0` を探します。完全なタグ名や、`--commit` によるコミットの指定もできます。選ばれたバージョンにそのディレクトリがなければエラーになります。

- タグがどのチャートのものかは、`Chart.yaml` の名前ではなくディレクトリ名で決まります。
- チャートのディレクトリは、パスの末尾が重複しないように名付けてください。`stable/web` と `beta/web` は同じ `web-` タグを共有することになり、バージョンを区別できません。
- ローカルに存在するパスが優先されます。現在のディレクトリに `demo/charts/web` があれば、`demo//charts/web` はそのローカルディレクトリを指します。`upgrade` と `diff` は記録された取得元を使うため、インストール済みのプロジェクトには影響しません。

サブディレクトリのチャートは[依存関係](#teachart-の依存関係)としても使えます。

#### リポジトリの保存場所

リポジトリと [Git の依存関係](#teachart-の依存関係)のキャッシュは、現在のユーザーのディレクトリに保存されます。保存場所を変更するオプションはありません。

| システム | リポジトリ | Git の依存関係のキャッシュ |
| --- | --- | --- |
| Linux | `$XDG_DATA_HOME/teachart/repos`、デフォルトは `~/.local/share/teachart/repos` | `$XDG_CACHE_HOME/teachart/deps`、デフォルトは `~/.cache/teachart/deps` |
| macOS | `~/Library/Application Support/teachart/repos` | `~/Library/Caches/teachart/deps` |
| Windows | `%LOCALAPPDATA%\teachart\repos` | `%LOCALAPPDATA%\teachart\deps` |

Linux では、これらの XDG 変数に相対パスを指定しても無視されます。`sudo` で追加したリポジトリは root のものになり、一般ユーザーからは見えません。

旧バージョンでは、実行ファイルと同じディレクトリにある `repos` にリポジトリを保存していました。これらのリポジトリは元の場所で引き続き使え、移動されません。同じ名前のリポジトリは、次のように扱います。

- 古い場所に同じ名前のリポジトリがある場合、`--force` を付けない `repo add` は失敗します。`--force` を付けると新しい場所に追加し、古いリポジトリは残します。以後は新しいリポジトリを使います。
- 新旧両方の場所に同じ名前のリポジトリがある場合、`repo list` と `repo update` は新しいリポジトリだけを表示、更新し、使われていない古いリポジトリのパスを含む警告を標準エラー出力に表示します。
- `repo remove` は使用中のリポジトリを削除します。新しいリポジトリを削除すると、古いリポジトリが再び有効になり、`repo remove` がその旨を表示します。

古い場所に書き込めない場合は、`teachart repo add NAME URL --force` で自分のディレクトリにリポジトリを追加してください。

#### チャートの確認とインストール

標準の Helm チャートと TeaChart 独自形式のチャートのどちらでも、`show`、サービスの選択、インストール記録、`status`、`list`、`logs`、`diff`、`upgrade`、`history`、`rollback` が使えます。
`show chart` は `Chart.yaml`、`show values` はデフォルトの `values.yaml` を出力します。コピーを編集して `--values`（`-f`）で `install` に渡すか、`--set` で個別の値を上書きします。
`show versions` は `--version` に指定できるバージョンを一覧表示します。詳しくは[新しいバージョンの確認](#新しいバージョンの確認)を参照してください。
Git のチャートでは、`show chart`、`show values`、`template`、`lint`、`convert`、`install`、`diff`、`upgrade` で `--commit` を使ってコミットを指定できます。`--commit` は `--version`（`-v`）より優先されます。認証が必要な場合は認証オプションを再度指定します。

``` bash
teachart show versions REPO_NAME
teachart show chart REPO_NAME --version v1.2.3
teachart show values REPO_NAME --commit COMMIT_SHA > values.yaml
teachart install REPO_NAME --commit COMMIT_SHA -f values.yaml
teachart install REPO_NAME --set image=nginx:alpine
```

`install REPO_NAME [SERVICE...]` で指定した Compose サービスとその依存先を起動します。`--dir` を使う場合、位置引数はすべてサービス名になります。`uninstall [SERVICE...]` は指定したサービスを削除します。サービス名を省略するとプロジェクト全体をインストールまたはアンインストールします。

``` bash
teachart install REPO_NAME web worker
teachart install --dir ./demo web
teachart uninstall worker
```

#### Compose のオプション

`install`、`upgrade`、`rollback` の `--pull` には `always`、`missing`、`never`、`policy`（デフォルト。各サービスの `pull_policy` に従う）を指定できます。`--quiet-pull` は取得の進捗を非表示にします。`--scale` を繰り返すとサービスごとにレプリカ数を指定できます。`--wait` はサービスが稼働中または正常になるまで待ち、`--wait-timeout` で待ち時間の上限を秒単位で指定できます。

``` bash
teachart install REPO_NAME --pull missing --quiet-pull --scale web=2 --scale worker=3 --wait --wait-timeout 90
```

Helm チャートから変換したメインサービスを `--scale` で指定すると、同じ Pod の他のコンテナも連動します。

- ネイティブサイドカーはメインサービスと同じ数になります。レプリカ数が 0 の通常の初期化コンテナは 1 になり、メインサービスの起動前に 1 回だけ実行されます。メインサービスが複数レプリカでも 1 回だけです。メインサービスが 0 なら、すべて 0 になります。
- 初期化コンテナやサイドカーに明示した値は、0 も含めて優先されます。
- Pod に通常のコンテナが複数ある場合、互いに連動しないため、それぞれ指定してください。サイドカーはその中の最大値になり、1 つでも 0 より大きければ初期化コンテナが実行されます。
- CronJob と TeaChart 独自形式のチャートでは連動せず、指定したサービスだけが変わります。

`--scale` の値は保存されないため、次回のデプロイ時に再度指定してください。

`--no-start` はコンテナを作成するだけで起動しません。`--no-recreate` は既存のコンテナを維持します。`--force-recreate`（変更がなくても再作成）や `--always-recreate-deps`（依存先を再作成）とは併用できません。`--renew-anon-volumes`（`-V`）は匿名ボリュームを新しく作成します。

``` bash
teachart install REPO_NAME --no-start --no-recreate
teachart install REPO_NAME --force-recreate --always-recreate-deps --renew-anon-volumes
```

`install`、`upgrade`、`rollback`、`uninstall` では `--timeout`（`-t`）で停止のタイムアウトを秒単位で指定し、`--remove-orphans` で Compose ファイルに定義されていないサービスのコンテナを削除できます。
アンインストール時に `--rmi local` はカスタムタグのないイメージを削除します（`all` なら全サービスのイメージ）。`--volumes`（`-v`）は宣言された名前付きボリュームと接続された匿名ボリュームを**データごと削除します**。`--clean-temp=false` は生成したファイルを残します。

``` bash
teachart uninstall --timeout 30 --remove-orphans --rmi local --volumes --clean-temp=false
```

#### インストール済みのプロジェクトの管理

生成された Docker Compose の YAML ファイル、インストール記録、リビジョンの履歴が入っている一時ディレクトリ（デフォルトは作業ディレクトリの `.teachart`）は削除しないでください。
`install`、`upgrade`、`rollback` が成功するたびに、インストール記録が `<一時ディレクトリ>/teachart-release.json`（デフォルトは `.teachart/teachart-release.json`、パーミッションは `0600`）に保存されます。
記録にはチャート、バージョンまたはコミット、ユーザーが指定した values が含まれます。認証オプションで渡したリポジトリの認証情報は保存されません。

`status` は記録を読み込み、現在のチャートとコンテナの状態を表示します。直近の操作が失敗または中断した場合は、そのリビジョンも表示します。`list`（`ls`）はこのマシンの TeaChart プロジェクトを一覧表示します。
`status` に `--check-updates` を付けると、[チャートに新しいバージョンがあるか確認](#新しいバージョンの確認)できます。
`logs` はすべてのサービスまたは指定したサービスのログを表示します。`--follow`（`-f`）で出力を追跡し、`--tail`（`-n`）でコンテナごとの行数を制限し、`--since` と `--until` で時間範囲を指定できます。`--timestamps`（`-t`）はタイムスタンプを表示し、`--no-color` は色付けを無効にし、`--no-log-prefix` はコンテナの接頭辞を非表示にします。

``` bash
teachart status
teachart status --check-updates
teachart list
teachart logs web --follow --tail 50 --timestamps
teachart logs --since 1h --until 10m --no-color --no-log-prefix
```

`upgrade` は指定がなければ記録されたチャート、バージョンまたはコミット、サービスの選択、values を引き継ぎます。`--reset-values` で新しい値を適用する前に保存済みの values を破棄できます。アップグレードとロールバックでは `--remove-orphans` のデフォルトは `true` です。`--dry-run` を付けると、アップグレードせずに[変更をプレビュー](#アップグレードのプレビュー)できます。
標準の Helm チャートでは、データベースマイグレーションなど、チャートのアップグレード用 Job も実行します。[フックの Job](#フックの-job) を参照してください。

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

プロジェクト全体をアンインストールすると、`--clean-temp=false` を指定した場合でも、インストール記録と履歴が削除されます。サービス名を指定したアンインストールでは、どちらも残ります。

``` bash
teachart uninstall
```

ここで紹介していないオプションは `-h` で確認できます。

#### 新しいバージョンの確認

`teachart show versions CHART` はチャートのバージョンを一覧表示し、`teachart status --check-updates` はインストール済みのチャートに新しいバージョンがあるかを確認します。どちらも取得元に問い合わせるだけで、アップグレードは行わず、リポジトリ、インストール記録、プロジェクトのファイルも変更しません。

``` text
$ teachart show versions demo --devel
VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v1.0.5
v1.0.0
```

プレリリースはデフォルトでは表示されず、`--devel` を付けると表示されます。`CHART` には[チャートの取得元](#チャートの取得元)のどの形式でも指定でき、`--dir` も使えます。`show versions` に `--version`、`--commit`、`--chart-type` を指定するとエラーになります。

``` bash
teachart show versions demo
teachart show versions --repo https://stefanprodan.github.io/podinfo podinfo
teachart show versions oci://ghcr.io/stefanprodan/charts/podinfo --devel
```

`status --check-updates` は、インストール情報とコンテナ一覧の間に確認結果を表示します。

``` text
$ teachart status --check-updates
...
Chart version: 6.5.0
...
Latest version: 6.7.1
Update available: 6.5.0 -> 6.7.1, run `teachart upgrade --version 6.7.1`
```

更新がなければ `Up to date`、判断できなければ `Cannot tell whether an update is available` と理由を表示します。`--devel` を付けると、プレリリースも確認の対象になります。

表示されたコマンドを実行するとそのバージョンが記録されるため、以後 `teachart upgrade` をオプションなしで実行しても同じバージョンのままです。再び最新バージョンに追従させるには、`teachart upgrade --version latest` を実行します。

| 取得元 | `show versions` | `status --check-updates` |
| --- | --- | --- |
| Git | リモートのタグのうち、有効なバージョンのもの。なければ、すべてのタグをコミット日時の新しい順に表示 | インストール時に指定したタグ、またはインストール済みのコミットを指すリモートのタグと比較。どちらもなければ判断できないが、最新バージョンは表示 |
| Helm リポジトリ | リモートのインデックスにあるバージョン | 記録されたチャートのバージョンと比較 |
| OCI | レジストリのタグのうち、有効なバージョンのもの | 記録されたチャートのバージョンと比較。インストール時のアドレスにタグやダイジェストが含まれる場合、アップグレードのコマンドは表示されないため、新しいアドレスでインストールし直す |
| ローカルディレクトリまたは `.tgz` | そのチャート自身のバージョンのみ | そのパスにある現在のバージョン（プレリリースを含む）と比較し、より高ければ `teachart upgrade` を案内 |

Git の `latest` は、リモートのタグから[タグの選択規則](#git-リポジトリの追加と更新)に従って選ばれます。一方、バージョンを指定しない `install` はローカルリポジトリにあるタグだけを使うため、新しいバージョンを選ばせるには先に `teachart repo update` を実行してください。`upgrade --version latest` も同様です。確認結果に表示される `upgrade` コマンドでは、この手順は不要です。

[サブディレクトリのチャート](#1-つの-git-リポジトリに複数のチャートを置く)では、どちらのコマンドもそのチャートのバージョンだけを対象にします。専用のタグがあればそれを使い、なければリポジトリ共通のバージョンタグを使います。同じリポジトリにある他のチャートの新しいバージョンは、更新とはみなしません。バージョンはディレクトリ名を除いて表示され、そのまま `--version` に指定できます。

``` bash
teachart show versions demo//charts/web
teachart status --check-updates
```

認証情報は記録されないため、非公開の取得元では再度指定します。HTTPS の Git、Helm リポジトリ、OCI では `--username` と `--password`、SSH では `--private-key` を使います。OCI では、Helm や Docker のログインで保存した認証情報も使います。`status` では、これらのオプションと `--devel` は `--check-updates` と一緒に指定する必要があります。

``` bash
teachart show versions demo --username USER --password TOKEN
teachart status --check-updates --private-key ~/.ssh/id_ed25519
```

1 回の問い合わせは最大 30 秒です。オフラインなどで失敗した場合は、ローカルの古いデータで代用せず、0 以外の終了コードで終了します。その場合も `status --check-updates` はインストール情報とコンテナを表示します。最新の場合、更新がある場合、判断できない場合の終了コードは、いずれも 0 です。

#### アップグレードのプレビュー

`teachart diff` と `teachart upgrade --dry-run` は、アップグレードで生成ファイルがどう変わるかを表示します。どちらも結果は同じです。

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

プレビューでは、履歴に保存された現在のリビジョンのすべての生成ファイルを、新しいレンダリング結果と比較します。プロジェクトディレクトリには書き込まず、Docker も必要ありません。終了コードは差分の有無にかかわらず `0` です。

`diff` では `upgrade` のオプションのうちレンダリングに影響するものを使えますが、サービス名とコンテナ用のオプションは使えません。`upgrade --dry-run` ではどちらも指定できますが、プレビューには影響しません。`upgrade SERVICE... --dry-run` でもすべてのファイルの差分が表示されます。検査されるのはコンテナ用オプションの書式だけで、指定したサービス（`--scale` のサービスを含む）が存在するかどうかは検査されません。

パスワードなどの機密情報はデフォルトで伏せられます。`--show-secrets` を指定すると表示されます（`upgrade` では `--dry-run` との併用が必要です）。Helm チャートでは、新しいバージョンで削除される環境変数の古い値も、出所がわからなくなるため伏せられます。伏せる対象は名前と出所で判断するため、**すべての機密情報を検出できるわけではありません**。出力を共有する前に内容を確認してください。

次の点にも注意してください。

- 履歴機能がない古いバージョンの TeaChart でインストールしたプロジェクトでは、次にアップグレードが成功するまで比較できません。それまでは `teachart template` で新しいレンダリング結果を確認してください。
- `helm upgrade --dry-run` はレンダリング結果全体を出力しますが、TeaChart は差分を出力します。全体を確認するには `teachart template` を使ってください。
- チャートの取得時にネットワークへアクセスし、プロジェクトディレクトリの外にあるチャートのキャッシュやリポジトリのチェックアウトを更新することがあります。
- プレビューでは Job は実行されません。
- テンプレートで乱数や現在時刻を使っている場合や、プレビュー後にチャートの取得元が変わった場合、実際のアップグレードはプレビューと異なることがあります。

#### 履歴とロールバック

`history` は `install`、`upgrade`、`rollback` で作成されたリビジョンを新しい順に一覧表示します。Docker は必要ありません。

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

| 状態 | 意味 |
| --- | --- |
| `deployed` | 現在のリビジョン |
| `superseded` | 成功した後、新しいリビジョンに置き換えられた |
| `failed` | 操作が失敗した |
| `pending` | 実行中、または途中で中断された |

`rollback` は以前に成功したリビジョンのファイルを復元し、そのサービスを起動します。チャートのダウンロードは不要で、結果は新しいリビジョンとして保存されます。
`rollback` でも自動ロールバックでも[フックの Job](#フックの-job) は実行されず、他のサービスもその完了を待ちません。

``` bash
teachart rollback
teachart rollback 2 --wait
```

`REVISION` を省略した場合、戻り先は直近の操作によって決まります。

- 成功した場合は、1 つ前の成功したリビジョンに戻ります。そのため、`rollback` を 2 回続けて実行すると元に戻ります。さらに前に戻すには `REVISION` を指定してください。
- インストールまたはアップグレードが失敗または中断した場合は、最後にデプロイに成功したリビジョンに戻ります。
- ロールバックが失敗または中断した場合は、同じリビジョンへのロールバックを再試行します。

デフォルトでは、アップグレードが失敗しても自動ではロールバックされません。インストール記録は最後に成功したリビジョンのままで、戻せるリビジョンがあれば、エラーメッセージで `teachart rollback` が案内されます。

`--rollback-on-failure`（デフォルトは無効）を付けると、アップグレードの失敗時に自動でそのリビジョンに戻ります。

``` bash
teachart upgrade --version 1.2.3 --wait --rollback-on-failure
```

- **失敗とみなす条件**：プロジェクトのファイルを変更し始めた後に発生したエラーです。イメージの取得失敗、ポートの競合、依存先のサービスの異常、アップグレード用 Job の失敗などが該当します。レンダリングエラーなど、それより前のエラーではプロジェクトは変更されないため、ロールバックは不要です。
- **`--wait` を付けた場合**：コンテナのクラッシュ、ヘルスチェックの失敗、待ち時間の超過も失敗とみなします。付けない場合、起動後にコンテナがクラッシュしても失敗とみなされないことがあります。
- **フックのない Job**：`--wait` を付けると、他のサービスから依存されていないこの種の Job は、終了コード `0` で終了しても失敗と判定されることがあります。その場合はロールバックが実行され、ロールバック自体の待機も失敗することがあります。
- **結果**：失敗したアップグレードは `failed` として履歴に記録されますが、履歴が上限に達すると削除されることがあります。ロールバックは新しいリビジョンとして保存されます。コマンドの終了コードは 0 以外のままです。ロールバックも失敗した場合は、両方のエラーと手動での復旧方法が表示されます。
- **事前の拒否**：履歴がないなどの理由で現在のリビジョンを復元できない場合は、アップグレードを開始せずにエラーになります。
- **復元されないもの**：ボリューム内のデータは復元されず、実行済みのデータベースマイグレーションも取り消されません。`--scale` の値はロールバックに引き継がれません。
- `--no-start` とは併用できません。

`rollback` では `upgrade` と同じデプロイ用オプションを使えますが、values、チャートのバージョン、認証のオプションは使えません。

履歴は一時ディレクトリ内の `teachart-history` に最大 10 リビジョンまで保存されます。再度インストールしても、リビジョン番号は続きから増えます。
指定した values と生成されたファイルが含まれるため、**パスワードが含まれることがあります**。パーミッションはディレクトリが `0700`、ファイルが `0600` です。認証オプションで渡したリポジトリの認証情報は保存されません。
この機能がない古いバージョンの TeaChart でインストールしたプロジェクトでは、次のアップグレードから履歴が記録されます。それより前のリビジョンには戻せません。

ロールバックには次の制限があります。

- ボリューム内のデータは復元されず、実行済みのデータベースマイグレーションも取り消されません。古いバージョンは変更後のデータを扱えないことがあります。
- アップグレード用 Job をスキップしていた古いバージョンの TeaChart が保存したリビジョンには、フックが記録されていません。その `post-install` Job はフックのない Job と区別できないため、再び実行されます。
- イメージは保存されません。ローカルにないイメージは取得されます。`latest` などのタグは、より新しいイメージを指していることがあります。
- `--scale` の値は保存されないため、再度指定してください。
- TeaChart 独自形式のチャート内の `${VAR}` には、現在の環境変数の値が使われます。
- 一時ディレクトリの外にあるファイルは復元されません。
- TeaChart 独自形式のチャートは、プロジェクトディレクトリを移動する前のリビジョンには戻せません。

#### コマンド一覧

すべてのオプションを確認するには `teachart <command> -h` を実行します。

| コマンド | 説明 |
| --- | --- |
| `teachart init` | TeaChart チャートを初期化します。 |
| `teachart template REPO_NAME` | テンプレートをローカルでレンダリングします。 |
| `teachart convert INPUT` | 標準の Helm チャートを Compose に、または Compose プロジェクトや TeaChart チャートを Helm に変換します。 |
| `teachart lint [PATHS]` | チャートを検査します。 |
| `teachart package CHART_DIR` | チャートのディレクトリを `<name>-<version>.tgz` にパッケージ化します。 |
| `teachart push ARCHIVE oci://HOST/PATH` | パッケージ化した TeaChart チャートを OCI レジストリにプッシュします（`--force` で既存のバージョンを上書き）。 |
| `teachart repo` | チャートリポジトリの追加、削除、一覧表示、更新を行います。 |
| `teachart repo add NAME URL` | チャートリポジトリを追加します。 |
| `teachart repo list` | すべてのチャートリポジトリを一覧表示します。 |
| `teachart repo remove NAME` | チャートリポジトリを削除します。 |
| `teachart repo update [NAME...]` | 指定したリポジトリまたは全リポジトリのデフォルトブランチとすべてのタグを取得します。 |
| `teachart show` | チャートのデフォルト値とメタデータを確認します。 |
| `teachart show chart REPO_NAME` | Chart.yaml を出力します。 |
| `teachart show values REPO_NAME` | デフォルトの values.yaml を出力します。 |
| `teachart show versions CHART` | チャートの利用可能なバージョンを一覧表示します（`--devel` でプレリリースも表示）。 |
| `teachart install REPO_NAME [SERVICE...]` | チャートまたは指定したサービスをインストールします。 |
| `teachart status` | 現在のプロジェクトのチャート、バージョン、各サービスの状態を表示します。 |
| `teachart status --check-updates` | チャートに新しいバージョンがあるかも確認します（`--devel` でプレリリースも対象）。 |
| `teachart list` (`ls`) | このマシンで TeaChart がデプロイしたプロジェクトを一覧表示します。 |
| `teachart logs [SERVICE...]` | すべてのサービスまたは指定したサービスの Compose ログを表示します。 |
| `teachart diff` | アップグレードで生成ファイルがどう変わるかをプレビューします。 |
| `teachart upgrade [SERVICE...]` | 新しいバージョンまたは values で再レンダリングして再デプロイします（`--dry-run` では変更のプレビューのみ、`--rollback-on-failure` では失敗時に自動でロールバック）。 |
| `teachart history` | 現在のプロジェクトのリビジョンを一覧表示します。 |
| `teachart rollback [REVISION]` | 以前に成功したリビジョンに戻します。 |
| `teachart uninstall [SERVICE...]` (`del`, `delete`, `un`) | プロジェクト全体または指定したサービスをアンインストールします。 |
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
| `--temp-dir-name string` | 生成した Compose ファイルを保存するプロジェクト内のディレクトリ名です。デフォルトは `.teachart` です。 |
| `-h, --help` | teachart のヘルプを表示します。 |

### 標準の Helm チャートを使う

`teachart` では、TeaChart 独自のチャートに加えて、標準の Helm チャートも使えます。
Helm のエンジンでチャートをレンダリングし（結果は `helm template` と同じです）、
Kubernetes リソースを Docker Compose プロジェクトに変換します。
必要なのは Docker だけで、`helm` の実行ファイルや Kubernetes クラスターは不要です。

#### チャートの種類

`Chart.yaml` に `apiVersion` フィールドがあれば、標準の Helm チャートとして扱います。
それ以外は、上で説明した TeaChart チャートとして扱います。
`install`、`template`、`convert`、`lint` では、`--chart-type auto|helm|teachart`（デフォルトは `auto`）で種類を指定できます。`show chart` と `show values` はこのオプションを `show` から継承します。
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
# chart in a subdirectory of that repository
teachart install REPO_NAME//charts/web
```

- コマンドでチャートを指定する場合（`install`、`template`、`convert`、`lint`、`show`）、
  引数がローカルに存在するパスなら、常にそのパスを使います。
  同名の Git リポジトリを使うには、`./` を付けずにリポジトリ名だけを指定し、
  現在のディレクトリに同名のディレクトリがないことを確認してください。
  同様に、ローカルに `demo/charts/web` があれば、`demo//charts/web` はそのディレクトリを指します。
- `upgrade`、`diff`、`status --check-updates` は、インストール時に記録された取得元を使います。
  チャートが作成したデータディレクトリなど、同名のファイルやディレクトリがあっても影響を受けません。
- `--repo` と `oci://` アドレスは併用できません。
- `--username` と `--password` は、Helm リポジトリと OCI レジストリのどちらにも使えます。
  OCI では、`helm registry login` や `docker login` で保存した認証情報も使います。
  認証情報を含む `oci://` アドレスは拒否されます。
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
  チャートにアップグレード時だけ実行する Job がある場合は、それを実行するコマンドも表示されます。[フックの Job](#フックの-job) を参照してください。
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
| Deployment, StatefulSet, ReplicaSet, Pod | コンテナごとに 1 サービス。サービス名はコンテナが一つなら `<workload>`、複数なら `<workload>-<container>`。後述のようにレプリカを分割する場合を除き、`replicas` は `deploy.replicas` に変換（0 の場合は `scale: 0` も設定） |
| DaemonSet | 1 レプリカのサービス。警告を表示 |
| Job（インストールまたはアップグレードのフックが付いた Job を含む） | `restart: "no"` を設定したサービス。ほかのサービスは `depends_on` で `pre-install` Job に依存し、条件は `service_completed_successfully`。アップグレードのフックだけが付いた Job は `helm-upgrade` プロファイルに入るため、`up` では起動しない。「フックの Job」を参照 |
| インストールまたはアップグレードのフックが付いた ConfigMap、Secret、PersistentVolumeClaim | フックの Job が環境変数、ファイル、ボリュームとして使用可能。「フックの Job」を参照。どのフックの Job も使わない場合は警告を表示してスキップ |
| CronJob | スケジュールに従ってタスクを実行するサービス `<cronjob>-scheduler` と、`up` では起動しないタスク用サービス。「CronJob」を参照 |
| initContainers | 独立したサービス `<workload>-init-<container>`。メインコンテナは `service_completed_successfully` を条件にこのサービスに依存。`restart: on-failure` を使い、Pod の `restartPolicy` が `Never` の場合と、CronJob およびアップグレードのフックだけが付いた Job では `"no"` を使う。最初の初期化コンテナは `healthcheck` を持つサービスも待つ（下記を参照） |
| `restartPolicy: Always` の initContainers（ネイティブサイドカー） | サービスの命名は同じだが、`restart: always` を使い、レプリカ数はメインコンテナと同じ。後続のコンテナは `service_started` を条件に依存し、`startupProbe` を変換した場合の条件は `service_healthy`（下記を参照）。CronJob には別の規則を適用 |
| image、command/args、env（ConfigMap/Secret の `valueFrom` と `envFrom` を含む）、workingDir、securityContext runAsUser/runAsGroup、privileged、readOnlyRootFilesystem、capabilities | 対応する Compose フィールド。env が参照する値は変換時に解決し、平文で書き込み |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe（`exec`、`httpGet`、`tcpSocket`） | `healthcheck`。「ヘルスチェック」を参照。`grpc` は警告を表示してスキップ。ネイティブサイドカーでは `startupProbe` を優先 |
| Service | 選択したワークロードのネットワークエイリアス。「ポートの公開」を参照 |
| Service のポート | 「ポートの公開」の規則に従って公開 |
| ボリュームとしてマウントする ConfigMap | `files/` 配下のディレクトリ全体を元のパスに読み取り専用でマウントし、Kubernetes が作成するシンボリックリンクも再現。`subPath` があれば該当キーのみを Compose の `configs` でマウント。例外は下記を参照 |
| ボリュームとしてマウントする Secret | デコードして ConfigMap と同じ方法でマウントし、`subPath` があれば Compose の `secrets` を使う。項目ごとの `mode` が `defaultMode` に優先する。ホスト上のファイルにはそのモードを使い、両方とも未指定なら `0600` を使う。ホスト上でのみ所有者の読み取り権限を確保し、いずれかの実行ビットが立っていれば所有者に実行権限も付与する |
| PersistentVolumeClaim, StatefulSet `volumeClaimTemplates` | 単独の PVC には PVC 名を使った名前付きボリュームを作成。StatefulSet の序数 0 は単一レプリカ時の名前 `<claim>`（使用済みなら `<claim>-<set>`）を維持し、後続のレプリカは `<claim>-<set>-<ordinal>` を使用。さらに重複する場合は末尾に `-1`、`-2` などを付ける |
| 両方の種類の PVC の `subPath` | `nocopy` 付きの `volume.subpath`。「PVC のサブディレクトリ」を参照 |
| `emptyDir` | ディスク上のボリュームは複数箇所にマウントする場合や権限設定用ヘルパーと共有する場合は単一の名前付きボリューム、それ以外は匿名ボリューム。`emptyDir` のすべてのマウントが `subPath` を使い、互いに入れ子でない場合は、`subPath` ごとに独立した `emptyDir` として扱う。`medium: Memory` は Pod 内で複数回マウントしない限り tmpfs を使用。スケーリング時の制限は下記を参照 |
| hostPath | 同じパスをバインドマウント |
| すべてのワークロード | 同じデフォルトネットワークに参加 |
| Ingress（`networking.k8s.io/v1`） | `--ingress` を指定すると、すべての Ingress を処理するリバースプロキシのサービスを 1 つ追加。「Ingress」を参照。指定しない場合はスキップし、警告でこのフラグを案内 |
| HPA、PDB、NetworkPolicy、ServiceAccount、Role/RoleBinding、CRD など、その他の未知の種類 | スキップ。種類ごとに 1 件の警告を表示し、スキップしたリソース数を通知 |

`emptyDir` をマウントする Pod、または `fsGroup` を設定して PVC をマウントする Pod の通常コンテナか初期化コンテナのいずれかで `runAsUser` が 0 以外、または `runAsNonRoot` が `true` の場合、
teachart は一度だけ実行する Compose サービス `<service>-volume-permissions` を追加します。コンテナの設定は Pod の既定値を上書きします。
明示的に指定した UID 0 が優先され、`fsGroup` だけではヘルパーは追加されません。イメージ内だけで指定されたユーザーは teachart では判別できません。
`<service>` には最初の通常コンテナのサービス名を使い、名前が重複する場合は末尾に番号を付けます。
このヘルパーは `alpine:3.25.1` 上で root として `/teachart-volumes/<n>` にある各 `emptyDir` ボリュームに `chmod 0777` を実行し、Kubernetes のディレクトリ権限を再現します。
Pod に `fsGroup` が設定されている場合は、各 PVC ボリュームの所有グループをそのグループに変更し、`chmod g+rwxs` も実行します。変更するのはボリュームのルートだけで、既存のファイルや `hostPath` は変更しません。
コンテナは `group_add` でそのグループに参加します。Docker が権限をイメージ内のディレクトリの権限に戻すのを防ぐため、これらのボリュームは `nocopy` でマウントします。
Pod 内の全コンテナはヘルパーの正常終了を待ってから起動します。ヘルパーには `x-kubernetes.composeOnly: true` が設定されます。

PVC を `subPath` でマウントする Pod にも、ユーザーに関係なくこのヘルパーを追加します。Docker はサブディレクトリを自動作成しないため、足りないものをヘルパーが作成します。新しいディレクトリのモードは `0777` です。
Pod に `fsGroup` が設定され、非 root で動くコンテナがある場合は、代わりにそのグループの所有とし、`g+rwxs` を付けます。既存のファイルやディレクトリの所有者とモードは変更しません。

ワークロード（CronJob を含む）は、自身の名前空間にある ConfigMap と Secret だけを読み込みます。名前空間の指定がないリソースは、リリースの名前空間（`--namespace`）に属します。
その名前空間にリソースがない場合は参照をスキップし、同名のリソースがあるほかの名前空間を警告に表示します。`--strict` では失敗します。`optional` の参照は警告なしでスキップします。
ファイルは `files/configmap-<name>` と `files/secret-<name>` に書き込みます。複数の名前空間に種類と名前が同じリソースがある場合に限り、リリースの名前空間のものはこの名前を維持し、ほかは `<kind>-<namespace>_<name>` を使います（例：`files/secret-team-a_token/`）。
それでも 2 つのリソースのディレクトリが同じになる場合（例：モード `0400` でマウントする ConfigMap `a` と ConfigMap `a-0400`）、変換はエラーで終了し、何も書き込みません。

ConfigMap と Secret のディレクトリには `app.conf -> ..data/app.conf` のような相対リンクが含まれます。出力をコピーするときは、`cp -r` や `tar` などでリンクを保持してください。
開発者モードも管理者権限もない Windows など、ホストでシンボリックリンクを作成できない場合、teachart は警告を表示し、`configs` または `secrets` としてファイルを 1 つずつマウントします。この場合、リンクを必要とするプログラムは動作しない可能性があります。
ディレクトリ内に別のファイルをマウントする場合も、警告を表示してファイルを 1 つずつマウントします。
`install`、`upgrade`、`rollback`、`convert --force` の実行後、実行中のコンテナからは Kubernetes と同様にこれらのディレクトリ内の変更後のファイルが見えますが、起動時にしか設定を読み込まないプログラムと、1 つずつマウントされたファイルについては、コンテナの再起動が必要です。
`convert --force` の後は `docker compose up -d` も実行してください。マウントの変更によりディレクトリ名が変わることがあり、古いディレクトリはすぐに削除されるためです。

CronJob とアップグレードのフックだけが付いた Job を除き、失敗した初期化コンテナは、Kubernetes と同様に成功するまで再試行されます。失敗し続ける間、`teachart install` は待機します。Ctrl+C で待機をやめ、`teachart logs` で原因を確認し、`teachart uninstall` で削除してください。
失敗を減らすため、`pre-install` Job とアップグレードのフックだけが付いた Job を除く各ワークロードの最初の初期化コンテナは、変換後の `healthcheck` を持つすべてのサービスを待ちます。
Job、初期化コンテナを持つワークロード、レプリカ数が 0 のワークロード、`restartPolicy` が `Always` 以外の Pod は待ちません。
追加する `depends_on` 項目には `service_healthy` と `required: false` を使います。待機先のサービスが unhealthy になるか終了した場合、Compose は警告を表示して続行します。
一部のサービスだけをインストールする場合も、その初期化コンテナが待つサービスを起動します。
これらの項目は `x-kubernetes.composeOnlyDependsOn` に記録され、Helm への逆変換時に省かれます。

CronJob を除き、ネイティブサイドカー（`restartPolicy: Always` の初期化コンテナ）はメインコンテナと並行して動き続けます。Pod の `restartPolicy` に関係なく `restart: always` を使うため、終了すると必ず Docker が再起動しますが、メインコンテナは再起動しません。
初期化コンテナの順序は変わりません。サイドカーは、その前にある通常の初期化コンテナの正常終了を待ちます。後続の初期化コンテナとメインコンテナはサイドカーの起動だけを待ち、`startupProbe` を変換した場合は healthy になるまで待ちます（「ヘルスチェック」を参照）。
レプリカ数はメインコンテナと同じです。
Job のメインコンテナが終了しても、Compose はサイドカーを自動停止できません。サイドカーは手動で停止するまで動き続けます。フックの Job には例外があります（「フックの Job」を参照）。teachart は通知を表示しますが、`--strict` は失敗しません。`pre-install` Job を待つサービスは、そのメインコンテナだけを待ちます。

`replicas` が 0 の場合、初期化コンテナ（マイグレーションなど）とサイドカーも実行されません。teachart が生成する準備用サービス（ボリュームの権限設定、プローブ用ツール）は実行されることがあります。
0 から増やすには teachart の `--scale` を使ってください（「Compose のオプション」を参照）。`docker compose` を直接使う場合は、その Pod のすべてのサービスを指定してください。指定しないと、Compose は通知なしで初期化コンテナをスキップします。`teachart convert` は完全なコマンドを表示します。例：

``` bash
docker compose up -d --scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1
```

共有しない `medium: Memory` ボリュームには元のサイズ制限とモード `01777` を設定した tmpfs を使い、ヘルパーは使いません。
Compose が同じサービスを複数のレプリカに拡張する場合、各レプリカは個別の匿名ボリュームまたは tmpfs を使います。
コンテナ間で共有できない場合や、非 root ユーザー向けに匿名ボリュームの書き込み権限を調整できない場合は通知します。
別々のサービスに分割したレプリカにはそれぞれヘルパーを使えます。

#### Ingress

`--ingress` を指定すると、teachart はプロジェクトに Caddy のリバースプロキシを追加します。チャートの Ingress に書かれたホスト名とパスで、このマシンからサービスにアクセスできます。

``` bash
teachart install ./mychart -p demo --ingress --ingress-http-port 8080 --ingress-https-port 8443
curl --resolve app.example.com:8080:127.0.0.1 http://app.example.com:8080/
```

| フラグ | デフォルト | 説明 |
|---|---|---|
| `--ingress` | `false` | プロキシを追加する。チャートに使用できる Ingress がなければ、通知を表示し、プロキシなしで続行する |
| `--ingress-http-port` | `80` | HTTP に使うホストポート |
| `--ingress-https-port` | `443` | HTTPS に使うホストポート。TLS のホスト名を持つ Ingress がある場合だけ公開する |

- これらのフラグは `install`、`upgrade`、`diff`、`template`、`convert`、`lint` で使えます。プロキシが有効でないときにポートを指定するとエラーになります。プロキシは `--ingress` で有効にします。`upgrade` と `diff` では、インストール済みのリリースで有効になっていればかまいません。
- `upgrade` と `diff` は記録された選択とポートを引き継ぎます。`teachart upgrade --ingress=false` でプロキシを削除できます。
- プロキシのサービス名は `teachart-ingress` です（名前が重複する場合は末尾に番号を付加）。`ingressClassName` に関係なく、すべての Ingress を処理します。ほかのサービスが公開するポートは変わりません。
- 一部のサービスだけをインストールまたはアップグレードする場合も、プロキシは起動します。
- リクエストは、一致する最も具体的なホスト名で処理します。優先順は、完全一致、ワイルドカード（1 階層のみ）、ホスト名のないルールです。そのホスト名に一致するパスがなければ、デフォルトバックエンドに送るか 404 を返し、より広いホスト名は試しません。
- パスは大文字と小文字を区別します。`Exact` はパス全体、`Prefix` はセグメント単位で照合します。`/foo` は `/foo/bar` に一致しますが、`/foobar` には一致しません。最も長いパスを優先し、同じ長さなら `Exact` を優先します。`use-regex` または `rewrite-target` を使うホスト名では、種類に関係なくすべてのパスを正規表現として扱い、一致する最も長い正規表現を優先します。「Ingress のアノテーション」を参照してください。

**ホスト名。** 変換時にアクセス先のアドレスを表示します。そのホスト名がこのマシンの IP アドレスに解決される必要があります。teachart は hosts ファイルを変更しないため、`/etc/hosts` などに自分で追加してください。

``` text
127.0.0.1 app.example.com api.example.com
```

hosts ファイルではワイルドカードを使えません。`*.example.com` のようなホスト名では、使う名前を一つずつ追加してください。ファイルを変更せずに試すには、上の例のように `curl --resolve` を使います。

**ポート。** teachart はポートが空いているかどうかを事前に確認しません。使用中の場合は Docker がエラーを報告し、コマンドは失敗します。別のポートを指定して再実行してください。同時に実行する複数のプロジェクトには、それぞれ異なるポートが必要です。

**プロキシが返すエラー：**

| ステータス | 理由 |
|---|---|
| `400` | パスに `.` または `..` のセグメントがある。エンコードされたものや、書き換えで生じたものも含む。入力した URL にあるこれらのセグメントは、ドットを `%2e` と書いた場合も含め、ブラウザーと新しいバージョンの `curl` が送信前に解決する。エンコードされたスラッシュ（`%2F`）に隣接するものは解決せず、`curl --path-as-is` はどれも解決しない |
| `404` | 一致するルールもデフォルトバックエンドもない。または、TLS のないホスト名に HTTPS のポートでアクセスした |
| `502` | アプリケーションの準備ができていないか、そのサービスがインストールされていない。プロキシはアプリケーションの起動を待たず、準備ができた後の再起動も不要 |
| `503` | teachart がこのパスを正しく処理できない。バックエンドを解決できないか、いずれかの Ingress がアクセスを制限している（「Ingress のアノテーション」を参照）。変換時に警告を表示 |

#### Ingress の TLS

`spec.tls` に書かれたホスト名は HTTPS で提供します。`hosts` のない項目は、その Ingress のすべてのルールに適用します。TLS のホスト名への HTTP リクエストは、ステータス 308 で HTTPS のポートにリダイレクトします。

- `secretName` の Secret がチャートに含まれ、証明書と秘密鍵が有効で対応していれば、その証明書を使います。期限切れの場合、有効期間の開始前の場合、ホスト名が証明書に含まれない場合も使い、通知を表示します。
- それ以外の場合は Caddy が自己署名証明書を発行し、自動で更新します。通知は表示しますが、`--strict` でも失敗しません。クラスターから Secret を読み取ることも、公開認証局に証明書を申請することもありません。
- IP アドレスや未知の名前での接続と、ホスト名のないルールへの接続には、`localhost` の自己署名証明書を使います。ただし、ホスト名のないルールにチャートの証明書がある場合は、その証明書を使います。
- チャートの証明書の秘密鍵は、`files/` の下にモード `0600` で書き込みます。CronJob が同じ Secret を使う場合は、`compose.yaml` にもその内容が含まれます。`teachart diff` は秘密鍵を表示しません。

ブラウザーや `curl` は、Caddy のルート証明書を信頼するまで自己署名証明書を拒否します。実行中のプロキシからルート証明書を取り出してください。`demo` は自分のプロジェクト名に置き換えます。

``` bash
docker cp demo-teachart-ingress-1:/data/caddy/pki/authorities/local/root.crt teachart-root.crt
curl --cacert teachart-root.crt --resolve app.example.com:8443:127.0.0.1 https://app.example.com:8443/
```

Debian や Ubuntu でシステム全体に信頼させるには、次を実行します。

``` bash
sudo install -m 644 teachart-root.crt /usr/local/share/ca-certificates/teachart-root.crt
sudo update-ca-certificates
```

Firefox など独自の証明書ストアを持つブラウザーでは、設定からこのファイルをインポートしてください。システム全体の信頼を取り消すには、インストールしたファイルを削除し、`sudo update-ca-certificates --fresh` を実行します。

ルート証明書とその秘密鍵は `teachart-ingress-data` ボリューム（Docker での名前は `demo_teachart-ingress-data`）に保存します。アップグレード、コンテナの再作成、通常のアンインストールでは残ります。`teachart uninstall --volumes` を実行すると削除されるため、新しいルート証明書を取り出して信頼し直す必要があります。

#### Ingress のアノテーション

接頭辞のない名前には、`nginx.ingress.kubernetes.io/` が付きます。

| アノテーション | 処理 |
|---|---|
| `ssl-redirect` | 変換。`"false"` で HTTPS へのリダイレクトを無効にする |
| `force-ssl-redirect` | ホスト名に TLS があれば変換。なければ警告を表示してスキップ |
| `backend-protocol` | `HTTP`、`HTTPS`、`GRPC`、`GRPCS` を変換。バックエンドの証明書は検証しない。その他の値は警告を表示してスキップ |
| `use-regex`、`rewrite-target` | `$1` などのグループも含めて変換。ingress-nginx と同じく、そのホスト名のすべてのパスを、大文字と小文字を区別せず、デコード後のパスの先頭から照合する正規表現として扱う。たとえば `/café` は `/caf%C3%A9/x` へのリクエストに一致する。nginx の変数や完全な URL を含む `rewrite-target` は警告を表示してスキップ。nginx と同じく、アプリケーションが受け取る書き換え後のパスでは `%2F` が `/` になる。文字としての `%`、`#`、`?` に一致させるパスの正規表現は `rewrite-target` と併用できず、該当するリクエストは 503 を返す場合がある（警告を表示） |
| `proxy-body-size`、`proxy-read-timeout`、`proxy-send-timeout`、`proxy-connect-timeout`、`proxy-buffering`、`proxy-request-buffering` | 通知。Caddy の既定の動作を使用 |
| `auth-url`、`auth-type`、`whitelist-source-range`、`allowlist-source-range`、`denylist-source-range`、`traefik.ingress.kubernetes.io/router.middlewares` | 警告を表示してスキップ。その Ingress のすべてのパスが 503 を返す |
| `auth-tls-secret` | 警告を表示してスキップ。ingress-nginx はホスト名全体にクライアント証明書を要求するため、その Ingress のホスト名へのリクエストは、ほかの Ingress が同じホスト名に定義したパスも含めてすべて 503 を返す。ホスト名のないルールの場合や、デフォルトバックエンドだけの Ingress の場合は、独自のルールを持たないすべてのホスト名が 503 を返す |
| `external-dns.alpha.kubernetes.io/*` | 通知。DNS レコードは作成しない |
| `cert-manager.io/*`、`kubernetes.io/ingress.class`、Helm 自身のアノテーション | 警告なしで無視 |
| その他のアノテーション | 警告を表示してスキップ。ルートは引き続き使える |

スキップしたアノテーションがあると `--strict` は失敗しますが、通知では失敗しません。アクセスを制限するアノテーションで 503 を返すのは、制限なしでリクエストを転送すると、チャートが保護しているサービスを公開してしまうためです。

#### ヘルスチェック

`httpGet` と `tcpSocket` の生存確認プローブと、ネイティブサイドカーの同じ種類の起動プローブは、アプリケーションコンテナの中で実行しますが、イメージに `curl` やシェルは必要ありません。
一度だけ実行するサービス `teachart-probe`（名前が重複する場合は末尾に番号を付加）が、`curlimages/curl:8.17.0` から `curl`、`busybox` とそのライブラリを小さな名前付きボリュームにコピーします。
これらのプローブを持つサービスは、このボリュームを `/.teachart-probe` に読み取り専用でマウントし、コピーの完了を待って起動します。該当するプローブがないプロジェクトには、このサービスを追加しません。

- 既定の接続先は `127.0.0.1` ではなく、コンテナ自身の IP アドレスです。Kubernetes が Pod IP に接続するのと同じです。プローブに `host` があれば、ループバックアドレスであってもその値を使います。
- Compose では Pod の各コンテナが個別の IP アドレスを持ちます。そのため、`host` のないプローブのポートを Pod 内の別のコンテナだけが宣言している場合は、警告を表示してスキップします。
- `httpGet` ではステータスコード 200～399 を正常とみなします。リダイレクトには従わず、レスポンスボディが終わらなくても失敗にはなりません。HTTPS 証明書は検証しません。
- `tcpSocket` では接続できれば正常とみなします。
- 各レプリカは自分自身を検査します。コンテナのプロキシ変数や `LD_*` 変数は検査に影響しません。
- **Kubernetes と異なり、ヘルスチェックに失敗しても Docker はコンテナを再起動しません。** コンテナは `unhealthy` と表示され、`--wait` が失敗するだけです。

| Compose | `httpGet` と `tcpSocket` での値 |
|---|---|
| `interval` | `periodSeconds`（既定値 10 秒） |
| `retries` | `failureThreshold`（既定値 3） |
| `timeout` | リクエスト自体の制限時間である `timeoutSeconds`（既定値 1 秒）に、Docker が検査を起動するための 5 秒を加えた値 |
| `start_period` | `initialDelaySeconds`。`startupProbe` があれば、その `initialDelaySeconds` と `periodSeconds` × `failureThreshold` も加算 |

`exec` プローブでは `timeout` は `timeoutSeconds` のままで、`startupProbe` があっても `start_period` は延びません。

CronJob を除き、ネイティブサイドカーに `startupProbe`（`exec`、`httpGet`、`tcpSocket`）があれば、そこから `healthcheck` を生成します。間隔、タイムアウト、再試行回数は上記の規則に従ってそのプローブから求め、`start_period` はその `initialDelaySeconds` です。後続のコンテナはサイドカーが healthy になるまで待ちます。

- `livenessProbe` だけの場合は、そこからサイドカーの `healthcheck` を生成しますが、Kubernetes と同様に、後続のコンテナは healthy になるのを待ちません。
- `grpc` など変換できない `startupProbe` は、警告を表示してスキップします。その場合、後続のコンテナはサイドカーの起動だけを待ち、`livenessProbe` を変換できればそこから `healthcheck` を生成します。
- `startupProbe` が失敗し続けると、`up` は依存先が unhealthy であると報告して失敗し、メインコンテナは起動しません。Kubernetes ではサイドカーを再起動して再試行します。

#### PVC のサブディレクトリ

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

#### CronJob

CronJob は、スケジューラーのサービス `<cronjob>-scheduler` と、コンテナおよび初期化コンテナごとのタスク用サービスに変換されます。タスク用サービスは専用の Compose プロファイルに入るため、`up` では起動しません。
スケジューラーは予定時刻ごとに新しいタスクコンテナを作成し、終了後に削除します。インストール時にタスクがすぐ実行されることはなく、最初の実行は次の予定時刻になります。
スケジューラーのログには、タスクの出力に加えて、各実行の開始、失敗した試行、結果が UTC の時刻付きで記録されます。CronJob の名前が `nightly` の場合は次のとおりです。

``` bash
teachart logs nightly-scheduler
```

**スケジューラーは Docker ソケットをマウントするため、ホストの root に相当する権限を持ちます。** CronJob を変換するたびに、teachart は通知を表示します。この通知によって `--strict` が失敗することはありません。
rootless Docker などでソケットのパスが異なる場合は、`teachart convert` を実行し、`compose.yaml` で `/var/run/docker.sock` のマウント元を変更してから、`docker compose up -d` で起動してください。
マウント元のソケットのパスに何も存在しない場合、Docker はそこに空のディレクトリを作成します。プロジェクトがそのパスを使わなくなったら、削除してかまいません。
起動時にソケット経由で Docker に接続できない場合、スケジューラーは理由をログに出力し、すぐにエラーで終了します。Docker が再起動を繰り返しますが、タスクは実行されません。
稼働中に Docker に接続できなくなった場合、スケジューラーは待機します。約 5 分後にエラーで終了し、Docker が現在のソケットをマウントして再起動します。

| CronJob のフィールド | Compose での動作 |
|---|---|
| `schedule` | 5 フィールドの書式（`MON` などの英語の略称と `?` を含む）と、`@daily` などの別名に対応。`@every` を使う場合やスケジュールが無効な場合は、警告を表示して CronJob 全体をスキップ |
| `timeZone` | 未設定の場合は、ホストのタイムゾーンに関係なく UTC を使用。夏時間に対応し、時計が進んで存在しなくなる時刻には実行せず、2 回現れる時刻には 2 回実行することがある。タイムゾーンの規則は変換時に固定されるため、規則が変わったら再度変換またはアップグレードする。新しい規則はシステムのタイムゾーンデータから、それがない場合は新しいバージョンの teachart から取得する。変換後の規則が対応するのは 2049 年末まで。タイムゾーンが無効な場合は、警告を表示して CronJob 全体をスキップ |
| `suspend` | `true` の場合はスケジューラーのレプリカ数が 0 になり（`scale: 0` も設定）、タスクは実行されない。再開するには `false` にしてアップグレードする |
| `concurrencyPolicy` | `Allow`（既定値）は前回の実行が終わっていなくても次を開始する。`Forbid` は今回の実行を見送り、ログに記録する。`Replace` は前回の実行を停止してから次を開始する |
| `backoffLimit` | 失敗後の再試行回数（既定値 6）。間隔は 10 秒から始まり、最長 6 分まで倍に延びる。`restartPolicy: OnFailure` の場合も、再試行のたびに新しいコンテナを使う |
| `activeDeadlineSeconds` | 再試行を含む 1 回の実行全体の制限時間。超過するとタスクを停止し、その実行は失敗となる |
| `completions`、`parallelism` | 1 より大きい値は警告を表示してスキップ。1 回の実行につきタスクを 1 つだけ実行する。どちらかが 0 の場合は `suspend: true` と同じ動作になる |
| `env` の `status.podIP` | 警告を表示して変数をスキップ |
| タスクコンテナの `livenessProbe` | 効果なし。通知を表示 |
| `startingDeadlineSeconds`、`successfulJobsHistoryLimit`、`failedJobsHistoryLimit` | 効果なし。通知は表示しない |

- 初期化コンテナが失敗すると、その試行は失敗となります。`backoffLimit` に従って再試行する際は、最初の初期化コンテナからやり直します。`restartPolicy: Always` の初期化コンテナはタスクと並行して動作し、終了しても再起動されず、実行の失敗にもなりません。終了コードが 0 以外の場合は、スケジューラーのログに記録されます。
- スケジューラーの停止中に逃した実行は、後から補われません。
- スケジューラーを停止またはアンインストールすると、実行中のタスクも停止します。アップグレードでスケジューラーが再作成される場合も同様です。
- スケジューラーはホストのレジストリへのログイン情報を利用できません。プライベートレジストリのイメージを使う場合は、タスクのイメージをあらかじめホストで取得し、アップグレードでイメージが変わったら取得し直してください。`compose.yaml` のあるディレクトリ（`teachart install` の場合は `.teachart`）で `docker compose --profile '*' pull` を実行します。
- 一部のサービスだけをインストールする場合、タスクを定期実行するには `<cronjob>-scheduler` を選択してください。同じ名前のサービスがすでにある場合、スケジューラーの名前には接尾辞が付くため、表示される通知に記載された名前を使ってください。

Helm に戻すと、元の CronJob と、それが使う ConfigMap、Secret、PVC が復元されます。`compose.yaml` でスケジューラーやタスク用サービスに加えた変更は反映されません。
復元のため、`compose.yaml` にはこれらの Secret がチャートの記述どおり、平文または base64 形式で保存されます。base64 は暗号化ではないため、**このファイルは機密情報として扱ってください。**

#### フックの Job

teachart は、`helm.sh/hook` に次の値を持つ Job を実行します。インストール用 Job とは `pre-install` または `post-install` が付いた Job、アップグレード用 Job とは `pre-upgrade` または `post-upgrade` が付いた Job のことです。

| フック | 実行するコマンド | タイミング |
|---|---|---|
| `pre-install` | `install` | 他のサービスの起動前。該当する Job が複数ある場合、順序は決まっていない |
| `post-install` | `install` | 他のサービスと同時 |
| `pre-upgrade` | `upgrade` | 新しいバージョンの起動前。古いコンテナは動き続ける |
| `post-upgrade` | `upgrade` | 新しいバージョンの起動後 |

インストールのフックが両方付いた Job は、インストールごとに 1 回だけ、他のサービスの起動前に実行されます。アップグレードのフックが両方付いた Job は、新しいバージョンの起動前と起動後に 1 回ずつ実行されます。フックのない Job は、`install`、`upgrade`、`rollback` のたびに他のサービスと一緒に起動します。

**`v0.1.0` からの変更点：**

- これまでスキップされていたアップグレード用 Job が、`teachart upgrade` で実行されるようになりました。
- インストールのフックだけが付いた Job は、アップグレードとロールバックで再実行されなくなりました。

`teachart upgrade` は次の順に処理します。values だけを変更した場合も同じです。

1. 新しいファイルを書き込み、`pre-upgrade` Job を 1 つずつ実行します。順序は `helm.sh/hook-weight` の小さい順で、同じ場合は名前順です。重みがない場合や無効な場合は 0 とみなします。
2. すべて成功したら、他のサービスを起動します。`--wait` を付けた場合は、準備ができるまで待ちます。
3. 同じ方法で `post-upgrade` Job を実行します。すべて成功して初めて、アップグレードが成功として記録されます。

Job が 1 つでも失敗すると、アップグレードは直ちに停止し、ゼロ以外の終了コードで終了します。エラーには Job 名とフックが表示され、Job が終了していた場合は終了コードも表示されます。アップグレード用 Job が 1 つでも起動した後にアップグレードが失敗すると、それらの Job による変更は取り消されないことも表示されます。

- `pre-upgrade` Job が失敗した場合、古いコンテナは動き続けますが、マウントされた設定ディレクトリの内容はすでに新しくなっています。
- `post-upgrade` Job が失敗した場合、ロールバックしない限り新しいバージョンが動き続けます。
- 前のバージョンに戻す方法は[履歴とロールバック](#履歴とロールバック)を参照してください。再試行するには、もう一度 `upgrade` を実行します。最初の Job からやり直すため、**マイグレーションは繰り返し実行しても安全でなければなりません**。

オプションと詳細：

- `upgrade` で、または以前の `install` でサービスを選択した場合、`pre-upgrade` Job はすべて実行されますが、`post-upgrade` Job は選択したものだけが実行され、残りは通知に一覧表示されます。フックの Job だけを選択した場合、他のサービスは起動しません。`install` でアップグレードのフックだけが付いた Job を指定するとエラーになります。
- `upgrade --no-start` はアップグレード用 Job を実行せず、通知を表示します。
- `--wait-timeout` はアップグレード用 Job ごとの実行時間を制限し、`--wait` がなくても有効です。イメージの取得とコンテナの作成にかかる時間は含みません。指定しない場合は無制限です。時間を超過した場合や Ctrl+C を押した場合は、実行中の Job が停止し、アップグレードは失敗します。
- `backoffLimit` の値にかかわらず、各 Job の試行は 1 回だけです。アップグレード用 Job はプロジェクトの他のサービスを待ちません。
- アップグレード用 Job にインストールのフックも付いている場合、`restartPolicy` が `Never` でない限り、その初期化コンテナは成功するまで再試行されます。このような Job では `--wait-timeout` の指定をお勧めします。
- アップグレード用 Job は既存のネットワークを使います。ネットワーク設定の変更は、新しいバージョンの起動時に反映されます。再作成が必要なネットワークをフックの Job のサイドカーがまだ使っている場合、teachart は警告を表示してサイドカーを停止し、その Job が再び実行されるまで停止したままになります。アップグレード用 Job が失敗、タイムアウト、中断した場合も、そのサイドカーは停止します。
- アップグレード用 Job のコンテナは次回の実行またはアンインストールまで残るため、`teachart logs <service>` で出力を確認できます。`helm.sh/hook-delete-policy` は Compose では効果がありません。
- 同名の ConfigMap、Secret、PVC が複数ある場合、フックの Job は自身と同じフックが付いたもの、フックのないもの、インストールまたはアップグレードの別のフックが付いたものの順に優先して使います。
- テンプレートは常にインストールとしてレンダリングされるため、`.Release.IsUpgrade` が true のときだけレンダリングされる Job は実行されません。

`teachart convert` で書き出したプロジェクトでは、アップグレードのフックだけが付いた Job を自分で実行してください。表示されたコマンドを順に実行し、失敗したらそこで中止します。例：

``` bash
docker compose run --rm pre-migrate
docker compose up -d
docker compose run --rm post-migrate
```

メインコンテナが複数ある Job では、`docker compose up --abort-on-container-failure` にそれらのサービスをすべて付けたコマンドが表示されます。
インストールのフックも付いた Job は `docker compose up` で起動するため、個別に実行する必要はありません。このコマンドは、インストールのフックが付いたすべての Job を毎回再実行します。
CronJob と同様に、`compose.yaml` には、アップグレードのフックだけが付いた Job の Secret と、後述のとおり Helm への逆変換用に保存されるインストール用 Job の Secret が含まれます。フックが付いた Secret もすべて含まれます。機密情報として扱ってください。

Helm に逆変換すると、アップグレードのフックだけが付いた Job は元のフックの Job として復元されます。チャートのインストール用 Job のうち 1 つでも `default` 以外の ServiceAccount を指定していれば、そのチャートのインストール用 Job もすべて復元されます。アカウント、フック、重み、削除ポリシーに加え、Job が使う通常の ConfigMap、Secret、PVC も元に戻ります。

- 復元される Job のサービスに Compose プロジェクトで加えた変更は反映されません。
- `helm uninstall` はフックのリソースを削除しないため、復元された Job やフックの ServiceAccount は、元のチャートと同様にアンインストール後も残ることがあります。

次のいずれかに当てはまる場合、インストール用 Job は 1 つも復元されず、initContainer またはフックのない Job に変換されます（「Compose を Helm に変換する」のマッピングを参照）。

- `pre-install` Job に必要な ServiceAccount、ConfigMap、Secret、PVC がチャートに含まれているものの、`pre-install` フックが付いたものがない。任意（optional）の参照は対象外。
- `pre-install` Job が、チャートに含まれない PVC をアプリケーションと共有している。変換後のチャートはこの PVC を通常のリソースとして作成するため、Job の実行に間に合わない。
- リリースの名前空間の外にあるインストール用 Job がある。
- 復元すると、異なる名前空間にある同名のリソース（PVC や ConfigMap など）がチャート内で重複し、変換がエラーになる。
- Compose プロジェクトが手書きであるか、古いバージョンの teachart で生成された。

このように変換された Job は、自身の ServiceAccount を失ったり、アカウントを利用できない時点で起動したりすることがあります。teachart はどちらの場合も警告を表示し、`--strict` では失敗します（未対応の機能の「Compose → Helm」を参照）。

#### レプリカと環境変数

複数のレプリカを持つ StatefulSet は `db-0`、`db-1` などに分割されます。各レプリカには専用のホスト名、
`volumeClaimTemplates` に対応する名前付きボリューム、`db-0.headless` やそれに上記の名前空間と DNS 接尾辞を付けたエイリアスが割り当てられます。
固定ホストポートを公開するのは序数 0 のレプリカだけです。`podManagementPolicy` が `Parallel` でない場合、
後続のレプリカは `depends_on` で直前のレプリカを待ちます。ヘルスチェックがあれば `service_healthy`、なければ `service_started` を使います。

downward API からは `metadata.name`（Pod 名）、`metadata.namespace`、`status.podIP` を取得できます。
初期化コンテナを含むいずれかのコンテナが Pod 名や IP を要求すると、Deployment や ReplicaSet の複数レプリカも分割されます。
`status.podIP` を使うと、最初の通常コンテナに Pod の固定 `ipv4_address` が `10.213.0.0/16` 上で割り当てられます。起動時に Docker がアドレス範囲の重複を報告したら、
`compose.yaml` のサブネット、アドレス、参照先の値を一緒に変更して再試行してください。
CronJob と、アップグレードのフックだけが付いた Job は `status.podIP` に対応していません。
teachart は `envFrom` を読み込んだ後、`env` 内の `$(VAR)` を宣言順に展開し、続いて `command` と `args` 内の参照を展開します。
未定義の参照はそのまま残り、`$$` はドル記号一つを表します。

### Compose を Helm に変換する

リポジトリのルートで以下の例のいずれかを実行します。最後の例ではローカルにチェックアウトした TeaChart チャートと values ファイルを使います。
この例の `local.yaml` では `gitea.admin.password` を必ず設定してください。`postgresql.enabled` が `false` でない限り、`postgresql.auth.password` も必要です。

``` bash
teachart convert tests/data/compose -p demo
teachart convert tests/data/compose/compose.yaml -p demo -o ./out
teachart convert --dir ../gitea -p gitea -f local.yaml --set gitea.admin.username=kindadmin
```

- `auto` モードで `.yaml` または `.yml` ファイルを渡す場合、`services` が必要です。Compose は環境変数と `.env` を使って変数を展開します。
- ディレクトリに `compose.yaml` と `Chart.yaml` がある場合は `Chart.yaml` が優先されます。Compose を使うにはファイルを直接指定してください。
  `Chart.yaml` がなければ `compose.yaml`、`compose.yml`、`docker-compose.yaml`、`docker-compose.yml` の順に探します。
- 標準の Helm チャートは前述のとおり Compose に変換します。TeaChart チャートは `-f/--values` や `--set` などの指定を反映して
  一時ディレクトリにレンダリングしてから変換します。`--chart-type teachart` で種類を明示できます。
- `-p` でプロジェクト名を指定します。出力先は既定で `./<project>-helm` です。`-o/--output` で変更できます。
  空でないディレクトリはエラーになります。`--force` を付けるとディレクトリを削除して置き換えます。
  警告は標準エラー、出力先の絶対パスは標準出力の最終行に表示します。`--strict` ではスキップがあると書き込み前に失敗します。
  `--publish-all`、`--kube-version`、`--ingress` 関連のフラグは効果がなく、通知を表示します。

#### 生成されるチャート

`Chart.yaml` にはプロジェクト名、`apiVersion: v2`、`version: 0.1.0` を使います。`templates/` にはサービスごとのテンプレート、
名前とラベルを定義する `_helpers.tpl`、Service の一覧と `kubectl port-forward` の例を載せた新しい `NOTES.txt` が入ります。
**名前空間ごとにインストールできるのは 1 リリースだけです。** `http://backend:9000` などのアドレスを引き続き使えるように、
リソース名にはリリース名を付けずに Compose サービス名を使います。2 回目のインストールは既存リソースとの競合で失敗することがあります。

`values.yaml` を編集するか、Helm で次の設定を上書きできます。`env` に平文のパスワードが含まれることがあるため、チャートは安全に管理してください。

| キー | 設定 |
|---|---|
| `services.<name>` | `image.repository`、`image.tag`、`image.pullPolicy`、`replicas`、`env`、`service.type`、`service.ports`、`resources` |
| `persistence.<volume>` | `size`（既定値 `1Gi`）、`storageClass`（クラス未指定の場合はクラスターの既定値） |

上の最初の変換例を実行した後、生成された `./demo-helm` に対して次のコマンドを実行します。
アップグレードで変更する `services.web.env.MESSAGE` は、デモ用プロジェクトの `web` サービスの環境変数 `MESSAGE` に対応します。

``` bash
helm lint ./demo-helm
helm template demo ./demo-helm
helm install demo ./demo-helm -n demo --create-namespace --wait
helm upgrade demo ./demo-helm -n demo --set services.web.env.MESSAGE=changed --wait
```

#### マッピング

| Compose | Kubernetes での変換結果 |
|---|---|
| `restart` なし、`always` または `unless-stopped` | Deployment。レプリカ数は `deploy.replicas` または `scale`（既定値 1）。PVC を使う場合は `Recreate` |
| `restart: "no"` または `on-failure` | 一度だけ実行するサービス。常駐サービスが直接、または一度だけ実行するサービスのみを経由して依存する場合、依存順に initContainer とボリュームを Pod に追加。別の常駐サービスに達したら、その先の依存関係はたどらない。どの Pod でも initContainer として使われなければ Job に変換し、再起動ポリシーはそれぞれ `Never` または `OnFailure` |
| `x-kubernetes.container.sidecar: true` | 常駐サービスが直接、または一度だけ実行するサービスやこの印の付いた別のサービスを経由して依存する場合、その常駐サービスの `restartPolicy: Always` の initContainer になり、ポートとプローブを保持。Kubernetes が待つのは `startupProbe` だけなので、保存されていない場合、依存元の `service_healthy` 条件は警告を表示してスキップ。Job だけが使う場合など、依存する常駐サービスがなければ独立したワークロードのまま |
| `image`、`pull_policy`、`entrypoint`、`command`、`working_dir` | イメージ、取得ポリシー（`Always`、`Never`、それ以外は `IfNotPresent`）、`command`、`args`、`workingDir` |
| `environment`、`env_file` | 明示的な `env` 項目に書き込む際、Compose のリテラル値や Helm の上書き値に含まれる `$` を `$$` にエスケープし、Kubernetes が値をそのまま扱うようにする |
| `user`（`uid` または `uid:gid`） | 数値の UID を `securityContext.runAsUser` に設定し、数値の GID も指定されていれば `runAsGroup` に設定。`root` は UID を 0 に設定し、`runAsGroup` は未設定のまま。`root:root` は UID と GID を両方とも 0 に設定 |
| `privileged`、`read_only`、`cap_add`、`cap_drop` | `securityContext` の特権モード、読み取り専用ルートファイルシステム、ケーパビリティ |
| `ports`、`expose` | コンテナポートを使う同名の ClusterIP Service。ホストポートが 30000–32767 なら `nodePort` に設定して NodePort に変更。それ以外のホストポートは破棄 |
| `healthcheck`（`CMD` または `CMD-SHELL`） | exec の生存確認・準備確認プローブ。シェルコマンドには `/bin/sh -c` を使用。間隔、タイムアウト、開始期間、再試行回数から周期、タイムアウト、初期遅延、失敗しきい値を設定 |
| `deploy.resources.limits` / `reservations` | CPU とメモリの `resources.limits` / `requests` |
| 匿名ボリューム | マウントごとに個別の `emptyDir` を作成して通知 |
| `x-kubernetes.emptyDir: true` が付いた名前付きボリューム | Pod 内で共有する `emptyDir` として復元。Compose 専用のサービスとその依存関係はストレージの種類に影響しない |
| 通常の名前付きボリューム | Compose のボリュームキーを DNS ラベルに正規化して PVC 名に使用（`db_data` は `db-data`）。既定のアクセスモードは `ReadWriteOnce`。異なるキーが正規化後に同じ PVC 名になると変換に失敗 |
| プロジェクト内のファイルや TeaChart のレンダリング先のファイル・ディレクトリのバインドマウント | 同じマウント先に読み取り専用の ConfigMap を配置。ファイルごとに 1 キー |
| 存在しないパスを含む、プロジェクト内のその他のディレクトリ | PVC `<service>-<directory>`。同じ Pod 内では同じマウント元の PVC を共有。既存データはコピーしない |
| `/etc/localtime` などプロジェクト外のバインド元 | ノード上の読み取り専用 `hostPath` に変換して通知。Docker ソケットのマウントはスキップ |
| `configs`（`file` または `content`）、`secrets`（`file`） | ConfigMap または Secret を `target` にマウント。既定はそれぞれ `/<name>` または `/run/secrets/<name>`。明示した `mode` を優先し、省略時は `.sh` が `0755`、他は `0444`。Helm から変換したサービスでは代わりに Kubernetes の既定値 `0644` を使用 |
| `--ingress` で追加したプロキシ | ポート、設定、ボリュームとともに省く。元の Ingress をすべてのアノテーションとともに復元し、チャートに含まれていた TLS Secret も復元 |
| CronJob のスケジューラーとタスク用サービス | 省き、元の CronJob を復元。「CronJob」を参照 |
| アップグレードのフックだけが付いた Job | 元の Job を、フック、重み、削除ポリシー、使用する ConfigMap、Secret、PVC とともに復元。`compose.yaml` でそのサービスに加えた変更は反映しない |
| インストールのフックが付いた Job | チャートのインストール用 Job のうち 1 つでも `default` 以外の ServiceAccount を指定していれば、アップグレードのフックだけが付いた Job と同様に、すべて元の Job として復元。例外は「フックの Job」を参照。それ以外は上記の `restart: "no"` の規則に従い、initContainer またはフックのない Job に変換。この場合、アップグレードのフックも付いていた Job を `helm upgrade` はフックとして実行しなくなる。復元したフックの Job と同名であれば `<name>-install` に改名し、通知を表示 |
| 生成されたワークロードがマウントするフック付き PVC | 復元した `pre-install` Job も使う場合は、`pre-install` フックだけを残し、削除ポリシーから `hook-succeeded` を除く。使わない場合は、フックが `pre-install` だけで、削除ポリシーに `hook-succeeded` を含まないときに限りフックを維持。それ以外は通常の PVC に変換し、通知を表示。この PVC がフックのリソースとしてまだ存在する場合、`helm upgrade` に `--take-ownership` が必要になることがある |

#### `x-kubernetes`

Docker Compose はこれらの拡張を無視します。Kubernetes 専用の設定を追加したり、Helm → Compose で書き込まれたメタデータを再変換用に残したりできます。
未知の拡張フィールドや型の誤りがあると、フィールドのパスを含むエラーを表示します。

``` yaml
services:
  worker:
    image: busybox:1.37.0
    command: [httpd, -f, -p, "8080"]
    volumes: ["/var/run/docker.sock:/var/run/docker.sock"]
    x-kubernetes:
      serviceAccountName: worker
      environment: {BACKEND: "kubernetes"}
      excludeVolumes: [/var/run/docker.sock]
      files: {"/etc/worker.conf": "mode=cluster"}
      ports: [8080]
x-kubernetes:
  manifests:
    - apiVersion: v1
      kind: ServiceAccount
      metadata: {name: worker}
```

| 場所 | フィールドと動作 |
|---|---|
| `services.<name>.x-kubernetes` | `serviceAccountName` は Pod のアカウントを指定。`environment` は文字列の環境変数を追加し、同名の値を上書き。`excludeVolumes` はコンテナ内のパスでマウントを除外し、スキップに数えない。`files` は追加のマウント先と ConfigMap のファイル内容の対応を指定 |
| 同じサービス | `composeOnly` は任意の真偽値（既定値 `false`）。`true` の場合、このサービスとこれを依存先とするすべての `depends_on` 項目をチャートから省く。どちらもスキップに数えない |
| 同じサービス | `composeOnlyDependsOn` は Compose での起動順だけを決める `depends_on` 項目のリスト。これらはチャートから省かれ、スキップには数えない。対象のサービスが削除されている場合は通知を表示する。`depends_on` にない名前は無視する |
| 同じサービス | `hook` は初期化コンテナやヘルパーを含め、フックの Job に属するすべてのサービスを示し、`upgrade` と `rollback` がこれで識別する。Helm → Compose の変換が `job`（`<namespace>/<name>`）、`types`（`pre-install`、`post-install`、`pre-upgrade`、`post-upgrade` のリスト）、`weight`（既定値 0）を設定する |
| 同じサービス | `composeOnlyHealthcheck` は任意の真偽値（既定値 `false`）。`true` の場合、teachart は Compose の `healthcheck` を無視し、保存されたプローブだけを復元する。`httpGet` と `tcpSocket` から変換したヘルスチェックと、`exec` を含むネイティブサイドカーのすべてのヘルスチェックに設定される。保存された `livenessProbe` がなければ、そのヘルスチェックはスキップとして扱う。ただし、`startupProbe` が保存されたサイドカーは除く |
| 同じサービス | `tlsSecrets` は `--ingress` のプロキシに設定され、`spec.tls` が参照するチャートの Secret を列挙する。各項目は `name`、`data`（Secret のキーとトップレベルの Compose secret 名の対応、データのない Secret では `{}`）、任意の `type`（既定値 `kubernetes.io/tls`）を持つ。teachart はこれらの Secret をファイルの現在の内容で復元する。`data` が `{}` の項目は復元されず、同じ名前で内容が異なる別の Secret がある場合に変換をエラーで終了させるためだけに使う。`manifest: true` は、CronJob が使う Secret など、`x-kubernetes.manifests` にも保存されている Secret を示す。この場合、ファイルを変更すると `manifests` の Secret に反映される。この指定がない場合、`manifests` にある同名の Secret と内容が異なると、変換はエラーで終了する。ただし、その Secret に Helm フックが付いていて Ingress と同じ名前空間のものであれば、両方とも維持する |
| 同じサービス | `ports` はポート番号またはオブジェクトを追加。オブジェクトには `port` と任意の `name`、`targetPort`（番号または名前）、`protocol`（`TCP`、`UDP`、`SCTP`）を指定。`livenessProbe`、`readinessProbe`、`startupProbe` は Kubernetes のプローブを指定し、自動生成された同種のプローブを上書き |
| 同じサービス | `podSecurityContext` は Pod レベルの `fsGroup`、`fsGroupChangePolicy`（`Always` または `OnRootMismatch`）、`supplementalGroups` を復元。対応する `group_add` の項目はスキップに数えない |
| 同じサービス | `fileDirectories` は、ConfigMap または Secret のボリューム全体がマウントされていたコンテナ内のディレクトリのリスト。各項目は `path` と、任意の `secret: true`、`defaultMode`、`modes`（ファイルパスとモードの対応）を持つ。そのパスにマウントしたディレクトリと、その配下にマウントしたすべてのファイル（`configs`、`secrets`、`x-kubernetes.files`、単一ファイルのバインドマウント）は 1 つのボリュームに戻り、Kubernetes が作成するシンボリックリンクも復元される。ConfigMap と Secret の両方に由来する場合は `projected` ボリュームになる。プロジェクト外のファイルのバインドマウントはスキップ |
| `services.<name>.x-kubernetes.container` | `pod` は元の Pod を識別する。Helm に戻す際、teachart は `pod` が同じ常駐 Compose サービスを複数のコンテナを持つ一つのワークロードにまとめ、0 から始まる `index` で元のコンテナ順を復元する |
| 同じ `container` | `ports` に `containerPort`、`name`、`protocol` を記録。`primary: true` は最初の通常コンテナを示す。Service の転送先は復元された Pod になる。`pod` がない旧形式のプロジェクトでは、数値で指定した転送先ポートをどのコンテナも宣言していない場合、最初の通常コンテナに対応するサービスを使う |
| 同じ `container` | `sidecar` はネイティブサイドカーを示す任意の真偽値（既定値 `false`）。Helm → Compose が設定し、自作の Compose ファイルでも使える。変換結果は上記のマッピング表を参照 |
| 同じ `container` | `$(VAR)` 式や downward API 参照を保持するため、元の `command`、`args` と明示的な `env` 項目を保存。`env` は同名の項目も含めて宣言順を維持する。`configMapKeyRef` と `secretKeyRef` は解決した値をリテラルとして保存。`x-kubernetes.environment` や Helm の values で上書きされるのは、各変数名の最後の定義だけ |
| 同じ `container` | `envFrom` は継承した値を解決し、名前と値の組として保存。Helm に戻す際、teachart はこれらの値を新しく生成する Secret に書き込み、`envFrom.secretRef` で参照する。明示的な `env` 項目は同名の継承値より優先される |
| 同じサービス | `statefulSet` には `name`、`ordinal`、`serviceName`、`replicas` が必須。任意の `podManagementPolicy` と `volumeClaimTemplates` で起動順とボリューム要求を復元。同じ StatefulSet 名のサービスを統合し、最小の序数のコンテナを Pod テンプレートに使用 |
| トップレベルの `x-kubernetes.services` | 自動生成する Service を置き換える。各項目に DNS ラベルの `name`、`selector`（Compose サービス名のリスト）、`ports`（上記のオブジェクトに `nodePort` も指定可能）が必須。任意の `type` は `ClusterIP`、`NodePort`、`LoadBalancer` のいずれか。`headless: true` で `clusterIP: None` を設定。`publishNotReadyAddresses: true` で準備が完了していない Pod の DNS レコードも維持 |
| トップレベルの `x-kubernetes.manifests` | Role や RoleBinding など、`apiVersion` と `kind` を持つリソースのリスト。各項目を別のテンプレートに保存。`{{` をエスケープし、`metadata.namespace` を削除して名前空間に属するリソースにはリリースの名前空間を使用。ロールバインディングの ServiceAccount サブジェクトも、元のリリースとは別の名前空間を指定していない限り同様。Helm → Compose の変換では、各 CronJob と復元対象の各フックの Job（「フックの Job」を参照）、それが使う ConfigMap と Secret、ほかのワークロードが使わない PVC もここに保存。フックが付いた ConfigMap、Secret、PVC は、使われていなくても必ず保存 |
| `services.<name>.x-kubernetes.statefulSet.volumes` | Compose ボリューム名が `<claim>-<set>-<ordinal>` と異なる場合、ボリューム要求テンプレート名との対応を記録 |
| `volumes.<name>.x-kubernetes` | `accessModes`（リスト）、`size`、`storageClassName` で PVC の既定値を設定。`storageClassName` に空文字列を明示するとクラスを使わない |
| 同じボリューム | `emptyDir` は任意の真偽値（既定値 `false`）。`true` の場合は Pod 内の `emptyDir` として復元 |
| 同じボリューム | `claimName` は任意で、PVC 名を指定する。省略時はボリュームのキーから名前を決める。復元する CronJob やフックの Job がその PVC を使う場合、またはフックが付いた PVC をサービスがマウントする場合に、teachart が設定する。CronJob がスキップされ、どのサービスもマウントしないボリュームにも設定する |

プロジェクトを Helm に戻すときは、生成時と同じか、より新しいバージョンの teachart を使ってください。古いバージョンは `composeOnlyHealthcheck`、`tlsSecrets`、`hook` などの新しいフィールドを認識できず、エラーになります。

名前の衝突を避けるため、teachart は `<workload>-<container>` に `-inherited-env-<hash>` を付けます。
ハッシュには、ワークロード名、NUL バイト一つ、コンテナ名を順に連結して計算した SHA-256 の先頭 12 桁の 16 進数を使います。
Secret 名全体が 63 文字以内に収まるように必要に応じて接頭辞を短縮し、接頭辞の末尾のハイフンを取り除きます。

継承した環境変数を格納する Secret のマニフェストをレンダリングし、そのリストを JSON に変換して SHA-256 チェックサムを計算します。
Deployment と StatefulSet では、この値を Pod テンプレートの `checksum/inherited-env` アノテーションに設定します。Helm のアップグレードで継承値を変更すると、
チェックサムが変わってロールアウトが始まり、新しい Pod に変更が反映されます。

単独の Job では Pod テンプレートを変更できないため、このアノテーションを付けません。継承値を変更した後は、
Job を削除して作成し直すか、Helm リリースをアンインストールしてから再インストールして、新しい値で実行してください。

### kind でテストする

通常のテストには 2 GB 以上、Gitea HA サンプルには 4 GB 以上のメモリを確保してください。このサンプルの実測ピークは、kind ではノード全体で約 2.9 GiB、Compose では約 810 MiB でした。WSL2 の既定の上限はホストメモリの半分です。
上限を引き上げるには `%UserProfile%\.wslconfig` の `[wsl2]` に `memory=4GB` 以上を設定します。作業を保存してから PowerShell で
`wsl --shutdown` を実行し、WSL と Docker を再起動してください。

1. PowerShell で `wsl --install -d Ubuntu` を実行して Ubuntu をインストールします。WSL2 エンジンを使う設定で Docker Desktop をインストールし、
   **Settings → Resources → WSL Integration** で Ubuntu を有効にして Docker Desktop を起動します。
2. Ubuntu に [Go](https://go.dev/doc/install) 1.27 以降をインストールし、`sudo apt update && sudo apt install make git curl tar` を実行します。
   Linux または WSL2（amd64 または arm64）でリポジトリのルートから次のコマンドを実行します。

``` bash
docker version
docker compose version
make kind-tools
export PATH="$PWD/bin:$PATH"
make kind-up
kubectl --context kind-teachart get nodes
make test-e2e-kind
```

`make kind-tools` は kind v0.33.0、kubectl v1.38.0、Helm v4.3.3 を `bin/` にインストールします。
`make kind-up` は `teachart` クラスター（固定イメージ `kindest/node:v1.37.0`）を作成または再利用し、local-path-provisioner v0.0.39 で
単一ノードの ReadWriteMany テスト用に `teachart-rwx` を設定します。

`make test-e2e-kind` は teachart をビルドし、チャートを変換・検査して一時的な名前空間にインストールします。
ポート転送でデモを確認し、最後に名前空間を削除します。管理者ログインとランナーの状態も確認するには、事前に [TeaChart/gitea](https://github.com/TeaChart/gitea)
のチェックアウト先の絶対パスを環境変数 `TEACHART_GITEA_CHART_DIR` に設定してください。未設定なら Gitea のテストをスキップします。
ツールやコンテキストがない場合もスキップします。既定の `make test` には kind のテストは含まれません。
ヘルスチェックのテスト（`TestProbe…`）は Docker だけを使い、クラスターは不要です。Docker がなければ失敗します。

| ターゲット | 実行内容 |
|---|---|
| `make test-samples-roundtrip` | 四つの[サンプル](tests/samples/README.md)を Compose に変換してから Helm に戻し、`helm lint` を実行。Docker やクラスターは不要。Helm がなければスキップ |
| `make test-e2e-samples` | `gitea-default`、`gitea-ha`、`grafana`、`keycloak` を Compose で実行し、往復変換を検査して生成されたチャートを kind でテスト |
| `make test-e2e-samples SAMPLES=gitea-ha` | HA のみを実行。複数選ぶ場合は名前をカンマで区切る |
| `make kind-down` | `teachart` クラスターを削除 |

サンプルは必要なポートが空いている隔離されたホストで実行してください。公開済みのテスト用認証情報を使い、すべてのインターフェイスでポートを公開する場合があります。
Docker Hub の取得制限に達した場合は `docker login` を実行し、サンプルの一覧で該当する各イメージについて `docker pull IMAGE:TAG` と
`kind load docker-image --name teachart IMAGE:TAG` を実行してください。

### 未対応の Helm と Kubernetes の機能

**スキップ** は変換先でその項目を利用せず、警告を表示することを示します。`--strict` ではエラーになります。
**通知** の場合は厳格モードでも変換を続けます。往復変換では一部のメタデータを保持しますが、元のテンプレートは復元できません。

#### Helm → Compose

| 機能 | 処理 |
|---|---|
| HPA、PDB、NetworkPolicy、IngressClass、ServiceAccount、Role/RoleBinding、レンダリングされた CRD など未知の種類 | 種類ごとにスキップ。レンダリングされたリソースは Helm に戻すため `x-kubernetes.manifests` に保存。`crds/` のファイルはテンプレートのレンダリング対象外 |
| `--ingress` を指定しない場合の Ingress、または `v1beta1` など `networking.k8s.io/v1` 以外の API の Ingress | スキップし `manifests` に保存。このような Ingress だけが使う TLS Secret は保存しない |
| Ingress のバックエンドが `resource`、ExternalName Service、フックの Service のいずれか、Service か TCP ポートが存在しない、または Service に対応するワークロードがない（Job と CronJob は対象外） | スキップ。そのパスは 503 を返す。パスを省くと、より短いパスに一致したリクエストが誤ったサービスに届く可能性があるため |
| Go で解析できない正規表現を含む Ingress のパス | そのパスをスキップ。同じホスト名のほかのパスがそのリクエストを受け取る場合がある。503 を返すべきパスの場合は、より長いパスに一致しない限り、正規表現の先頭の固定文字列で始まるすべてのリクエストに 503 を返す |
| Kubernetes が受け付けない Ingress のホスト名 | 該当するルールまたは TLS の項目をスキップ |
| ホスト名、パス、種類が同じ Ingress のルール、または複数のデフォルトバックエンド | 競合の警告を表示。`--strict` でも失敗しない。名前空間と名前の順で最初のものを使用 |
| Ingress のパスの種類 `ImplementationSpecific` | `Prefix` として扱う |
| 未対応の Ingress アノテーション | 「Ingress のアノテーション」を参照 |
| `auth-secret` または `auth-tls-secret` アノテーションだけが参照する Secret | 保存しないため、Helm に戻しても復元されない。自分で作成する必要がある |
| CronJob | 通知。スケジューラーのサービスが Docker ソケットをマウントする。「CronJob」を参照。タスクコンテナの `livenessProbe` は無視し、別の通知を表示 |
| `@every` を使う CronJob、または `schedule` か `timeZone` が無効な CronJob | CronJob をスキップし `manifests` に保存 |
| CronJob の 1 より大きい `completions` や `parallelism`、または `status.podIP` | フィールドまたは変数をスキップ |
| アップグレードのフックだけが付いた Job の `status.podIP`、またはそのサイドカーの `exec` 以外の `startupProbe` | 変数またはプローブをスキップ |
| ネイティブサイドカーを持つ Job | 通知。Job の終了後もサイドカーは動き続けるため、手動で停止する。例外は「フックの Job」を参照 |
| テストフック、`templates/tests/`、その他の `helm.sh/hook` 付きリソース（`pre-delete` や `pre-rollback` の Job、フックの ServiceAccount など） | スキップし `manifests` に保存。インストールまたはアップグレードのフックが付いたテスト以外の Job と、それらの Job が使う、同じくインストールまたはアップグレードのフックが付いた ConfigMap、Secret、PVC はスキップしない。`lookup` は空の結果を返す |
| 同名で内容の異なる複数のフック付き ConfigMap、Secret、PVC に該当するフックの Job | アップグレードのフックが付いたものを優先して 1 つだけ使い、残りはスキップ |
| `.Release.IsUpgrade` に依存するテンプレート | 常にインストールとしてレンダリング。「フックの Job」を参照 |
| ExternalName Service またはセレクターに一致するワークロードがない Service | スキップし `manifests` に保存。`manifests` 内の Service は同名の生成される Service より優先。フックが付いている場合、置き換えるのは自動生成される Service だけで、`x-kubernetes.services` にある同名の項目はその Service とともに維持 |
| 宣言されていない名前付き `targetPort` | そのポートをスキップ。`port` と解決後のポートが異なると、エイリアスではポートを変換できないため `targetPort` に接続するよう通知 |
| ランダムなホストポート | 複数レプリカの Deployment と ReplicaSet はランダムなホストポートを使用。通知に記載されたサービス名を使う。単一の `web` サービスをスケールした場合、2 番目のレプリカは `docker compose port --index 2 web 8080` で確認。`web-0` と `web-1` に分割された場合は `docker compose port web-1 8080` を使用（通知の `docker compose port --index 1 web-1 8080` と同じ） |
| 固定ホストポート | StatefulSet では序数 0 のレプリカだけが Service のポートを公開。固定ポートとプロトコルが重複すると競合を警告し、起動に失敗する場合がある |
| DaemonSet、大規模な StatefulSet | 通知。DaemonSet は 1 レプリカ、StatefulSet は全レプリカを起動（10 を超えると CPU とメモリの使用量について通知） |
| ワークロード名の重複 | 通知し、種類を小文字にして末尾に追加。それでも重複すればエラー |
| `grpc` の生存確認プローブ | スキップ。`httpGet` と `tcpSocket` は変換するが、指定した名前のポートがコンテナにない場合や、`host` がなくポートを Pod 内の別のコンテナだけが宣言している場合はスキップ |
| 準備確認・起動プローブ | Compose では警告なしで無視。ただし `startupProbe` は `httpGet` と `tcpSocket` の生存確認プローブの `start_period` を延ばす。`httpGet`、`tcpSocket`、`grpc` のプローブは Helm への逆変換用に `x-kubernetes` に保存。ネイティブサイドカーでは `startupProbe` が `healthcheck` になり（変換できなければ警告を表示してスキップ）、`exec` プローブも保存 |
| `spec.nodeName` などその他の downward API フィールドや `resourceFieldRef` | Compose では変数をスキップ。Helm に戻すために元の参照を `x-kubernetes.container.env` に保存 |
| `runAsUser` のない `runAsGroup` | グループをスキップ |
| レンダリング結果で、ワークロードの名前空間に ConfigMap や Secret がない場合 | 該当する環境変数の取得元、変数、ボリュームをスキップ。ほかの名前空間に同名のリソースがあれば、それは使わないが、その名前空間を警告に表示。任意の参照がない場合は警告なし |
| ワークロードの名前空間にある ConfigMap や Secret にキーがない場合 | 該当する変数、マウントするキーをスキップ。警告にはキーとリソースを表示し、ほかの名前空間は検索も表示もしない。任意の参照がない場合は警告なし |
| 2 つの ConfigMap または 2 つの Secret の `files/` 配下のディレクトリが同じになる場合 | エラー。何も書き込まない |
| 未定義のボリュームまたは未対応のボリューム種別 | マウントまたはボリュームをスキップ |
| ConfigMap/Secret のキーに一致しない `subPath`、または絶対パスか `..` を含む PVC の `subPath` | マウントをスキップ |
| 以前のバージョンでインストールした `volumeClaimTemplates` ボリュームの `subPath` | `subPath` をスキップし、ボリューム全体をマウント。データの移動方法は「PVC のサブディレクトリ」を参照 |
| PVC の `subPathExpr` | 式をスキップし、ボリューム全体をマウント |
| `emptyDir` 全体と `subPath` の両方をマウントする場合、または `a` と `a/b` のように `subPath` が入れ子の場合 | 別々のボリュームではファイルを共有できないため、`subPath` のマウントをスキップ。`emptyDir` の `subPathExpr` もスキップ |
| 複数レプリカの Deployment のコンテナが共有する `emptyDir` | 通知。Compose ではレプリカ内だけで共有できないため、各サービスが個別のマウントを使用 |
| 複数レプリカの Deployment で非 root コンテナが使う `emptyDir` | 通知。Compose はレプリカごとの匿名ボリュームの書き込み権限を調整しない |
| `fsGroup` | 非 root ユーザーを指定するコンテナがある場合、PVC ボリュームのルートに適用（上記の対応表の説明を参照）。それ以外は Helm に戻すために `x-kubernetes` に保存するだけ |
| `medium: Memory` の共有 `emptyDir` | サービス間で tmpfs を共有できないため、通知して名前付きボリュームに変更。Compose で拡張するサービスには個別の tmpfs を使用 |
| Windows | `hostPath` をそのまま出力。動作は Docker Desktop に依存。Secret のモード `0600` は強制されない |

#### Compose → Helm

| 機能 | 処理 |
|---|---|
| 異なる名前空間のワークロード | 生成されるチャートは一つの名前空間を使用。元の名前空間が異なるワークロードの名前がその名前空間で重複する場合、変換はエラーで終了 |
| 異なる名前空間の ConfigMap、Secret、PVC | CronJob や復元したフックの Job が使う ConfigMap や Secret、または Ingress の TLS Secret の名前が、その名前空間で保存済みの別の ConfigMap や Secret と重複する場合、内容が同じものは一つのリソースにまとめ、内容が異なれば変換はエラーで終了。CronJob や復元したフックの Job が使う PVC はデータが異なる可能性があるためまとめない。その名前空間で別の PVC と名前が重複する場合、変換はエラーで終了。`manifests` にあるフック付きの ConfigMap と Secret も、互いに、または `manifests` のほかの同名リソースとまとめることはない |
| 未設定の `${TAG}`、無効なフラグ | 通知して空文字列に置換。`${TAG:?}` は未設定または空ならエラー。`--publish-all`、`--kube-version`、`--ingress` 関連のフラグは通知して無視 |
| `networks`（通常の既定ネットワークを除く）、`network_mode`、`container_name`、`hostname`、`logging`、未対応のサービスや `deploy` のフィールド | 報告されたフィールドごとにスキップ。ネットワークエイリアスや固定 IP は Kubernetes のネットワーク設定に反映されない |
| 未対応の入れ子のオプション | 報告されたパスごとにスキップ。例は `healthcheck.start_interval`、`ports[0].host_ip`、ingress 以外のポートの `mode`、`configs` や `secrets` の `uid` と `gid`、`volumes[0].bind.propagation`、`volumes[0].volume.nocopy`。Kubernetes はイメージの内容をコピーしないため、`emptyDir` ボリューム、`volume.subpath` を使うマウント、`podSecurityContext.fsGroup` がある場合の `nocopy` は報告しない |
| `group_add` | `x-kubernetes.podSecurityContext` にないグループをそれぞれスキップ |
| `depends_on.<service>.restart: true` または `required: false` | 依存先が initContainer になる場合も各オプションをスキップ |
| `build` | `image` があれば `build` をスキップ。`image` がなければエラー |
| 無効なサービス名 | 通知して小文字に変換。`_` など連続した無効文字を `-` に置換し、両端のハイフンを削除。必要に応じて `svc-` を付け、63 文字を超える場合は短縮してハッシュを追加。環境変数内の参照は変更しない。名前や PVC の競合はエラー |
| `root` 以外のユーザー名またはグループ名 | ユーザーとグループを個別に確認し、未対応の名前ごとに警告を表示してスキップ |
| 常駐サービスを依存先とする `depends_on` | Kubernetes は起動順を保証しないため依存関係をスキップ。ただし、依存先が同じ Pod のネイティブサイドカーになる場合は除く。変換時に見つからない依存先は通知して無視。循環依存はエラー |
| 複数のサービスが同じ一度限りの処理またはネイティブサイドカーに依存する場合 | 通知し、依存する各 Pod で initContainer を実行。initContainer のポート（`expose` を含む）はスキップ。プローブは警告なしで省略。ネイティブサイドカーのポートとプローブは保持 |
| サービスの統合先の Pod が別の ServiceAccount を使う場合 | 該当する Pod ごとに、サービスの `serviceAccountName` をスキップ。コンテナは Pod のアカウントで動くため、権限が不足することがある。このバージョンの teachart で元のチャートから変換し直すか、アカウントを自分で調整する |
| 生成されたフックのない Job の ServiceAccount またはそのバインディングが、フックの実行中しか利用できない場合 | 警告を表示し、スキップとして扱う。Job が失敗したり、インストールが完了しなかったりすることがある。対処法は上の行と同じ |
| `ports`、`expose`、拡張のポートがすべてない場合 | 通知し、Service を自動生成しない |
| 匿名ボリューム | `<service>: mapped anonymous volume at <path> to emptyDir` と通知。ボリュームの寿命は Pod と同じ。この変換は `--strict` でも成功する |
| `/var/run/docker.sock`、`tmpfs` など未対応のマウント種別 | マウントをスキップ。対象パスを明示的に除外すればスキップに数えない。`excludeVolumes` に一致するマウントがなければ通知 |
| 外部ファイルや環境変数から取得するファイル（`configs` / `secrets`） | ファイルをスキップ。通常のサービスの `env_file` は読み込む。ファイルや生成した ConfigMap/Secret のデータが 1 MiB を超えるとエラー |
| プロジェクト外のバインド元やプロジェクト内の空でないディレクトリ | 通知。前者はノード上のパスを読み取り専用でマウントし、後者は内容をコピーせず PVC を作成 |
| 古い `statefulSet` メタデータ | 通知。序数に欠番があれば 0 から振り直し、欠落したレプリカを無視して残った序数の種類数を `replicas` に設定 |
| 古い Service の `selector` | 通知して存在しないサービスと initContainer を無視。元のリストが空でなく、対象がすべてなくなった場合は Service を省略 |

ほかにプロジェクトファイルに関する CLI 警告が二つあります。`teachart init` は既存ファイルを上書きする前に警告します。
`teachart uninstall --volume` は非推奨の警告を表示し、`--volumes` として処理します。

### チャート開発者向けガイド

#### チャートを作成する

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
`git+https://`、`git+ssh://`、`git+file://` でリポジトリのアドレスだけを書くと、ルートにあるチャートを使います。`version` には正確なタグ名を指定し、存在しないタグはエラーになります。省略するか `latest` を指定すると、[リポジトリと同じ規則](#git-リポジトリの追加と更新)でタグを選びます。優先順は、最も高い安定版、最も高いプレリリース、コミット日時が最も新しいタグです。タグがなければデフォルトブランチの最新コミットを使います。安定版がある場合にプレリリースを使うには、`version` にそのタグを指定します。対象になるのは、リモートに現在あるタグだけです。Git の依存関係では `Chart.lock` を無視します。

この例では `cache.enabled` を `false` にすると、キャッシュサービスを除いて親チャートをレンダリングできます。

``` bash
teachart template --dir ./demo --set cache.enabled=false
```

サブディレクトリのチャートを使うには、Git アドレスの後ろに `//` とパスを付けます。この場合の `version` は[複数のチャートを置く場合のタグ規則](#1-つの-git-リポジトリに複数のチャートを置く)に従うため、次の例の `1.2.0` では、まず `worker-1.2.0` を探します。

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

#### OCI レジストリへのプッシュ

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

### TeaChart 開発者向けガイド

#### 開発環境を準備する

このリポジトリを [Dev Container](.devcontainer/devcontainer.json) で開くことをおすすめします。
Go 1.27 と Docker-in-Docker が用意され、コンテナの作成後に `make deps` が実行されます。
チャートをインストールするテストには、稼働中の Docker デーモンが必要です。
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

#### CI

プルリクエストと `main` へのプッシュの際に、[build-tests.yml](.github/workflows/build-tests.yml) が Ubuntu 上で次のコマンドを実行します。プルリクエストを作成する前にローカルでも順番に実行してください。

``` bash
make deps
make checks
make lint
make build
make test
```

`v*.*.*` に一致するタグをプッシュすると、[release.yml](.github/workflows/release.yml) が `make deps`、`make checks`、`make lint`、`make test` を順に実行します。すべて成功すると、GoReleaser が 6 種類のアーカイブと `checksums.txt` を作成して公開します。

#### リリース

タグを付ける前に、`.github/release-notes/vX.Y.Z.md` をマージしておきます。内容はレベル 2 の見出し `Highlights` で始めます。ファイル名はタグと一致させる必要があり、プレリリースにもこのファイルが必要です。ファイルがない場合、リリースは失敗します。

続いて、対象のコミットに `vX.Y.Z` タグを付けてプッシュします。`v0.1.0-rc.1` のように `-` を含むタグはプレリリースになります。リリースノートの PR 一覧は引き続き GitHub が自動生成します。

``` bash
git tag v0.1.0-rc.1
git push origin v0.1.0-rc.1
```

同じタグで再度公開すると失敗します。再公開するには、先に GitHub Release とタグを削除してから、タグを作り直してプッシュしてください。

`teachart version` は先頭行に `teachart version <tag>`（先頭の `v` を含む）を表示し、続いてコミット、ビルド日時、コミット日時、Go バージョン、プラットフォームを 1 行ずつ表示します。
`--format` には `text`（デフォルト）、`json`、`yaml` を指定できます。`--short` は形式を指定してもバージョンだけを出力します。
`make build` は `git describe --tags --always --dirty` を使います。到達可能なタグがない場合はコミットの短縮ハッシュを表示し、ローカルに変更がある場合は `-dirty` が付きます。
Makefile のリンカーフラグを指定せずに `go build` を実行すると、`teachart version` には `(devel)` と表示されます。

``` bash
teachart version
teachart version --short
teachart version --format json
teachart version --format yaml
```

#### コードの構成

| ディレクトリ | 内容 |
| --- | --- |
| `cmd/teachart` | CLI コマンドとオプション |
| `internal/query` | Git と Helm の取得元へのバージョン問い合わせで共用する補助関数 |
| `pkg/app` | デフォルト値とチャートの初期ファイル |
| `pkg/compose` | Docker Compose クライアント |
| `pkg/convert` | Kubernetes リソースから Compose プロジェクトへの変換 |
| `pkg/engine` | TeaChart の依存関係の管理、テンプレートのレンダリングとファイル出力 |
| `pkg/helmchart` | チャートの種類の判定と、標準の Helm チャートの検索、読み込み、レンダリング |
| `pkg/options` | グローバルオプションとチャートのオプション |
| `pkg/release` | デプロイしたチャートのインストール記録とリビジョン履歴 |
| `pkg/repo` | `go-git` による Git リポジトリ管理 |
| `pkg/values` | テンプレートで使う TeaChart のメタデータ |
| `tests/data` | テスト用データ |

## ライセンス

TeaChart は、Forgejo 関係者を適用対象から除外する追加条項を設けた MIT ライセンスの下で公開されています。
全文は [LICENSE](LICENSE) を参照してください。
