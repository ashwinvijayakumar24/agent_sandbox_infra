# Firecracker snapshot restore, no model latency (Slurm session 17164900)

## Setup

docs/PLAN.md arm 6: the Firecracker backend with `--fc-snapshot` (`e7540d3`). Each pool manager boots one template VM, runs Python once in it, snapshots it, and creates every sandbox after that by restoring the snapshot. VMs: 1 vCPU, 512 MiB, no network, root filesystem with `sandboxd` from `fccc25c`. Same workloads as the boot-mode Firecracker arms and the Podman arms: 2 `embers` sandbox nodes plus the control node, 8 cores each, 3,000 replayed RL trajectories.

## Results

| Arm | Podman | Firecracker, boot | **Firecracker, snapshot** |
|---|---|---|---|
| No model latency, 8 VMs/node: trajectories/hour | 74,994 | 63,791 | **89,722** ([`…1842_fc_snap_arm4_oc1x_lat0`](../2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3/)) |
| 0.2× latency, 8 VMs/node: trajectories/hour | 25,113 | 24,468 | **24,038** ([`…1851_fc_snap_arm4_oc1x_lat02`](../2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3/)) |
| Cold, 8 tasks/s: task latency p50 / p99 | 2.47 s / 5.47 s | 3.05 s / 6.12 s | **2.57 s / 5.51 s** ([`…1858_fc_snap_arm1_cold`](../2026-12-14T1858_fc_snap_arm1_cold_e7540d3/)) |
| Cold, 8 tasks/s: queue wait p50 | 0.15 s | 0.68 s | **0.08 s** |
| Create p50 | 0.10-0.34 s | 0.73-0.77 s | **0.027-0.052 s** |

Podman and boot-mode runs: [`…1026_ckA_arm5_oc1x_lat0`](../2026-12-14T1026_ckA_arm5_oc1x_lat0_d818815/), [`…0027_ckA_arm5_oc1x`](../2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/), [`…0026_ckA_arm1_cold`](../2026-12-14T0026_ckA_arm1_cold_c9b29a4/), [`…1455_fc_arm4_oc1x_lat0`](../2026-12-14T1455_fc_arm4_oc1x_lat0_fccc25c/), [`…1500_fc_arm4_oc1x_lat02`](../2026-12-14T1500_fc_arm4_oc1x_lat02_fccc25c/), [`…1523_fc_arm1_cold`](../2026-12-14T1523_fc_arm1_cold_fccc25c/).

Every snapshot arm: 2,999 of 3,000 succeeded (the known unseeded-random episode `kodcode/Taco_69682_I#3`), no retries, integrity check passed, no warnings or errors in any pool manager log.

## What it means

- **A restored VM is created faster than a container.** Create p50 drops from about 0.75 s (boot) to 27-52 ms, below rootless Podman's 0.10-0.34 s.
- **Where creation was the bottleneck, Firecracker now wins.** With no model latency, snapshot Firecracker runs 41% more trajectories per hour than booted Firecracker and 20% more than Podman. Creation cost CPU that tasks needed; a restore costs almost none.
- **Where it was not, nothing changes.** At 0.2× latency all three are within 4% (24,038 to 25,113), because the warm pool already hid creation; the differences are within node-to-node variation for one run each.
- **The cold-start penalty of microVMs mostly disappears.** Cold task latency p50 falls from 3.05 s to 2.57 s, within 4% of Podman cold (2.47 s).
- **What snapshots cost.** One template boot and snapshot per pool manager (about 1.2 s), a 512 MiB memory file on node-local disk, and every VM starting from the same guest state (the kernel reseeds its random generator on restore; see [`…1836_m3_fc_snap_smoke`](../2026-12-14T1836_m3_fc_snap_smoke_c2a031e/)). One run per arm.

Files: `raw/tasks.jsonl`, `raw/session/` (database dump and connection string left out).

Counts: valid.
