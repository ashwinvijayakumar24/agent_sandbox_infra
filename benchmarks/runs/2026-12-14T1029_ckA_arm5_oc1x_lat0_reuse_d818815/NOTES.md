# Overcommit 1× with in-run reuse at zero model latency (Slurm session 17147998)

## Setup

2 `embers` sandbox nodes plus the control node (a 3-node Slurm job); Xeon Gold 6226, 8 cores per node; rootless Podman, no network. Workload: 3,000 replayed RL trajectories (traces `rl_v2`) submitted at once, at **latency scale 0**: the recorded model wait is skipped, so sandboxes never sit idle waiting for a model. This repeats the Checkpoint A overcommit arms (which used latency scale 0.2) to test the second half of PLAN 3.4 prediction 5.

## Results (all three zero-latency arms)

| Arm | Sandboxes per core | Reuse | Trajectories/hour | Run time p50 / p99 | Create p50 |
|---|---|---|---|---|---|
| [`oc1x_lat0`](../2026-12-14T1026_ckA_arm5_oc1x_lat0_d818815/) | 1× | off | 74,994 | 0.66 s / 1.56 s | 0.34 s |
| [`oc2x_lat0`](../2026-12-14T1026_ckA_arm5_oc2x_lat0_d818815/) | 2× | off | 75,459 | 1.37 s / 3.37 s | 0.55 s |
| [`oc1x_lat0_reuse`](../2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815/) | 1× | 20 | 98,484 | 0.47 s / 1.15 s | 0.23 s |

All three: 3,000 of 3,000 succeeded, 0 retries, 0 observation mismatches, integrity check passed.

## What it means

- **With no model wait, overcommit buys nothing.** Going from 1× to 2× raised throughput 0.6% and doubled the run time p50. The cores were already busy, so a second sandbox per core only queued behind the first. Prediction 5 held in both halves: nearly free at real latency (Checkpoint A), not free at zero.
- **Creation costs real CPU when sandboxes never idle.** Reuse (up to 20 tasks per sandbox, 2,857 full resets, none failed) raised throughput 31% at 1× and cut the run time p50 from 0.66 s to 0.47 s. With fewer containers being created next to running tasks, those tasks got more CPU. At latency scale 0.2 the same change gave only +3% (Checkpoint A arm 3), because the model wait hid the creation cost.
- **Single runs.** Each arm ran once. The 31% gap is large relative to the 0.6% between the two non-reuse arms, but there is no repeat to give a spread.

Reset counts (worker metrics): 1,453 + 1,404 = 2,857 full, 0 partial, 0 failed. The sandbox image was built at `b2d8bfc`, which includes `Reset`.

Counts: valid.
