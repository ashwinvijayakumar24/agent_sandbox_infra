# M6: RemoteSandbox at 1× (24 sandboxes on 24 cores), before the FIFO claim queue (Slurm job 17126711)

**Result: time inside the sandbox now matches LocalSandbox, but the claim path wasted capacity and stretched the tail.** This run found a design flaw in `RunOnce` that is now fixed; the rerun with the fix is the M6 comparison.

Setup as in `2026-12-14T0007_m6_remote_sandbox_7ff4045`, but with 8 warm sandboxes per 8-core node (24 on 24 cores), matching LocalSandbox's 24 slots on one 24-core node of the same CPU model (Xeon Gold 6226).

| Concurrency | Remote fresh (exec/s; p99) | Remote reuse 20 (exec/s; p99) | Local (exec/s; p99) |
|---|---|---|---|
| 16 | 38.3; 0.57 s | 36.8; 0.55 s | 34.6; 0.51 s |
| 64 | 43.2; 2.91 s | 45.0; 2.81 s | 54.4; 1.28 s |
| 128 | 42.9; 5.62 s | 42.4; 5.84 s | 55.6; 2.34 s |
| 256 | 38.5; 12.45 s | 39.3; 12.34 s | 57.3; 4.51 s |

Time inside the sandbox matched local (p50 0.41 s, p99 0.87 s versus 0.41 s and 0.57 s), so execution is not the problem. 24 sandboxes at 0.42 s each could do about 57 executions per second; 43 means they sat idle about a quarter of the time. The cause was the claim path: each waiting `RunOnce` polled Postgres with its own backoff of up to 200 ms, so a freed sandbox waited for some poller to wake, and requests were not served in arrival order, so unlucky ones kept losing (p99 12.4 s against 4.5 s).

Fix (commit f255f4e): one dispatcher per pool claims for waiters in arrival order and is woken as soon as the API server releases a sandbox. A new test fails 3 of 3 times on the old code.

Every reference solution passed at every level (`ref_pass_rate` 1.0).

Counts: valid; superseded as the M6 comparison by the FIFO rerun.
