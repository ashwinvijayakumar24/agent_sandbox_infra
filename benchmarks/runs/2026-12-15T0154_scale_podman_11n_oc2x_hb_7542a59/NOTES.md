# Scale session on 7542a59: heartbeat off the control loop (Slurm session 17178119)

## Setup

Same shape as the two earlier scale sessions: 11 rootless Podman sandbox nodes of 12 cores (264 slots) plus a control node, 50,000 replayed trajectories from `traces_rl_v2` at 0.2x latency, submitted at once. Code `7542a59`: task specs stored once (`f034561`) and the pool manager's heartbeat on its own goroutine.

## Results

| Measure | [`e7540d3`](../2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/) | [`f034561`](../2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561/) | **This run, `7542a59`** |
|---|---|---|---|
| Submit, before the first task can start | 76 s | 12 s | **12 s** |
| Trajectories per hour, whole run | 365,043 | 416,095 | **414,643** |
| Steady-state results per second | 121.8 | 120.8 | **120.3** |
| Slot utilization, steady state | 97% | 97% | **97%** |
| Assignment to start p50 / p99 | 32 / 55 ms | 26 / 56 ms | **28 / 55 ms** |
| Agents declared dead while alive | 0 | 1 | **0** |
| Retried tasks, rejected commits | 0, 0 | 3, 1 | **0, 0** |
| Succeeded / failed | 49,986 / 14 | 49,979 / 21 | **49,984 / 16** |

Integrity check passed with no duplicates or stream gaps; all 16 failures are the known unseeded-random episode `kodcode/Taco_69682_I#3`.

## The same slow node, now handled

Slurm placed this run on the same degraded machine, `atl1-1-02-004-21-2` (agent `ag-17178119-4`). It again created sandboxes slowly: 4.25 s on average and only 616 creates, against 0.19-0.37 s and 4,438-5,132 on the other ten nodes. In the previous run the same machine's pool manager was declared dead about 25 s in. This time its heartbeat, now on its own goroutine, stayed current: no agent was declared dead, no attempt was lost, and every attempt committed on the first try.

## What it means

- **The heartbeat fix works under the condition that triggered the bug**, on the same machine. A node that is slow at making sandboxes keeps its existing sandboxes and their running tasks.
- **The submit fix holds:** 12 s again, and no forced Postgres checkpoints.
- **Whole-run throughput is the same as the previous run** (414,643 vs 416,095 per hour, 0.3% apart): the three retries there cost little, so the heartbeat fix is about correctness, not speed.
- **The degraded machine is persistent.** Why it is slow is still not known; the system does not need to know, because the other ten nodes' warm pools covered for it in all three runs it could affect. One run.

The agent-to-host mapping came from the session's database dump on PACE (`node0/db.sql.gz`, not copied here).

Files: `raw/tasks.jsonl`, `raw/session/` (database dump and connection string left out).

Counts: valid.
