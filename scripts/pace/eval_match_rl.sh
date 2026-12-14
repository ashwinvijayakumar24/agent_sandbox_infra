#!/bin/bash
# M5 eval-match, RL repo side: the frozen RL checkout's own held-out eval of
# the base model, through its unchanged job script. One training step is
# requested (zero would leave the LR schedule empty); evaluation then loads
# the base weights from disk, so the trained step does not affect "base".
# Run on the PACE login node.
set -euo pipefail
STORE=$HOME/ps-simpliearn-0
RL=$STORE/asi_rl_frozen
OUT=$STORE/asi_runs/rl_base_eval
mkdir -p "$RL/logs"
cd "$RL"
REPO=$RL PTS_RESUBMIT=0 sbatch --parsable --qos=embers --partition=gpu-h100 --gres=gpu:h100:2 --cpus-per-task=16 \
  --mem=160G --time=04:00:00 --job-name=asi_rl_base_eval scripts/slurm/job.sbatch pts.train.grpo_async \
  --config configs/code_multi.yaml --out "$OUT" --set grpo.max_steps=1 --set 'eval.at_steps=[]' \
  --set data.pass_rate_file=null --set seed=0
