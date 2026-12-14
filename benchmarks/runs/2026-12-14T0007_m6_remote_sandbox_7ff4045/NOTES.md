# M6: the RL repo's M5 sandbox benchmark through RemoteSandbox, 4× overcommitted (Slurm job 17126545)

**Result: correct but overcommitted, so not the fair comparison.** Every reference solution passed at every concurrency level through `RemoteSandbox`, but throughput was lower than `LocalSandbox` because this run let 96 sandboxes run at once on 24 cores. A rerun at 1× (24 sandboxes on 24 cores) is the comparison that counts.

## Setup

- 4 `embers` nodes (Xeon Gold 6226, 8 cores each). Node 0 ran Postgres, the schedulers, `asi-api` and the benchmark client; nodes 1 to 3 each kept **32** warm rootless-Podman sandboxes (no network). So 24 sandbox cores served up to 96 concurrent executions: 4× overcommit.
- The benchmark is the RL repo's own `pts.bench.m5_sandbox` (frozen checkout, commit 969c73c), unchanged: `asi_sandbox.bench_m5` swaps its `LocalSandbox` for `RemoteSandbox`. Each execution is one `grade()` call (about 5.6 tests) through the nonce-verified harness.
- Arms: a fresh sandbox per execution (`reuse0`), reuse up to 20 times per sandbox (`reuse20`), and reuse with 5% hanging programs, stopping at the first failure (`reuse20_tf0.05_stopfail`).
- Comparison: the RL repo's `LocalSandbox` numbers (`results/m5_sandbox/throughput_tf0.0`), measured on one 24-core node of the same CPU model with 24 slots.

## Results (executions per second; latency p99)

| Concurrency | Remote, fresh | Remote, reuse 20 | Local, 24 slots |
|---|---|---|---|
| 16 | 31.0; 0.95 s | 36.3; 0.63 s | 34.6; 0.51 s |
| 64 | 47.9; 1.97 s | 43.8; 2.38 s | 54.4; 1.28 s |
| 128 | 43.5; 5.68 s | 40.8; 6.13 s | 55.6; 2.34 s |
| 256 | 37.9; 12.84 s | 38.5; 12.62 s | 57.3; 4.51 s |

`ref_pass_rate` was 1.0 in every row: no healthy program failed under load (the RL benchmark's check for sandbox-induced reward noise).

## Why remote was slower

Time inside the sandbox explains it. Locally, at most 24 executions run at once, and the in-sandbox time stays at p50 0.4 s and p99 0.6 s at every level. Remotely, up to 96 ran at once on 24 cores, and the in-sandbox p99 grew to 2.0 to 2.3 s from concurrency 64 up. Waiting before execution was the same on both sides (at 256 clients, latency minus execution time is 3.7 s at p50 in both), so the API's claim path is not the bottleneck. Reuse did not help either, which confirms sandbox creation was not the limit. The limit was CPU oversubscription, the same effect arm 5 of Checkpoint A measures.

## The test suite in this session

`raw/pytest_remote.txt` shows 29 failures, but none is a sandbox failure: the grpo env has no `pytest-asyncio`, so pytest could not run async tests at all. It reran in job 17126703 with the plugin installed in a separate overlay directory.

Counts: valid as a 4× overcommit data point; not the M6 comparison.
