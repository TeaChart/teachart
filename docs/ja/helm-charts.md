# 標準の Helm チャートを使う

[English](../helm-charts.md) | [简体中文](../zh-CN/helm-charts.md) | 日本語

[ホームページに戻る](../../README.ja.md)

`teachart` では、TeaChart 独自のチャートに加えて、標準の Helm チャートも使えます。
Helm のエンジンでチャートをレンダリングし（結果は `helm template` と同じです）、
Kubernetes リソースを Docker Compose プロジェクトに変換します。
必要なのは Docker だけで、`helm` の実行ファイルや Kubernetes クラスターは不要です。

## チャートの種類

`Chart.yaml` に `apiVersion` フィールドがあれば、標準の Helm チャートとして扱います。
それ以外は TeaChart チャートとして扱います。使い方は[チャートのインストールと管理](usage.md)を参照してください。
`install`、`template`、`convert`、`lint` では、`--chart-type auto|helm|teachart`（デフォルトは `auto`）で種類を指定できます。`show chart` と `show values` はこのオプションを `show` から継承します。
`install`、`template`、`convert`、`lint` で誤った種類を指定すると、チャートの種類を確認するよう促すエラーが表示され、コマンドが失敗します。`show chart` と `show values` は、有効な種類であればどれを指定してもファイルの内容を表示します。

## チャートの取得元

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

- コマンドでチャートを指定する場合（`install`、`template`、`convert`、`show`）、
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

## コマンド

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

## フックの Job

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
- 前のバージョンに戻す方法は[履歴とロールバック](upgrade-rollback.md#履歴とロールバック)を参照してください。再試行するには、もう一度 `upgrade` を実行します。最初の Job からやり直すため、**マイグレーションは繰り返し実行しても安全でなければなりません**。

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

次のいずれかに当てはまる場合、インストール用 Job は 1 つも復元されず、initContainer またはフックのない Job に変換されます（[「Compose を Helm に変換する」のマッピング](compose-to-helm.md#マッピング)を参照）。

- `pre-install` Job に必要な ServiceAccount、ConfigMap、Secret、PVC がチャートに含まれているものの、`pre-install` フックが付いたものがない。任意（optional）の参照は対象外。
- `pre-install` Job が、チャートに含まれない PVC をアプリケーションと共有している。変換後のチャートはこの PVC を通常のリソースとして作成するため、Job の実行に間に合わない。
- リリースの名前空間の外にあるインストール用 Job がある。
- 復元すると、異なる名前空間にある同名のリソース（PVC や ConfigMap など）がチャート内で重複し、変換がエラーになる。復元しなくても PVC の名前が重複する場合、変換はエラーで終了する（[Compose → Helm](unsupported.md#compose--helm)を参照）。
- Compose プロジェクトが手書きであるか、古いバージョンの teachart で生成された。

このように変換された Job は、自身の ServiceAccount を失ったり、アカウントを利用できない時点で起動したりすることがあります。teachart はどちらの場合も警告を表示し、`--strict` では失敗します（未対応の機能の[Compose → Helm](unsupported.md#compose--helm)を参照）。
