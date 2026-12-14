# M7 without the warm reserve (Slurm job 17129875)

**Result: shares and quota pass; RL p99 queue wait 1.15 s (target under 5 s), but one RL burst waited 106 s, and the cause was a bug in run cancellation, not in priority.**

Same setup as [`…0138_m7_fairness_pace_08781d3`](../2026-12-14T0138_m7_fairness_pace_08781d3/) (3 sandbox nodes × 16 sandboxes / 16 slots, rootless Podman, replay traces `rl_v2` at latency scale 0.3, four tenants), except the schedulers ran without `--reserve-warm`.

| Check | Target | With reserve (0138) | Without reserve (this run) |
|---|---|---|---|
| A:B share | 2:1 within 5% | 1.989 | 1.989 |
| Capped tenant peak | ≤ 4 | 4 | 4 |
| RL p50 / p99 queue wait | p99 < 5 s | 0.24 / 0.93 s | 0.27 / 1.15 s |
| RL max queue wait | — | 1.14 s | **105.97 s** |

## The 106 s outlier

All 8 tasks of the last RL burst (`rl121`, submitted at 06:59:28 UTC, just before the window ended) were first assigned at 07:01:14. Nothing at all, for any tenant, was assigned between 06:59:28 and 07:01:09. That is when `asi-fair` cancelled the three batch runs (138,885 pending tasks).

`CancelRun` was one transaction per run. It row-locked every task of the run and the run's cursor row, then inserted one result per task with two round trips each. A worker finishing a running task of that run must update the same task row and the cursor row, so every worker's commit waited for the cancellation. No slot freed for about 100 s, and the RL burst had nowhere to go. The run with the reserve avoided it only by timing: its last RL burst was assigned before the cancellation began.

So the outlier is real (an operator cancelling a large eval would stall the whole cluster, RL included), but it is not evidence about priority without the reserve. Fixed in `cb9f2db` (cancellation in chunks of 1,000 that skip held rows; 20,000 tasks in 0.4 s instead of 17 s, with tests that fail on the old code). Rerun on the fixed build: see FINDINGS.

## What this run does show

Until the cancellation, strict priority alone kept RL waits low: p99 1.15 s against 0.93 s with the reserve. The reserve's contribution at this load is small.

Counts: valid for shares and quota; the RL wait figures include the cancellation stall and are superseded by the rerun.
