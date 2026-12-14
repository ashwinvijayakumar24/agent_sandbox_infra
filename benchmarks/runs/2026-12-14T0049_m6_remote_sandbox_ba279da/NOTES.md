# M6: RemoteSandbox after bounding reuse-key reservations — still overcommitted (Slurm job 17127747)

**Result: the fresh arm repeats earlier runs (40–48 executions/s). The reuse arm (52–75/s) is still not a fair comparison: the pool still grew past its budget, for a second reason.**

Setup as in `2026-12-14T0038_m6_remote_sandbox_44e7ec6`, with commit d00d4b9's fix (reuse-key reservations count toward the warm target; idle reservations of other keys are evicted; keys scoped by tenant). The RL test suite passed again (30 passed, 4 skipped).

| Concurrency | Fresh (exec/s; p99) | Reuse 20 (exec/s; p99; in-sandbox p50) |
|---|---|---|
| 16 | 40.5; 0.55 s | 52.6; 0.34 s; 0.24 s |
| 64 | 48.2; 1.65 s | 71.8; 1.53 s; 0.61 s |
| 128 | 46.5; 3.38 s | 74.6; 3.24 s; 0.27 s |
| 256 | 40.5; 9.63 s | 69.2; 6.44 s; 1.22 s |

The fix did what it was meant to (183 evictions, 1,304 reused calls), but the sandbox nodes still ended with 30, 60 and 42 warm sandboxes against a target of 8 each. The second cause: the warm target counts only *idle* sandboxes. Sandboxes held by `RunOnce` callers are invisible to it, so with up to 256 clients the pool kept creating replacements while sandboxes were busy. Worker-driven runs never hit this, because the scheduler caps them at worker capacity; the remote path has nothing in front of it.

Fix: `asi-poolmgr --max-total`, a hard cap on all live sandboxes of a node, which M6 sessions set to 8 (commit after ba279da). Rerun as job 17127967.

Counts: fresh arm valid; reuse arm void as a comparison.
