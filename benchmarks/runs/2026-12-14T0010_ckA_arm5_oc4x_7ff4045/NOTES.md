# Checkpoint A — Arm 5: overcommit 4× (32 sandboxes per 8-core node)

Part of the Checkpoint A comparison; the write-up across all arms is `benchmarks/checkpoints/checkpoint-a.md`.

## Setup

2 `embers` nodes for sandboxes plus the control node (a 3-node Slurm job) (Postgres, two schedulers, `asi-api`, `asi-bench`); Xeon Gold 6226, 8 cores per node; rootless Podman, no network. Workload: 3,000 replayed RL trajectories (traces `rl_v2`) at latency scale 0.2, so the simulated model wait is one fifth of the recorded one while every sandbox command really runs.

Closed loop: all 3,000 tasks submitted at once; 32 warm sandboxes and worker capacity 32 per node.

## Results

| Metric | Value |
|---|---|
| Tasks | 3000 (2999 succeeded, 1 failed) |
| Trajectories per hour | 68,648 |
| Queue wait p50 / p99 | 75.91 s / 145.59 s |
| Run time p50 / p99 | 3.24 s / 7.03 s |
| Task latency p50 / p99 | 78.80 s / 149.19 s |
| Sandbox create p50 | 0.453 s |
| Duplicates; integrity | 0; pass |

The failed task is a replay mismatch in episode `kodcode/Taco_69682_I#3`, not an infrastructure fault. The model's own program draws random numbers at module level (`random.randint`) and then asserts on the result, so it almost always raises `AssertionError`; the recorded run was a rare pass. The 8 rechecks all failed the same way, and the recheck compares reruns with each other rather than with the recording, so it did not label the step nondeterministic.

Counts: valid.
