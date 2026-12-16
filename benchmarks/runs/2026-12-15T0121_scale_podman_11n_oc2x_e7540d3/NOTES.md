# Headline scale session: 50,000 trajectories on 11 Podman nodes (Slurm session 17176685)

## Setup

docs/PLAN.md's headline PACE benchmark (20,000-50,000 trajectories on about 150-250 cores), on `e7540d3`. 12 `embers` nodes with 12 cores and 32 GB each: node 0 runs Postgres, two schedulers (leader and standby) and the benchmark driver; nodes 1-11 each run a rootless Podman pool manager and a worker with 24 warm sandboxes and 24 worker slots (2 per core). That is 132 sandbox cores and 264 slots. 50,000 replayed RL trajectories from `traces_rl_v2` (2,000 episodes, each used 25 times), model latency scaled to 0.2x, all submitted at once.

Shape change, recorded honestly: the first attempt (job 17165520) asked for 8 whole 24-core nodes (168 sandbox cores). It waited about 6 hours on priority while the partition had no idle nodes, and was cancelled before it started; it produced no data. Half-node requests fit beside other jobs; this one started about 15 minutes after submission. 132 sandbox cores is below the plan's 150-250.

## Results

| Measure | Value |
|---|---|
| Tasks | 50,000: 49,986 succeeded, 14 failed |
| Wall time, submit to last result | 493 s |
| Trajectories per hour, whole run | 365,043 |
| Submit transaction (nothing can start until it commits) | 76 s |
| Results per second, steady state (10th-90th percentile of completions) | 121.8 (438,517 per hour) |
| Ceiling: 264 slots / mean task run time 2.098 s | 125.8 per second |
| Slot utilization in steady state | 97% |
| Assignment to start p50 / p99 | 32 ms / 55 ms |
| Task run time p50 / p99 | 2.13 s / 5.09 s |
| Sandbox create p50 | 0.16 s |
| Scheduler: assignments, claims, mean claim | 50,000 in 8,060 claims, 2.7 ms each |
| Scheduler loop busy | 209 s of ticks in a session of about 9 minutes |
| Retries, duplicates, stream gaps | 0, 0, 0; integrity check passed |

The 14 failures are all the known unseeded-random episode `kodcode/Taco_69682_I#3`. Queue wait p50 (281 s) and task latency p50 (284 s) measure the backlog of 50,000 tasks submitted at once, not the system.

## What it means

- **The control plane is not the bottleneck at about 120 tasks per second.** Slots were 97% busy, a task started 32 ms after it was assigned, and the scheduler handled about 6 tasks per claim. Running the session faster needs more sandbox slots, not a faster scheduler.
- **Submission was the bottleneck.** The run spent its first 76 s (15% of wall time) in one transaction that wrote about 2 GB: each task stored its whole 42 KB episode, 25 copies of each. Postgres checkpointed twice during it (536 MB and 543 MB of write-ahead log). Fixed in `f034561` by storing each distinct spec once; see [`…0026_submit_inline_3cd21e7`](../2026-12-15T0026_submit_inline_3cd21e7/) and [`…0029_submit_dedup_f034561`](../2026-12-15T0029_submit_dedup_f034561/). A re-run on `f034561` follows.
- **Throughput scales about linearly with slots.** Per slot, the steady state gives 0.46 results per second; the 16-slot Podman session at the same latency gave 25,113 per hour, or 0.44 per slot per second ([`…0027_ckA_arm5_oc1x`](../2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/)). That session ran 1 slot per core and this one 2, so the comparison is approximate.
- One run.

Harmless log noise: each sandbox node's setup printed `cp: -r not specified; omitting directory .../bin/linux_amd64/control` (a directory in the release folder that the copy skips; the binaries it needs were copied).

Files: `raw/tasks.jsonl`, `raw/session/` (database dump and connection string left out).

Counts: valid. The cancelled 8-node job 17165520 never started and has no folder.
