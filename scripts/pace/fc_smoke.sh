#!/bin/bash
# Boots one Firecracker microVM by hand and runs the conformance suite
# against its sandboxd over vsock. Run inside a PACE job on a node with
# /dev/kvm (embers CPU nodes have it):
#
#   srun -A "$ASI_PACE_ACCOUNT" -q embers -p cpu-small -N1 -c4 --mem=8G -t 20 \
#     bash "$STORE/asi/scripts/pace/fc_smoke.sh" OUTDIR
#
# Needs $STORE/asi_fc/{release-v1.18.0-x86_64,dl/vmlinux-*,rootfs.ext4} and
# bin/linux_amd64/conformance.test (built by sync.sh via make linux).
set -euo pipefail
STORE=${ASI_PACE_STORAGE:-$HOME/ps-simpliearn-0}
FC=$STORE/asi_fc
OUT=${1:?output dir}
mkdir -p "$OUT"
FCBIN=$FC/release-v1.18.0-x86_64/firecracker-v1.18.0-x86_64
KERNEL=$(ls "$FC"/dl/vmlinux-* | grep -v config | tail -1)
V=$(mktemp -d /tmp/asi-fcsmoke.XXXXXX)
# Node-local copies: the VM reads its kernel and disk from local disk, not NFS.
cp "$KERNEL" "$V/vmlinux"; cp "$FC/rootfs.ext4" "$V/rootfs.ext4"
cat > "$V/vm.json" <<JSON
{
  "boot-source": {
    "kernel_image_path": "$V/vmlinux",
    "boot_args": "console=ttyS0 reboot=k panic=1 pci=off ro quiet init=/usr/local/bin/sandboxd -- --vm-init --listen vsock://:7000 --session-dir /work --user sandbox --cgroup-root auto --id smoke"
  },
  "drives": [{"drive_id": "rootfs", "path_on_host": "$V/rootfs.ext4", "is_root_device": true, "is_read_only": true}],
  "machine-config": {"vcpu_count": 1, "mem_size_mib": 512},
  "vsock": {"guest_cid": 3, "uds_path": "$V/v.sock"}
}
JSON
{
  echo "host: $(hostname) $(uname -r)"; ls -l /dev/kvm; nproc; free -g | head -2
  "$FCBIN" --version | head -1; echo "kernel: $(basename "$KERNEL")"
  echo "rootfs sandboxd commit: $(cat "$FC/rootfs.ext4.commit")"
} > "$OUT/env.txt" 2>&1
t0=$(date +%s.%N)
"$FCBIN" --no-api --config-file "$V/vm.json" > "$OUT/console.log" 2>&1 &
FCPID=$!
trap 'kill -9 $FCPID 2>/dev/null; rm -rf "$V"' EXIT
# wait for sandboxd's ready line on the serial console
for _ in $(seq 300); do
  grep -q SANDBOXD_READY "$OUT/console.log" && break
  kill -0 $FCPID 2>/dev/null || { echo "firecracker exited"; tail -30 "$OUT/console.log"; exit 1; }
  sleep 0.05
done
t1=$(date +%s.%N)
echo "boot_to_ready_s $(awk "BEGIN{print $t1 - $t0}")" | tee "$OUT/boot.txt"
grep -q SANDBOXD_READY "$OUT/console.log" || { echo "no ready line"; tail -30 "$OUT/console.log"; exit 1; }
set +e
ASI_CONFORMANCE_ADDR="fcvsock://$V/v.sock:7000" "$STORE/asi/bin/linux_amd64/conformance.test" \
  -test.run TestRemote -test.v -test.count=1 > "$OUT/conformance.txt" 2>&1
echo "conformance rc=$?" | tee -a "$OUT/boot.txt"
grep -E "^(=== RUN|--- |    conformance)|capabilities" "$OUT/conformance.txt" | grep -v "=== RUN" | head -40
