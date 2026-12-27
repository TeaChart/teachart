# Ingress

[English](../ingress.md) | 简体中文 | [日本語](../ja/ingress.md)

[返回首页](../../README.zh-CN.md)

指定 `--ingress` 后，teachart 会在项目中添加一个 Caddy 反向代理，让你可以在本机按 chart 中 Ingress 的主机名和路径访问服务：

``` bash
teachart install ./mychart -p demo --ingress --ingress-http-port 8080 --ingress-https-port 8443
curl --resolve app.example.com:8080:127.0.0.1 http://app.example.com:8080/
```

| 参数 | 默认值 | 说明 |
|---|---|---|
| `--ingress` | `false` | 添加代理。如果 chart 中没有可用的 Ingress，会显示提示并继续，不添加代理 |
| `--ingress-http-port` | `80` | HTTP 使用的宿主机端口 |
| `--ingress-https-port` | `443` | HTTPS 使用的宿主机端口，只有 Ingress 中存在 TLS 主机名时才发布 |

- `install`、`upgrade`、`diff`、`template`、`convert` 和 `lint` 都支持这些参数。未启用代理却指定端口会报错。代理可以由 `--ingress` 启用；对于 `upgrade` 和 `diff`，已安装的版本启用了代理也可以。
- `upgrade` 和 `diff` 沿用安装记录中的选择和端口。`teachart upgrade --ingress=false` 会移除代理。
- 代理服务名为 `teachart-ingress`，重名时追加数字后缀。它处理所有 Ingress，不区分 `ingressClassName`。其他服务发布的端口不变。
- 只安装或升级指定服务时，代理也会启动。
- 请求由最具体的匹配主机名处理：先是精确主机名，再是通配主机名（只匹配一级），最后是不写主机名的规则。如果该主机名下没有匹配的路径，则交给默认后端或返回 404，不会再尝试更宽泛的主机名。
- 路径区分大小写。`Exact` 匹配完整路径，`Prefix` 按路径段匹配：`/foo` 匹配 `/foo/bar`，但不匹配 `/foobar`。最长的路径优先，长度相同时 `Exact` 优先。在使用 `use-regex` 或 `rewrite-target` 的主机名上，所有路径不论类型都按正则表达式处理，匹配的表达式中最长的优先，见“Ingress 注解”。

**主机名。** 转换时会列出可访问的地址，其中的主机名需要解析到本机。teachart 不会修改 hosts 文件，请自行添加，例如写入 `/etc/hosts`：

``` text
127.0.0.1 app.example.com api.example.com
```

hosts 文件不支持通配符。对于 `*.example.com` 这样的主机名，请逐个添加要用的名称。如果只想测试而不修改该文件，可以像上面那样使用 `curl --resolve`。

**端口。** teachart 不会预先检查端口是否空闲。端口被占用时，Docker 会报错，命令失败，换用其他端口重新运行即可。同时运行的多个项目需要使用不同的端口。

**代理返回的错误状态码：**

| 状态码 | 原因 |
|---|---|
| `400` | 路径中含有 `.` 或 `..` 段，包括经过编码的和由重写产生的。对于输入的 URL 中的这些段，包括把点写成 `%2e` 的，浏览器和较新版本的 `curl` 会在发送请求前处理掉。与编码斜杠（`%2F`）相邻的段不会被处理，`curl --path-as-is` 则完全不处理 |
| `404` | 没有匹配的规则，也没有默认后端；或通过 HTTPS 端口访问没有 TLS 的主机名 |
| `502` | 应用尚未就绪，或对应的服务没有安装。代理不等待应用启动，应用就绪后也无需重启代理 |
| `503` | teachart 无法正确处理该路径：找不到可用的后端，或有 Ingress 限制了对它的访问，见“Ingress 注解”。转换时会显示警告 |

## Ingress 的 TLS

`spec.tls` 中列出的主机名通过 HTTPS 提供服务。如果某一项没有写 `hosts`，则适用于该 Ingress 的全部规则。对 TLS 主机名的 HTTP 请求会以 308 状态码跳转到 HTTPS 端口。

- 如果 `secretName` 指定的 Secret 包含在 chart 中，且证书和私钥有效并匹配，就使用该证书，即使证书已过期、尚未生效或不包含该主机名。这些情况会显示提示。
- 否则由 Caddy 签发自签名证书并自动续期。此时会显示提示，`--strict` 仍可通过。teachart 不会从集群读取 Secret，代理也不会申请公网证书。
- 通过 IP 地址或未知名称连接，或访问不写主机名的规则时，使用 `localhost` 的自签名证书，除非不写主机名的规则有 chart 自带的证书。
- chart 自带证书的私钥写入 `files/`，权限为 `0600`。如果 CronJob 也使用该 Secret，`compose.yaml` 中同样包含其内容。`teachart diff` 不会显示私钥。

浏览器和 `curl` 在信任 Caddy 的根证书之前，会拒绝自签名证书。请从运行中的代理导出根证书，并将 `demo` 替换为你的项目名：

``` bash
docker cp demo-teachart-ingress-1:/data/caddy/pki/authorities/local/root.crt teachart-root.crt
curl --cacert teachart-root.crt --resolve app.example.com:8443:127.0.0.1 https://app.example.com:8443/
```

在 Debian 或 Ubuntu 上让整个系统信任它：

``` bash
sudo install -m 644 teachart-root.crt /usr/local/share/ca-certificates/teachart-root.crt
sudo update-ca-certificates
```

Firefox 等自带证书库的浏览器需要在设置中导入该文件。要取消系统信任，请删除已安装的文件，再运行 `sudo update-ca-certificates --fresh`。

根证书及其私钥保存在 `teachart-ingress-data` 卷中（在 Docker 中名为 `demo_teachart-ingress-data`）。升级、重建容器和普通卸载都会保留它们。`teachart uninstall --volumes` 会将其删除，之后需要重新导出并信任新的根证书。

## Ingress 注解

下表中没有前缀的注解，前缀都是 `nginx.ingress.kubernetes.io/`。

| 注解 | 处理方式 |
|---|---|
| `ssl-redirect` | 转换。设为 `"false"` 时不跳转到 HTTPS |
| `force-ssl-redirect` | 主机名有 TLS 时转换，否则跳过并显示警告 |
| `backend-protocol` | 转换 `HTTP`、`HTTPS`、`GRPC` 和 `GRPCS`，不校验后端证书。其他值跳过并显示警告 |
| `use-regex`、`rewrite-target` | 转换，支持 `$1` 等分组。与 ingress-nginx 一致，使用后该主机名的所有路径都按不区分大小写、从解码后的路径开头匹配的正则表达式处理：`/café` 可以匹配对 `/caf%C3%A9/x` 的请求。`rewrite-target` 含有 nginx 变量或完整 URL 时跳过并显示警告。与 nginx 一致，应用收到的重写后路径中 `%2F` 会变成 `/`。需要匹配字面 `%`、`#` 或 `?` 的路径表达式不能与 `rewrite-target` 一起使用：这类请求可能返回 503，并显示警告 |
| `proxy-body-size`、`proxy-read-timeout`、`proxy-send-timeout`、`proxy-connect-timeout`、`proxy-buffering`、`proxy-request-buffering` | 提示。使用 Caddy 的默认行为 |
| `auth-url`、`auth-type`、`whitelist-source-range`、`allowlist-source-range`、`denylist-source-range`、`traefik.ingress.kubernetes.io/router.middlewares` | 跳过并显示警告，该 Ingress 的所有路径返回 503 |
| `auth-tls-secret` | 跳过并显示警告。ingress-nginx 要求该主机名下的所有请求都提供客户端证书，因此发往该 Ingress 各主机名的所有请求都返回 503，包括其他 Ingress 在这些主机名上定义的路径。如果规则没有写主机名，或该 Ingress 只有默认后端，则所有没有自己规则的主机名都返回 503 |
| `external-dns.alpha.kubernetes.io/*` | 提示。不会创建 DNS 记录 |
| `cert-manager.io/*`、`acme.cert-manager.io/*`、`kubernetes.io/ingress.class`、`kubernetes.io/tls-acme`、Helm 自身的注解 | 忽略，不显示警告 |
| 其他注解 | 跳过并显示警告，路由仍然可用 |

跳过的注解会导致 `--strict` 失败，提示则不会。限制访问的注解会使路径返回 503，因为去掉限制直接转发请求，会暴露 chart 原本保护的服务。
