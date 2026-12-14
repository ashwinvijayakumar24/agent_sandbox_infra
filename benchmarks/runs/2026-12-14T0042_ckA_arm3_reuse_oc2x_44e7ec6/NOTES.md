# Checkpoint A — Arm 3: in-run reuse at 2× overcommit (Slurm job 17127351)

**Result: reuse worked and cut container creation about 10×, but raised throughput only 3%.** Compare with arm 5 at 2× without reuse (`2026-12-14T0012_ckA_arm5_oc2x_7ff4045`).

## Setup

2 `embers` sandbox nodes plus the control node (a 3-node Slurm job); Xeon Gold 6226, 8 cores per node; rootless Podman, no network. 16 warm sandboxes and worker capacity 16 per node (2× overcommit), all 3,000 tasks submitted at once, each sandbox reused for up to 20 tasks of the run. Replayed RL trajectories at latency scale 0.2. The image is the rebuilt one carrying sandboxd's `Reset` (commit b2d8bfc, recorded in `node*/image_commit.txt`).

## Did reuse actually happen?

Yes, checked this time from the workers' metrics: `asi_sandbox_resets_total{outcome="full"}` was 1,425 and 1,441 on the two nodes, with no failed resets, and the pool managers created only 97 and 98 containers. Without reuse the same workload creates about 1,000 per node.

## Results

| | Reuse 20 | No reuse (arm 5, 2×) |
|---|---|---|
| Tasks | 3,000 succeeded | 2,999 succeeded, 1 failed (the known `Taco_69682_I#3` mismatch) |
| Trajectories per hour | 48,374 | 46,916 |
| Run time p50 / p99 | 2.28 s / 5.25 s | 2.37 s / 5.27 s |
| Duplicates; integrity | 0; pass | 0; pass |

Container creation with no network takes about 0.17 s and happens in the background to refill the warm pool, so removing most of it frees little time on the critical path. Reuse matters more where creation is expensive (published ports, microVMs) or on the remote-sandbox path, where a create follows every call.

Counts: valid.
