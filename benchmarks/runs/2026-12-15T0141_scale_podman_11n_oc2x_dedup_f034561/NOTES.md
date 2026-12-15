# Scale session on f034561: task specs stored once (Slurm session 17177738)

## Setup

Same shape as [`…0121_scale_podman_11n_oc2x_e7540d3`](../2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/): 12 `embers` nodes with 12 cores and 32 GB each, 11 rootless Podman sandbox nodes with 24 warm sandboxes and 24 worker slots each (264 slots), 50,000 replayed trajectories from `traces_rl_v2` at 0.2x latency, submitted at once. Code `f034561`: each distinct task spec is stored once in `task_specs`. Different node set from the first run (Slurm picks them).

## Results

| Measure | First run (`e7540d3`) | This run (`f034561`) |
|---|---|---|
| Submit transaction, before the first task can start | 76 s | **12 s** |
| Postgres checkpoints forced by write-ahead log volume | 2 | **0** |
| Wall time | 493 s | **433 s** |
| Trajectories per hour, whole run | 365,043 | **416,095** (+14%) |
| Steady-state results per second (10th-90th percentile) | 121.8 | 120.8 |
| Slot utilization in steady state | 97% | 97% |
| Assignment to start p50 / p99 | 32 / 55 ms | 26 / 56 ms |
| Succeeded / failed | 49,986 / 14 | 49,979 / 21 |
| Retried tasks, rejected (fenced) commits | 0, 0 | **3, 1** |
| Duplicates, stream gaps; integrity check | 0, 0; passed | 0, 0; passed |

All failures in both runs are the known unseeded-random episode `kodcode/Taco_69682_I#3`; how many of its 25 copies fail varies by chance.

## The degraded node

One node, `atl1-1-02-004-21-2` (agent `ag-17177738-2`), created Podman sandboxes in 4.57 s on average against 0.18-0.20 s on the other ten, and made only 563 against about 4,950 each. Its pool manager sent heartbeats from its control loop, behind those slow backend calls, and at 01:35:02 (about 25 s into the run) it was more than 10 s late. The reaper declared the agent dead: its sandboxes were marked dead and the 3 attempts running in them were marked LOST and requeued. The agent kept heartbeating until the end (last at 01:41:49), so the process was alive throughout.

- **Exactly-once held.** All 3 tasks committed on their second attempt on other nodes. The first attempt of task 002579 tried to commit at 01:35:02.55, after it had been fenced, and was rejected.
- **The retries ran last.** A requeued task goes behind the existing queue, so all 3 ran at 01:41:30, 6.5 minutes later.
- **The fleet routed around it.** Workers claim warm sandboxes from any node, so the other ten nodes' pools covered the slow one, and slot utilization stayed at 97%.
- **Why the node was slow is not known.** It was not in the first run's node set. These are half-node requests, so another job may have shared the node; nothing recorded here shows that.
- **Fix:** `7542a59` runs the heartbeat on its own goroutine. Its test fails on the old structure (heartbeat 1.46 s stale during a 2 s backend call) and passes now.

## What it means

- **Storing each spec once removed the submit bottleneck on PACE:** 76 s to 12 s, and the whole run is 14% faster. The steady state did not change, as expected: the fix touches only submission.
- **The remaining 12 s** is mostly the driver building and hashing 2 GB of task JSON before the database sees it.
- **A slow node exposed a liveness bug**, recovered from correctly. One run.

The lookups of attempts, sandboxes and agents came from the session's database dump on PACE (`node0/db.sql.gz`, not copied here).

Files: `raw/tasks.jsonl`, `raw/session/` (database dump and connection string left out).

Counts: valid. Throughput counts; it includes the effect of one degraded node.
