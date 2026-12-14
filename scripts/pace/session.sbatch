#!/bin/bash
# M2.5: a multi-node control-plane session on PACE embers CPU nodes.
#
#   node 0      Postgres (conda env, node-local disk, password auth),
#               two schedulers (leader + standby), the benchmark driver
#   nodes 1..   rootless Podman pool manager + worker
#
# Nodes coordinate through files in a job directory on project storage:
# node 0 writes the DSN, sandbox nodes write a ready marker, node 0 writes
# "done" when the benchmark has finished.
#
#   ASI_TRACES=... sbatch -A "$ASI_PACE_ACCOUNT" -N 3 scripts/pace/session.sbatch
#
# Tunables (environment): ASI_TRACES, ASI_TASKS (default 4000),
# ASI_TARGET (warm sandboxes per node, 32), ASI_CAPACITY (worker slots per
# node, 32), ASI_LATENCY_SCALE (0), ASI_NAME (m25_podman_session).
# ASI_BACKEND (podman | firecracker; firecracker needs $STORE/asi_fc from
# scripts/pace/fc_rootfs.sh), ASI_FC_MEM_MB (512 per VM), ASI_FC_VCPUS (1),
# ASI_FC_SNAPSHOT (1 = create VMs by restoring a template snapshot).
#SBATCH --job-name=asi_session
#SBATCH --qos=embers
#SBATCH --partition=cpu-small
#SBATCH --nodes=3
#SBATCH --ntasks-per-node=1
#SBATCH --cpus-per-task=24
#SBATCH --mem=64G
#SBATCH --time=01:30:00
set -u
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
export ASI_STORE=$STORE
export ASI_JOBDIR=$STORE/asi_runs/session_$SLURM_JOB_ID
mkdir -p "$ASI_JOBDIR" && chmod 700 "$ASI_JOBDIR"
echo "session $SLURM_JOB_ID nodes=$SLURM_JOB_NODELIST jobdir=$ASI_JOBDIR"
srun --ntasks="$SLURM_JOB_NUM_NODES" --ntasks-per-node=1 --kill-on-bad-exit=0 \
  bash "$STORE/asi/scripts/pace/session_node.sh"
echo "session done"
