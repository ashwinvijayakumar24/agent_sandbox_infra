#!/bin/bash
# M6 GRPO check: a short run of the RL repo's own trainer (configs/code_multi.yaml,
# 20 steps) with its sandbox either local (unchanged) or this system's remote
# sandbox, plugged in from outside by scripts/pace/rl_grpo_remote.py.
#   local:  sbatch --export=ALL,ASI_GRPO_SANDBOX=local rl_grpo_remote.sbatch
#   remote: start a session with ASI_MODE=serve first, then
#           sbatch --export=ALL,ASI_GRPO_SANDBOX=remote,ASI_SERVE_JOB=<session job> rl_grpo_remote.sbatch
# 2 H100s (trainer + one vLLM server) and 16 CPUs, as the RL repo's jobs use.
#SBATCH --job-name=asi_rl_grpo
#SBATCH --qos=embers
#SBATCH --partition=gpu-h100
#SBATCH --gres=gpu:h100:2
#SBATCH --cpus-per-task=16
#SBATCH --mem=160G
#SBATCH --time=03:00:00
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
  SJ=$STORE/asi_runs/session_${ASI_SERVE_JOB:?session job id}
  for _ in $(seq 900); do [ -s "$SJ/api_url" ] && break; sleep 2; done
  export ASI_API_URL=$(cat "$SJ/api_url")
  trap 'touch "$SJ/stop"' EXIT   # let the serving session finish and record its metrics
fi
python "$STORE/asi/scripts/pace/rl_grpo_remote.py" --rl "$RL" -- \
  --config configs/code_multi.yaml --out "$OUT" \
  --set grpo.max_steps=20 --set 'eval.at_steps=[]' --set eval.limit=40 --set data.pass_rate_file=null --set seed=0
echo RL_GRPO_DONE
