# 未対応の Helm と Kubernetes の機能

[English](../unsupported.md) | [简体中文](../zh-CN/unsupported.md) | 日本語

[ホームページに戻る](../../README.ja.md)

**スキップ** は変換先でその項目を利用せず、警告を表示することを示します。`--strict` ではエラーになります。
**通知** の場合は厳格モードでも変換を続けます。往復変換では一部のメタデータを保持しますが、元のテンプレートは復元できません。

## Helm → Compose

| 機能 | 処理 |
|---|---|
| HPA、PDB、NetworkPolicy、IngressClass、ServiceAccount、Role/RoleBinding、レンダリングされた CRD など未知の種類 | 種類ごとにスキップ。レンダリングされたリソースは Helm に戻すため `x-kubernetes.manifests` に保存。`crds/` のファイルはテンプレートのレンダリング対象外 |
| `--ingress` を指定しない場合の Ingress、または `v1beta1` など `networking.k8s.io/v1` 以外の API の Ingress | スキップし `manifests` に保存。このような Ingress だけが使う TLS Secret は保存しない |
| Ingress のバックエンドが `resource`、ExternalName Service、フックの Service のいずれか、Service か TCP ポートが存在しない、または Service に対応するワークロードがない（Job と CronJob は対象外） | スキップ。そのパスは 503 を返す。パスを省くと、より短いパスに一致したリクエストが誤ったサービスに届く可能性があるため |
| Go で解析できない正規表現を含む Ingress のパス | そのパスをスキップ。同じホスト名のほかのパスがそのリクエストを受け取る場合がある。503 を返すべきパスの場合は、より長いパスに一致しない限り、正規表現の先頭の固定文字列で始まるすべてのリクエストに 503 を返す |
| Kubernetes が受け付けない Ingress のホスト名 | 該当するルールまたは TLS の項目をスキップ |
| ホスト名、パス、種類が同じ Ingress のルール、または複数のデフォルトバックエンド | 競合の警告を表示。`--strict` でも失敗しない。名前空間と名前の順で最初のものを使用 |
| Ingress のパスの種類 `ImplementationSpecific` | `Prefix` として扱う |
| 未対応の Ingress アノテーション | [Ingress のアノテーション](ingress.md#ingress-のアノテーション)を参照 |
| `auth-secret` または `auth-tls-secret` アノテーションだけが参照する Secret | 保存しないため、Helm に戻しても復元されない。自分で作成する必要がある |
| CronJob | 通知。スケジューラーのサービスが Docker ソケットをマウントする。[CronJob](cronjobs.md)を参照。タスクコンテナの `livenessProbe` は無視し、別の通知を表示 |
| `@every` を使う CronJob、または `schedule` か `timeZone` が無効な CronJob | CronJob をスキップし `manifests` に保存 |
| CronJob の 1 より大きい `completions` や `parallelism`、または `status.podIP` | フィールドまたは変数をスキップ |
| アップグレードのフックだけが付いた Job の `status.podIP`、またはそのサイドカーの `exec` 以外の `startupProbe` | 変数またはプローブをスキップ |
| ネイティブサイドカーを持つ Job | 通知。Job の終了後もサイドカーは動き続けるため、手動で停止する。例外は[フックの Job](helm-charts.md#フックの-job)を参照 |
| テストフック、`templates/tests/`、その他の `helm.sh/hook` 付きリソース（`pre-delete` や `pre-rollback` の Job、フックの ServiceAccount など） | スキップし `manifests` に保存。インストールまたはアップグレードのフックが付いたテスト以外の Job と、それらの Job が使う、同じくインストールまたはアップグレードのフックが付いた ConfigMap、Secret、PVC はスキップしない。`lookup` は空の結果を返す |
| 同名で内容の異なる複数のフック付き ConfigMap、Secret、PVC に該当するフックの Job | アップグレードのフックが付いたものを優先して 1 つだけ使い、残りはスキップ |
| `.Release.IsUpgrade` に依存するテンプレート | 常にインストールとしてレンダリング。[フックの Job](helm-charts.md#フックの-job)を参照 |
| ExternalName Service またはセレクターに一致するワークロードがない Service | スキップし `manifests` に保存。`manifests` 内の Service は同名の生成される Service より優先。フックが付いている場合、置き換えるのは自動生成される Service だけで、`x-kubernetes.services` にある同名の項目はその Service とともに維持 |
| 宣言されていない名前付き `targetPort` | そのポートをスキップ。`port` と解決後のポートが異なると、エイリアスではポートを変換できないため `targetPort` に接続するよう通知 |
| ランダムなホストポート | 複数レプリカの Deployment と ReplicaSet はランダムなホストポートを使用。通知に記載されたサービス名を使う。単一の `web` サービスをスケールした場合、2 番目のレプリカは `docker compose port --index 2 web 8080` で確認。`web-0` と `web-1` に分割された場合は `docker compose port web-1 8080` を使用（通知の `docker compose port --index 1 web-1 8080` と同じ） |
| 固定ホストポート | StatefulSet では序数 0 のレプリカだけが Service のポートを公開。固定ポートとプロトコルが重複すると競合を警告し、起動に失敗する場合がある |
| DaemonSet、大規模な StatefulSet | 通知。DaemonSet は 1 レプリカ、StatefulSet は全レプリカを起動（10 を超えると CPU とメモリの使用量について通知） |
| `serviceName` が空でなく、DNS-1123 ラベルでもない StatefulSet | エラー。変換を中止 |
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
| 以前のバージョンでインストールした `volumeClaimTemplates` ボリュームの `subPath` | `subPath` をスキップし、ボリューム全体をマウント。データの移動方法は[PVC のサブディレクトリ](pvc-subpaths.md)を参照 |
| PVC の `subPathExpr` | 式をスキップし、ボリューム全体をマウント |
| `emptyDir` 全体と `subPath` の両方をマウントする場合、または `a` と `a/b` のように `subPath` が入れ子の場合 | 別々のボリュームではファイルを共有できないため、`subPath` のマウントをスキップ。`emptyDir` の `subPathExpr` もスキップ |
| 複数レプリカの Deployment のコンテナが共有する `emptyDir` | 通知。Compose ではレプリカ内だけで共有できないため、各サービスが個別のマウントを使用 |
| 複数レプリカの Deployment で非 root コンテナが使う `emptyDir` | 通知。Compose はレプリカごとの匿名ボリュームの書き込み権限を調整しない |
| `fsGroup` | 非 root ユーザーを指定するコンテナがある場合、PVC ボリュームのルートに適用（[対応関係](helm-to-compose.md#対応関係)を参照）。それ以外は Helm に戻すために `x-kubernetes` に保存するだけ |
| `medium: Memory` の共有 `emptyDir` | サービス間で tmpfs を共有できないため、通知して名前付きボリュームに変更。Compose で拡張するサービスには個別の tmpfs を使用 |
| Windows | `hostPath` をそのまま出力。動作は Docker Desktop に依存。Secret のモード `0600` は強制されない |

## Compose → Helm

| 機能 | 処理 |
|---|---|
| 異なる名前空間のワークロード | 生成されるチャートは一つの名前空間を使用。元の名前空間が異なるワークロードの名前がその名前空間で重複する場合、変換はエラーで終了 |
| 異なる名前空間の ConfigMap と Secret | CronJob や復元したフックの Job が使う ConfigMap や Secret、または Ingress の TLS Secret の名前が、その名前空間で保存済みの別の ConfigMap や Secret と重複する場合、内容が同じものは一つのリソースにまとめ、内容が異なれば変換はエラーで終了。`manifests` にあるフック付きの ConfigMap と Secret は、互いに、または `manifests` のほかの同名リソースとまとめることはない |
| 異なる PVC が変換後に同じ名前になる場合 | データが異なる可能性があるため、`--strict` を付けなくても変換はエラーで終了。元の名前空間と元の名前がどちらも同じ場合だけ同一の PVC とみなし、共有できる。対象は、アプリケーション、生成された Job、保存されたワークロード（Job、CronJob、Pod、Deployment、StatefulSet、DaemonSet、ReplicaSet）が使う PVC、`manifests` にある PVC（フックの有無を問わない）、StatefulSet の現在のレプリカの PVC。PVC がチャートに含まれていない場合や、同じ名前空間の `data.v1` と `data-v1` のような名前にも適用する。複数の名前空間で同じ名前を持つのが、アプリケーションと生成された Job の通常の PVC だけなら、ボリューム名の番号によって PVC が分かれるため変換できる。それ以外は、元のチャートで一方の PVC の名前を変更してから変換し直す。古いバージョンで生成したプロジェクトや手書きのプロジェクトについては [`x-kubernetes`](compose-to-helm.md#x-kubernetes) を参照 |
| 同一の PVC が変換後に異なる名前になる場合 | データを共有できなくなるため、`--strict` を付けなくても変換はエラーで終了。StatefulSet の PVC をアプリケーションもマウントする場合に起こり得る。アプリケーションのボリューム名には番号が付く（`data-db-0-1` など）一方、StatefulSet や保存されたワークロードは元の名前を使うため。元のチャートで、別の名前空間にある同名の PVC の名前を変更してから変換し直す |
| 未設定の `${TAG}`、無効なフラグ | 通知して空文字列に置換。`${TAG:?}` は未設定または空ならエラー。`--publish-all`、`--kube-version`、`--ingress` 関連のフラグは通知して無視 |
| `networks`（通常の既定ネットワークを除く）、`network_mode`、`container_name`、`hostname`、`logging`、未対応のサービスや `deploy` のフィールド | 報告されたフィールドごとにスキップ。ネットワークエイリアスや固定 IP は Kubernetes のネットワーク設定に反映されない |
| 未対応の入れ子のオプション | 報告されたパスごとにスキップ。例は `healthcheck.start_interval`、`ports[0].host_ip`、ingress 以外のポートの `mode`、`configs` や `secrets` の `uid` と `gid`、`volumes[0].bind.propagation`、`volumes[0].volume.nocopy`。Kubernetes はイメージの内容をコピーしないため、`emptyDir` ボリューム、`volume.subpath` を使うマウント、`podSecurityContext.fsGroup` がある場合の `nocopy` は報告しない |
| `group_add` | `x-kubernetes.podSecurityContext` にないグループをそれぞれスキップ |
| `depends_on.<service>.restart: true` または `required: false` | 依存先が initContainer になる場合も各オプションをスキップ |
| `build` | `image` があれば `build` をスキップ。`image` がなければエラー |
| 無効なサービス名 | 通知して小文字に変換。`_` など連続した無効文字を `-` に置換し、両端のハイフンを削除。必要に応じて `svc-` を付け、63 文字を超える場合は短縮してハッシュを追加。環境変数内の参照は変更しない。名前や PVC の競合はエラー |
| `root` 以外のユーザー名またはグループ名 | ユーザーとグループを個別に確認し、未対応の名前ごとに警告を表示してスキップ |
| StatefulSet（`my.db` など）の名前が変更され、その PVC をほかのワークロードが古い名前で使う場合 | 警告を表示し、スキップとして扱う（両者の名前空間が異なると確認できる場合を除く）。両者は PVC を共有しなくなる。元のチャートで StatefulSet の名前を変更してから変換し直す |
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
