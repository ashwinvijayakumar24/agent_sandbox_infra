#!/bin/bash
# Firecracker snapshot-restore smoke test (docs/PLAN.md arm 6, stretch goal).
# Boots one template VM, snapshots it once sandboxd is ready, then restores
# N VMs from that snapshot and measures each restore until sandboxd answers.
# Checks that restored VMs work (conformance on the first) and that they do
# not share random state (the guest kernel has VMGENID, which Firecracker
# uses to make the guest reseed after a restore).
#
# Every restored VM uses the same snapshot, which records the vsock socket
# path. The template uses a relative path ("v.sock"), and each restored VM's
# Firecracker runs in its own directory, so each gets its own socket.
#
#   srun ... bash scripts/pace/fc_snap_smoke.sh OUTDIR [N]
set -u
OUT=$1; N=${2:-8}
mkdir -p "$OUT"; OUT=$(cd "$OUT" && pwd)  # absolute: the script cd's into VM directories
STORE=$ASI_STORE; ASI=$STORE/asi; BIN=$ASI/bin/linux_amd64
mkdir -p "$OUT"
W=$(mktemp -d /tmp/asi-fcsnap.XXXXXX)
cleanup() { pkill -9 -f "^$W/firecracker" 2>/dev/null; rm -rf "$W"; }
trap cleanup EXIT
cp "$STORE/asi_fc/release-v1.18.0-x86_64/firecracker-v1.18.0-x86_64" "$W/firecracker"
cp "$(ls "$STORE"/asi_fc/dl/vmlinux-* | grep -v config | tail -1)" "$W/vmlinux"
cp "$STORE/asi_fc/rootfs.ext4" "$W/rootfs.ext4"
cp "$BIN/asi-exec" "$BIN/conformance.test" "$W/"
now() { date +%s.%N; }
api() { # api SOCK METHOD PATH BODY -> prints HTTP code, saves body
  curl -s -o "$W/api_body" -w '%{http_code}' --unix-socket "$1" -X "$2" "http://localhost$3" \
    -H 'Content-Type: application/json' -d "$4"
}
ready() { "$W/asi-exec" --timeout 2s --addr "fcvsock://$1/v.sock:7000" -- true > /dev/null 2>&1; }
{
  echo "host: $(hostname) $(uname -r)"; ls -l /dev/kvm
  echo "firecracker: $("$W/firecracker" --version | head -1)"; echo "rootfs commit: $(cat "$STORE/asi_fc/rootfs.ext4.commit")"
} > "$OUT/env.txt"

# 1. Template VM.
T=$W/tmpl; mkdir -p "$T"; cd "$T"
cat > vm.json <<EOF
{"boot-source": {"kernel_image_path": "$W/vmlinux",
  "boot_args": "console=ttyS0 reboot=k panic=1 pci=off ro quiet init=/usr/local/bin/sandboxd -- --vm-init --listen vsock://:7000 --session-dir /work --user sandbox --cgroup-root auto --id tmpl"},
 "drives": [{"drive_id": "rootfs", "path_on_host": "$W/rootfs.ext4", "is_root_device": true, "is_read_only": true}],
 "machine-config": {"vcpu_count": 1, "mem_size_mib": 512},
 "vsock": {"guest_cid": 3, "uds_path": "v.sock"}}
EOF
t0=$(now)
"$W/firecracker" --api-sock "$T/api.sock" --config-file vm.json > console.log 2>&1 &
for _ in $(seq 300); do ready "$T" && break; sleep 0.1; done
ready "$T" || { echo "template never became ready" | tee "$OUT/FAILED"; cp console.log "$OUT/tmpl_console.log"; exit 1; }
echo "template_boot_to_ready_s $(echo "$(now) - $t0" | bc)" | tee "$OUT/snap.txt"
# Warm the guest the way a task would, so the snapshot holds a used Python.
"$W/asi-exec" --addr "fcvsock://$T/v.sock:7000" -- python3 -c 'import json, random; print("warm")' >> "$OUT/snap.txt"
echo "pause $(api "$T/api.sock" PATCH /vm '{"state":"Paused"}') $(cat "$W/api_body")" | tee -a "$OUT/snap.txt"
t0=$(now)
echo "create $(api "$T/api.sock" PUT /snapshot/create "{\"snapshot_type\":\"Full\",\"snapshot_path\":\"$W/snap\",\"mem_file_path\":\"$W/mem\"}") $(cat "$W/api_body")" | tee -a "$OUT/snap.txt"
echo "snapshot_create_s $(echo "$(now) - $t0" | bc)" | tee -a "$OUT/snap.txt"
ls -l "$W/snap" "$W/mem" | awk '{print $5, $9}' >> "$OUT/snap.txt"
du -k "$W/mem" | awk '{print "mem_file_allocated_kib", $1}' >> "$OUT/snap.txt"
cp console.log "$OUT/tmpl_console.log"
pkill -9 -f "^$W/firecracker --api-sock $T/" ; sleep 0.5

# 2. Restore N VMs, one after another, timing each until sandboxd answers.
echo "i load_http restore_to_ready_s" > "$OUT/restore.txt"
for i in $(seq "$N"); do
  R=$W/r$i; mkdir -p "$R"; cd "$R"
  t0=$(now)
  "$W/firecracker" --api-sock "$R/api.sock" > console.log 2>&1 &
  for _ in $(seq 200); do [ -S "$R/api.sock" ] && break; sleep 0.005; done
  code=$(api "$R/api.sock" PUT /snapshot/load "{\"snapshot_path\":\"$W/snap\",\"mem_backend\":{\"backend_type\":\"File\",\"backend_path\":\"$W/mem\"},\"resume_vm\":true}")
  for _ in $(seq 400); do ready "$R" && break; sleep 0.01; done
  if ready "$R"; then echo "$i $code $(echo "$(now) - $t0" | bc)"; else echo "$i $code FAILED $(cat "$W/api_body")"; fi >> "$OUT/restore.txt"
done
cat "$OUT/restore.txt"

# 3. Do restored VMs share random state?
for i in $(seq "$N"); do
  echo "r$i $("$W/asi-exec" --addr "fcvsock://$W/r$i/v.sock:7000" -- python3 -c 'import os, random; print(random.random(), os.urandom(8).hex())' 2>&1)"
done > "$OUT/random.txt"
cat "$OUT/random.txt"
echo "distinct random.random: $(awk '{print $2}' "$OUT/random.txt" | sort -u | wc -l) of $N; distinct urandom: $(awk '{print $3}' "$OUT/random.txt" | sort -u | wc -l) of $N" | tee -a "$OUT/random.txt"

# 4. Memory: restored VMs map the same memory file copy-on-write.
ps -o pid=,rss= -p "$(pgrep -d, -f "^$W/firecracker")" | awk '{s+=$2; n++} END {print "firecracker processes", n, "total_rss_kib", s}' | tee "$OUT/memory.txt"
free -k | tee -a "$OUT/memory.txt"

# 5. Conformance against the first restored VM.
cd "$W"
ASI_CONFORMANCE_ADDR="fcvsock://$W/r1/v.sock:7000" "$W/conformance.test" -test.run 'TestRemote' -test.v > "$OUT/conformance.txt" 2>&1
echo "conformance rc=$?" | tee -a "$OUT/conformance.txt"
grep -E "^(--- |ok|FAIL|PASS)" "$OUT/conformance.txt" | tail -25
cp "$W/r1/console.log" "$OUT/r1_console.log"
