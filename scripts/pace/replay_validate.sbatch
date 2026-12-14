#!/bin/bash
# M0 validation: replay every recorded RL episode on an embers CPU node, once
# in process and once through sandboxd over a unix socket, with the same
# Python the recording used. Both runs must have 0 mismatches.
# Submit from $ASI_PACE_STORAGE/asi with:
#   ASI_TRACES=... sbatch -A "$ASI_PACE_ACCOUNT" scripts/pace/replay_validate.sbatch
#SBATCH --job-name=asi_replay_validate
#SBATCH --qos=embers
#SBATCH --partition=cpu-small
#SBATCH --nodes=1
#SBATCH --ntasks=1
#SBATCH --cpus-per-task=16
#SBATCH --mem=32G
#SBATCH --time=01:00:00
#SBATCH --output=asi_replay_validate_%j.out
set -u
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
PY=$STORE/envs/grpo/bin/python
TRACES=${ASI_TRACES:?set ASI_TRACES}
RUNS=${ASI_RUNS_OUT:-$STORE/asi_runs/replay_runs}
CONC=${ASI_CONCURRENCY:-12}
# Run node-local copies of the binaries. Project storage is a network file
# system: replacing a binary there (scripts/pace/sync.sh) while a job on
# another node runs it makes that process die with SIGBUS, which killed four
# Checkpoint A sessions on 2026-12-14.
BIN=/tmp/asi-bin-$SLURM_JOB_ID-${SLURM_NODEID:-0}
mkdir -p "$BIN" && cp -p $PWD/bin/linux_amd64/* "$BIN/"
mkdir -p "$RUNS"
echo "node=$(hostname -s) cpus=$(nproc) python=$($PY -V)"

"$BIN/asi-replay" --executor local --traces "$TRACES" --python "$PY" --concurrency "$CONC" \
  --name m0_replay_rl_pace_local --runs "$RUNS"
echo "local_exit=$?"

SOCK=/tmp/asi-sbd-$SLURM_JOB_ID.sock
"$BIN/sandboxd" --listen "unix://$SOCK" --user "" --cgroup-root off --max-concurrent 64 \
  --session-dir /tmp/asi-sbd-$SLURM_JOB_ID --run-base /tmp/asi-sbd-runs-$SLURM_JOB_ID > "$RUNS/sandboxd_$SLURM_JOB_ID.log" 2>&1 &
SBD=$!
for _ in $(seq 50); do grep -q SANDBOXD_READY "$RUNS/sandboxd_$SLURM_JOB_ID.log" && break; sleep 0.2; done
"$BIN/asi-replay" --executor "sandboxd=unix://$SOCK" --traces "$TRACES" --python "$PY" --concurrency "$CONC" \
  --name m0_replay_rl_pace_sandboxd --runs "$RUNS"
echo "sandboxd_exit=$?"
kill $SBD
