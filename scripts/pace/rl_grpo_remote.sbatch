#!/bin/bash
# M6 GRPO check: a short run of the RL repo's own trainer (configs/code_multi.yaml,
# 20 steps) with its sandbox either local (unchanged) or this system's remote
# sandbox, plugged in from outside by scripts/pace/rl_grpo_remote.py.
#   local:  sbatch --export=ALL,ASI_GRPO_SANDBOX=local rl_grpo_remote.sbatch
#   remote: sbatch --export=ALL,ASI_GRPO_SANDBOX=remote rl_grpo_remote.sbatch
#           (it starts its own control-plane session once it has its GPUs)
# 2 H100s (trainer + one vLLM server) and 16 CPUs, as the RL repo's jobs use.
#SBATCH --job-name=asi_rl_grpo
#SBATCH --qos=embers
#SBATCH --partition=gpu-h100
#SBATCH --gres=gpu:h100:2
#SBATCH --cpus-per-task=16
#SBATCH --mem=160G
#SBATCH --time=02:00:00
#SBATCH --exclude=atl1-1-02-014-9-0   # thermally throttling GPUs (RL repo 8281d99)
set -eu
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
RL=$STORE/asi_rl_frozen
MODE=${ASI_GRPO_SANDBOX:?local or remote}
OUT=$STORE/asi_runs/rl_grpo_${MODE}_$SLURM_JOB_ID
mkdir -p "$OUT"
# The RL repo's job environment (scripts/slurm/job.sbatch), plus the asi client.
export PYTHONPATH="$RL:$STORE/envs/pts_extra:$STORE/asi/clients/python${PYTHONPATH:+:$PYTHONPATH}"
export HF_HOME=$STORE/.hf_cache HF_HUB_OFFLINE=1 TOKENIZERS_PARALLELISM=false PYTHONUNBUFFERED=1
export VLLM_CACHE_ROOT=$STORE/.vllm_cache TRITON_CACHE_DIR=$STORE/.triton_cache
export PYTORCH_CUDA_ALLOC_CONF=${PYTORCH_CUDA_ALLOC_CONF:-expandable_segments:True}
module load cuda/12.9.1
export PATH="$STORE/envs/grpo/bin:$PATH"
git -C "$RL" rev-parse HEAD > "$OUT/rl_commit.txt"
if [ "$MODE" = remote ]; then
  # Start the control plane now that this job has its GPUs: a session on
  # 3 CPU nodes that publishes its API address to serve_for_<this job>.
  SD=$STORE/asi_runs/serve_for_$SLURM_JOB_ID
  mkdir -p "$SD"
  # Clear this job's SLURM_* variables so they do not leak into the new job.
  S=$(env $(env | sed -n 's/^\(SLURM_[A-Za-z0-9_]*\)=.*/-u \1/p') ASI_MODE=serve ASI_SERVE_FOR=$SLURM_JOB_ID ASI_SERVE_MIN=110 ASI_TARGET=24 ASI_CAPACITY=24 \
        ASI_TRACES=$STORE/asi_runs/traces_rl_v2/traces.jsonl.gz \
        sbatch -A "${ASI_PACE_ACCOUNT:?set it to your PACE account}" -N 3 -c 8 --mem=24G -t 120 --parsable \
        --output="$STORE/asi_runs/asi_session_%j.out" "$STORE/asi/scripts/pace/session.sbatch")
  echo "serving session $S" | tee "$OUT/serve_job.txt"
  trap 'touch "$SD/stop"' EXIT   # let the session finish and record its metrics
  for _ in $(seq 1350); do [ -s "$SD/api_url" ] && break; sleep 2; done
  export ASI_API_URL=$(cat "$SD/api_url")
  echo "asi API $ASI_API_URL"
fi
# checkpoint.enabled=false: at RL commit a86c569 the code task hung in the first periodic
# resume checkpoint (step 10) in both arms, local and remote (jobs 17130100, 17130127,
# benchmarks/FINDINGS.md 2026-12-14). A 20-step check does not need resume checkpoints.
python "$STORE/asi/scripts/pace/rl_grpo_remote.py" --rl "$RL" -- \
  --config configs/code_multi.yaml --out "$OUT" \
  --set grpo.max_steps=20 --set 'eval.at_steps=[]' --set eval.limit=40 --set data.pass_rate_file=null --set seed=0 \
  --set checkpoint.enabled=false
echo RL_GRPO_DONE
