# Checkpoint A — Arm 1: cold start

Part of the Checkpoint A comparison; the write-up across all arms is `benchmarks/checkpoints/checkpoint-a.md`.

## Setup

2 `embers` nodes for sandboxes plus the control node (a 3-node Slurm job) (Postgres, two schedulers, `asi-api`, `asi-bench`); Xeon Gold 6226, 8 cores per node; rootless Podman, no network. Workload: 3,000 replayed RL trajectories (traces `rl_v2`) at latency scale 0.2, so the simulated model wait is one fifth of the recorded one while every sandbox command really runs.

No warm sandboxes. `--on-demand --max 16` per node: the pool manager starts sandboxes only as tasks wait (target = ceil(waiting tasks / agents)). Open-loop arrivals at 8 tasks/s, worker capacity 16 per node.

## Results

| Metric | Value |
|---|---|
| Tasks | 3000 (2999 succeeded, 1 failed) |
| Trajectories per hour | 28,171 |
| Queue wait p50 / p99 | 0.15 s / 0.55 s |
| Run time p50 / p99 | 2.24 s / 5.22 s |
| Task latency p50 / p99 | 2.47 s / 5.47 s |
| Sandbox create p50 | 0.104 s |
| Duplicates; integrity | 0; pass |

The failed task is a replay mismatch in episode `kodcode/Taco_69682_I#3`, not an infrastructure fault. The model's own program draws random numbers at module level (`random.randint`) and then asserts on the result, so it almost always raises `AssertionError`; the recorded run was a rare pass. The 8 rechecks all failed the same way, and the recheck compares reruns with each other rather than with the recording, so it did not label the step nondeterministic.

Counts: valid.
