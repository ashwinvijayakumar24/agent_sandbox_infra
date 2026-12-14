# M6: RemoteSandbox at 1× with the FIFO claim queue (Slurm job 17126869)

**Result: the FIFO queue cut the p99 tail (12.4 s to 10.3 s at 256 clients; 5.6 s to 3.7 s at 128) but did not raise throughput, which stays at 38 to 45 executions per second against LocalSandbox's 54 to 57.** So the remaining gap is not the order of claims. The reuse-20 arm here is void for the same reason as Checkpoint A arm 3: the PACE image's sandboxd had no `Reset`, so every request got a fresh sandbox (`asi_runonce_total` shows only `outcome="fresh"`).

Setup as in `2026-12-14T0013_m6_remote_sandbox_55ca3ce`: 3 sandbox nodes × 8 warm sandboxes (24 on 24 cores) against LocalSandbox's 24 slots on one 24-core node of the same CPU model.

| Concurrency | Fresh, FIFO (exec/s; p50; p99) | Fresh, before FIFO | Local |
|---|---|---|---|
| 16 | 37.1; 0.34 s; 0.59 s | 38.3; 0.38 s; 0.57 s | 34.6; 0.38 s; 0.51 s |
| 64 | 41.6; 1.21 s; 2.22 s | 43.2; 0.59 s; 2.91 s | 54.4; 0.94 s; 1.28 s |
| 128 | 43.0; 2.63 s; 3.66 s | 42.9; 1.57 s; 5.62 s | 55.6; 1.95 s; 2.34 s |
| 256 | 38.5; 5.57 s; 10.26 s | 38.5; 3.92 s; 12.45 s | 57.3; 4.13 s; 4.51 s |

FIFO trades median for tail, as expected: no request jumps the queue any more, so p50 rises and p99 falls.

## Where the remaining gap is

The API's own metrics for the session: 2,616 `RunOnce` calls with a mean claim wait of 2.07 s and a mean total time of 2.66 s, so a call holds a sandbox for about 0.59 s on average, against about 0.42 s of execution inside it. The extra 0.17 s per call (network round trips, Postgres claim and release, the `Exec` relay through the pool manager's forwarder) is time a sandbox is held but not executing. 24 sandboxes ÷ 0.59 s ≈ 41 executions per second, which is the measured ceiling. In addition, each fresh sandbox is destroyed and replaced after one use (850 to 930 container creates per node), and those creates run on the same 8 cores. Working reuse, which skips destroy-and-create, is the next thing to measure.

Every reference solution passed at every level (`ref_pass_rate` 1.0).

Counts: fresh arm valid; reuse-20 arm void.
