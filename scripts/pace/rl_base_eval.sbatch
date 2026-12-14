#!/bin/bash
# M5 eval-match, RL side: run scripts/pace/rl_base_eval.py (the frozen RL
# repo's own base-model eval on eval_id, without training) on one embers H100.
# 8 CPUs is the H100 partition's limit per GPU.
#SBATCH --job-name=asi_rl_base_eval
#SBATCH --qos=embers
#SBATCH --partition=gpu-h100
#SBATCH --gres=gpu:h100:1
#SBATCH --cpus-per-task=8
#SBATCH --mem=64G
#SBATCH --time=04:00:00
set -eu
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
RL=$STORE/asi_rl_frozen
OUT=$STORE/asi_runs/rl_base_eval_$SLURM_JOB_ID
mkdir -p "$OUT"
# The RL repo's job environment (scripts/slurm/job.sbatch lines 63-73 at the
# frozen commit): without the env's bin on PATH, vLLM cannot find ninja and
# its engine dies at startup (job 17126947).
export PYTHONPATH="$STORE/asi_rl_frozen:$STORE/envs/pts_extra${PYTHONPATH:+:$PYTHONPATH}"
export HF_HOME=$STORE/.hf_cache HF_HUB_OFFLINE=1 TOKENIZERS_PARALLELISM=false PYTHONUNBUFFERED=1
export VLLM_CACHE_ROOT=$STORE/.vllm_cache TRITON_CACHE_DIR=$STORE/.triton_cache
export PYTORCH_CUDA_ALLOC_CONF=${PYTORCH_CUDA_ALLOC_CONF:-expandable_segments:True}
module load cuda/12.9.1
export PATH="$STORE/envs/grpo/bin:$PATH"
cd "$RL" && echo "rl commit: $(git rev-parse HEAD 2>/dev/null || cat GIT_SHA 2>/dev/null)" | tee "$OUT/rl_commit.txt"
"$STORE/envs/grpo/bin/python" "$STORE/asi/scripts/pace/rl_base_eval.py" --rl "$RL" --out "$OUT" --gpu 0
echo RL_BASE_EVAL_DONE
