#!/bin/bash
# M0 probe: two embers CPU nodes. Measures hardware, local disk, cross-node TCP,
# and whether rootless Podman works once XDG_RUNTIME_DIR is set.
# Submit with: sbatch -A "$ASI_PACE_ACCOUNT" scripts/pace/probe_m0.sbatch
#SBATCH --job-name=asi_probe_m0
#SBATCH --qos=embers
#SBATCH --partition=cpu-small
#SBATCH --nodes=2
#SBATCH --ntasks-per-node=1
#SBATCH --cpus-per-task=4
#SBATCH --mem=8G
#SBATCH --time=00:30:00
#SBATCH --output=asi_probe_m0_%j.out
set -u
OUT=${ASI_PROBE_OUT:-$HOME/asi_probe_m0_$SLURM_JOB_ID}
mkdir -p "$OUT"
cat > "$OUT/node_probe.sh" <<'NODE'
#!/bin/bash
o=$1/node_$(hostname -s).txt
{
echo "host=$(hostname -s)"
echo "cpu_model=$(lscpu | awk -F: '/Model name/{gsub(/^ +/,"",$2); print $2; exit}')"
echo "node_cpus=$(nproc --all) alloc_cpus=$(nproc)"
echo "mem_total_kb=$(awk '/MemTotal/{print $2}' /proc/meminfo)"
echo "kernel=$(uname -r)"
echo "kvm=$(ls -l /dev/kvm 2>&1)"
echo "tmpdir=${TMPDIR:-unset}"
df -h /tmp "${TMPDIR:-/tmp}" 2>&1 | sed 's/^/df: /'
echo "subuid=$(grep -c "^$(id -un):" /etc/subuid 2>/dev/null || echo 0)"
export XDG_RUNTIME_DIR=/tmp/xdg-$(id -u); mkdir -p $XDG_RUNTIME_DIR; chmod 700 $XDG_RUNTIME_DIR
timeout 120 podman run --rm docker.io/library/alpine:3.20 echo podman_ok 2>&1 | tail -3 | sed 's/^/podman: /'
echo "ips=$(hostname -I)"
} > "$o" 2>&1
NODE
chmod +x "$OUT/node_probe.sh"
srun --ntasks=2 --ntasks-per-node=1 "$OUT/node_probe.sh" "$OUT"

# Cross-node TCP: node 0 listens, node 1 sends 2 GiB and reports throughput and connect time.
NODES=($(scontrol show hostnames "$SLURM_JOB_NODELIST"))
cat > "$OUT/tcp.py" <<'PY'
import socket, sys, time
mode, host, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
if mode == "server":
    s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(("0.0.0.0", port)); s.listen(1); c, _ = s.accept(); n = 0
    while True:
        b = c.recv(1 << 20)
        if not b: break
        n += len(b)
    print("server_received_bytes", n)
else:
    t0 = time.time(); c = socket.create_connection((host, port), timeout=10); t1 = time.time()
    buf = b"x" * (1 << 20); total = 2 << 30; sent = 0
    while sent < total:
        c.sendall(buf); sent += len(buf)
    c.close(); t2 = time.time()
    print(f"connect_ms={(t1-t0)*1000:.2f} gbit_per_s={sent*8/(t2-t1)/1e9:.2f}")
PY
srun --nodes=1 --ntasks=1 -w "${NODES[0]}" python3 "$OUT/tcp.py" server 0 47011 > "$OUT/tcp_server.txt" 2>&1 &
sleep 5
srun --nodes=1 --ntasks=1 -w "${NODES[1]}" python3 "$OUT/tcp.py" client "${NODES[0]}" 47011 > "$OUT/tcp_client.txt" 2>&1
wait
echo "nodes=${NODES[*]}" > "$OUT/summary.txt"
cat "$OUT"/node_*.txt "$OUT"/tcp_*.txt >> "$OUT/summary.txt"
echo PROBE_DONE >> "$OUT/summary.txt"
