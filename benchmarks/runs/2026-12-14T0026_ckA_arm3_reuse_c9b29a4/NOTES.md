# Checkpoint A — Arm 3: warm pool with in-run reuse (VOID)

Part of the Checkpoint A comparison; the write-up across all arms is `benchmarks/checkpoints/checkpoint-a.md`.

## Setup

2 `embers` nodes for sandboxes plus the control node (a 3-node Slurm job) (Postgres, two schedulers, `asi-api`, `asi-bench`); Xeon Gold 6226, 8 cores per node; rootless Podman, no network. Workload: 3,000 replayed RL trajectories (traces `rl_v2`) at latency scale 0.2, so the simulated model wait is one fifth of the recorded one while every sandbox command really runs.

Meant to reuse each sandbox for up to 20 tasks of the run. **Void:** the PACE sandbox image predated sandboxd's `Reset`, so all 3,000 resets failed with HTTP 404 and every task fell back to a fresh sandbox. This arm therefore repeats arm 2. The image is rebuilt and the arm will be rerun.

## Results

| Metric | Value |
|---|---|
| Tasks | 3000 (3000 succeeded, 0 failed) |
| Trajectories per hour | 28,178 |
| Queue wait p50 / p99 | 0.03 s / 0.05 s |
| Run time p50 / p99 | 2.28 s / 5.25 s |
| Task latency p50 / p99 | 2.34 s / 5.30 s |
| Sandbox create p50 | 0.125 s |
| Duplicates; integrity | 0; pass |

Counts: void.
