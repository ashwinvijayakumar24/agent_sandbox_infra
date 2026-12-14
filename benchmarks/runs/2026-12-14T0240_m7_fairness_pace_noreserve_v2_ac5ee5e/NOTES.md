# M7 fairness on PACE, fixed build, without the warm reserve (Slurm job 17131063)

**Result: all three M7 checks pass, and the quota is now checked from metrics.**

Built from `ac5ee5e`, which includes chunked run cancellation (`cb9f2db`) and the per-tenant metrics (`849922f`). Setup as in [`…0138_m7_fairness_pace_08781d3`](../2026-12-14T0138_m7_fairness_pace_08781d3/): 3 sandbox nodes × 16 rootless-Podman sandboxes / 16 slots (48 slots), replay traces `rl_v2` at latency scale 0.3, tenants `fair-a` (weight 2), `fair-b` (weight 1), `fair-capped` (cap 4) and `fair-rl` (8 RL-priority tasks every 5 s), 600 s measured after 30 s warm-up.

| Check | Target | Measured |
|---|---|---|
| A:B share | 2:1 within 5% | 1.993 (0.37% off); every 30 s window within 5% |
| Capped tenant, from attempt intervals | ≤ 4 | 4 |
| Capped tenant, from `asi_tenant_active` (scraped from both schedulers once a second) | ≤ 4 | 4 |
| RL p50 / p99 / max queue wait | p99 < 5 s | 0.25 / 0.89 / 1.25 s (976 tasks) |

Batch-A median queue wait was 427 s and over 42,000 tasks per batch tenant were still pending at the end, so both weighted tenants stayed backlogged. Metric peaks for the other tenants (fair-a 31, fair-b 16, fair-rl 8) are each tenant's own maximum and occur at different times, so they do not sum to the 48 slots. fair-rl above 8 means two bursts overlapped.

The scrape samples once a second, so a spike shorter than a second could be missed; the attempt-interval peak is exact, and the two agree.

Counts: valid.
