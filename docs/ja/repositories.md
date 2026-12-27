# Git リポジトリ

[English](../repositories.md) | [简体中文](../zh-CN/repositories.md) | 日本語

[ホームページに戻る](../../README.ja.md)

## Git リポジトリの追加と更新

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

TeaChart `v0.1.0` はコミット日時が最も新しいタグを選んでいたため、`v0.1.0` から TeaChart をアップグレードすると、デフォルトで選ばれるバージョンが変わることがあります。バージョンを指定せずにインストールしたプロジェクトも、次の `teachart upgrade` で影響を受けます。より高いバージョンに変わることも、プレリリースから安定版に戻ることもあります。`teachart diff` で[変更をプレビュー](upgrade-rollback.md#アップグレードのプレビュー)するか、`--version` でバージョンを固定できます。

``` bash
teachart diff
teachart upgrade --version v1.2.3
```

## 1 つの Git リポジトリに複数のチャートを置く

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

サブディレクトリのチャートは[依存関係](chart-development.md#teachart-の依存関係)としても使えます。

## リポジトリの保存場所

リポジトリと [Git の依存関係](chart-development.md#teachart-の依存関係)のキャッシュは、現在のユーザーのディレクトリに保存されます。保存場所を変更するオプションはありません。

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
