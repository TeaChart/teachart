# Ingress

[English](../ingress.md) | [简体中文](../zh-CN/ingress.md) | 日本語

[ホームページに戻る](../../README.ja.md)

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

## Ingress の TLS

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

## Ingress のアノテーション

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
| `cert-manager.io/*`、`acme.cert-manager.io/*`、`kubernetes.io/ingress.class`、`kubernetes.io/tls-acme`、Helm 自身のアノテーション | 警告なしで無視 |
| その他のアノテーション | 警告を表示してスキップ。ルートは引き続き使える |

スキップしたアノテーションがあると `--strict` は失敗しますが、通知では失敗しません。アクセスを制限するアノテーションで 503 を返すのは、制限なしでリクエストを転送すると、チャートが保護しているサービスを公開してしまうためです。
