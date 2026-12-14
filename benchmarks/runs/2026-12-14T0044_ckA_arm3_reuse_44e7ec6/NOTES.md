# Checkpoint A — Arm 3: warm pool with in-run reuse, at 8 tasks/s (Slurm job 17127349)

**Result: the same latency as the warm pool without reuse, with about 10× fewer container creates.** This is the valid rerun of the void `2026-12-14T0026_ckA_arm3_reuse_c9b29a4`.

Setup as arm 2 (`2026-12-14T0026_ckA_arm2_warm_c9b29a4`): 2 `embers` sandbox nodes plus the control node, 16 warm sandboxes and worker capacity 16 per node, open-loop arrivals at 8 tasks/s, 3,000 replayed RL trajectories at latency scale 0.2. Each sandbox is reused for up to 20 tasks of the run. The image is the rebuilt one with sandboxd's `Reset`.

**Reuse happened:** `asi_sandbox_resets_total{outcome="full"}` was 1,466 and 1,397 on the two nodes, with no failed resets; the pool managers created 96 and 94 containers.

| | Reuse 20 | No reuse (arm 2) |
|---|---|---|
| Queue wait p50 / p99 | 0.028 s / 0.052 s | 0.03 s / 0.05 s |
| Task latency p50 / p99 | 2.30 s / 5.26 s | 2.32 s / 5.27 s |
| Trajectories per hour | 28,188 | 28,183 |
| Duplicates; integrity | 0; pass | 0; pass |

Below capacity, a warm pool already hides creation, so reuse changes nothing visible to tasks; what it saves is creation work (about 190 creates instead of about 3,000). The one failure is the known `Taco_69682_I#3` replay mismatch (unseeded `random` in the model's program).

Counts: valid.
