# M7: fairness, quotas and priority on the laptop (process backend)

**Result: all three M7 checks passed over 10 minutes.**

Setup: one laptop (Apple M-series, 10 cores), the process backend (sandboxd processes, no containers), 24 warm sandboxes and 24 worker slots, one scheduler with `--reserve-warm 4`, synthetic traces at 0.3× model latency. Four tenants:

- `fair-a` (weight 2) and `fair-b` (weight 1), each with 40,000 batch tasks so both stay saturated;
- `fair-capped` (weight 1, concurrency cap 4), also saturated;
- `fair-rl` (priority RL), submitting a burst of 8 tasks every 5 s.

Measurement window: 600 s after a 30 s warm-up. Shares are slot-seconds: the integral of how many slots each tenant held, from assignment to finish, which is what the scheduler's fair share counts.

| Check | Target | Measured | Pass |
|---|---|---|---|
| Share ratio A:B | 2:1 within 5% | 1.972 (1.4% off); 20 of 20 30-second windows within 5% | yes |
| Capped tenant's peak concurrency | ≤ 4 | 4 | yes |
| RL-priority p99 queue wait | < 5 s | 0.83 s (p50 0.33 s, max 1.10 s, 976 tasks) | yes |

For contrast, batch tasks of tenant A waited a median of 314 s, because each batch tenant had a deep backlog: the RL tier jumps that queue, as intended.

Both batch tenants still had more than 35,000 pending tasks at the end (`pending_at_end`), confirming they were saturated throughout.

Caveat: in the last few minutes a separate cold/warm check ran on the same laptop and took CPU. That slows everything equally, so the share ratio and the cap are unaffected; the RL wait may be slightly higher than on an idle machine.

Counts: valid M7 run (laptop). The same benchmark on PACE is a follow-up.
