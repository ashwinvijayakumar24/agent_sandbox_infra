# M7: fairness, quotas and priority on PACE (Slurm job 17128714)

**Result: all three M7 checks pass on a saturated 3-node cluster.**

| Check (PLAN M7) | Target | Measured |
|---|---|---|
| Shares of two tenants at weights 2:1, over 10 minutes | within 5% of 2:1 | 1.989 (0.55% off); every 30 s window within 5% |
| No tenant exceeds its concurrency quota | capped tenant ≤ 4 | peak 4 (from attempt intervals) |
| RL-priority p99 queue wait while batch saturates | under 5 s | 0.93 s over 976 tasks (p50 0.24 s, max 1.14 s) |

## Setup

4 `embers` nodes (Xeon Gold 6226, 8 cores each): node 0 runs Postgres, two schedulers (`--reserve-warm 4`), `asi-api` and `asi-fair`; nodes 1 to 3 each have 16 warm rootless-Podman sandboxes (no network) and a worker with 16 slots, so 48 slots, all busy throughout (2× overcommit). Workload: replayed RL trajectories (traces `rl_v2`) at latency scale 0.3. Tenants:

- `fair-a` (weight 2) and `fair-b` (weight 1): 50,000 batch tasks each, far more than 10 minutes can run, so both stay backlogged;
- `fair-capped`: a batch tenant with a concurrency cap of 4;
- `fair-rl`: a burst of 8 tasks at RL priority every 5 s (122 runs).

Slot-seconds come from each attempt's assigned-to-finished interval; the first 30 s are excluded as warm-up. The batch tenants' median queue wait was 424 s, which is expected: they are deliberately oversubscribed.

## Failures

22 of about 11,800 finished tasks failed, all replay mismatches in 7 specific episodes that recur across repeats; 31 attempts were lost or failed for infrastructure reasons and retried. The two mismatching episodes examined so far both come from model-written programs that call `random.randint` at module level and then assert on the result (`Taco_69682_I#3`, `Data_Structure_49543_I#5`), so their output depends on the draw. These affect the replay verdict, not fairness: slot-seconds count every attempt.

## Comparison with the laptop run

The laptop run (`2026-12-13T2303_m7_fairness_laptop_process_03190ab`, process backend, 24 slots) gave ratio 1.972 and RL p99 0.83 s. PACE, with twice the slots and real containers, gave 1.989 and 0.93 s.

Counts: valid.
