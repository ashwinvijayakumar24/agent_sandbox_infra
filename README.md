# agent_sandbox_infra

A control plane and sandbox fleet for running AI agents' code at scale, written in Go. One system serves two kinds of user: **evaluations**, which run an agent over a benchmark and score it, and **RL training**, which needs thousands of short sandboxed executions per training step. Tasks are leased from Postgres and fenced so that every task commits exactly one result, even when workers, sandboxes, schedulers, the API, or whole nodes are killed.

Benchmarked on two systems: Georgia Tech's PACE Phoenix cluster, on free, preemptible `embers` nodes (Intel Xeon Gold 6226, rootless Podman or Firecracker), and a small Kubernetes cluster on EC2 spot instances with gVisor. Every number below links to a run folder in [`benchmarks/runs/`](benchmarks/runs/) with its job or cluster, git SHA, node hardware, configuration, raw data and notes. Failed and void runs are kept there too, and [`benchmarks/FINDINGS.md`](benchmarks/FINDINGS.md) is the dated log of what each run taught.

**This is README v3, the final version** (`v1.0`). All three phases are done: the core system on PACE, eval mode with the RL integration and fairness, and Kubernetes. A claim is marked earned only when a committed run shows it. Open items for the owner are in [`docs/BLOCKERS.md`](docs/BLOCKERS.md); none blocks anything.

| | Claim | Result | Status |
|---|---|---|---|
| **A1** | Exactly one result per task under faults | **6,000 / 6,000** results, **0** duplicates, **227 / 227** retried tasks recovered, while workers, containers, the scheduler leader, the API and a whole node were killed | Earned |
| **A2** | Fast leader failover | standby scheduler took over **0.78 s** after `kill -9` of the leader | Earned |
| **A3** | Throughput, and CPU overcommit | **25.1k → 46.9k → 68.6k** trajectories/hour at 1×, 2×, 4× sandboxes per core on 16 sandbox cores; **0.64 → 0.23** vCPU-hours per 1,000 trajectories | Earned (replayed workload, see below) |
| **A4** | Warm pool versus cold start | warm cuts queue wait p99 from **0.55 s to 0.05 s** at 8 tasks/s; cold start costs only ~5% of a median episode | Earned, but small: cold start is cheap here |
| **A5** | In-run sandbox reuse | container creates cut **~10×** (3,000 → ~190); throughput **+3%** at 2× overcommit, no change below capacity | Earned, but small: creation was already cheap |
| **A6** | Drop-in sandbox for the RL repo | RL repo's own sandbox test suite **30 passed, 4 skipped** against the remote sandbox; every reference solution passed under load | Earned for correctness |
| **A7** | Remote sandbox as fast as local | with reuse **49–74 vs 35–56** executions/s at 16–128 clients; **52 vs 57** at 256; without reuse **35–41** | Earned with reuse up to 128 clients; not at 256, and not without reuse |
| **A8** | Firecracker microVM isolation on PACE | all **10/10** protections (Podman: 8); throughput **-2.6%** vs Podman at 0.2× latency, **equal** with reuse and under faults | Earned (after Checkpoint B; D7) |
| **A9** | Snapshot restore (arm 6) makes microVMs cheap to create | create p50 **27-52 ms** (Podman 0.10-0.34 s); **+20%** over Podman with no model latency | Earned (stretch goal) |
| **A10** | Scale on PACE | **50,000** trajectories on 132 sandbox cores (264 slots): **415k**/hour, slots **97%** busy; **0** duplicates in 3 runs; found and fixed a 76 s submit stall and a false node death | Earned (3 runs; below the plan's 150-250 cores) |
| **B2** | Fair share, quotas and RL priority | weights 2:1 → **1.988 / 1.993** over 10 min; capped tenant peak **4 / 4** (from metrics and from attempts); RL p99 queue wait **1.03 s / 0.89 s** while batch saturates 48 slots (with / without warm reserve) | Earned (phase 2, PACE) |
| **B1** | Eval mode reproduces the RL repo's own eval | pass@1 **0.486 vs 0.468** (sampled), **0.420 vs 0.435** (greedy); paired difference CI contains 0 | Earned (phase 2) |
| **B3** | RL trainer trains through the remote sandbox | **20 / 20** GRPO steps, Llama 3.2 3B on 2x H100, 13,603 sandbox calls with **0** errors; training time **405 s vs 626 s** with the trainer's local sandbox (one run each) | Earned (phase 2, PACE) |
| **C1** | Throughput on Kubernetes versus plain Jobs (gVisor) | **18.5** tasks/s vs **17.2** for one Job per task, both tuned (+8%); at stock Kubernetes limits 18.8 vs 3.3 | Earned, but small: both hit the nodes' pod-start limit |
| **C2** | In-run reuse on Kubernetes | **33.8** tasks/s, **2.0×** the best Jobs rate, 94 of 96 slots running | Earned (one run) |
| **C3** | Losing a spot node | all **20 / 20** interrupted tasks recovered, **0** duplicates; last result **146 s** after the kill (Jobs: 358 s) | Earned (one run each) |
| **C4** | Two cluster-level bottlenecks found | stale neighbour entries on reused pod addresses (+70% per node when fixed); a stock 20 requests/s limit in the Job controller | Earned |

---

## Results

> **Workload.** Unless stated otherwise, a task is one replayed RL trajectory: a real multi-turn coding episode recorded from Llama 3.2 3B in the RL repo, re-executed step by step in a fresh sandbox, with every sandbox command really run and its output compared with the recording. The model's thinking time is replayed as a sleep scaled to 0.2× of the recorded latency. So the sandbox work is real, and model wait is simulated at one fifth of its real length.

### A1, A2: fault tolerance on preemptible nodes

One 4-node session (a control node with Postgres, two schedulers and the API; three sandbox nodes) ran 6,000 tasks while a fault schedule ran alongside: `kill -9` of a random sandbox container every 20 s and of a random worker every 60 s, of the scheduler leader at 45 s, of `asi-api` at 75 s (while a client streamed results through it), and the loss of a whole sandbox node at 100 s.

| Measure | Value |
|---|---|
| Results / tasks | 6,000 / 6,000 |
| Duplicate results; late commits rejected | 0; 0 |
| Tasks retried after an infrastructure failure | 227, all recovered |
| Leader failover | 0.78 s |
| Result stream through the killed API | 6,000 received, 0 gaps, 0 duplicates, 5 reconnects |

One result per task comes from leases with fencing: each retry of a task is a new numbered attempt, a worker's commit names the attempt it was given, and the commit changes nothing unless that attempt is still the task's current one. So a worker that was presumed dead and comes back cannot overwrite the retry's result.

*Artifacts: [`2026-12-13T2351_m4_pace_faults_0dd3cf7`](benchmarks/runs/2026-12-13T2351_m4_pace_faults_0dd3cf7/) · job 17125666. The first attempt stalled on two bugs (a fault loop re-firing every second, and a pool-manager panic), and is kept as [`…_m4_pace_faults_FAILED_af37c92`](benchmarks/runs/2026-12-13T2316_m4_pace_faults_FAILED_af37c92/).*

### A3: throughput and CPU overcommit

All 3,000 tasks submitted at once to 2 sandbox nodes (16 cores), with 1, 2 or 4 sandboxes per core.

| Sandboxes per core | Trajectories/hour | Run time p50 / p99 | vCPU-h per 1k trajectories |
|---|---|---|---|
| 1× | 25,113 | 2.25 s / 5.22 s | 0.64 |
| 2× | 46,916 | 2.37 s / 5.27 s | 0.34 |
| 4× | 68,648 | 3.24 s / 7.03 s | 0.23 |

An agent episode spends most of its time waiting for the model, and during that wait its sandbox's core is idle. So packing two sandboxes per core nearly doubles throughput at a 5% slower median; four per core gives 2.7× at a 44% slower median. **With real (5×) model latency the idle share is larger**, so these ratios understate the headroom rather than overstate it. vCPU-hours count sandbox-node cores only (16), not the control node.

*Artifacts: [`…0027_ckA_arm5_oc1x_c9b29a4`](benchmarks/runs/2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/), [`…0012_ckA_arm5_oc2x_7ff4045`](benchmarks/runs/2026-12-14T0012_ckA_arm5_oc2x_7ff4045/), [`…0010_ckA_arm5_oc4x_7ff4045`](benchmarks/runs/2026-12-14T0010_ckA_arm5_oc4x_7ff4045/).*

### A10: 50,000 trajectories at scale

The plan's headline PACE run: 11 sandbox nodes of 12 cores (264 slots at 2 per core) plus one control node running Postgres and both schedulers, with 50,000 replayed trajectories submitted at once at 0.2× latency. It ran three times; each run found something, and the last confirms both fixes.

| | Run 1 (`e7540d3`) | Run 2 (`f034561`) | Run 3 (`7542a59`) |
|---|---|---|---|
| Wait before the first task can start | 76 s | 12 s | **12 s** |
| Trajectories/hour, whole run | 365,043 | 416,095 | **414,643** |
| Steady state, results/s (slots busy) | 121.8 (97%) | 120.8 (97%) | **120.3 (97%)** |
| Assignment to start, p50 | 32 ms | 26 ms | **28 ms** |
| Nodes falsely declared dead; retried tasks | 0; 0 | 1; 3 | **0; 0** |
| Duplicate results | 0 | 0 | **0** |

**The control plane kept up.** At about 120 tasks per second, slots were 97% busy and a task started about 30 ms after assignment, so a single Postgres and scheduler were not the limit; more throughput needs more sandbox slots. Per slot, run 1 matched the 16-slot session (0.46 vs 0.44 results per second), so scaling from 16 to 264 slots was about linear.

**Run 1 found a slow submit.** Nothing ran for 76 s, because every task stored its whole 42 KB episode and the run wrote 2 GB in one transaction. Storing each distinct episode once (`f034561`) cut that to 12 s on PACE and made the whole run 14% faster.

**Run 2 found a liveness bug.** One machine created sandboxes 24 times slower than the rest. Its pool manager sent heartbeats from the same loop as those slow calls, fell 10 s behind, and was declared dead while alive; 3 tasks were retried and one late commit was fenced, so exactly-once held. With the heartbeat on its own goroutine (`7542a59`), run 3 landed on the same slow machine and lost nothing.

The first request, for 8 whole 24-core nodes, waited about 6 hours on a full partition and was cancelled before it started; half-node requests fit beside other jobs. So these runs have 132 sandbox cores, below the plan's 150-250.

*Artifacts: [`…0121_scale_podman_11n_oc2x_e7540d3`](benchmarks/runs/2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/), [`…0141_scale_podman_11n_oc2x_dedup_f034561`](benchmarks/runs/2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561/), [`…0154_scale_podman_11n_oc2x_hb_7542a59`](benchmarks/runs/2026-12-15T0154_scale_podman_11n_oc2x_hb_7542a59/), and the submit timings [`…0026_submit_inline_3cd21e7`](benchmarks/runs/2026-12-15T0026_submit_inline_3cd21e7/), [`…0029_submit_dedup_f034561`](benchmarks/runs/2026-12-15T0029_submit_dedup_f034561/).*

### A4: warm pool versus cold start

Open-loop arrivals at 8 tasks/s (below capacity), with either 16 warm sandboxes per node or none (the pool manager starts sandboxes only as tasks wait).

| | Queue wait p50 / p99 | Task latency p50 / p99 |
|---|---|---|
| Cold | 0.15 s / 0.55 s | 2.47 s / 5.47 s |
| Warm | 0.03 s / 0.05 s | 2.32 s / 5.27 s |

The warm pool works, but cold start was already cheap: a rootless-Podman sandbox with no network starts in 0.10–0.13 s (p50). Giving each container a published port instead made creation 0.69 s, so the no-network design is what makes cold start affordable.

*Artifacts: [`…0026_ckA_arm1_cold_c9b29a4`](benchmarks/runs/2026-12-14T0026_ckA_arm1_cold_c9b29a4/), [`…0026_ckA_arm2_warm_c9b29a4`](benchmarks/runs/2026-12-14T0026_ckA_arm2_warm_c9b29a4/).*

### A5: in-run sandbox reuse

Reuse keeps one sandbox for up to 20 tasks of the same run, resetting it between tasks instead of destroying it.

| | Without reuse | Reuse 20 |
|---|---|---|
| 8 tasks/s: task latency p50 / p99 | 2.32 s / 5.27 s | 2.30 s / 5.26 s |
| 2× overcommit, closed loop: trajectories/hour | 46,916 | 48,374 |
| Containers created per 3,000 tasks | about 3,000 | about 190 |

Reuse works (2,863 and 2,866 successful resets in the two runs, none failed) and removes most container creation. It barely moves throughput, because a no-network container starts in about 0.17 s and the warm pool creates them in the background. It should matter more where creation is expensive (microVMs) and on the remote-sandbox path, where a create follows every call.

The first PACE measurement was **void**: the sandbox image had been built four minutes before `Reset` was added, so every reset failed and every task silently got a fresh sandbox. The results were still correct, which is exactly why the bug was easy to miss. The image now records its commit, sessions refuse reuse runs on an image without one, and reuse notes now report reset counts.

*Artifacts: [`…0044_ckA_arm3_reuse_44e7ec6`](benchmarks/runs/2026-12-14T0044_ckA_arm3_reuse_44e7ec6/), [`…0042_ckA_arm3_reuse_oc2x_44e7ec6`](benchmarks/runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/); void [`…0026_ckA_arm3_reuse_c9b29a4`](benchmarks/runs/2026-12-14T0026_ckA_arm3_reuse_c9b29a4/).*

### A6, A7: the RL repo's sandbox, served remotely

`clients/python` provides `RemoteSandbox`, which implements the RL repo's sandbox interface over this system's API. The RL repo's own sandbox tests and sandbox benchmark run against it unchanged, through a wrapper that swaps the sandbox in. The RL trainer builds its sandbox itself; a driver script swaps `RemoteSandbox` in before the trainer starts, so the trainer runs through it unchanged (see B3 below). A small built-in option is proposed in [`docs/rl_repo_change.md`](docs/rl_repo_change.md) but is not needed.

- **Correctness (earned).** The RL repo's own `tests/test_sandbox.py` passes against it on PACE: 30 passed, 4 skipped in five sessions (two tests are specific to the local sandbox; two isolation properties rootless Podman on PACE cannot provide are skipped by the suite itself). Under the RL repo's sandbox benchmark, every reference solution passed at every concurrency level. In the latest session one test failed, `test_children_are_killed_with_the_group`: it compares a process ID from inside the sandbox with the test machine's processes, which means nothing across machines. That property is now checked inside the sandbox by this repo's conformance suite.
- **Speed (earned with reuse, up to 128 clients).** 24 remote sandboxes (3 nodes, capped at 8 each) against the RL repo's local sandbox with 24 slots on a 24-core node of the same CPU:

| Concurrent clients | Remote, fresh (exec/s; p99) | Remote, reuse 20 (exec/s; p99) | Local (exec/s; p99) |
|---|---|---|---|
| 16 | 35.4; 0.64 s | 48.9; 0.42 s | 34.6; 0.51 s |
| 64 | 40.7; 1.88 s | 73.5; 1.04 s | 54.4; 1.28 s |
| 128 | 39.2; 3.85 s | 68.4; 3.23 s | 55.6; 2.34 s |
| 256 | 36.4; 10.2 s | 52.3; 7.6 s | 57.3; 4.5 s |

Without reuse every call destroys its sandbox and the node creates another on the same cores, and each call also pays network round trips and a database claim. Reuse removes the destroy-and-create, which outweighs the remaining overhead. At 256 clients, with every sandbox busy, queueing shows in the p99.

Getting a fair number took four fixes, each found by a run that looked wrong: claims that polled instead of queueing, a sandbox image without `Reset`, reuse reservations that grew with client count, and a pool target that ignored sandboxes in use (one node reached 139 sandboxes with a target of 8). The pool manager now has a hard cap, `--max-total`.

*Artifacts: [`…0055_m6_remote_sandbox_aedc032`](benchmarks/runs/2026-12-14T0055_m6_remote_sandbox_aedc032/) (the fair run), [`…0012_m6_remote_sandbox_pytest_55ca3ce`](benchmarks/runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/), [`…0020_m6_remote_sandbox_c9b29a4`](benchmarks/runs/2026-12-14T0020_m6_remote_sandbox_c9b29a4/), and the runs before the claim queue ([`…0013_…55ca3ce`](benchmarks/runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/), 4× overcommitted [`…0007_…7ff4045`](benchmarks/runs/2026-12-14T0007_m6_remote_sandbox_7ff4045/)).*

### B1: eval mode matches the RL repo (phase 2, M5)

`asi-eval` runs the RL repo's coding benchmark with a Go port of its episode and grader. On the RL repo's held-out `eval_id` split (200 problems, Llama 3.2 3B, 8 samples plus one greedy episode per problem), it was compared with the RL repo's own evaluation code run on the same weights:

| | RL repo | asi-eval | asi − RL, paired (95% CI) |
|---|---|---|---|
| pass@1, sampled | 0.468 [0.429, 0.504] | 0.486 [0.447, 0.524] | +0.018 [−0.006, +0.040] |
| pass@1, greedy | 0.435 [0.365, 0.505] | 0.420 [0.355, 0.495] | −0.015 [−0.055, +0.025] |

Sampling randomness is not shared between the two servers, so the claim is statistical agreement, tested with a paired bootstrap over the same problems.

*Artifacts: [`…0110_m5_eval_match_ba730ba`](benchmarks/runs/2026-12-14T0110_m5_eval_match_ba730ba/).*

### B2: fairness, quotas and priority (phase 2, M7)

Four tenants competed for 48 slots on 3 PACE sandbox nodes for 10 minutes: two batch tenants at weights 2:1 with far more work than could run, a batch tenant capped at 4 concurrent tasks, and RL-priority bursts of 8 tasks every 5 seconds. The test ran twice, with and without a warm reserve (4 warm sandboxes per pool that batch work may not take).

| Check | Target | With reserve | Without reserve |
|---|---|---|---|
| A:B share | 2:1 within 5% | 1.988; every 30 s window within 5% | 1.993; every window within 5% |
| Capped tenant | never above 4 | peak 4 (metrics and attempts) | peak 4 |
| RL queue wait p99 / max | p99 under 5 s | 1.03 s / 1.57 s | 0.89 s / 1.25 s |

The scheduler serves priority tiers strictly (RL above interactive above batch) and weighted fair share within a tier. At this load strict priority alone keeps RL waits around a second; the warm reserve made no measurable difference.

An earlier run found a real bug here. Cancelling the batch runs at the end of the test (about 140,000 pending tasks) held their rows in one long transaction. Every worker commit waited, no slot freed for about 100 s, and one RL burst waited 106 s. Cancellation now works in short chunks that skip rows a worker is committing (20,000 tasks: 17 s → 0.4 s), and the reruns above use the fix.

*Artifacts: [`…0239_m7_fairness_pace_v2_ac5ee5e`](benchmarks/runs/2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e/), [`…0240_m7_fairness_pace_noreserve_v2_ac5ee5e`](benchmarks/runs/2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e/); the run that found the bug [`…0206_m7_fairness_pace_noreserve_08781d3`](benchmarks/runs/2026-12-14T0206_m7_fairness_pace_noreserve_08781d3/); the first PACE run [`…0138_m7_fairness_pace_08781d3`](benchmarks/runs/2026-12-14T0138_m7_fairness_pace_08781d3/).*

### B3: GRPO training through the remote sandbox (phase 2, M6)

The RL trainer ran 20 steps of multi-turn code GRPO (Llama 3.2 3B, full fine-tune, 2x H100) with every tool call and every grade going through this system. [`scripts/pace/rl_grpo_remote.py`](scripts/pace/rl_grpo_remote.py) replaces the trainer's `LocalSandbox` class with a `RemoteSandbox` subclass and then runs the trainer's own entry point, so no RL-repo file changes. The GPU job starts its own 3-node sandbox session and stops it when training ends. A second job ran the same command with the trainer's own sandbox for comparison.

| Measure (20 steps, one run per arm) | Trainer's local sandbox | Remote sandbox |
|---|---|---|
| Training time | 626 s | 405 s |
| Trainer wait for a batch, per step | 12.5 s | 0.46 s |
| Sandbox wait per episode | 8.3 s | 0.61 s |
| Mean reward, steps 1-5 → 16-20 | 0.43 → 0.73 | 0.43 → 0.70 |

- **Learning looks the same.** Reward and hidden-test pass rate climb by similar amounts with either sandbox. One seed cannot show equivalence.
- **Faster here, cause not measured.** The local sandbox runs 48 programs on the GPU node's 16 CPUs, which also feed the GPUs; the remote one runs them on two other nodes. Contention is plausible but not shown, and this is one run per arm.
- **The service:** 13,603 calls, 95% on a reused warm sandbox, 0.22 s each on average, no errors.
- **Evaluation gap explained.** The base model's greedy pass@1 differed (0.45 vs 0.30 on 40 problems). Every one of the 48 differing greedy transcripts first differs in text the model wrote, never in sandbox output, and no identical program was graded differently. So the gap is vLLM's greedy decoding not being exactly repeatable across jobs, not the sandbox.
- **A trainer hang found on the way.** The first attempt hung in both arms right after the trainer's first periodic resume checkpoint (step 10), with vLLM left paused, until the cluster preempted the jobs. The local arm hung the same way, so it is in the RL trainer, not this system. The rerun turned periodic checkpoints off and passed step 10 in both arms.

*Artifacts: [`…0947_m6_grpo_remote_20steps_c1a90b2`](benchmarks/runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/) (the passing run), [`…0501_m6_grpo_step10_hang_1364757`](benchmarks/runs/2026-12-14T0501_m6_grpo_step10_hang_1364757/) (the hang).*

### A8: Firecracker microVMs on PACE

Each sandbox is a Firecracker microVM: its own guest kernel under KVM, a read-only root disk, no network device, 1 vCPU and 512 MiB. `sandboxd` is the VM's first process, and the pool manager reaches it over vsock (a host-to-VM socket that needs no network). It ran on 2026-12-14, before PACE answered the acceptable-use email, by the owner's decision ([`docs/DECISIONS.md`](docs/DECISIONS.md) D7).

**Isolation.** The VM passes the whole conformance suite with all ten protections, including the two rootless Podman on PACE cannot give: a per-run process limit and write isolation ([`…1451_m3_fc_smoke_fccc25c`](benchmarks/runs/2026-12-14T1451_m3_fc_smoke_fccc25c/)). It is ready 0.68 s after launch.

**Cost, against Podman on the same nodes and workload:**

| Workload | Podman | Firecracker |
|---|---|---|
| 0.2× model latency, 2 nodes | 25,113/h | 24,468/h (-2.6%) |
| No model latency | 74,994/h | 63,791/h (-15%) |
| No model latency, reuse 20 | 98,484/h | 98,873/h |
| Fault configuration, no faults, 3 nodes | 75,882/h | 74,437/h (-1.9%) |
| Same, with the A1 faults | 54,204/h | 54,269/h and 53,800/h |
| Task latency p50, warm pool vs cold (8 tasks/s) | 2.32 s vs 2.47 s | 2.45 s vs 3.05 s |

The whole cost is creation: about 0.75 s per VM against 0.12-0.34 s per container. Code inside the VM runs no slower. The warm pool hides the boot while episodes wait on a model, and reuse removes it. That is also why the warm pool matters more here: it cuts Firecracker's task latency by 20%, against 6% on Podman. Under faults, recovery is identical, because it lives in the control plane, not the backend. All runs are listed in [`benchmarks/FINDINGS.md`](benchmarks/FINDINGS.md), 2026-12-14.

**Snapshot restore (arm 6).** With `--fc-snapshot`, each pool manager boots one template VM, snapshots it, and creates every later VM by restoring the snapshot. A restore answers in 53-62 ms against 0.67 s for a boot, faster than creating a Podman container. Where creation was the bottleneck (no model latency) this turns Firecracker's -15% into **+20%** over Podman (89,722 vs 74,994 per hour); at 0.2× latency all three setups are within 4%; and cold task latency p50 falls to 2.57 s (Podman 2.47 s). Restored VMs drew distinct random numbers, because the guest kernel reseeds on restore (VMGenID). Runs: [`…1836_m3_fc_snap_smoke`](benchmarks/runs/2026-12-14T1836_m3_fc_snap_smoke_c2a031e/), [`…1842_fc_snap_arm4_oc1x_lat0`](benchmarks/runs/2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3/), [`…1851_fc_snap_arm4_oc1x_lat02`](benchmarks/runs/2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3/), [`…1858_fc_snap_arm1_cold`](benchmarks/runs/2026-12-14T1858_fc_snap_arm1_cold_e7540d3/).

**A bug the faults exposed.** In the first two fault runs, VMs killed by a fault kept counting against the node's memory budget, until one node refused all new VMs and throughput fell 25%. Both runs are kept and marked as not counted; the fix is `af2fdc2`.

---

### C1, C2: Kubernetes on EC2 (phase 3, M9)

A k3s cluster on EC2: one on-demand control node and three spot workers of 16 vCPUs, running 3,000 replayed trajectories per run at 0.2× model latency with up to 96 worker slots. The baseline, "Jobs", is the plain Kubernetes way: one Job with a fresh pod per task, and none of this system. Agent Sandbox is the upstream Kubernetes project with its own warm pool, used here as a backend.

| Arm (steady tasks per second) | Stock Kubernetes limits | Limits raised | Dollars per 1,000 tasks |
|---|---|---|---|
| Jobs, 96 at once | 3.3 | 15.0 | 0.023 |
| Jobs, 192 at once | 3.3 | 17.2 | 0.020 |
| asi on Agent Sandbox | 7.7 | 17.7 | 0.020 |
| **asi, gVisor** | **18.8** | **18.5** | **0.019** |
| asi, ordinary containers (runc) | 22.4 | 24.8 | 0.014 |
| **asi, gVisor, reuse 20** | not run | **33.8** | **0.010** |

- **The large gap at stock limits is mostly one setting.** Kubernetes' Job controller sends at most 20 API requests per second by default, which held Jobs at 3.3 per second on three nodes, barely above the 3.0 of one node. With that raised, Jobs come within 8% of this system.
- **The real limit is starting pods.** With gVisor each node starts and removes only about 6 pods per second. A warm pool hides the start from a single task, but under sustained load it must refill at the same rate, so it cannot lift throughput.
- **Reuse lifts it.** Resetting a sandbox between tasks of the same run, instead of replacing the pod, gives 2.0 times the best Jobs rate. It weakens isolation between tasks of one run, so it is off by default.
- **gVisor costs 25%** of throughput against ordinary containers on this path.

Dollars use the raised-limit rates and that day's prices ($0.2817 an hour per spot worker, $0.4106 for the control node). Most cells are the mean of two runs; Jobs at 192 with raised limits and the reuse arm are single runs. The Agent Sandbox column also includes a fix to this project's own adapter, which had been polling too often.

*Artifacts: all `2026-12-16T…_m9_…` (stock) and `…_m9t_…` (raised) folders in [`benchmarks/runs/`](benchmarks/runs/), linked one by one in [`benchmarks/FINDINGS.md`](benchmarks/FINDINGS.md), 2026-12-16.*

### C3: losing a spot node

One of the three workers was terminated through the EC2 API 60 s into a run. No task was lost or committed twice in any arm, including plain Jobs.

The first run still took far too long: four tasks hung for about 355 s. Kubernetes waits 300 s before it evicts pods from an unreachable node, and until then their sandboxes looked alive. Sandbox pods now leave after 5 s (`fa949b1`), which cut the last result from 360 s after the kill to 146 s. Plain Jobs wait the same 300 s, and their last work finished at 358 s.

*Artifacts: [`…0509_m9t_fault_asi_gvisor_84ddc14`](benchmarks/runs/2026-12-16T0509_m9t_fault_asi_gvisor_84ddc14/) (before), [`…0520_m9t_fault_asi_gvisor_d51d5f4`](benchmarks/runs/2026-12-16T0520_m9t_fault_asi_gvisor_d51d5f4/) (after), [`…0532_m9t_fault_jobs96_gvisor_d51d5f4`](benchmarks/runs/2026-12-16T0532_m9t_fault_jobs96_gvisor_d51d5f4/) (Jobs).*

### C4: what one pod per task does to a cluster

Before the main runs, a third of episodes stalled for 11 to 13 s, under every container runtime, and only after about 250 pods. A packet capture showed why: pod addresses were being reused, and Linux still held the old pod's hardware address, so the first packets to the new pod went nowhere. Giving each node more addresses and letting old entries expire raised throughput per node from 3.8 to 6.5 tasks per second.

*Artifacts: [`…0259_diag2_c228245`](benchmarks/runs/2026-12-16T0259_diag2_c228245/) (capture), [`…0304_check_asi_5ac028a`](benchmarks/runs/2026-12-16T0304_check_asi_5ac028a/) (after the fix).*

---

## What went wrong, and is kept

Each of these is recorded with its run folder in [`benchmarks/FINDINGS.md`](benchmarks/FINDINGS.md):

- **Sandboxes had internet access.** The RL suite's network test reached `example.com` through Docker's default bridge network. Containers now start with no network and sandboxd is reached through a forwarded Unix socket.
- **Syncing binaries killed running jobs.** Replacing a binary on PACE's network file system while another node ran it crashed four sessions with SIGBUS. Jobs now run node-local copies, and uploads go to versioned directories behind an atomic symlink.
- **Killed microVMs leaked memory budget** (A8): a node stopped creating VMs after enough faults, until the backend learned to forget VMs that exit on their own.
- **A healthy node was declared dead** (A10): a pool manager's heartbeat waited behind slow sandbox creation on one degraded machine. It now runs on its own goroutine.
- **Submitting a large run held up the whole run** (A10): 50,000 tasks each stored their whole episode, and nothing could start during the first 76 s, spent in one 2 GB transaction. Each distinct spec is now stored once.
- **An unfair baseline** (C1): plain Jobs first looked 5.7 times slower, because of a stock rate limit. The comparison was rerun with the limit raised.
- **Tasks hung on a dead Kubernetes node** (C3) for a default 5 minutes.
- **A reuse feature that never ran** (A5), because the fallback kept results correct.
- **Remote claims polled the database** with independent backoff, idling freed sandboxes and serving requests out of order (A7).

---

## Architecture

```
          asi-bench / asi-eval / RL trainer (RemoteSandbox)
                        │  Connect RPC (HTTP/JSON or gRPC)
                     asi-api ───────────────┐
                        │                   │ sessions, RunOnce
                    Postgres  ◄── asi-scheduler ×2 (leader via advisory lock, standby)
        runs, tasks, leases, fencing, sandboxes, sessions
                        │
      ┌─────────────────┼─────────────────┐       one per sandbox node
  asi-worker        asi-poolmgr        sandboxd (in each container or VM)
  leases tasks,     keeps N warm       runs commands, files, resets;
  runs agents,      sandboxes; cold    reports what isolation it
  commits results   start on demand    actually enforces
```

- **Postgres is the source of truth.** Every state change is a transaction; the scheduler, workers and pool managers are stateless and can be killed at any time.
- **Scheduling** is weighted fair share across tenants within strict priority tiers (RL above interactive above batch), with per-tenant caps.
- **Backends:** plain processes (laptop), Docker and rootless Podman (PACE), Kubernetes with gVisor (via a `SandboxPool` controller), and Firecracker microVMs (PACE).
- **Eval mode** (`asi-eval`) runs an agent over a benchmark with the RL repo's grader, ported to Go and checked against vectors generated by the RL repo's own code.

---

## Benchmark methodology

Every run writes a folder `benchmarks/runs/<date>_<name>_<sha>/` with `config.json`, `env.json` (hardware, job, versions), `summary.json`, `raw/` and `NOTES.md`, and gets an append-only entry in `benchmarks/FINDINGS.md`. Integrity is checked after every run: one result per task, none duplicated, none rejected, none left unfinished. Failed and void runs are kept and labelled.

## Setup

```bash
make build          # Go binaries into bin/
make test           # needs ASI_TEST_DSN pointing at a Postgres for the store tests
```

The EC2 benchmark is in [`scripts/aws/`](scripts/aws/) (`up.sh`, `push.sh`, `tune.sh`, `series.sh`, and `down.sh`, which terminates everything), and a local Kubernetes cluster in [`scripts/kind/`](scripts/kind/). PACE scripts are in [`scripts/pace/`](scripts/pace/); `session.sbatch` runs a multi-node session, and storage paths are read from `$ASI_PACE_STORAGE`. The Grafana dashboard and Prometheus config are in [`deploy/`](deploy/).

## Testing

`go test -race ./...` (with `ASI_TEST_DSN` set) and `golangci-lint run ./...` run in CI on every push. The Python client is tested against the RL repo's own sandbox test suite (`clients/python/tests/`).
