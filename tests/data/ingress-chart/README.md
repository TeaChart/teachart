# Ingress chart

A standard Helm chart for testing `--ingress`. Every service runs the public image `traefik/whoami`, whose response contains the service (`Name`), the replica (`Hostname`) and the request it received, so nothing has to be built or loaded into kind. It returns JSON for `/api` and text for other paths.

## Services

| Service | Details |
| --- | --- |
| `web` | Two replicas, Service port 80 to the named container port 8080 |
| `api` | One replica, headless Service with the named port 9000 |
| `https-backend` | HTTPS only, added by `annotations.enabled` |

## Values

| Value | Default | Effect |
| --- | --- | --- |
| `http.enabled` | `true` | Adds the HTTP hosts below |
| `http.webHost` | `web.example.test` | `/` goes to `web`, `http.apiPath` and exactly `/exact` to `api` |
| `http.apiHost` | `api.example.test` | `/` goes to `api` |
| `http.wildcardHost` | `*.wild.example.test` | `/only` goes to `web` |
| `http.apiPath` | `/api` | Change it to test an upgrade |
| `web.replicas` | `2` | Replicas of `web` |
| `defaultBackend.enabled` | `false` | Sends unmatched requests to `api` instead of answering 404 |
| `tls.enabled` | `false` | Adds `tls.certHost` and `tls.missingHost`; requires a certificate and its key |
| `tls.certHost` | `secure.example.test` | Goes to `web` with `tls.certificate` and `tls.key` |
| `tls.missingHost` | `missing.example.test` | Goes to `api`; its Secret is not in the chart |
| `tls.mismatchHost` | empty | Another host for `web` that uses `tls.certificate` |
| `tls.anyHost` | `false` | Adds a TLS rule without a host, which goes to `api` |
| `annotations.enabled` | `false` | Adds `rewrite.example.test` (`/old/...` becomes `/new/...` at `api`, `/private/...` must return 503, other paths go to `web`), `https-backend.example.test`, and `/restricted` on `http.webHost`, which must return 503 |
| `invalidBackend.enabled` | `false` | Adds `/invalid` on `http.webHost` for a Service that does not exist, which must return 503 |

`annotations.enabled` generates a new backend certificate on every render, so an upgrade always recreates `https-backend`. It and `invalidBackend.enabled` cause warnings that fail `--strict`; the other values do not.

## Examples

Run these from the repository root.

HTTP hosts only:

``` bash
teachart install tests/data/ingress-chart -p ingress-http --ingress --ingress-http-port 18080 --ingress-https-port 18443
curl --resolve web.example.test:18080:127.0.0.1 http://web.example.test:18080/
curl --resolve web.example.test:18080:127.0.0.1 http://web.example.test:18080/api
teachart upgrade -p ingress-http --set http.apiPath=/v2
teachart uninstall -p ingress-http --volumes
```

TLS hosts. The key stays in a temporary directory; run the first two commands again for another certificate.

``` bash
certs=$(mktemp -d)
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=secure.example.test -addext subjectAltName=DNS:secure.example.test -keyout "$certs/tls.key" -out "$certs/tls.crt"
tls=(--set tls.enabled=true --set-file "tls.certificate=$certs/tls.crt,tls.key=$certs/tls.key")
teachart install tests/data/ingress-chart -p ingress-tls --strict --ingress --ingress-http-port 28080 --ingress-https-port 28443 "${tls[@]}"
curl --cacert "$certs/tls.crt" --resolve secure.example.test:28443:127.0.0.1 https://secure.example.test:28443/
teachart uninstall -p ingress-tls --volumes
```

On kind, without an Ingress controller:

``` bash
helm install ingress tests/data/ingress-chart --kube-context kind-teachart --namespace ingress-test --create-namespace --wait "${tls[@]}"
```
