# Probe server

A static Go program for testing HTTP and TCP health checks. Its default image is built from `scratch`, so it has no shell and no `curl`.

Build it from the repository root on Linux or WSL2. The binary goes to a temporary directory, not the source tree.

``` bash
out=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux go build -o "$out/probe-server" ./tests/data/probe-server
docker build -t probe-server:test -f tests/data/probe-server/Dockerfile "$out"
rm -r "$out"
```

Add `--build-arg BASE=alpine:3.25.1` or `--build-arg BASE=debian:bookworm-slim` for an image with musl or glibc.

Load the image into the cluster created by `make kind-up`:

``` bash
kind load docker-image --name teachart probe-server:test
```

## Flags

| Flag | Behavior |
| --- | --- |
| `-protocol` | `http` (default), `https` with a self-signed certificate, `h2c` (HTTP/2 without TLS, HTTP/1.1 is refused) or `tcp` |
| `-port` | Port to listen on, `8080` by default |
| `-container-ip` | Listen only on the container's own IPv4 address, not on `127.0.0.1` |
| `-delay` | Wait before listening, for example `12s` |
| `-require-host` | Answer `400` unless the request has this `Host` header |

## HTTP paths

| Path | Response |
| --- | --- |
| `/redirect` | `302` to a host that does not exist |
| `/endless` | `200` with a body that never ends |
| `/error` | `500` |
| Any other | `200` |
