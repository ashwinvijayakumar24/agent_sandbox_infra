# Firecracker warm pool, A4 repeated (Slurm session 17158877)

## Setup

Checkpoint A arm pair A4 repeated on the Firecracker backend: 2 `embers` sandbox nodes plus the control node, 8 cores each. 3,000 replayed RL trajectories at latency scale 0.2, open-loop arrivals at 8 tasks/s (below capacity), 16 worker slots per node. Cold: no warm VMs, `--on-demand --max 16` (the pool manager boots VMs only as tasks wait). Warm: 16 warm VMs per node. VMs: 1 vCPU, 512 MiB, no network, root filesystem with `sandboxd` from `fccc25c`. The warm run's directory name says `21f811e` because PACE binaries were synced between the two jobs; the only change is the fault log line in `scripts/pace/session_node.sh`, which this run does not use.

## Results

| | Queue wait p50 / p99 | Task latency p50 / p99 | Create p50 |
|---|---|---|---|
| Podman cold ([`…0026_ckA_arm1_cold`](../2026-12-14T0026_ckA_arm1_cold_c9b29a4/)) | 0.15 s / 0.55 s | 2.47 s / 5.47 s | 0.10 s |
| Podman warm ([`…0026_ckA_arm2_warm`](../2026-12-14T0026_ckA_arm2_warm_c9b29a4/)) | 0.03 s / 0.05 s | 2.32 s / 5.27 s | 0.13 s |
| **Firecracker cold** ([`…1523_fc_arm1_cold`](../2026-12-14T1523_fc_arm1_cold_fccc25c/)) | **0.68 s / 1.09 s** | **3.05 s / 6.12 s** | 0.74 s |
| **Firecracker warm** ([`…1530_fc_arm2_warm`](../2026-12-14T1530_fc_arm2_warm_21f811e/)) | **0.03 s / 0.05 s** | **2.45 s / 5.42 s** | 0.74 s |

Cold: 2,999 of 3,000 (the known `kodcode/Taco_69682_I#3` episode, which uses unseeded random numbers). Warm: 3,000 of 3,000 (the same episode happened to pass). No retries; integrity check passed in both.

## What it means

- **The warm pool matters more when creation is expensive, as PLAN 3.4 prediction 3 said.** On Firecracker the warm pool cuts queue wait p50 24-fold (0.68 s to 0.03 s) and task latency p50 by 20%, against 6% on Podman.
- **Warm Firecracker is within 6% of warm Podman** on task latency p50 (2.45 s vs 2.32 s), because the boot happens before the task arrives.
- **Claim against boot (M3 check 3.4).** In the warm run the scheduler claimed a warm VM in a median between 0.5 and 1 ms (histogram `asi_sched_claim_seconds`, 3,000 claims, mean 0.53 ms, `raw/session/node0/metrics_*.txt`), against a VM create p50 of 0.74 s: about 1,000 times faster.
- One run per arm.

Files: `raw/tasks.jsonl`, `raw/session/` (database dump left out).

Counts: valid.
