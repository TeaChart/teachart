#!/usr/bin/env bash
set -euo pipefail

tools=(docker kind)
if [[ $1 == kind-up ]]; then
    tools+=(kubectl helm)
fi
for tool in "${tools[@]}"; do
    if ! command -v "$tool" >/dev/null; then
        echo "Skipping $1. Install $tool (Docker Engine, or make kind-tools and add ./bin to PATH)."
        exit 0
    fi
done

if [[ $1 == kind-down ]]; then
    exec kind delete cluster --name teachart
fi

clusters=$(kind get clusters)
if grep -qx teachart <<<"$clusters"; then
    echo 'Cluster teachart already exists, reusing it.'
    if kubectl --context kind-teachart get storageclass teachart-rwx >/dev/null 2>&1; then
        exit 0
    fi
else
    kind create cluster --name teachart --image "$2" --wait 180s
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
archive="$tmp/local-path-provisioner.tar.gz"
sha256=d4bcb131162bb02ff62d38e07f4b44f0ce9318dfc07c2727ae0796b7c093cfec
curl -fsSL --retry 3 -o "$archive" https://github.com/rancher/local-path-provisioner/archive/refs/tags/v0.0.39.tar.gz
printf '%s  %s\n' "$sha256" "$archive" | sha256sum -c -
tar -xzf "$archive" -C "$tmp" --strip-components=3 local-path-provisioner-0.0.39/deploy/chart/local-path-provisioner
helm upgrade --install teachart-rwx "$tmp/local-path-provisioner" --kube-context kind-teachart \
    --namespace teachart-storage --create-namespace --values tests/kind/storage.yaml --wait --timeout 5m
