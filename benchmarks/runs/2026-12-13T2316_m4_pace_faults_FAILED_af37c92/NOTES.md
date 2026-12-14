# M4 fault-injection session that failed (Slurm job 17124766, cancelled)

The first PACE fault-injection session (4 nodes: node 0 with Postgres, schedulers and API; 3 sandbox nodes with rootless Podman, 16 warm containers and 16 worker slots each; 6,000 real-trace tasks at 0.2× model latency) stopped making progress after about 15 minutes, at 4,541 succeeded and 1,459 pending. It was cancelled, so there is no summary.json. It is recorded because failed runs count.

Two bugs caused it, both fixed in the next commit:

1. **The fault loop repeated every fault.** Sandbox nodes looked for `fault_<node>_*` command files and renamed each to `*.done` after acting on it. The pattern also matched the `.done` files, so every fault ran again once per second (file names grew to `....done.done.done`). Workers and containers were killed continuously, which is a far harsher schedule than the planned one and not a meaningful measurement.
2. **The pool manager on node 1 panicked** (`raw/node1/poolmgr.log.gz`, line 174): `podman port` returned nothing because a fault had killed the container right after it started, and the container backend indexed the empty result. With no pool manager, node 1 created no more sandboxes.

What did work, before the stall: the leader kill at 45 s (the standby took over at once), the API kill at 75 s, and losing node 3 at 100 s (its 56 sandboxes were marked dead and 5 leases requeued by the reaper). See `raw/node0/faults.txt` and the scheduler logs.

Counts: not a valid measurement.
