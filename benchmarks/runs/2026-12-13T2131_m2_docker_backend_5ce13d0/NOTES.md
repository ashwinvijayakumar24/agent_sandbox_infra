# M2 control plane on the Docker backend (laptop)

One scheduler, one pool manager on the `docker` backend (12 warm containers, at most 6 created at once, 1 GiB memory and 256 pids per container) and one worker with 12 slots. 300 replay tasks from 300 synthetic episodes, with model latency set to zero, so the run measures the sandbox path alone.

Result: 300/300 succeeded, 300 attempts, 0 infra failures, 0 observation mismatches.

| Metric | Value |
|---|---|
| Container create p50 | 1.55 s |
| Task run time p50 / p99 | 0.12 s / 2.04 s |
| Throughput | about 13,000 trajectories per hour |

The pool, not the worker, is the limit here: each task uses a fresh container, and creation (1.55 s) is about 13 times slower than the task itself (0.12 s). With 6 creations at a time, the pool refills at about 4 containers per second, which matches the throughput. This is the number M3 (Firecracker snapshot restore) and M8 (warm pools on Kubernetes) are meant to improve.

**A bug this run found.** The first attempt at this run (not kept; same code otherwise) had 8 attempts fail as "sandbox vanished" although the containers were fine. Reconciliation listed the containers first (`docker ps` takes about 100 ms) and read the database rows second. A container that turned warm in between was in the rows but not in the list, so it looked lost. The fix reads rows before listing; `TestReconcileNoFalseVanish` reproduces the race and fails on the old code. A second bug: on shutdown, containers still being created were leaked (4 left behind). Shutdown now waits for in-flight creates first; 3 of 3 shutdown trials left no containers.

Counts: valid run (after both fixes).
