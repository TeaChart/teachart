# Helm から Compose への変換

[English](../helm-to-compose.md) | [简体中文](../zh-CN/helm-to-compose.md) | 日本語

[ホームページに戻る](../../README.ja.md)

## ポートの公開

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

## 対応関係

| Kubernetes のリソースまたはフィールド | Compose への変換結果 |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | コンテナごとに 1 サービス。サービス名はコンテナが一つなら `<workload>`、複数なら `<workload>-<container>`。後述のようにレプリカを分割する場合を除き、`replicas` は `deploy.replicas` に変換（0 の場合は `scale: 0` も設定） |
| DaemonSet | 1 レプリカのサービス。警告を表示 |
| Job（インストールまたはアップグレードのフックが付いた Job を含む） | `restart: "no"` を設定したサービス。ほかのサービスは `depends_on` で `pre-install` Job に依存し、条件は `service_completed_successfully`。アップグレードのフックだけが付いた Job は `helm-upgrade` プロファイルに入るため、`up` では起動しない。[フックの Job](helm-charts.md#フックの-job)を参照 |
| インストールまたはアップグレードのフックが付いた ConfigMap、Secret、PersistentVolumeClaim | フックの Job が環境変数、ファイル、ボリュームとして使用可能。[フックの Job](helm-charts.md#フックの-job)を参照。どのフックの Job も使わない場合は警告を表示してスキップ |
| CronJob | スケジュールに従ってタスクを実行するサービス `<cronjob>-scheduler` と、`up` では起動しないタスク用サービス。[CronJob](cronjobs.md)を参照 |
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
| 両方の種類の PVC の `subPath` | `nocopy` 付きの `volume.subpath`。[PVC のサブディレクトリ](pvc-subpaths.md)を参照 |
| `emptyDir` | ディスク上のボリュームは複数箇所にマウントする場合や権限設定用ヘルパーと共有する場合は単一の名前付きボリューム、それ以外は匿名ボリューム。`emptyDir` のすべてのマウントが `subPath` を使い、互いに入れ子でない場合は、`subPath` ごとに独立した `emptyDir` として扱う。`medium: Memory` は Pod 内で複数回マウントしない限り tmpfs を使用。スケーリング時の制限は下記を参照 |
| hostPath | 同じパスをバインドマウント |
| すべてのワークロード | 同じデフォルトネットワークに参加 |
| Ingress（`networking.k8s.io/v1`） | `--ingress` を指定すると、すべての Ingress を処理するリバースプロキシのサービスを 1 つ追加。[Ingress](ingress.md)を参照。指定しない場合はスキップし、警告でこのフラグを案内 |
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
Job のメインコンテナが終了しても、Compose はサイドカーを自動停止できません。サイドカーは手動で停止するまで動き続けます。フックの Job には例外があります（[フックの Job](helm-charts.md#フックの-job)を参照）。teachart は通知を表示しますが、`--strict` は失敗しません。`pre-install` Job を待つサービスは、そのメインコンテナだけを待ちます。

`replicas` が 0 の場合、初期化コンテナ（マイグレーションなど）とサイドカーも実行されません。teachart が生成する準備用サービス（ボリュームの権限設定、プローブ用ツール）は実行されることがあります。
0 から増やすには teachart の `--scale` を使ってください（[Compose のオプション](usage.md#compose-のオプション)を参照）。`docker compose` を直接使う場合は、その Pod のすべてのサービスを指定してください。指定しないと、Compose は通知なしで初期化コンテナをスキップします。`teachart convert` は完全なコマンドを表示します。例：

``` bash
docker compose up -d --scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1
```

共有しない `medium: Memory` ボリュームには元のサイズ制限とモード `01777` を設定した tmpfs を使い、ヘルパーは使いません。
Compose が同じサービスを複数のレプリカに拡張する場合、各レプリカは個別の匿名ボリュームまたは tmpfs を使います。
コンテナ間で共有できない場合や、非 root ユーザー向けに匿名ボリュームの書き込み権限を調整できない場合は通知します。
別々のサービスに分割したレプリカにはそれぞれヘルパーを使えます。

## ヘルスチェック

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

## レプリカと環境変数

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
