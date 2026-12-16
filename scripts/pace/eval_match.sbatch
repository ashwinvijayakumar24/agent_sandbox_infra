#!/bin/bash
# M5 eval-match, asi side: serve the base Llama 3.2 3B Instruct with vLLM on
# one embers H100 (the same local weights the RL repo resolves through pts.paths.model_dir), and run the held-out code eval through asi on the same node.
# The RL repo side is scripts/pace/eval_match_rl.sh; compare the two with
#   asi-eval compare --run <id> --rl <rl out>/eval_code/base/per_item_eval_id.jsonl
#
# Sandboxes use the process backend with the grpo env's Python, the same
# interpreter the RL repo's LocalSandbox runs, so tracebacks in the feedback
# the model reads are identical. Concurrency is 24 (8 CPUs; the RL side matches it).
# Submit with: sbatch -A "$ASI_PACE_ACCOUNT" scripts/pace/eval_match.sbatch
#SBATCH --job-name=asi_evalmatch
#SBATCH --qos=embers
#SBATCH --partition=gpu-h100
#SBATCH --gres=gpu:h100:1
#SBATCH --cpus-per-task=8
#SBATCH --mem=96G
#SBATCH --time=04:00:00
set -u
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
ASI=$STORE/asi
# Run node-local copies of the binaries. Project storage is a network file
# system: replacing a binary there (scripts/pace/sync.sh) while a job on
# another node runs it makes that process die with SIGBUS, which killed four
# Checkpoint A sessions on 2026-12-14.
BIN=/tmp/asi-bin-$SLURM_JOB_ID-${SLURM_NODEID:-0}
mkdir -p "$BIN" && cp -p $ASI/bin/linux_amd64/* "$BIN/"
RL=$STORE/asi_rl_frozen
PY=$STORE/envs/grpo/bin/python
J=$STORE/asi_runs/evalmatch_$SLURM_JOB_ID
mkdir -p "$J"
cd "$ASI"
export ASI_GIT_SHA=$(awk '{print $1}' GIT_SHA)
# The RL repo's job environment (scripts/slurm/job.sbatch lines 63-73 at the
# frozen commit): without the env's bin on PATH, vLLM cannot find ninja and
# its engine dies at startup (job 17126947).
export PYTHONPATH="$STORE/asi_rl_frozen:$STORE/envs/pts_extra${PYTHONPATH:+:$PYTHONPATH}"
export HF_HOME=$STORE/.hf_cache HF_HUB_OFFLINE=1 TOKENIZERS_PARALLELISM=false PYTHONUNBUFFERED=1
export VLLM_CACHE_ROOT=$STORE/.vllm_cache TRITON_CACHE_DIR=$STORE/.triton_cache
export PYTORCH_CUDA_ALLOC_CONF=${PYTORCH_CUDA_ALLOC_CONF:-expandable_segments:True}
module load cuda/12.9.1
export PATH="$STORE/envs/grpo/bin:$PATH"
pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null; done; wait; }
trap cleanup EXIT

"$PY" -m vllm.entrypoints.openai.api_server --model $STORE/models/Llama-3.2-3B-Instruct --served-model-name policy \
  --host 127.0.0.1 --port 8000 --max-model-len 4096 --gpu-memory-utilization 0.85 --seed 0 > "$J/vllm.log" 2>&1 &
VLLM=$!; pids+=($VLLM)

PG=$STORE/envs/asi_pg/bin
D=/tmp/asi-pg-$SLURM_JOB_ID
"$PG/initdb" -D "$D" -U asi --auth=trust > "$J/initdb.log"
"$PG/pg_ctl" -D "$D" -l "$J/postgres.log" -w start -o "-p 15433 -k /tmp -c listen_addresses='' -c max_connections=300 -c synchronous_commit=off"
"$PG/createdb" -h /tmp -p 15433 -U asi asi
export ASI_DSN="postgres://asi@/asi?host=/tmp&port=15433&sslmode=disable"

"$BIN/asi-scheduler" > "$J/sched.log" 2>&1 & pids+=($!)
sleep 2
"$BIN/asi-poolmgr" --backend process --target 28 --max-creating 8 --id ag-$SLURM_JOB_ID \
  --dir /tmp/asi-sbx-$SLURM_JOB_ID > "$J/poolmgr.log" 2>&1 & pids+=($!)
"$BIN/asi-worker" --capacity 24 --llm-retries 8 > "$J/worker.log" 2>&1 & pids+=($!)

for _ in $(seq 600); do curl -sf http://127.0.0.1:8000/v1/models > /dev/null && break; kill -0 $VLLM 2>/dev/null || break; sleep 2; done
curl -sf http://127.0.0.1:8000/v1/models > "$J/models.json" || { echo "vLLM did not start"; tail -50 "$J/vllm.log"; exit 1; }

# The checked-in spec, pointed at this node's server, the frozen RL data and
# the grpo env's Python.
"$PY" - "$ASI/benchmarks/specs/m5_code_eval_id_llama3b.json" "$J/spec.json" "$RL" "$PY" <<'PYEOF'
import json, sys
src, dst, rl, py = sys.argv[1:]
s = json.load(open(src))
s["agent"]["model"]["base_url"] = "http://127.0.0.1:8000/v1"
s["benchmark"]["source"] = f"jsonl://{rl}/data/code/eval_id.jsonl"
s["agent"]["python"] = py
s.setdefault("quotas", {})["max_concurrent"] = 24
json.dump(s, open(dst, "w"), indent=2)
PYEOF
"$BIN/asi-eval" run --runs "$STORE/asi_runs/bench_runs" "$J/spec.json" > "$J/eval_run.out" 2> "$J/eval_run.err"
echo "eval_exit=$?" >> "$J/eval_run.out"
RUN=$(sed -n 's/.*submitted \(.*\)$/\1/p' "$J/eval_run.err" | head -1)
echo "run id: $RUN" | tee -a "$J/eval_run.out"
"$BIN/asi-eval" report --run "$RUN" --out "$J/eval_report.json" > "$J/eval_report.txt" 2>&1
"$PG/pg_dump" -h /tmp -p 15433 -U asi asi | gzip > "$J/db.sql.gz"
cleanup; trap - EXIT
"$PG/pg_ctl" -D "$D" -m fast stop
rm -rf "$D" /tmp/asi-sbx-$SLURM_JOB_ID "$BIN"
