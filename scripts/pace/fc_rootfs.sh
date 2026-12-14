#!/bin/bash
# Builds the Firecracker guest root filesystem from the PACE sandbox image.
# Run inside a PACE job (it uses node-local Podman storage):
#
#   srun -A "$ASI_PACE_ACCOUNT" -q embers -p cpu-small -N1 -c4 --mem=8G -t 20 \
#     bash "$STORE/asi/scripts/pace/fc_rootfs.sh"
#
# Output: $STORE/asi_fc/rootfs.ext4 (a read-only ext4 image) and
# rootfs.ext4.commit (the commit of the sandboxd inside it).
#
# Steps: export the image's files, replace sandboxd with the current build
# (the image may carry an older one), add a "sandbox" user for commands to run
# as, create the mount points the guest init needs, then pack the directory
# into ext4 with mkfs.ext4 -d. The extract and mkfs run inside
# "podman unshare", where files owned by the PACE user appear as root, so the
# image records root ownership (rootless Podman here maps only uid 0).
set -euo pipefail
STORE=${ASI_PACE_STORAGE:-$HOME/ps-simpliearn-0}
ASI=$STORE/asi
OUT=$STORE/asi_fc/rootfs.ext4
SANDBOXD=$ASI/bin/linux_amd64/sandboxd
. "$ASI/scripts/pace/podman_env.sh"

W=$(mktemp -d /tmp/asi-fcroot.XXXXXX)
trap 'podman unshare rm -rf "$W"' EXIT
podman load -q -i "$STORE/asi_images/asi-sandbox-pace.tar" >/dev/null
cid=$(podman create localhost/asi-sandbox:pace)
podman export "$cid" > "$W/root.tar"
podman rm -f "$cid" >/dev/null
cp "$SANDBOXD" "$W/sandboxd"

podman unshare bash -euo pipefail -c '
  W=$1; OUT=$2
  mkdir "$W/root"
  tar -C "$W/root" -xf "$W/root.tar"
  cd "$W/root"
  install -m 0755 "$W/sandboxd" usr/local/bin/sandboxd
  grep -q "^sandbox:" etc/group  || echo "sandbox:x:1000:" >> etc/group
  grep -q "^sandbox:" etc/passwd || echo "sandbox:x:1000:1000:sandbox:/work:/bin/sh" >> etc/passwd
  mkdir -p proc sys dev run tmp work
  # size: contents plus a third, at least 256 MiB
  mb=$(du -sm . | cut -f1); mb=$(( mb + mb / 3 + 64 )); [ "$mb" -lt 256 ] && mb=256
  rm -f "$OUT.tmp"
  mkfs.ext4 -q -F -L asiroot -d . "$OUT.tmp" "${mb}M"
' _ "$W" "$OUT"
mv -f "$OUT.tmp" "$OUT"
cat "$ASI/GIT_SHA" > "$OUT.commit"
echo "rootfs $OUT ($(du -h "$OUT" | cut -f1) on disk), sandboxd from $(cat "$OUT.commit")"
