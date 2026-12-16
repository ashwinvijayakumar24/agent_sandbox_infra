# Final checkpoint: phase 3 "done when" checks

> **A dated record.** README claim codes (A1 to C4) now live in [docs/RESULTS.md](../../docs/RESULTS.md), and later corrections are in the last entry of [FINDINGS.md](../FINDINGS.md). The study guide mentioned here is a private file.

This file lists every "**Done when:**" check of phase 3 in [`docs/PLAN.md`](../../docs/PLAN.md) (milestones M8 and M9), whether it passed, and the evidence. Phases 1 and 2 are in [`checkpoint-a.md`](checkpoint-a.md) and [`checkpoint-b.md`](checkpoint-b.md). It was written on 2026-12-16 (UTC); the tag `v1.0` points at the commit that adds it.

**Summary:** of 8 checks, 7 passed and 1 passed partly (gVisor conformance, 8.3).

## M8. The Kubernetes backend

| # | Check | Status | Evidence |
|---|---|---|---|
| 8.1 | envtest tests cover create, replace-dead-pod, orphan cleanup and resize | Passed | `internal/k8s/poolctl/controller_test.go`: `TestCreatesHardenedWarmPods`, `TestReplacesDeadPod`, `TestCleansUpOrphans`, `TestResize` |
| 8.2 | Deleting 20% of sandbox pods mid-run on kind leaves every task terminal, 0 duplicates | Passed | [`2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5`](../runs/2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5/) |
| 8.3 | The conformance suite passes under gVisor, including blocked egress and token reads | Partly | [kind](../runs/2026-12-13T2240_m8_conformance_k8s_55e0e8c/), [EC2](../runs/2026-12-16T0155_m9_conformance_ec2_e0807a0/) |
| 8.4 | The same replay gives the same results on Docker and Kubernetes | Passed | [gVisor](../runs/2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5/), [Docker](../runs/2026-12-13T2239_m8_replay_docker_ab164d5/) |

**8.3.** Egress blocking, the missing service-account token and every other isolation check pass. The exception is the fork bomb: under gVisor it is contained, but it takes its own sandbox down, so `pod_pids_limit` and the checks that run after it in the same sandbox fail. The control plane treats that as a lost sandbox and retries the task.

## M9. AWS benchmark and the final write-up

| # | Check | Status | Evidence |
|---|---|---|---|
| 9.1 | Arms 7 to 10 run, with results, git SHA, hardware and the day's prices | Passed, except that the spot price is recorded only in FINDINGS, not in the run folders | The `2026-12-16T…_m9_…` and `…_m9t_…` folders; [`FINDINGS.md`](../FINDINGS.md), entries of 2026-12-16 |
| 9.2 | The bottleneck analysis says which hypotheses held | Passed | [`docs/BOTTLENECKS.md`](../../docs/BOTTLENECKS.md) |
| 9.3 | AWS spend under $20, every instance terminated | Passed | Estimated $4.46; `scripts/aws/down.sh` and separate queries found no instances or volumes left |
| 9.4 | This file, the `v1.0` tag and the study guide's phase 3 section | Passed | The study guide is private and not in the repository |

**9.1.** Changes from the plan:

- k3s on EC2 instead of EKS (D8). Worker type c6a.4xlarge, the plan's fallback; control node one size larger than planned.
- Two rounds at stock Kubernetes limits and up to two at raised limits, instead of three identical rounds (D9). Jobs at 192 with raised limits, reuse, the rate-limit arm and each node-loss run are single runs.
- The four Jobs runs at stock limits reached their 12 minute limit with about a fifth of their tasks unfinished. They are used for their rate only.
- In the Jobs node-loss run the dead node object was deleted by hand so its Jobs could complete.

**9.3.** The cost comes from launch times and the day's spot price, not from the bill.

## Not done

- **Stretch goals:** hard preemption, a SWE-bench Lite workload and a 50,000-task run with faults. Snapshot restore was done earlier (RESULTS A9).
- **B2:** the optional commit to the RL repo has not been made. Nothing depends on it.
