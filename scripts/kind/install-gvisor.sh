#!/usr/bin/env bash
# Installs gVisor (runsc and containerd-shim-runsc-v1) into every node of the
# kind cluster and creates the "gvisor" RuntimeClass. The binaries come from
# gVisor's official release bucket as one tarball (gvisor.tar.bz2; releases
# since late 2026 no longer publish loose binaries), checked against the
# published SHA-512 sum before it is unpacked. The node architecture decides the
# build (aarch64 on Apple Silicon).
set -euo pipefail
CLUSTER=${CLUSTER:-asi}
RELEASE=${GVISOR_RELEASE:-20261207.4}
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
CACHE=${GVISOR_CACHE:-$HOME/.cache/asi-gvisor}

node0=$(kind get nodes --name "$CLUSTER" | head -1)
arch=$(docker exec "$node0" uname -m)
dir="$CACHE/$RELEASE/$arch"
mkdir -p "$dir"
url="https://storage.googleapis.com/gvisor/releases/release/$RELEASE/$arch"
if [ ! -f "$dir/gvisor.tar.bz2" ]; then
  curl -fsSL -o "$dir/gvisor.tar.bz2" "$url/gvisor.tar.bz2"
  curl -fsSL -o "$dir/gvisor.tar.bz2.sha512" "$url/gvisor.tar.bz2.sha512"
fi
# The .sha512 file holds the hash and possibly a path; compare the hash only.
want=$(awk '{print $1}' "$dir/gvisor.tar.bz2.sha512")
have=$(shasum -a 512 "$dir/gvisor.tar.bz2" | awk '{print $1}')
[ "$want" = "$have" ] || { echo "gvisor.tar.bz2: SHA-512 mismatch" >&2; exit 1; }
mkdir -p "$dir/x"
tar -xjf "$dir/gvisor.tar.bz2" -C "$dir/x"
for f in runsc containerd-shim-runsc-v1; do
  p=$(find "$dir/x" -type f -name "$f" | head -1)
  [ -n "$p" ] || { echo "$f not in the tarball" >&2; exit 1; }
  cp "$p" "$dir/$f"
done
chmod +x "$dir/runsc" "$dir/containerd-shim-runsc-v1"

# Recent runsc releases start helper binaries (for example gvisor_sentry)
# from a gvisor-bin directory next to runsc, so the whole layout is copied.
bindir=$(dirname "$(find "$dir/x" -type f -name runsc | head -1)")
for n in $(kind get nodes --name "$CLUSTER"); do
  docker cp "$dir/runsc" "$n:/usr/local/bin/runsc"
  docker cp "$dir/containerd-shim-runsc-v1" "$n:/usr/local/bin/containerd-shim-runsc-v1"
  if [ -d "$bindir/gvisor-bin" ]; then
    docker exec "$n" rm -rf /usr/local/bin/gvisor-bin
    docker cp "$bindir/gvisor-bin" "$n:/usr/local/bin/gvisor-bin"
  fi
  docker exec "$n" runsc --version | head -1
done
kubectl --context "kind-$CLUSTER" apply -f "$ROOT/deploy/k8s/runtimeclass.yaml"
echo "gVisor installed; test it with scripts/kind/check-gvisor.sh"
