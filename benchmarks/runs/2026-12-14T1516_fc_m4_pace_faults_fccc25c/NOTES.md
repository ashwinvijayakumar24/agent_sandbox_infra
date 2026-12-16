# Firecracker fault run, first attempt (Slurm session 17158779): hit a budget leak

## Result

6,000 of 6,000 tasks committed, 5,999 succeeded (the known unseeded-random episode failed), 232 retried and all recovered. Throughput **40,540 per hour**, against 54,204 for Podman's fault run ([`…2351_m4_pace_faults`](../2026-12-13T2351_m4_pace_faults_0dd3cf7/)) and 74,437 for Firecracker without faults ([`…1535_fc_m4_nofaults`](../2026-12-14T1535_fc_m4_nofaults_21f811e/)).

Same faults as the Podman run (docs/PLAN.md section 3.1): a sandbox killed every 20 s, a worker every 60 s, the scheduler leader at 45 s, the API at 75 s, and the last sandbox node lost at 100 s. 4 `embers` nodes, 16 VMs and 16 slots per sandbox node, 6,000 tasks at latency 0.2.

## Why this run is not counted

A bug in the Firecracker backend (fixed in `af2fdc2`) let VMs killed by the sandbox fault keep counting against the per-node memory budget (job memory minus 4 GiB = 20,480 MiB, 40 VMs of 512 MiB). Reconciliation marks a vanished sandbox dead but never calls `Destroy` on it, and only `Destroy` removed a VM from the backend's table. After enough kills, a node refused every new VM with `firecracker: memory budget: 41 VMs x 512 MiB would exceed 20480 MiB` while about 32 were actually running, and its free worker slots had no warm sandboxes to claim. The pool manager logs show the refusals (`grep "memory budget" raw/session/node*/poolmgr.log`).

What the run does show is still true: every attempt lost to a fault was retried and every task committed exactly once (integrity check passed). What it does not show is Firecracker's throughput under faults, because one node's capacity was cut by the bug, not by the faults.

725 refusals across nodes; node 1 alone logged 696 and finished only 227 attempts, against 1,585 on node 2. The fault log of this run also cannot show which VM each kill hit (it printed no pid; fixed in `21f811e`).

Counts: affected by a bug (budget leak); integrity result valid, throughput not.
