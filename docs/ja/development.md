# TeaChart 開発者向けガイド

[English](../development.md) | [简体中文](../zh-CN/development.md) | 日本語

[ホームページに戻る](../../README.ja.md)

## 開発環境を準備する

このリポジトリを [Dev Container](../../.devcontainer/devcontainer.json) で開くことをおすすめします。
Go 1.27 と Docker-in-Docker が用意され、コンテナの作成後に `make deps` が実行されます。
チャートをインストールするテストには、稼働中の Docker デーモンが必要です。
手動で準備する場合は、Go 1.27 の最新パッチ版、Docker、GNU make、Git をインストールしてください。
[go.mod](../../go.mod) が要求する最低バージョンは Go 1.27.0 ですが、標準ライブラリに既知の脆弱性があるバージョンでは `make checks` が実行する `govulncheck` が失敗することがあります。
`date`、`grep`、`cut` が使えるシェルで、リポジトリのルートから `make deps` を実行します。

## ビルドとテスト

| コマンド | 動作 |
| --- | --- |
| `make deps` | Go モジュールをダウンロードし、開発ツールをインストールします。 |
| `make build` | リポジトリのルートに実行ファイル `teachart` をビルドします。`./teachart version` で確認できます。 |
| `make test` | Go のテストを実行します。`TEST_TAGS` でビルドタグを、`GOTESTFLAGS` で `go test` の追加オプションを指定できます。例は `make test GOTESTFLAGS='-v -count=1'` です。 |
| `make lint` | `golangci-lint` を実行します。 |
| `make lint-fix` | `golangci-lint` を実行し、自動修正できる箇所を修正します。 |
| `make checks` | `make tidy` を実行して `go.mod` と `go.sum` の変更を確認し、続いて `misspell` と `govulncheck` を実行します。 |
| `make tidy` | `go.mod` の互換バージョンを指定して `go mod tidy` を実行します。 |

## CI

プルリクエストと `main` へのプッシュの際に、[build-tests.yml](../../.github/workflows/build-tests.yml) が Ubuntu 上で次のコマンドを実行します。プルリクエストを作成する前にローカルでも順番に実行してください。

``` bash
make deps
make checks
make lint
make build
make test
```

これらのコマンドは `build` ジョブで実行されます。このジョブは `TestUpgradeHooksOnDocker` も個別に実行し、このテストがスキップされると失敗します。ローカルの `make test` では、Linux コンテナを実行できる Docker エンジンがない場合、このテストはスキップされます。`e2e-kind` ジョブは [TeaChart/gitea](https://github.com/TeaChart/gitea) の `main` ブランチを使い、`make kind-tools`、`make kind-up`、`make test-e2e-kind`、`make test-samples-roundtrip` を順に実行します。こちらも、いずれかのテストがスキップされると失敗します。ローカルで実行する方法は [kind でテストする](#kind-でテストする)を参照してください。

`v*.*.*` に一致するタグをプッシュすると、[release.yml](../../.github/workflows/release.yml) が `make deps`、`make checks`、`make lint`、`make test` を順に実行します。すべて成功すると、GoReleaser が 6 種類のアーカイブと `checksums.txt` を作成して公開します。

## リリース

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

## コードの構成

| ディレクトリ | 内容 |
| --- | --- |
| `cmd/teachart` | CLI コマンドとオプション |
| `internal/query` | Git と Helm の取得元へのバージョン問い合わせで共用する補助関数 |
| `pkg/app` | デフォルト値とチャートの初期ファイル |
| `pkg/compose` | Docker Compose クライアント |
| `pkg/convert` | Kubernetes リソースから Compose プロジェクトへの変換 |
| `pkg/diff` | アップグレードのプレビュー用に生成ファイルを比較し、機密情報を伏せる処理 |
| `pkg/engine` | TeaChart の依存関係の管理、テンプレートのレンダリングとファイル出力 |
| `pkg/helmchart` | チャートの種類の判定と、標準の Helm チャートの検索、読み込み、レンダリング |
| `pkg/options` | グローバルオプションとチャートのオプション |
| `pkg/release` | デプロイしたチャートのインストール記録とリビジョン履歴 |
| `pkg/repo` | `go-git` による Git リポジトリ管理 |
| `pkg/tohelm` | Compose プロジェクトから Helm チャートへの変換 |
| `pkg/values` | テンプレートで使う TeaChart のメタデータ |
| `pkg/xkube` | `x-kubernetes` 拡張フィールド |
| `tests/data` | テスト用データ |
| `tests/docs` | ドキュメントのリンクと言語間の一致の検査 |
| `tests/e2e` | 変換したチャートの kind と Docker でのテスト |
| `tests/internal` | テストで共用するポート転送の補助コード |
| `tests/kind` | kind クラスター用のスクリプトとストレージ設定 |
| `tests/samples` | サンプルチャートの values ファイルと、その Compose、往復変換、kind のテスト |

## kind でテストする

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
| `make test-samples-roundtrip` | 四つの[サンプル](../../tests/samples/README.md)を Compose に変換してから Helm に戻し、`helm lint` を実行。Docker やクラスターは不要。Helm がなければスキップ |
| `make test-e2e-samples` | `gitea-default`、`gitea-ha`、`grafana`、`keycloak` を Compose で実行し、往復変換を検査して生成されたチャートを kind でテスト |
| `make test-e2e-samples SAMPLES=gitea-ha` | HA のみを実行。複数選ぶ場合は名前をカンマで区切る |
| `make kind-down` | `teachart` クラスターを削除 |

サンプルは必要なポートが空いている隔離されたホストで実行してください。公開済みのテスト用認証情報を使い、すべてのインターフェイスでポートを公開する場合があります。
Docker Hub の取得制限に達した場合は `docker login` を実行し、サンプルの一覧で該当する各イメージについて `docker pull IMAGE:TAG` と
`kind load docker-image --name teachart IMAGE:TAG` を実行してください。
