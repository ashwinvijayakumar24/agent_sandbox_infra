# Firecracker under PACE faults, run 1 (Slurm session 17160756)

## Setup

PACE fault run (docs/PLAN.md section 3.1, README A1) on the Firecracker backend, with the budget-leak fix (`af2fdc2`). 4 `embers` nodes (8 cores, 24 GB each): node 0 runs Postgres, two schedulers and the API; nodes 1-3 each run a pool manager with 16 warm VMs (1 vCPU, 512 MiB, no network, root filesystem with `sandboxd` from `fccc25c`) and a worker with 16 slots. 6,000 replayed RL trajectories at latency 0.2, all submitted at once. Faults: a random VM `kill -9`ed every 20 s (each logged with its pid), a worker every 60 s, the scheduler leader at 45 s, the API at 75 s, the last sandbox node lost at 100 s. Run twice in a row.

## Results

| Run | Trajectories/hour | Wall | Retried, all recovered | Attempts lost / infra-failed | VM kills landed |
|---|---|---|---|---|---|
| Podman ([`…2351_m4_pace_faults`](../2026-12-13T2351_m4_pace_faults_0dd3cf7/)) | 54,204 | 398 s | 227 | 193 / 34 | (containers) |
| Firecracker 1 ([`…1600_fc_m4_pace_faults`](../2026-12-14T1600_fc_m4_pace_faults_af2fdc2/)) | **54,269** | 398 s | 230 | 199 / 32 | 20 of 20 |
| Firecracker 2 ([`…1608_fc_m4_pace_faults`](../2026-12-14T1608_fc_m4_pace_faults_af2fdc2/)) | **53,800** | 401 s | 222 | 194 / 29 | 20 of 20 |

Every task committed exactly once in both runs (integrity check passed). The 2 and 3 failed tasks are all the known unseeded-random episode `kodcode/Taco_69682_I#3`.

## What it means

- **Firecracker recovers from the same faults as Podman, at the same throughput** (within 1%). Fault recovery lives in the control plane (leases, fencing, retries), not in the backend, so it carries over unchanged.
- **The memory budget still refused creates, by design.** About 235 refusals per run, every one at the 40-VM ceiling, clustered in the seconds after a worker kill on the same node: the killed worker's VMs stay claimed until their leases expire while the restarted worker claims 16 more. Podman has no such cap and would start more containers instead. Here the cap cost no measurable throughput. Before the fix these refusals never cleared (FINDINGS 2026-12-14).

Files: `raw/tasks.jsonl`, `raw/session/` (database dump and connection string left out; `node0/faults.txt` and `node*/faults.txt` list every fault).

Counts: valid.
