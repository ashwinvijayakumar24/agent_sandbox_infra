# Firecracker vs Podman, latency 0.2 (Slurm session 17158182)

## Setup

PACE Checkpoint A arm 4: Firecracker microVMs against rootless Podman on the same workload. 2 `embers` sandbox nodes plus the control node (a 3-node Slurm job), Xeon Gold 6226, 8 cores per node, `--mem=24G`. Each sandbox is a Firecracker v1.18.0 microVM (1 vCPU, 512 MiB, read-only ext4 root, no network device, vsock only) booted by the pool manager's Firecracker backend (`fccc25c`). 8 warm VMs and 8 worker slots per node: one running episode per core. 3,000 replayed RL trajectories (traces `rl_v2`) submitted at once. The Podman numbers are the matching arms already recorded.

## Results

| Arm | Trajectories/hour | Run time p50 / p99 | Create p50 |
|---|---|---|---|
| Podman, latency 0.2 ([`…0027_ckA_arm5_oc1x`](../2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/)) | 25,113 | 2.25 s / 5.22 s | 0.12 s |
| **Firecracker, latency 0.2** ([`…1500_fc_arm4_oc1x_lat02`](../2026-12-14T1500_fc_arm4_oc1x_lat02_fccc25c/)) | **24,468** | 2.34 s / 5.31 s | 0.73 s |
| Podman, latency 0 ([`…1026_ckA_arm5_oc1x_lat0`](../2026-12-14T1026_ckA_arm5_oc1x_lat0_d818815/)) | 74,994 | 0.66 s / 1.56 s | 0.34 s |
| **Firecracker, latency 0** ([`…1455_fc_arm4_oc1x_lat0`](../2026-12-14T1455_fc_arm4_oc1x_lat0_fccc25c/)) | **63,791** | 0.52 s / 1.24 s | 0.76 s |
| Podman, latency 0, reuse 20 ([`…1029_ckA_arm5_oc1x_lat0_reuse`](../2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815/)) | 98,484 | 0.47 s / 1.15 s | 0.23 s |
| **Firecracker, latency 0, reuse 20** ([`…1504_fc_arm4_oc1x_lat0_reuse`](../2026-12-14T1504_fc_arm4_oc1x_lat0_reuse_fccc25c/)) | **98,873** | 0.48 s / 1.18 s | 0.77 s |

Every Firecracker arm: 2,999 of 3,000 succeeded, 0 retries, integrity check passed. The one failure each time is `kodcode/Taco_69682_I#3`, the known model-written program that asserts on unseeded `random.randint` output (FINDINGS 2026-12-14); it fails the same way on Podman. No VM was left running at the end of any session.

## What it means

- **A VM costs about 0.6 s more to create than a container** (create p50 0.73-0.77 s against 0.12-0.34 s), and that is the whole difference.
- **With model wait, it is hidden.** At latency 0.2 Firecracker is 2.6% behind Podman, because the warm pool boots VMs in the background while episodes wait on the model.
- **With no model wait, it shows.** At latency 0 Firecracker is 15% behind: creation, which uses CPU, competes with tasks on the same cores, and the pool cannot keep up with 3,000 back-to-back tasks.
- **With reuse it disappears.** Reusing each VM for up to 20 tasks of the run (2,856 full resets, none failed) brings Firecracker to 98,873 per hour, equal to Podman with reuse. Running code inside the VM costs nothing measurable here: the run time p50 is the same or lower than in a container.
- **Isolation is stronger at that price.** The VM enforces all ten conformance protections; Podman on PACE enforces eight (no per-run process limit, no write isolation). See [`…1451_m3_fc_smoke_fccc25c`](../2026-12-14T1451_m3_fc_smoke_fccc25c/).
- One run per arm.

Files: `raw/tasks.jsonl` (per task), `raw/session/` (logs and metrics of every node; database dump left out). VMs created / destroyed: 1,532 + 1,484 / 1,524 + 1,476.

Counts: valid.
