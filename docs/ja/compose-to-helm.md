# Compose を Helm に変換する

[English](../compose-to-helm.md) | [简体中文](../zh-CN/compose-to-helm.md) | 日本語

[ホームページに戻る](../../README.ja.md)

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
- 標準の Helm チャートは [Helm から Compose への変換](helm-to-compose.md)のとおり Compose に変換します。TeaChart チャートは `-f/--values` や `--set` などの指定を反映して
  一時ディレクトリにレンダリングしてから変換します。`--chart-type teachart` で種類を明示できます。
- `-p` でプロジェクト名を指定します。出力先は既定で `./<project>-helm` です。`-o/--output` で変更できます。
  空でないディレクトリはエラーになります。`--force` を付けるとディレクトリを削除して置き換えます。
  警告は標準エラー、出力先の絶対パスは標準出力の最終行に表示します。`--strict` ではスキップがあると書き込み前に失敗します。
  `--publish-all`、`--kube-version`、`--ingress` 関連のフラグは効果がなく、通知を表示します。

## 生成されるチャート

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

## マッピング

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
| 通常の名前付きボリューム | Compose のボリュームキーを DNS ラベルに正規化して PVC 名に使用（`db_data` は `db-data`）。既定のアクセスモードは `ReadWriteOnce`。異なるキーが正規化後に同じ PVC 名になると変換に失敗（[`claimName`](#x-kubernetes) で一つの PVC を共有する場合を除く） |
| プロジェクト内のファイルや TeaChart のレンダリング先のファイル・ディレクトリのバインドマウント | 同じマウント先に読み取り専用の ConfigMap を配置。ファイルごとに 1 キー |
| 存在しないパスを含む、プロジェクト内のその他のディレクトリ | PVC `<service>-<directory>`。同じ Pod 内では同じマウント元の PVC を共有。既存データはコピーしない |
| `/etc/localtime` などプロジェクト外のバインド元 | ノード上の読み取り専用 `hostPath` に変換して通知。Docker ソケットのマウントはスキップ |
| `configs`（`file` または `content`）、`secrets`（`file`） | ConfigMap または Secret を `target` にマウント。既定はそれぞれ `/<name>` または `/run/secrets/<name>`。明示した `mode` を優先し、省略時は `.sh` が `0755`、他は `0444`。Helm から変換したサービスでは代わりに Kubernetes の既定値 `0644` を使用 |
| `--ingress` で追加したプロキシ | ポート、設定、ボリュームとともに省く。元の Ingress をすべてのアノテーションとともに復元し、チャートに含まれていた TLS Secret も復元 |
| CronJob のスケジューラーとタスク用サービス | 省き、元の CronJob を復元。[CronJob](cronjobs.md)を参照 |
| アップグレードのフックだけが付いた Job | 元の Job を、フック、重み、削除ポリシー、使用する ConfigMap、Secret、PVC とともに復元。`compose.yaml` でそのサービスに加えた変更は反映しない |
| インストールのフックが付いた Job | チャートのインストール用 Job のうち 1 つでも `default` 以外の ServiceAccount を指定していれば、アップグレードのフックだけが付いた Job と同様に、すべて元の Job として復元。例外は[フックの Job](helm-charts.md#フックの-job)を参照。それ以外は上記の `restart: "no"` の規則に従い、initContainer またはフックのない Job に変換。この場合、アップグレードのフックも付いていた Job を `helm upgrade` はフックとして実行しなくなる。復元したフックの Job と同名であれば `<name>-install` に改名し、通知を表示 |
| 生成されたワークロードがマウントするフック付き PVC | 復元した `pre-install` Job も使う場合は、`pre-install` フックだけを残し、削除ポリシーから `hook-succeeded` を除く。使わない場合は、フックが `pre-install` だけで、削除ポリシーに `hook-succeeded` を含まないときに限りフックを維持。それ以外は通常の PVC に変換し、通知を表示。この PVC がフックのリソースとしてまだ存在する場合、`helm upgrade` に `--take-ownership` が必要になることがある。変換後に別の PVC と同じ名前になる場合、変換はエラーで終了（[Compose → Helm](unsupported.md#compose--helm)を参照） |

## `x-kubernetes`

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
| 同じサービス | `statefulSet` には `name`、`ordinal`、`replicas` が必須。`serviceName` は任意で、空でない場合は DNS-1123 ラベル（63 文字以内、小文字の英字、数字、`-` のみ、先頭と末尾は英字か数字）であること。任意の `podManagementPolicy` と `volumeClaimTemplates` で起動順とボリューム要求を復元。同じ StatefulSet 名のサービスを統合し、最小の序数のコンテナを Pod テンプレートに使用 |
| トップレベルの `x-kubernetes.services` | 自動生成する Service を置き換える。各項目に DNS ラベルの `name`、`selector`（Compose サービス名のリスト）、`ports`（上記のオブジェクトに `nodePort` も指定可能）が必須。任意の `type` は `ClusterIP`、`NodePort`、`LoadBalancer` のいずれか。`headless: true` で `clusterIP: None` を設定。`publishNotReadyAddresses: true` で準備が完了していない Pod の DNS レコードも維持 |
| トップレベルの `x-kubernetes.manifests` | Role や RoleBinding など、`apiVersion` と `kind` を持つリソースのリスト。各項目を別のテンプレートに保存。`{{` をエスケープし、`metadata.namespace` を削除して名前空間に属するリソースにはリリースの名前空間を使用。ロールバインディングの ServiceAccount サブジェクトも、元のリリースとは別の名前空間を指定していない限り同様。Helm → Compose の変換では、各 CronJob と復元対象の各フックの Job（[フックの Job](helm-charts.md#フックの-job)を参照）、それが使う ConfigMap と Secret、ほかのワークロードが使わない PVC もここに保存。フックが付いた ConfigMap、Secret、PVC は、使われていなくても必ず保存 |
| `services.<name>.x-kubernetes.statefulSet.volumes` | Compose ボリューム名が `<claim>-<set>-<ordinal>` と異なる場合、ボリューム要求テンプレート名との対応を記録 |
| `volumes.<name>.x-kubernetes` | `accessModes`（リスト）、`size`、`storageClassName` で PVC の既定値を設定。`storageClassName` に空文字列を明示するとクラスを使わない |
| 同じボリューム | `emptyDir` は任意の真偽値（既定値 `false`）。`true` の場合は Pod 内の `emptyDir` として復元 |
| 同じボリューム | `claimName` は任意で、PVC 名を指定する。省略時はボリュームのキーから名前を決める。復元する CronJob やフックの Job がその PVC を使う場合、またはフックが付いた PVC をサービスがマウントする場合に、teachart が設定する。保存されたほかのワークロード（`pre-delete` の Job、テスト用の Pod、フックが付いた Deployment など）が、同じ名前空間のアプリケーションと PVC を共有する場合にも設定する（StatefulSet の PVC を除く）。CronJob がスキップされ、どのサービスもマウントしないボリュームにも設定する。`claimName` が同じボリュームは、`claim` も同じか、どちらにも名前空間の情報がなければ、一つの PVC を共有する。サイズとアクセスモードは最初のボリュームのものを使う |
| 同じボリューム | `claim` は元の PVC を `namespace` と `name`（どちらも必須）で記録する（例：`claim: {namespace: other, name: data-db-0}`）。Helm → Compose は、`volumeClaimTemplates` によるものを除き、PVC に由来するすべてのボリュームに書き込む。teachart はこれを使って PVC を区別する。PVC 名の指定には使わない |
| トップレベルの `x-kubernetes.namespace` | 元のリリースの名前空間。`manifests` で名前空間を省略したリソースはここに属する。プロジェクトに PVC のボリューム、`volumeClaimTemplates`、`manifests` のいずれかがある場合に Helm → Compose が書き込む。生成するチャートの名前空間の指定には使わない |

プロジェクトを Helm に戻すときは、生成時と同じか、より新しいバージョンの teachart を使ってください。古いバージョンは `composeOnlyHealthcheck`、`tlsSecrets`、`hook`、`claim`、トップレベルの `namespace` などの新しいフィールドを認識できず、エラーになります。
teachart の更新後、最初の差分表示やアップグレードのプレビューには、追加された `claim`、`claimName`、`namespace` フィールドが一度だけ表示されます。ボリュームは再作成されません。

古いバージョンで生成したプロジェクトや手書きのプロジェクトには、`claim` とトップレベルの `namespace` がないことがあります。その場合に PVC の名前が重複すると、teachart は次のように判断します。最初の規則はほかの規則より優先されます。

- `claim` も `claimName` もないボリュームの PVC 名が、別のボリュームの `claimName` や、`manifests` にあるフック付きの PVC の名前と重複する場合、変換はエラーで終了します。`claim` がなく、生成されるどのワークロードもマウントしないボリュームの `claimName` が、StatefulSet の PVC の名前と重複する場合も同様です。古いプロジェクトでは、PVC が異なる名前空間のものである可能性を示すためです。
- サービスに記録された Pod の名前空間を比較します。同じ名前空間の PVC はこれまでどおり共有し、名前空間が異なれば変換はエラーで終了します。
- すべての Pod が一つの名前空間にあり、`manifests` にその名前空間が明記されていなければ、それをリリースの名前空間とみなします。そのため、名前空間が一つだけの古いプロジェクトは、通常そのまま変換できます。リリースの名前空間に、保存されたリソース（`pre-delete` の Job など）しかない場合、この推測は誤りになります。その場合は、元のチャートを変換し直してください。
- ボリュームに名前空間の情報がなくても、同じ名前を `claimName` に指定していれば、同一の PVC であると明示したものとみなします。
- それ以外で同一の PVC かどうかを判断できない場合、変換はエラーで終了します。たとえば、手書きのプロジェクトでボリュームと保存された Job が同じ PVC 名を使い、名前空間がどこにも記録されていない場合です。

名前空間が記録されていないために変換が失敗した場合は、このバージョンの teachart で元のチャートを変換し直すか、エラーに示されたフィールドを手動で追加してください。
`manifests` で名前空間を省略したリソースは、リリースの名前空間がわかる場合にだけ `claim` と比較できます。そのため、ボリュームの `claim` とトップレベルの `namespace` の両方が必要になることがあります。
ボリュームに名前空間の情報がない場合は、代わりに `claimName` にその PVC 名を設定することもできます。二つのボリュームが同じ PVC を表す場合は、両方に `claimName` を設定してください。
`claim` と `claimName` のどちらを使う場合も、`manifests` にフックの付いていない同じ PVC があるときは、ボリュームから PVC が生成されるため、その PVC を `manifests` から削除し、`size`、`accessModes`、`storageClassName` をボリュームに設定してください。複数のボリュームがその PVC を表す場合、teachart はそのうち一つの値だけを使うため、すべてのボリュームにこれらの値を設定してください。
`claim` も `claimName` もないボリュームの PVC 名が正規化によって変わり（`data.v1` が `data-v1` になるなど）、保存されたワークロードや `manifests` の PVC が元の名前のままの場合、teachart はデータを共有しなくなる可能性があると警告します。`--strict` を付けると変換は失敗します。

名前の衝突を避けるため、teachart は `<workload>-<container>` に `-inherited-env-<hash>` を付けます。
ハッシュには、ワークロード名、NUL バイト一つ、コンテナ名を順に連結して計算した SHA-256 の先頭 12 桁の 16 進数を使います。
Secret 名全体が 63 文字以内に収まるように必要に応じて接頭辞を短縮し、接頭辞の末尾のハイフンを取り除きます。

継承した環境変数を格納する Secret のマニフェストをレンダリングし、そのリストを JSON に変換して SHA-256 チェックサムを計算します。
Deployment と StatefulSet では、この値を Pod テンプレートの `checksum/inherited-env` アノテーションに設定します。Helm のアップグレードで継承値を変更すると、
チェックサムが変わってロールアウトが始まり、新しい Pod に変更が反映されます。

単独の Job では Pod テンプレートを変更できないため、このアノテーションを付けません。継承値を変更した後は、
Job を削除して作成し直すか、Helm リリースをアンインストールしてから再インストールして、新しい値で実行してください。
