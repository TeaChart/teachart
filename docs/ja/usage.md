# チャートのインストールと管理

[English](../usage.md) | [简体中文](../zh-CN/usage.md) | 日本語

[ホームページに戻る](../../README.ja.md)

## チャートの確認とインストール

標準の Helm チャートと TeaChart 独自形式のチャートのどちらでも、`show`、サービスの選択、インストール記録、`status`、`list`、`logs`、`diff`、`upgrade`、`history`、`rollback` が使えます。
`show chart` は `Chart.yaml`、`show values` はデフォルトの `values.yaml` を出力します。コピーを編集して `--values`（`-f`）で `install` に渡すか、`--set` で個別の値を上書きします。
`show versions` は `--version` に指定できるバージョンを一覧表示します。詳しくは[新しいバージョンの確認](#新しいバージョンの確認)を参照してください。
Git のチャートでは、`show chart`、`show values`、`template`、`convert`、`install`、`diff`、`upgrade` で `--commit` を使ってコミットを指定できます。`--commit` は `--version`（`-v`）より優先されます。認証が必要な場合は認証オプションを再度指定します。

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

## Compose のオプション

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

## インストール済みのプロジェクトの管理

生成された Docker Compose の YAML ファイル、インストール記録、リビジョンの履歴が入っている一時ディレクトリ（デフォルトは作業ディレクトリの `.teachart`）は削除しないでください。
`install`、`upgrade`、`rollback` が成功するたびに、インストール記録が `<一時ディレクトリ>/teachart-release.json`（デフォルトは `.teachart/teachart-release.json`、パーミッションは `0600`）に保存されます。
記録にはチャート、バージョンまたはコミット、ユーザーが指定した values が含まれます。認証オプションで渡したリポジトリの認証情報は保存されません。

一時ディレクトリ内のファイルにはパスワードが含まれることがあるため、TeaChart はこのディレクトリのパーミッションを `0700` に設定します。生成されたファイルのパーミッションは変わらず、たとえば YAML ファイルは `0644` のままです。他のユーザーのアクセスを防ぐのはディレクトリのパーミッションです。
既存のプロジェクトでは、次回の `install`、`upgrade`、`rollback` の実行時に制限されます。それまでは、`chmod 700 .teachart` を自分で実行できます。`--temp-dir-name` を使っている場合は、代わりにそのディレクトリに対して実行してください。
Windows や、Unix のパーミッションに対応していないマウント（デフォルト設定の WSL の `/mnt/c` など）では、`0700` が効かないことがあり、アクセスはシステム自体の権限で制御されます。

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

`upgrade` は指定がなければ記録されたチャート、バージョンまたはコミット、サービスの選択、values を引き継ぎます。`--reset-values` で新しい値を適用する前に保存済みの values を破棄できます。アップグレードとロールバックでは `--remove-orphans` のデフォルトは `true` です。`--dry-run` を付けると、アップグレードせずに[変更をプレビュー](upgrade-rollback.md#アップグレードのプレビュー)できます。
標準の Helm チャートでは、データベースマイグレーションなど、チャートのアップグレード用 Job も実行します。[フックの Job](helm-charts.md#フックの-job) を参照してください。

``` bash
teachart upgrade --version 1.2.3
teachart upgrade web --commit COMMIT_SHA --reset-values -f values.yaml --remove-orphans=false
```

プロジェクト全体をアンインストールすると、`--clean-temp=false` を指定した場合でも、インストール記録と履歴が削除されます。サービス名を指定したアンインストールでは、どちらも残ります。
`-p` を省略すると、どちらのアンインストールもインストール記録のプロジェクト名を使います。異なる名前を指定するとエラーになり、何も変更されません。`status`、`upgrade`、`rollback` などの他のコマンドは、デフォルトでディレクトリ名を使います。

``` bash
teachart uninstall
```

ここで紹介していないオプションは `-h` で確認できます。

## 新しいバージョンの確認

`teachart show versions CHART` はチャートのバージョンを一覧表示し、`teachart status --check-updates` はインストール済みのチャートに新しいバージョンがあるかを確認します。どちらも取得元に問い合わせるだけで、アップグレードは行わず、リポジトリ、インストール記録、プロジェクトのファイルも変更しません。

``` text
$ teachart show versions demo --devel
VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v1.0.5
v1.0.0
```

プレリリースはデフォルトでは表示されず、`--devel` を付けると表示されます。`CHART` には[チャートの取得元](helm-charts.md#チャートの取得元)のどの形式でも指定でき、`--dir` も使えます。`show versions` に `--version`、`--commit`、`--chart-type` を指定するとエラーになります。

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

Git の `latest` は、リモートのタグから[タグの選択規則](repositories.md#git-リポジトリの追加と更新)に従って選ばれます。一方、バージョンを指定しない `install` はローカルリポジトリにあるタグだけを使うため、新しいバージョンを選ばせるには先に `teachart repo update` を実行してください。`upgrade --version latest` も同様です。確認結果に表示される `upgrade` コマンドでは、この手順は不要です。

[サブディレクトリのチャート](repositories.md#1-つの-git-リポジトリに複数のチャートを置く)では、どちらのコマンドもそのチャートのバージョンだけを対象にします。専用のタグがあればそれを使い、なければリポジトリ共通のバージョンタグを使います。同じリポジトリにある他のチャートの新しいバージョンは、更新とはみなしません。バージョンはディレクトリ名を除いて表示され、そのまま `--version` に指定できます。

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
