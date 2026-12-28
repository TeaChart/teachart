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
- **配布とインストール。** Compose は利用者が用意したプロジェクトからサービスを起動します。TeaChart では `teachart repo add` で Git リポジトリを追加し、`teachart lint` でローカルのチャートを検査し、`teachart template` で結果をプレビューできます。`teachart install` でサービスを起動すると、`NOTES.txt` があれば案内が表示されます。削除には `teachart uninstall` を使います。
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
アーカイブを展開し、`teachart`（Windows では `teachart.exe`）を `PATH` の通ったディレクトリに置きます。アーカイブには `LICENSE`、3 言語の README、`docs/` も含まれます。

ソースからビルドする場合は、[Dev Container](https://code.visualstudio.com/docs/devcontainers/containers) でリポジトリを開き、ルートディレクトリで次のコマンドを実行することをおすすめします。

``` bash
make build
```

生成された実行ファイルのあるディレクトリを `PATH` に追加し、`teachart version --short` でインストールを確認します。

## クイックスタート

Docker が起動していて、`teachart` に `PATH` が通っている必要があります。それぞれの例は、新しい空のディレクトリで実行してください。`curl` コマンドはページが応答するまで待ちます。これには curl 7.71 以降が必要です。古いバージョンの場合は、応答するまでブラウザーでページを再読み込みしてください。

### TeaChart リポジトリから Gitea をインストール

このチャートは Linux ホストのみに対応しています。Actions runner は Docker ソケットをマウントするため、ホストの Docker デーモンにアクセスできます。ポート 3000（Web）と 2222（SSH）は空いている必要があり、すべてのネットワークインターフェースで公開されます。

``` bash
mkdir gitea-demo && cd gitea-demo
teachart repo add gitea https://github.com/TeaChart/gitea
```

次の内容を `my-values.yaml` として保存します。プレースホルダーは、英数字だけの異なる 2 つのランダムなパスワードに置き換えてください。`openssl rand -hex 16` などで生成できます。引用符は残し、このファイルは他人に見られないように管理してください。

``` yaml
gitea:
  admin:
    password: "REPLACE_WITH_RANDOM_ADMIN_PASSWORD"
postgresql:
  auth:
    password: "REPLACE_WITH_RANDOM_DATABASE_PASSWORD"
```

``` bash
teachart install gitea -f my-values.yaml
curl --retry 30 --retry-all-errors --retry-delay 2 -fsS -o /dev/null http://127.0.0.1:3000
teachart status
```

Gitea の起動中は、`curl` が接続のリセットを報告したり、`runner` が数秒間再起動中と表示されたりすることがあります。セットアップが完了すると、`gitea-init` と `gitea-config` は終了コード 0 で終了します。

<http://127.0.0.1:3000> を開き、`gitea_admin` と設定した管理者パスワードでサインインします。アンインストールするには、同じディレクトリで次のコマンドを実行します。

``` bash
teachart uninstall
```

このコマンドは、コンテナ、ネットワーク、`.teachart/` を削除します。`gitea/`、`postgresql/`、`runner/` のデータ、`my-values.yaml`、イメージ、匿名の Docker ボリュームは残ります。`-v` を付けると、これらのボリュームも削除されます。`postgresql/` と `runner/` の所有者は root なので、削除には `sudo` が必要です。

### Helm リポジトリから podinfo をインストール

TeaChart では、Kubernetes クラスターなしで標準の Helm チャートも実行できます。ポート 9898 と 9999 は空いている必要があります。`--publish-all` を付けると、両方のポートがすべてのネットワークインターフェースで公開されます。

``` bash
mkdir podinfo-demo && cd podinfo-demo
teachart install --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0 -p podinfo --publish-all
curl --retry 30 --retry-all-errors --retry-delay 2 -fsS http://127.0.0.1:9898
teachart status -p podinfo
```

<http://127.0.0.1:9898> を開きます。公開されたポートは `teachart status` の `PORTS` 列で確認できます。チャートが表示する `kubectl` の手順は無視してかまいません。アンインストールするには、同じディレクトリで次のコマンドを実行します。

``` bash
teachart uninstall -p podinfo
```

このコマンドは、コンテナ、ネットワーク、`.teachart/` を削除し、イメージと匿名の Docker ボリュームを残します。`-v` を付けると、これらのボリュームも削除されます。`-p` を省略すると、`uninstall` はインストール記録のプロジェクト名を使います。異なる名前を指定するとエラーになり、何も変更されません。`status`、`upgrade`、`rollback` はデフォルトでディレクトリ名を使うため、ここでは `-p podinfo` が必要です。

## ドキュメント

| ドキュメント | 内容 |
| --- | --- |
| [Git リポジトリ](docs/ja/repositories.md) | Git リポジトリの追加と更新、バージョンの選択規則、1 つのリポジトリに複数のチャートを置く方法、リポジトリの保存場所。 |
| [チャートのインストールと管理](docs/ja/usage.md) | チャートの確認とインストール、Compose のオプション、状態とログの表示、アンインストール、新しいバージョンの確認。 |
| [アップグレードとロールバック](docs/ja/upgrade-rollback.md) | アップグレードのプレビュー、履歴の表示、手動または自動のロールバック。 |
| [コマンド一覧](docs/ja/commands.md) | すべてのコマンドとグローバルオプション。 |
| [標準の Helm チャートを使う](docs/ja/helm-charts.md) | チャートの種類と取得元、Helm チャートで使うコマンド、インストール時とアップグレード時の Job の動作。 |
| [Helm から Compose への変換](docs/ja/helm-to-compose.md) | ポート、ワークロード、ボリューム、ヘルスチェック、レプリカ、環境変数の変換方法。 |
| [Ingress](docs/ja/ingress.md) | ローカルのプロキシを通して Ingress のホストとパスにアクセスする方法、TLS、対応するアノテーション。 |
| [PVC のサブディレクトリ](docs/ja/pvc-subpaths.md) | PVC の `subPath` を使うための要件と、既存の古いデータをサブディレクトリに移動する手順。 |
| [CronJob](docs/ja/cronjobs.md) | Compose で CronJob をスケジュールどおりに実行する仕組みと、対応するフィールド。 |
| [Compose を Helm に変換する](docs/ja/compose-to-helm.md) | Compose プロジェクトや TeaChart チャートから Helm チャートを生成する方法と、`x-kubernetes` 拡張。 |
| [未対応の Helm と Kubernetes の機能](docs/ja/unsupported.md) | 双方向の変換でスキップまたは変更される内容。 |
| [チャート開発者向けガイド](docs/ja/chart-development.md) | TeaChart チャートの作成、依存関係とテンプレート、ローカルでの試用、OCI レジストリへのプッシュ。 |
| [TeaChart 開発者向けガイド](docs/ja/development.md) | 開発環境の準備、TeaChart のビルド、テスト（kind を使うテストを含む）、リリース、コードの構成。 |

## ライセンス

TeaChart は、Forgejo 関係者を適用対象から除外する追加条項を設けた MIT ライセンスの下で公開されています。
全文は [LICENSE](LICENSE) を参照してください。
