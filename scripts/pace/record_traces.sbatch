#!/bin/bash
# M0: record replayable traces from the RL repo's multi-turn code episodes on one
# embers GPU, and check that a GPU job can reach a CPU job over TCP.
# Submit (from the login node, after scripts/pace/sync.sh):
#   sbatch -A "$ASI_PACE_ACCOUNT" $ASI/scripts/pace/record_traces.sbatch
#SBATCH --job-name=asi_record
#SBATCH --qos=embers
#SBATCH --partition=gpu-a100,gpu-l40s,gpu-h100,gpu-h200
#SBATCH --gres=gpu:1
#SBATCH --nodes=1
#SBATCH --ntasks=1
#SBATCH --cpus-per-task=12
#SBATCH --mem=96G
#SBATCH --time=03:00:00
#SBATCH --output=asi_record_%j.out
set -euo pipefail
STORE=${ASI_PACE_STORAGE:?set ASI_PACE_STORAGE}
ASI=$STORE/asi
RL=$STORE/asi_rl_frozen
OUT=${ASI_RECORD_OUT:-$STORE/asi_runs/traces_rl_v1}
PY=$STORE/envs/grpo/bin/python
mkdir -p "$OUT"
echo "job $SLURM_JOB_ID on $(hostname) at $(date -Is) partition=${SLURM_JOB_PARTITION:-}"
nvidia-smi --query-gpu=name,memory.total --format=csv,noheader | tee "$OUT/gpu.txt"

# GPU job -> CPU job TCP check, in the background while recording starts.
(
  HF=$OUT/tcp_cpu_host_$SLURM_JOB_ID.txt; rm -f "$HF"
  CJ=$(sbatch --parsable -A "${SLURM_JOB_ACCOUNT}" --qos=embers --partition=cpu-small -N1 -n1 -c1 --mem=1G \
        --time=00:40:00 --job-name=asi_tcpsrv --output=/dev/null --wrap "python3 $ASI/scripts/pace/tcp_server.py $HF")
  for i in $(seq 1 120); do [ -s "$HF" ] && break; sleep 10; done
  if [ -s "$HF" ]; then
    HP=$(cat "$HF")
    python3 - "$HP" > "$OUT/gpu_to_cpu_tcp.txt" 2>&1 <<'PYEOF'
import socket, sys, time
h, p = sys.argv[1].split(":")
t = time.time(); c = socket.create_connection((h, int(p)), timeout=10); dt = time.time() - t
print(f"ok connect_ms={dt*1000:.2f} peer={c.recv(256).decode()} from={socket.gethostname()}")
PYEOF
  else
    echo "cpu job $CJ never started within 20 min" > "$OUT/gpu_to_cpu_tcp.txt"
  fi
  scancel "$CJ" 2>/dev/null || true
) &

export PYTHONPATH="$RL:$STORE/envs/pts_extra:$ASI/clients/python"
export HF_HOME=$STORE/.hf_cache HF_HUB_OFFLINE=1 TOKENIZERS_PARALLELISM=false PYTHONUNBUFFERED=1
export VLLM_CACHE_ROOT=$STORE/.vllm_cache TRITON_CACHE_DIR=$STORE/.triton_cache
module load cuda/12.9.1 2>/dev/null || true
export PATH="$(dirname "$PY"):$PATH"
cd "$RL"
"$PY" -m asi_sandbox.record_rl --config configs/code_multi.yaml --out "$OUT" \
  --problems "${ASI_PROBLEMS:-250}" --samples "${ASI_SAMPLES:-8}" --max-groups 32
wait
echo "done at $(date -Is)"
