# Firecracker, fault configuration without faults (Slurm session 17159255)

## Setup

The fault run's configuration without faults, on each backend: 3 `embers` sandbox nodes plus the control node (8 cores each), 16 warm sandboxes and 16 worker slots per node, 6,000 replayed RL trajectories at latency scale 0.2, all submitted at once. Firecracker VMs: 1 vCPU, 512 MiB, no network. These are the baselines for the fault runs, done after the first Firecracker fault run came out 25% slower than Podman's and the cause had to be separated from the faults.

## Results

| | Trajectories/hour | Wall | Run time p50 | Create p50 |
|---|---|---|---|---|
| Podman ([`…1540_podman_m4_nofaults`](../2026-12-14T1540_podman_m4_nofaults_21f811e/)) | 75,882 | 285 s | 2.17 s | 0.15 s |
| Firecracker ([`…1535_fc_m4_nofaults`](../2026-12-14T1535_fc_m4_nofaults_21f811e/)) | 74,437 | 290 s | 2.24 s | 0.75 s |

Both: 5,998 of 6,000 succeeded (the 2 failures are the known unseeded-random episode `kodcode/Taco_69682_I`, two of its repeats), no retries, integrity check passed. Without faults the backends differ by 1.9%, so the gap in the first fault run did not come from Firecracker itself. It came from a bug in the Firecracker backend that only faults trigger (FINDINGS 2026-12-14, fixed in `af2fdc2`). One run per backend.

Files: `raw/tasks.jsonl`, `raw/session/` (database dump left out).

Counts: valid.
