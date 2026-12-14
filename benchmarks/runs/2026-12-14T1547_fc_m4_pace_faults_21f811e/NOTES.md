# Firecracker fault run, second attempt (Slurm session 17159257): same budget leak

## Result

6,000 of 6,000 committed, 5,997 succeeded, 220 retried and all recovered. Throughput **53,545 per hour**. 20 VM kills landed, each logged with its pid.

## Why this run is not counted

A bug in the Firecracker backend (fixed in `af2fdc2`) let VMs killed by the sandbox fault keep counting against the per-node memory budget (job memory minus 4 GiB = 20,480 MiB, 40 VMs of 512 MiB). Reconciliation marks a vanished sandbox dead but never calls `Destroy` on it, and only `Destroy` removed a VM from the backend's table. After enough kills, a node refused every new VM with `firecracker: memory budget: 41 VMs x 512 MiB would exceed 20480 MiB` while about 32 were actually running, and its free worker slots had no warm sandboxes to claim. The pool manager logs show the refusals (`grep "memory budget" raw/session/node*/poolmgr.log`).

What the run does show is still true: every attempt lost to a fault was retried and every task committed exactly once (integrity check passed). What it does not show is Firecracker's throughput under faults, because one node's capacity was cut by the bug, not by the faults.

632 refusals across nodes in this run. Its throughput happens to match Podman's fault run, but it is not counted, because the bug cut capacity by an amount that depended on which node the kills hit. The counted runs are on `af2fdc2`.

Counts: affected by a bug (budget leak); integrity result valid, throughput not.
