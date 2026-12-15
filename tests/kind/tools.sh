#!/usr/bin/env bash
set -euo pipefail

case $(uname -sm) in
    'Linux x86_64') arch=amd64 ;;
    'Linux aarch64') arch=arm64 ;;
    *) echo 'Use Linux or WSL2 on amd64 or arm64' >&2; exit 1 ;;
esac

mkdir -p bin
dest=$(realpath bin)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"

download() {
    local url=$1 file=${1##*/} checksum
    curl -fsSL --retry 3 "$url" -o "$file"
    checksum=$(curl -fsSL --retry 3 "$url.$2")
    printf '%s  %s\n' "${checksum%%[[:space:]]*}" "$file" | sha256sum -c -
}

download "https://kind.sigs.k8s.io/dl/$1/kind-linux-$arch" sha256sum
download "https://dl.k8s.io/release/$2/bin/linux/$arch/kubectl" sha256
download "https://get.helm.sh/helm-$3-linux-$arch.tar.gz" sha256sum
tar -xzf "helm-$3-linux-$arch.tar.gz" "linux-$arch/helm"
install -m 755 "kind-linux-$arch" "$dest/kind"
install -m 755 kubectl "linux-$arch/helm" "$dest/"
echo "Add $dest to PATH to use the pinned tools."
