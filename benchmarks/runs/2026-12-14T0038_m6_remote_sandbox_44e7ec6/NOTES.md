# M6: RemoteSandbox with working reuse — fresh arm valid, reuse arm overcommitted (Slurm job 17127352)

**Result: the fresh arm repeats the earlier measurement (40–48 executions/s against LocalSandbox's 35–57). The reuse-20 arm reached 52–75 executions/s, but it is not a fair comparison: it found a resource leak that let the pool grow far past 24 sandboxes.**

Setup as in `2026-12-14T0020_m6_remote_sandbox_c9b29a4` (3 sandbox nodes × 8 warm sandboxes on 24 cores), on the rebuilt image with sandboxd's `Reset`. The RL test suite passed again (30 passed, 4 skipped).

| Concurrency | Fresh (exec/s; p99) | Reuse 20 (exec/s; p99; in-sandbox p50) | Local (exec/s; p99) |
|---|---|---|---|
| 16 | 40.3; 0.53 s | 52.1; 0.34 s; 0.24 s | 34.6; 0.51 s |
| 64 | 48.0; 1.65 s | 71.2; 1.47 s; 0.60 s | 54.4; 1.28 s |
| 128 | 46.2; 3.53 s | 75.5; 3.17 s; 0.86 s | 55.6; 2.34 s |
| 256 | 40.9; 9.67 s | 49.4; 9.40 s; 1.62 s | 57.3; 4.51 s |

## Why the reuse arm does not count

Reuse did happen (`asi_runonce_total`: 1,213 reused, 1,403 fresh). But time inside the sandbox rose with load (p50 0.24 s to 1.62 s), which cannot happen with 24 sandboxes on 24 cores. The pool manager on node 1 ended with 139 warm sandboxes against a target of 8, after 473 creates. Each call released its sandbox reserved for the caller's reuse key, so reservations grew to match client concurrency, and the pool manager did not count them toward its target. More than 24 executions ran at once, so the reuse arm was overcommitted.

Fixed in commit d00d4b9: key reservations count toward the target, a waiting caller evicts one idle reservation of another key, and keys are scoped by tenant (a second problem found in the same code). The reuse arm is rerun on the fix.

Counts: fresh arm valid; reuse-20 arm void as a comparison.
