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
cd "$RL" && echo "rl commit: $(git rev-parse HEAD 2>/dev/null || cat GIT_SHA 2>/dev/null)" | tee "$OUT/rl_commit.txt"
"$STORE/envs/grpo/bin/python" "$STORE/asi/scripts/pace/rl_base_eval.py" --rl "$RL" --out "$OUT" --gpu 0
echo RL_BASE_EVAL_DONE
