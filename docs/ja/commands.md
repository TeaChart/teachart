# コマンド一覧

[English](../commands.md) | [简体中文](../zh-CN/commands.md) | 日本語

[ホームページに戻る](../../README.ja.md)

すべてのオプションを確認するには `teachart <command> -h` を実行します。

| コマンド | 説明 |
| --- | --- |
| `teachart init` | TeaChart チャートを初期化します。 |
| `teachart template REPO_NAME` | テンプレートをローカルでレンダリングします。 |
| `teachart convert CHART\|COMPOSE` | 標準の Helm チャートを Compose に、または Compose プロジェクトや TeaChart チャートを Helm に変換します。 |
| `teachart lint [PATHS]` | ローカルのチャートを検査します。 |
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
