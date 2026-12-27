# Ingress

English | [简体中文](zh-CN/ingress.md) | [日本語](ja/ingress.md)

[Back to the homepage](../README.md)

With `--ingress`, teachart adds a Caddy reverse proxy to the project, so that you can open the hosts and paths of the chart's Ingresses on this machine:

``` bash
teachart install ./mychart -p demo --ingress --ingress-http-port 8080 --ingress-https-port 8443
curl --resolve app.example.com:8080:127.0.0.1 http://app.example.com:8080/
```

| Flag | Default | Description |
|---|---|---|
| `--ingress` | `false` | Add the proxy. If the chart has no usable Ingress, teachart prints a notice and continues without it |
| `--ingress-http-port` | `80` | Host port for HTTP |
| `--ingress-https-port` | `443` | Host port for HTTPS, published only if an Ingress has a TLS host |

- `install`, `upgrade`, `diff`, `template`, `convert` and `lint` accept these flags. A port flag is an error unless the proxy is enabled, either by `--ingress` or, for `upgrade` and `diff`, by the installed release.
- `upgrade` and `diff` keep the recorded choice and ports. `teachart upgrade --ingress=false` removes the proxy.
- The proxy service is named `teachart-ingress`, with a numeric suffix if the name is taken. It handles all Ingresses, whatever their `ingressClassName`. Published ports of other services do not change.
- It also starts when you install or upgrade only selected services.
- A request belongs to its most specific host: an exact name, then a wildcard (one level only), then rules without a host. If no path of that host matches, the request goes to the default backend or gets 404, not to a less specific host.
- Paths are case-sensitive. `Exact` matches the whole path and `Prefix` matches by segment: `/foo` matches `/foo/bar` but not `/foobar`. The longest path wins, and `Exact` wins a tie. On hosts with `use-regex` or `rewrite-target`, all paths are regular expressions whatever their type, and the longest expression that matches wins, see "Ingress annotations".

**Host names.** The conversion prints the addresses. Their host names must resolve to this machine. teachart never edits the hosts file, so add the names yourself, for example to `/etc/hosts`:

``` text
127.0.0.1 app.example.com api.example.com
```

The hosts file has no wildcards. For a host such as `*.example.com`, add each name you use. To test without editing the file, use `curl --resolve` as above.

**Ports.** teachart does not check whether the ports are free. If one is in use, Docker reports it and the command fails. Run it again with other ports. Projects that run at the same time each need their own ports.

**Error responses** from the proxy:

| Status | Reason |
|---|---|
| `400` | The path has a `.` or `..` segment, also if it is encoded or a rewrite creates it. Browsers and recent versions of `curl` resolve these segments in the URL you enter, also if the dots are written as `%2e`, before they send the request. They do not resolve segments next to an encoded slash (`%2F`), and `curl --path-as-is` resolves none |
| `404` | No rule matches and there is no default backend, or the host has no TLS and was requested on the HTTPS port |
| `502` | The application is not ready yet, or its service is not installed. The proxy does not wait for applications and needs no restart once they are ready |
| `503` | teachart cannot serve this path correctly: its backend cannot be resolved, or an Ingress restricts access to it, see "Ingress annotations". The conversion prints a warning |

## Ingress TLS

Hosts listed in `spec.tls` are served over HTTPS. If an entry has no `hosts`, it applies to all rules of that Ingress. HTTP requests to TLS hosts are redirected to the HTTPS port with status 308.

- If the Secret named by `secretName` is part of the chart and has a valid certificate and key pair, it is used, even if the certificate has expired, is not valid yet or is for another host. teachart prints a notice in these cases.
- Otherwise Caddy issues a self-signed certificate and renews it. teachart prints a notice, and `--strict` still passes. It does not read Secrets from a cluster or request public certificates.
- Connections by IP address, with an unknown name or to a rule without a host get a self-signed certificate for `localhost`, unless the rule without a host has a certificate from the chart.
- The private keys of chart certificates are written under `files/` with mode `0600`. If a CronJob uses the same Secret, `compose.yaml` contains it too. `teachart diff` does not show the keys.

Browsers and `curl` reject self-signed certificates until they trust Caddy's root certificate. Export it from the running proxy. Replace `demo` with your project name:

``` bash
docker cp demo-teachart-ingress-1:/data/caddy/pki/authorities/local/root.crt teachart-root.crt
curl --cacert teachart-root.crt --resolve app.example.com:8443:127.0.0.1 https://app.example.com:8443/
```

To trust it system-wide on Debian or Ubuntu:

``` bash
sudo install -m 644 teachart-root.crt /usr/local/share/ca-certificates/teachart-root.crt
sudo update-ca-certificates
```

Browsers with their own certificate store, such as Firefox, need the file imported in their settings. To undo the system-wide trust, delete the installed file and run `sudo update-ca-certificates --fresh`.

The root certificate and its private key are stored in the `teachart-ingress-data` volume (`demo_teachart-ingress-data` in Docker). They survive upgrades, recreated containers and a normal uninstall. `teachart uninstall --volumes` deletes them, and you then have to export and trust a new root certificate.

## Ingress annotations

Names without a prefix start with `nginx.ingress.kubernetes.io/`.

| Annotation | Result |
|---|---|
| `ssl-redirect` | Converted. `"false"` turns off the redirect to HTTPS |
| `force-ssl-redirect` | Converted if the host has TLS, otherwise skipped with a warning |
| `backend-protocol` | `HTTP`, `HTTPS`, `GRPC` and `GRPCS` are converted, without verifying the backend's certificate. Other values are skipped with a warning |
| `use-regex`, `rewrite-target` | Converted, including groups such as `$1`. As in ingress-nginx, all paths of the host then become case-insensitive regular expressions matched from the start of the decoded path: `/café` matches a request for `/caf%C3%A9/x`. A `rewrite-target` with nginx variables or a full URL is skipped with a warning. As in nginx, the application receives a rewritten path in which `%2F` has become `/`. A path expression that must match a literal `%`, `#` or `?` cannot be combined with `rewrite-target`: such requests can return 503, with a warning |
| `proxy-body-size`, `proxy-read-timeout`, `proxy-send-timeout`, `proxy-connect-timeout`, `proxy-buffering`, `proxy-request-buffering` | Notice. Caddy's defaults apply |
| `auth-url`, `auth-type`, `whitelist-source-range`, `allowlist-source-range`, `denylist-source-range`, `traefik.ingress.kubernetes.io/router.middlewares` | Skipped with a warning. All paths of the Ingress return 503 |
| `auth-tls-secret` | Skipped with a warning. ingress-nginx requires the client certificate for whole hosts, so every request to the hosts of this Ingress returns 503, including paths that other Ingresses define on them. A rule without a host, or an Ingress with only a default backend, blocks every host that has no rules of its own |
| `external-dns.alpha.kubernetes.io/*` | Notice. No DNS records are created |
| `cert-manager.io/*`, `acme.cert-manager.io/*`, `kubernetes.io/ingress.class`, `kubernetes.io/tls-acme`, Helm's own annotations | Ignored without a warning |
| Any other annotation | Skipped with a warning. The routes still work |

Skipped annotations fail `--strict`, notices do not. Annotations that restrict access give 503 because forwarding the requests without the restriction would expose a service that the chart protects.
