# Pinned versions for kind tests

| Component | Version or image | Source | Lookup date |
| --- | --- | --- | --- |
| `KIND_VERSION` | `v0.33.0` | [kind release](https://github.com/kubernetes-sigs/kind/releases/tag/v0.33.0) | 2026-12-16 |
| `KUBECTL_VERSION` | `v1.37.4` | [Kubernetes stable release](https://dl.k8s.io/release/stable.txt) | 2026-12-16 |
| `HELM_VERSION` | `v4.3.3` | [Helm release](https://github.com/helm/helm/releases/tag/v4.3.3) | 2026-12-16 |
| `KIND_NODE_IMAGE` | `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5` | [kind release notes](https://github.com/kubernetes-sigs/kind/releases/tag/v0.33.0) | 2026-12-16 |
| `local-path-provisioner` | `v0.0.39` · Archive SHA-256 `d4bcb131162bb02ff62d38e07f4b44f0ce9318dfc07c2727ae0796b7c093cfec` | [Rancher source archive](https://github.com/rancher/local-path-provisioner/archive/refs/tags/v0.0.39.tar.gz) | 2026-12-16 |
| Storage helper | `docker.io/library/alpine:3.25.0` was the newest official image published on Docker Hub as of 2026-12-16. Alpine [announced 3.25.1](https://alpinelinux.org/posts/alpine-3.25.1-released/) on 2026-12-15, but Docker Hub had yet to publish the image. Bump the pin to `3.25.1` when it appears. | [Docker Hub](https://hub.docker.com/_/alpine/tags?name=3.25.0) | 2026-12-16 |
| All services in [compose](../data/compose/compose.yaml) and [compose-docker-sock](../data/compose-docker-sock/compose.yaml) | `python:3.15.3-alpine3.25` | [Docker Hub](https://hub.docker.com/_/python/tags?name=3.15.3-alpine3.25) | 2026-12-16 |
