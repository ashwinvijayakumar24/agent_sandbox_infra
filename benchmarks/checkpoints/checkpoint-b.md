# Checkpoint B: phase 2 "done when" checks

> **A dated record.** README claim codes (A1 to C4) now live in [docs/RESULTS.md](../../docs/RESULTS.md), and later corrections are in the last entry of [FINDINGS.md](../FINDINGS.md). The study guide mentioned here is a private file.

This file lists every "**Done when:**" check of phase 2 in [`docs/PLAN.md`](../../docs/PLAN.md) (milestones M5, M6 and M7), whether it passed, and the run folder, test, commit or document that proves it. It was written on 2026-12-14 against commit `c4179df`.

## Summary

**Update (after review and reruns):** **all 11 checks passed**. The GRPO run through the remote sandbox (6.3) passed on its second attempt, and the `checkpoint-b` tag (7.5a) points at the commit that contains this sentence. The quota is now checked from metrics, the fairness runs were repeated on a build that fixes a cancellation stall they found, README v2 is complete, and the study guide has its fairness section.

**As first written:** of the 11 checks, 6 passed, 3 partly passed, 1 was blocked and 1 was pending. The text below keeps that review; update notes at the top of each milestone say what changed.

Status words used below:

- **Passed**: the evidence linked in the row shows the check as written.
- **Partly**: some of the check is shown; the text under the table says what is missing.
- **Blocked (B2)**: waits for blocker B2 in [the build log](../../docs/BUILD_LOG.md#the-three-blockers), a yes or no on the one RL-repo commit.
- **Pending**: the work is in flight or waits only on a final step.

---

## M5. Eval mode end to end

| # | Check | Status | Evidence |
|---|---|---|---|
| 5.1 | The RL repo's held-out code eval, run through `asi` on PACE with the same model and sampling, gives a pass@1 inside the bootstrap CI of the RL repo's own `evaluate_checkpoint` | Passed | [`2026-12-14T0110_m5_eval_match_ba730ba`](../runs/2026-12-14T0110_m5_eval_match_ba730ba/); FINDINGS entry "eval-match passes (M5)" |

**5.1.** Both sides evaluated the RL repo's `eval_id` split (200 problems) with Llama 3.2 3B Instruct from the same local weights, one H100 and 8 CPUs each, 8 sampled episodes at temperature 1.0 plus one greedy episode per problem. The RL side (Slurm job 17128305) ran `scripts/pace/rl_base_eval.py`, which imports the frozen RL checkout and calls its own `code_task.evaluate_checkpoint`, exactly as the trainer's base evaluation does. The asi side (Slurm job 17127344, `scripts/pace/eval_match.sbatch`) ran `asi-eval run` with [`benchmarks/specs/m5_code_eval_id_llama3b.json`](../specs/m5_code_eval_id_llama3b.json), then `asi-eval report`. The folder's `summary.json` is the output of `asi-eval compare`.

| | RL repo | asi-eval | asi − RL, paired (95% CI) |
|---|---|---|---|
| pass@1, sampled | 0.468 [0.429, 0.504] | 0.486 [0.447, 0.524] | +0.018 [−0.006, +0.040] |
| pass@1, greedy | 0.435 [0.365, 0.505] | 0.420 [0.355, 0.495] | −0.015 [−0.055, +0.025] |

The plan's test is that asi's pass@1 falls inside the RL repo's confidence interval (CI, the range the bootstrap says the true value likely lies in). It does: `asi_pass1_inside_rl_ci` is `true`. The stronger paired test (the difference between the two systems, computed problem by problem over the same 200 problems) also has a CI that contains 0 (`diff_ci_contains_zero: true`), for sampled pass@1, greedy pass@1 and the valid-protocol rate. The notes end "Counts: valid."

Three details matter for reading this. First, the two vLLM servers do not share sampling randomness, so individual episodes differ; the claim is statistical agreement, not episode-by-episode identity. Second, the RL checkout was moved from the frozen commit `969c73c` to `a86c569`, the RL repo's own fix for a keep-alive race that killed the first two attempts; the notes record that the grader, episode, data, sandbox and config files are byte-identical between the two. Third, the asi side ran a build of `44e7ec6` (`config.json`), while the folder name carries `ba730ba`, the commit at which it was recorded.

A small inconsistency to fix later: the header of `scripts/pace/eval_match.sbatch` says sandbox concurrency is 48, while the run's `config.json` and notes say 24 on both sides.

---

## M6. RL mode

| # | Check | Status | Evidence |
|---|---|---|---|
| 6.1 | The RL repo's `tests/test_sandbox.py` passes against `RemoteSandbox`, skipping tests specific to `LocalSandbox` | Passed | [`2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce`](../runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/) (30 passed, 4 skipped); wrapper [`clients/python/tests/test_rl_sandbox_suite.py`](../../clients/python/tests/test_rl_sandbox_suite.py) |
| 6.2 | The RL repo's `m5_sandbox` benchmark runs against `RemoteSandbox` on PACE, with its numbers next to `LocalSandbox`'s | Passed | [`2026-12-14T0055_m6_remote_sandbox_aedc032`](../runs/2026-12-14T0055_m6_remote_sandbox_aedc032/) (the fair comparison) |
| 6.3 | A short multi-turn GRPO run (about 20 steps, Llama 3.2, `embers` GPU) with every tool call through `RemoteSandbox` | Passed | [`…0947_m6_grpo_remote_20steps_c1a90b2`](../runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/): 20/20 steps, 13,603 sandbox calls, 0 errors; first attempt [`…0501_m6_grpo_step10_hang_1364757`](../runs/2026-12-14T0501_m6_grpo_step10_hang_1364757/) hung in the trainer's step-10 checkpoint |

**6.1.** The RL repo's own suite runs unchanged: the wrapper loads `tests/test_sandbox.py` from the frozen RL checkout (commit `969c73c`) and overrides only its sandbox fixture with `RemoteSandbox`. The command is the `ASI_MODE=m6` branch of [`scripts/pace/session_node.sh`](../../scripts/pace/session_node.sh), started with `ASI_MODE=m6 ASI_M6_PYTEST_ONLY=1 sbatch -N 2 scripts/pace/session.sbatch`; in Slurm job 17126703 it gave **30 passed, 4 skipped** against rootless-Podman sandboxes with no network. The same result repeated in four later sessions (`…0013_…55ca3ce`, `…0020_…c9b29a4`, `…0038_…44e7ec6`, `…0049_…ba279da`; each `raw/pytest_remote.txt` ends "30 passed, 4 skipped").

The four skips need explaining, because the check allows only skips "specific to `LocalSandbox`":

- Two are local-only by nature: one sets the caller's own environment, and one reads the host's repo checkout.
- Two are the suite's own capability skips: `process_limit` and `fs_write_isolation`. The suite's `needs(...)` skips a test when the sandbox does not claim that protection, exactly as it does for `LocalSandbox` on Linux. On PACE, rootless Podman maps one user ID and has no writable cgroups, so `sandboxd` does not claim them (the `capabilities` line in each `m5_sandbox.json` lists what it does claim).

This counts as passing, in the same sense as M1's "enforced or explicitly reported missing": nothing is claimed that is not enforced. It does mean the remote sandbox on PACE does not yet provide those two protections.

Two caveats. The fair M6 run ([`…0055_…aedc032`](../runs/2026-12-14T0055_m6_remote_sandbox_aedc032/)) gave **29 passed, 1 failed, 4 skipped**. The failure, `test_children_are_killed_with_the_group`, compares a process ID printed inside the sandbox with the processes on the test machine, which is meaningless when the sandbox is on another node in its own PID namespace; earlier runs passed by luck. Commit `4bb835f` lists that test as local-only in the wrapper and adds a grandchild-survival check to the Go conformance suite (`internal/conformance/conformance.go`), which checks the same property from inside the sandbox. No PACE run has yet used the updated wrapper (it should give 29 passed, 5 skipped), and no PACE conformance run includes the new grandchild check. Also, the pytest-only folder's `NOTES.md` has no final "Counts:" line; its raw output and its use in FINDINGS show it as valid, but the line should be added.

**6.2.** The RL repo's own `pts.bench.m5_sandbox` ran unchanged, with `asi_sandbox.bench_m5` swapping its `LocalSandbox` for `RemoteSandbox`. Slurm job 17127967 used 4 `embers` nodes (Xeon Gold 6226, 8 cores each): node 0 ran Postgres, the schedulers, `asi-api` and the benchmark client, and nodes 1 to 3 each held at most 8 sandboxes (`asi-poolmgr --target 8 --max-total 8`). That makes 24 sandboxes on 24 cores, against the RL repo's `LocalSandbox` numbers measured with 24 slots on one 24-core node of the same CPU model. The command is `ASI_MODE=m6 ASI_TARGET=8 sbatch -N 4 scripts/pace/session.sbatch` (in M6 mode `--max-total` defaults to the target). The notes end "Counts: valid (both arms)."

| Clients | Remote, fresh (exec/s; p99) | Remote, reuse 20 (exec/s; p99) | Local, 24 slots (exec/s; p99) |
|---|---|---|---|
| 16 | 35.4; 0.64 s | 48.9; 0.42 s | 34.6; 0.51 s |
| 64 | 40.7; 1.88 s | 73.5; 1.04 s | 54.4; 1.28 s |
| 128 | 39.2; 3.85 s | 68.4; 3.23 s | 55.6; 2.34 s |
| 256 | 36.4; 10.18 s | 52.3; 7.62 s | 57.3; 4.51 s |

Every reference solution passed at every level (`ref_pass_rate` 1.0 in each row of `raw/reuse*/m5_sandbox.json`), which is the RL benchmark's own check that the sandbox adds no reward noise. With reuse (one sandbox kept for up to 20 calls and reset between them), the remote sandbox is faster than local up to 128 clients and about 9% slower at 256. Without reuse it is slower at every level above 16. The local numbers were not re-measured in this session; they come from the RL repo's earlier `results/m5_sandbox/throughput_tf0.0`.

This is the only M6 run that counts as the comparison. The others, each kept with notes that say why:

| Folder | What its notes say |
|---|---|
| [`…0007_m6_remote_sandbox_7ff4045`](../runs/2026-12-14T0007_m6_remote_sandbox_7ff4045/) | Valid only as a 4× overcommit data point (96 sandboxes on 24 cores); its test suite could not run async tests |
| [`…0013_m6_remote_sandbox_55ca3ce`](../runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/) | Valid, superseded: found the polling claim path, fixed in `f255f4e` |
| [`…0020_m6_remote_sandbox_c9b29a4`](../runs/2026-12-14T0020_m6_remote_sandbox_c9b29a4/) | Fresh arm valid; reuse arm void (image had no `Reset`) |
| [`…0038_m6_remote_sandbox_44e7ec6`](../runs/2026-12-14T0038_m6_remote_sandbox_44e7ec6/) | Fresh arm valid; reuse arm void (pool grew to 139 sandboxes on one node) |
| [`…0049_m6_remote_sandbox_ba279da`](../runs/2026-12-14T0049_m6_remote_sandbox_ba279da/) | Fresh arm valid; reuse arm void (pool still grew to 30–60 per node; fixed by `--max-total` in `aedc032`) |

**6.3 (update).** This check no longer waits for B2. [`scripts/pace/rl_grpo_remote.py`](../../scripts/pace/rl_grpo_remote.py) replaces the trainer's `LocalSandbox` class with a `RemoteSandbox`-building class before running the trainer's own `main()`, which is what the plan's work list meant by plugging the client in from outside. No RL-repo file changes. Two 20-step jobs of `configs/code_multi.yaml` (evaluation limited to 40 problems) are queued behind other GPU work: one through the remote sandbox, which starts its own 3-node control plane once it has its GPUs, and one unchanged as the comparison. The text below was written before the driver existed.

**6.3 (third update): passed.** The rerun with `checkpoint.enabled=false` finished 20 steps and the base evaluation in both arms (jobs 17142732 remote, 17142731 local). Every tool call and grade in the remote arm went through `RemoteSandbox`: 13,603 calls, 95% on a reused sandbox, no errors. Training took 405 s against 626 s for the local arm, and reward climbed by similar amounts in both. A gap in the base model's greedy evaluation score was traced to generation nondeterminism, not the sandbox ([run notes](../runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/NOTES.md)).

**6.3 (second update).** The first pair of jobs did not finish. Both arms trained 10 steps, then hung right after the trainer wrote its first periodic resume checkpoint, and the cluster preempted them hours later. The local arm hung the same way and does not use this project, so the cause is in the RL trainer's checkpoint path, not in the sandbox ([FINDINGS](../FINDINGS.md), 2026-12-14). The 10 steps do show the remote sandbox working inside real training: 4,784 sandbox calls with no errors, and a sandbox wait per episode of 0.29 s against 8.3 s for the local sandbox. The check stays Pending until the rerun with `checkpoint.enabled=false` reaches 20 steps.

**6.3 (as first written).** No GRPO training run through the remote sandbox exists: no run folder, script or FINDINGS entry was found for one. The RL trainer builds its sandbox inside `pts/train/grpo_async.py` and has no option to use anything but `LocalSandbox`. The proposed change, a `sandbox.backend: remote` config option of about 25 lines whose default keeps today's behaviour, is written up in [the build log](../../docs/BUILD_LOG.md#proposal-a-built-in-remote-sandbox-option-for-the-rl-trainer) and waits for an answer as B2. The plan's fallback (a fake-engine rollout) applies only "if GPU-to-CPU job networking fails", and it did not fail: the M0 trace-recording job measured a 1.87 ms TCP connect from a GPU node to a CPU node ([`2026-12-13T2208_m0_record_rl_v1`](../runs/2026-12-13T2208_m0_record_rl_v1/), `gpu_to_cpu_tcp.txt`). So the fallback does not stand in for this check.

One option: the plan's M6 work list says to run the GRPO test "with the client plugged in from outside", and the M5 eval driver already shows how (import the RL code and make the trainer's own calls). A driver that substitutes `RemoteSandbox` from outside the RL repo might run this check without the RL-repo commit. Nothing in the repository has tried this, so it is listed here as an option, not as evidence.

---

## M7. Fairness, quotas and priority; Checkpoint B

**Update after review.** The PACE runs were repeated on a build with two fixes, with and without the warm reserve. The no-reserve run had found that cancelling a large run blocked every worker commit for ~100 s (one RL burst waited 106 s), fixed in `cb9f2db`. Results: shares 1.988 / 1.993; capped tenant peak 4 from the `asi_tenant_active` metric and from attempts; RL p99 1.03 s / 0.89 s, max 1.57 s / 1.25 s. The reserve made no measurable difference at this load. README v2 now has a phase-status paragraph, no longer says the trainer can use `RemoteSandbox` unchanged, and notes the 29/1/4 suite result. The study guide's fairness section is written. The detailed text below describes the first PACE run and the state before these fixes.

| # | Check | Status | Evidence |
|---|---|---|---|
| 7.1 | Two tenants at weights 2:1 saturating the cluster get shares within 5% of 2:1 over 10 minutes | Passed | [`…0239_m7_fairness_pace_v2_ac5ee5e`](../runs/2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e/), [`…0240_…noreserve_v2_ac5ee5e`](../runs/2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e/); earlier [`…0138_m7_fairness_pace_08781d3`](../runs/2026-12-14T0138_m7_fairness_pace_08781d3/); laptop [`…2303_m7_fairness_laptop_process_03190ab`](../runs/2026-12-13T2303_m7_fairness_laptop_process_03190ab/) |
| 7.2 | No tenant ever exceeds its concurrency quota, as checked from metrics | Passed | The two `_v2_` folders: `asi_tenant_active` peak 4 for the capped tenant (commit `849922f`), matching the attempt-interval peak |
| 7.3 | An RL-priority run's p99 queue wait stays under 5 s while a batch eval saturates the cluster | Passed | Same folders |
| 7.4 | README v2 adds the eval-match result, the RL integration, and the fairness numbers | Passed | [`README.md`](../../README.md) claims B1, B2, A6, A7 (commits `4bb835f`, `e28ad2b`, `f76cf9a`, `c4179df`) |
| 7.5a | This file is written, and the commit is tagged `checkpoint-b` | Passed | Tag `checkpoint-b` is on the commit that adds this row |
| 7.5b | The study guide has its phase 2 section | Passed | `private/STUDY_GUIDE.md` (gitignored), section "Checkpoint B", including "Fairness (M7)" |
| 7.6 | The small RL-repo commit (a `remote` sandbox option) is made after approval, or is waiting in the list of blockers | Passed | B2 in [the build log](../../docs/BUILD_LOG.md#the-three-blockers); [the proposal](../../docs/BUILD_LOG.md#proposal-a-built-in-remote-sandbox-option-for-the-rl-trainer) (commit `ab0890a`) |

**The PACE fairness run.** Slurm job 17128714 used 4 `embers` nodes: node 0 ran Postgres, two schedulers with `--reserve-warm 4` (4 warm sandboxes per pool that batch work may not take), `asi-api` and `asi-fair`; nodes 1 to 3 each had 16 warm rootless-Podman sandboxes and a worker with 16 slots, so 48 slots at 2× overcommit. The command is `ASI_MODE=fair ASI_TARGET=16 ASI_CAPACITY=16 ASI_SCHED_FLAGS="--reserve-warm 4" sbatch -N 4 scripts/pace/session.sbatch` (commit `08781d3` added the fair mode). The workload was replayed RL trajectories at 0.3× model latency, with four tenants: `fair-a` (weight 2) and `fair-b` (weight 1) with 50,000 batch tasks each, `fair-capped` with a cap of 4, and `fair-rl` submitting 8 RL-priority tasks every 5 s. Measurement covered 600 s after a 30 s warm-up. `env.json` shows a clean tree at `08781d3`. The notes end "Counts: valid."

| Check | Target | PACE (48 slots) | Laptop (24 slots, process backend) |
|---|---|---|---|
| A:B share ratio | 2.0, within 5% | 1.989 (0.55% off); 20 of 20 windows within 5% | 1.972 (1.4% off); 20 of 20 windows |
| Capped tenant's peak concurrency | ≤ 4 | 4 | 4 |
| RL p99 queue wait | < 5 s | 0.93 s (976 tasks; max 1.14 s) | 0.83 s (976 tasks; max 1.10 s) |

**7.1.** Shares are slot-seconds: the time each tenant held a worker slot, summed from each attempt's assigned-to-finished interval. Both batch tenants were saturated for the whole window: over 42,000 tasks each were still pending at the end (`pending_at_end`), while batch-A tasks waited a median of 424 s. The per-window ratios are in `raw/windows.json`.

**7.2.** The property held: the capped tenant's peak was exactly its cap of 4 on both PACE and the laptop. It stays at "Partly" for two reasons. First, the plan says "as checked from metrics", but `asi-fair` computes the peak from the attempts table in Postgres (see the header of [`cmd/asi-fair/main.go`](../../cmd/asi-fair/main.go)), and no per-tenant concurrency metric exists in [`internal/metrics/metrics.go`](../../internal/metrics/metrics.go). The attempts table records every slot hold exactly, so it is arguably the stronger check, but it is not what the plan names. Either add a per-tenant running-tasks gauge and read it during a run, or accept the attempts table and say so in [`docs/PLAN.md`](../../docs/PLAN.md). Second, only one tenant had a quota, so "no tenant" was tested with a single capped tenant. The scheduler logic also has unit tests: `TestCapsAndWarmLimit` in [`internal/scheduler/decide_test.go`](../../internal/scheduler/decide_test.go).

**7.3.** The RL-priority tenant's 976 tasks waited 0.24 s at p50 and 0.93 s at p99 while batch tasks waited a median of 424 s, well under the 5 s target. One wording difference from the plan: the saturating "batch eval" was replayed RL trajectories submitted as batch-priority runs, not `asi-eval` runs. To the scheduler these are the same thing (batch-priority tasks from a saturating tenant). Both fairness runs used `--reserve-warm 4`, so how much of the low RL wait comes from the reserve rather than from strict priority alone is unmeasured; README B2 says so (commit `c4179df`). Related unit tests: `TestPriorityTierBeatsFairShare` and `TestReserveWarmHoldsBackBatch` in the same file.

**Pending supporting evidence (not a check).** A PACE fairness run without the warm reserve (Slurm job name `m7_fairness_pace_noreserve`) was in flight when this file was written; no folder for it exists yet. It would show whether strict priority alone keeps the RL wait under 5 s. It does not change any status above.

**7.4.** The README now has the three things the check names: claim **B1** (eval match, with the paired CIs), claim **B2** (fairness, with the PACE numbers), and claims **A6** and **A7** (the RL integration: the RL test suite and the `m5_sandbox` comparison). Each links its run folders. It stays at "Partly" for four reasons:

- **It still calls itself v1.** The intro says "This is README v1, written at Checkpoint A (the end of phase 1…)".
- **The RL integration is overstated in one sentence and incomplete in another.** Section A6, A7 says "Unchanged RL code can use it." That is true for the RL repo's test suite and sandbox benchmark, which run unchanged through a wrapper, but not for the trainer, which needs the B2 commit. The README never mentions that the GRPO run through the remote sandbox is waiting on B2.
- **A6's test count is not the latest.** A6 says "30 passed, 4 skipped", which matches five sessions, but the fair run that A7 cites gave 29 passed, 1 failed (explained under 6.1). The README does not mention it.
- **Phase status is not stated.** The plan says that if the project stops at Checkpoint B, the README should "say so plainly" that only the Kubernetes backend is missing. The README says nothing about phases 2 or 3 beyond labels on B1 and B2. That sentence from the plan is also out of date: the Kubernetes backend on kind (M8) is built and its four runs are valid ([`…2237_m8_k8s_chaos_gvisor_ab164d5`](../runs/2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5/), [`…2238_m8_replay_k8s_gvisor_ab164d5`](../runs/2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5/), [`…2239_m8_replay_docker_ab164d5`](../runs/2026-12-13T2239_m8_replay_docker_ab164d5/), [`…2240_m8_conformance_k8s_55e0e8c`](../runs/2026-12-13T2240_m8_conformance_k8s_55e0e8c/)), yet the README mentions Kubernetes only in one line of the architecture section and has no claim for it. What is actually missing at Checkpoint B is the AWS run (M9, blocked on B3), the GRPO run (B2) and Firecracker (B1). An accurate status paragraph would say that.

**7.5a.** This file is the first half of the check. It passes once it is committed and that commit is tagged `checkpoint-b`.

**7.5b.** The study guide has a "Checkpoint B" section with a code reading order, key decisions, results to know, five phase 2 bugs with lessons, and three self-test questions. It covers M5 and M6 fully. Its "Fairness (M7)" subsection still reads "(Added when the PACE fairness run is recorded.)", although that run is now recorded, so M7's design (strict tiers, weighted fair share within a tier, the warm reserve) and its results are not yet in the guide. Its "Results to know by heart" also has no fairness numbers.

**7.6.** The RL-repo commit has not been made; it waits as B2, which states what is needed, why, and what continues meanwhile. That is the second option the check allows. A small inconsistency in the proposal: its heading says "one file plus one dependency", but the list below it changes two files (`pts/train/grpo_async.py` and `pts/train/code_task.py`), as B2 itself says.

---

## Other gaps found while writing this file

These are not "done when" checks, so they are not in the counts.

- **The progress log is behind.** Its M5 entry still says "The PACE eval-match run is still to do", and it has no entry for the M6 fair run or the M7 PACE run. The plan asks for a PROGRESS entry at the end of every milestone.
- **FINDINGS corrections are in place.** The earlier Checkpoint A entry's 24-core figures are corrected by the later dated entry, and the M7 laptop entry's open question about the warm reserve is carried into README B2. Nothing in phase 2's FINDINGS entries contradicts the run folders.

---

## Numbers for README v2

Every number below is copied from the named folder's `summary.json`, raw output or `NOTES.md`. All PACE runs used `embers` nodes with Xeon Gold 6226 CPUs and 8 cores per node.

### Eval match (M5)

| Measure | asi-eval | RL repo | Paired difference (95% CI) | Folder |
|---|---|---|---|---|
| pass@1, sampled | 0.486 | 0.468 | +0.018 [−0.006, +0.040] | [`…0110_m5_eval_match_ba730ba`](../runs/2026-12-14T0110_m5_eval_match_ba730ba/) |
| pass@1, greedy | 0.420 | 0.435 | −0.015 [−0.055, +0.025] | same |
| Valid-protocol rate | 0.176 | 0.168 | +0.008 [−0.009, +0.024] | same (`NOTES.md`) |
| pass@8 | 0.895 | 0.905 | not computed | same (`NOTES.md`) |

200 held-out problems, Llama 3.2 3B Instruct, 8 samples plus one greedy episode per problem, 1,000 bootstrap resamples.

### The RL repo's sandbox through `RemoteSandbox` (M6)

| Measure | Value | Folder |
|---|---|---|
| RL test suite | 30 passed, 4 skipped | [`…0012_m6_remote_sandbox_pytest_55ca3ce`](../runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/) |
| Same suite in the fair run | 29 passed, 1 failed (a test-machine PID check), 4 skipped | [`…0055_m6_remote_sandbox_aedc032`](../runs/2026-12-14T0055_m6_remote_sandbox_aedc032/) |
| Reference solutions passing under load | 100% at every level | same |
| Remote with reuse, 16 / 64 / 128 / 256 clients | 48.9 / 73.5 / 68.4 / 52.3 exec/s | same |
| Remote without reuse | 35.4 / 40.7 / 39.2 / 36.4 exec/s | same |
| Local, 24 slots | 34.6 / 54.4 / 55.6 / 57.3 exec/s | RL repo's `results/m5_sandbox`, as quoted in the same `NOTES.md` |
| p99 at 256 clients, remote with reuse vs local | 7.62 s vs 4.51 s | same |
| `RunOnce` calls in the fair run | 1,514 reused, 1,102 fresh, 2 failed and retried | same (`NOTES.md`) |

24 remote sandboxes on 3 sandbox nodes (8 each) against 24 local slots on one 24-core node.

### Fairness, quotas and priority (M7)

| Measure | PACE | Laptop |
|---|---|---|
| Share ratio for weights 2:1 over 10 minutes | 1.989 (0.55% off) | 1.972 (1.4% off) |
| 30 s windows within 5% of 2:1 | 20 of 20 | 20 of 20 |
| Capped tenant peak / cap | 4 / 4 | 4 / 4 |
| RL-priority queue wait p50 / p99 / max | 0.24 s / 0.93 s / 1.14 s | 0.33 s / 0.83 s / 1.10 s |
| RL tasks measured | 976 | 976 |
| Batch-A queue wait p50 (saturation) | 424 s | 314 s |
| Slots | 48 (3 nodes × 16, Podman) | 24 (process backend) |
| Folder | [`…0138_m7_fairness_pace_08781d3`](../runs/2026-12-14T0138_m7_fairness_pace_08781d3/) | [`…2303_m7_fairness_laptop_process_03190ab`](../runs/2026-12-13T2303_m7_fairness_laptop_process_03190ab/) |

Both runs used `--reserve-warm 4`; the no-reserve PACE run is pending.
