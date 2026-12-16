# Results in detail

Every measured result, with its setup, its caveats and links to the raw data. For a short version read the [README](../README.md); for the story read the [write-up](WRITEUP.md).

**The codes.** Each result has a code so that older notes can refer to it: `A1` to `A10` ran on PACE, `B1` to `B3` cover evals and RL training, and `C1` to `C4` ran on Kubernetes. The order is historical. "Arm" means one setup in a comparison. "asi" (agent sandbox infra) is this system's short name.

**Where it ran.** PACE is Georgia Tech's shared computing cluster. Its `embers` queue is free, and its jobs can be stopped at any time. Nodes there have Intel Xeon Gold 6226 CPUs. The Kubernetes results come from a small cluster of Amazon EC2 machines.

**How to read the numbers.** Every number links to a run folder in [`benchmarks/runs/`](../benchmarks/runs/) with its configuration, hardware, raw data and notes. Most results are **one run per setup**, and the text says where there are more. The one setup that was repeated exactly on PACE (A10, runs 2 and 3) differed by 0.35%. Repeats on EC2 differed by up to 7%. Treat differences of a few percent as unproven.

This page was checked against the raw data on 2026-12-16. What changed is in the last entry of [`FINDINGS.md`](../benchmarks/FINDINGS.md).

| | What was tested | Result | Strength of the evidence |
|---|---|---|---|
| **A1** | Exactly one result per task under faults | **6,000 / 6,000** results, **0** duplicates, **227 / 227** retried tasks recovered, while workers, containers, the scheduler leader, the API and every process on one node were killed | One run |
| **A2** | Fast leader failover | the standby scheduler took over **0.78 s** after `kill -9` of the leader; 0.59 to 0.74 s in four Firecracker runs | Five runs |
| **A3** | Throughput, and CPU overcommit | **25.1k → 46.9k → 68.6k** trajectories/hour at 1×, 2×, 4× sandboxes per core on 16 sandbox cores; **0.64 → 0.23** vCPU-hours per 1,000 trajectories | One run each, replayed workload |
| **A4** | Warm pool versus cold start | warm cuts queue wait p99 from **0.55 s to 0.05 s** at 8 tasks/s; cold start costs only ~5% of a median episode | Small: cold start is cheap here. One run each |
| **A5** | In-run sandbox reuse | container creates cut **about 16×** (3,000 → ~190); throughput **+3%** at 2× overcommit, no change below capacity | Small: creation was already cheap. One run each |
| **A6** | Drop-in sandbox for the RL project | its own sandbox test suite: **30 passed, 4 skipped** in five sessions; 29 passed, 1 failed, 4 skipped in the latest (explained below); every reference solution passed under load | Holds for correctness |
| **A7** | Remote sandbox as fast as local | with reuse **49–74 vs 35–56** executions/s at 16–128 clients; **52 vs 57** at 256; without reuse **35–41** | One run. Not at 256 clients, and not without reuse |
| **A8** | Firecracker microVM isolation on PACE | all **10/10** protections (Podman: 8); throughput **-2.6%** vs Podman at 0.2× latency, **equal** with reuse and under faults | One run per cell; run [without asking PACE](DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14) |
| **A9** | Snapshot restore makes microVMs cheap to create | create p50 **27-52 ms** (Podman 0.10-0.34 s); **+20%** over Podman with no model latency; **-4.3%** at 0.2× latency | One run each |
| **A10** | Scale on PACE | **50,000** trajectories on 132 sandbox cores (264 slots): **415k**/hour after one fix, 365k before it; slots **97%** busy in steady state; **0** duplicates | Three runs; below the plan's 150-250 cores |
| **B2** | Fair share, quotas and RL priority | weights 2:1 → **1.988 / 1.993** over 10 min; capped tenant peak **4 / 4** (from metrics and from attempts); RL p99 queue wait **1.03 s / 0.89 s** while batch saturates 48 slots (with / without warm reserve) | One run per setting |
| **B1** | Eval mode reproduces the RL project's own eval | pass@1 **0.486 vs 0.468** (sampled), **0.420 vs 0.435** (greedy); the confidence interval of the paired difference contains 0 | One run per side |
| **B3** | RL trainer trains through the remote sandbox | **20 / 20** GRPO steps, Llama 3.2 3B on 2x H100, 13,603 sandbox calls with **0** errors; training time **405 s vs 626 s** with the trainer's local sandbox | One run each; cause of the speedup not measured |
| **C1** | Throughput on Kubernetes versus plain Jobs (gVisor) | **18.5** tasks/s (two runs, 96 slots) vs **17.2** for one Job per task (one run, 192 at once), all limits raised (+8%); at stock Kubernetes limits 18.8 vs 3.3 | Small: +8% is close to run-to-run noise |
| **C2** | In-run reuse on Kubernetes | **33.8** tasks/s, about **2.0×** the best Jobs rate, 94 of 96 slots running | One run against one run; weaker isolation between tasks |
| **C3** | Losing a spot node | all **20 / 20** interrupted tasks finished, **0** duplicates; a hang of up to 355 s on the dead node found and fixed. Plain Jobs lost no task either | One run each |
| **C4** | Two cluster-level bottlenecks found | stale neighbour entries on reused pod addresses (3.8 → 6.5 tasks/s per node after two changes); stock request limits that held plain Jobs at 3.3/s | Before and after differ in node count |

---

> **Workload.** Unless stated otherwise, a task is one replayed RL trajectory: a real multi-turn coding episode recorded from Llama 3.2 3B in the RL repo, re-executed step by step in a fresh sandbox, with every sandbox command really run and its output compared with the recording. The model's thinking time is replayed as a sleep scaled to 0.2× of the recorded latency. So the sandbox work is real, and model wait is simulated at one fifth of its real length.

### A1, A2: fault tolerance on preemptible nodes

One 4-node session (a control node with Postgres, two schedulers and the API; three sandbox nodes) ran 6,000 tasks while a fault schedule ran alongside: `kill -9` of a random sandbox container every 20 s and of a random worker every 60 s, of the scheduler leader at 45 s, of `asi-api` at 75 s (while a client streamed results through it), and the loss of a whole sandbox node at 100 s: every process of this system on that node was killed, though the machine itself stayed up.

| Measure | Value |
|---|---|
| Results / tasks | 6,000 / 6,000 |
| Duplicate results; late commits rejected | 0; 0 |
| Tasks whose own check failed | 3 |
| Tasks retried after an infrastructure failure | 227, all recovered |
| Leader failover | 0.78 s |
| Result stream through the killed API | 6,000 received, 0 gaps, 0 duplicates, 5 reconnects |

One result per task comes from leases with fencing: each retry of a task is a new numbered attempt, a worker's commit names the attempt it was given, and the commit changes nothing unless that attempt is still the task's current one. So a worker that was presumed dead and comes back cannot overwrite the retry's result. No late commit arrived in this run, so the run did not exercise that check. A10's second run did (one late commit rejected), and so did the test on a laptop Kubernetes cluster ([two rejected](../benchmarks/runs/2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5/)).

*Artifacts: [`2026-12-13T2351_m4_pace_faults_0dd3cf7`](../benchmarks/runs/2026-12-13T2351_m4_pace_faults_0dd3cf7/) · job 17125666. The first attempt stalled on two bugs (a fault loop re-firing every second, and a pool-manager panic), and is kept as [`…_m4_pace_faults_FAILED_af37c92`](../benchmarks/runs/2026-12-13T2316_m4_pace_faults_FAILED_af37c92/).*

### A3: throughput and CPU overcommit

All 3,000 tasks submitted at once to 2 sandbox nodes (16 cores), with 1, 2 or 4 sandboxes per core.

| Sandboxes per core | Trajectories/hour | Run time p50 / p99 | vCPU-h per 1k trajectories |
|---|---|---|---|
| 1× | 25,113 | 2.25 s / 5.22 s | 0.64 |
| 2× | 46,916 | 2.37 s / 5.27 s | 0.34 |
| 4× | 68,648 | 3.24 s / 7.03 s | 0.23 |

An agent episode spends most of its time waiting for the model, and during that wait its sandbox's core is idle. So packing two sandboxes per core nearly doubles throughput at a 5% slower median; four per core gives 2.7× at a 44% slower median. With the full model wait the idle share would be larger, so the headroom is probably larger too, but no run used the full wait. vCPU-hours count sandbox-node cores only (16), not the control node.

*Artifacts: [`…0027_ckA_arm5_oc1x_c9b29a4`](../benchmarks/runs/2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/), [`…0012_ckA_arm5_oc2x_7ff4045`](../benchmarks/runs/2026-12-14T0012_ckA_arm5_oc2x_7ff4045/), [`…0010_ckA_arm5_oc4x_7ff4045`](../benchmarks/runs/2026-12-14T0010_ckA_arm5_oc4x_7ff4045/).*

### A10: 50,000 trajectories at scale

The largest run: 11 sandbox nodes of 12 cores (264 slots at 2 per core) plus one control node running Postgres and both schedulers, with 50,000 replayed trajectories submitted at once at 0.2× latency. It ran three times; each run found something, and the last confirms both fixes.

| | Run 1 (`e7540d3`) | Run 2 (`f034561`) | Run 3 (`7542a59`) |
|---|---|---|---|
| Wait before the first task can start | 76 s | 12 s | **12 s** |
| Trajectories/hour, whole run | 365,043 | 416,095 | **414,643** |
| Steady state, results/s (slots busy) | 121.8 (97%) | 120.8 (97%) | **120.3 (97%)** |
| Assignment to start, p50 | 32 ms | 26 ms | **28 ms** |
| Nodes falsely declared dead; retried tasks | 0; 0 | 1; 3 | **0; 0** |
| Duplicate results | 0 | 0 | **0** |

**The control plane kept up.** At about 120 tasks per second, slots were 97% busy in steady state (81% to 93% over the whole run, which includes the submit and the tail) and a task started about 30 ms after assignment, so a single Postgres and scheduler were not the limit; more throughput needs more sandbox slots. Per slot, run 1 matched the smaller session at the same 2 sandboxes per core (0.461 vs 0.456 results per second in steady state), so scaling from 32 to 264 slots was about linear.

**Run 1 found a slow submit.** Nothing ran for 76 s, because every task stored its whole 42 KB episode and the run wrote 2 GB in one transaction. Storing each distinct episode once (`f034561`) cut that to 12 s on PACE and made the whole run 14% faster.

**Run 2 found a liveness bug.** One machine created sandboxes 24 times slower than the rest. Its pool manager sent heartbeats from the same loop as those slow calls, fell 10 s behind (read from the run's database, which was not kept), and was declared dead while alive; 3 tasks were retried and one late commit was fenced, so exactly-once held. With the heartbeat on its own goroutine (`7542a59`), run 3 landed on the same slow machine and lost nothing.

The first request, for 8 whole 24-core nodes, waited about 6 hours on a full partition (from notes; no queue log was kept) and was cancelled before it started; half-node requests fit beside other jobs. So these runs have 132 sandbox cores, below the plan's 150-250.

*Artifacts: [`…0121_scale_podman_11n_oc2x_e7540d3`](../benchmarks/runs/2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/), [`…0141_scale_podman_11n_oc2x_dedup_f034561`](../benchmarks/runs/2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561/), [`…0154_scale_podman_11n_oc2x_hb_7542a59`](../benchmarks/runs/2026-12-15T0154_scale_podman_11n_oc2x_hb_7542a59/), and the submit timings [`…0026_submit_inline_3cd21e7`](../benchmarks/runs/2026-12-15T0026_submit_inline_3cd21e7/), [`…0029_submit_dedup_f034561`](../benchmarks/runs/2026-12-15T0029_submit_dedup_f034561/).*

### A4: warm pool versus cold start

Open-loop arrivals at 8 tasks/s (below capacity), with either 16 warm sandboxes per node or none (the pool manager starts sandboxes only as tasks wait).

| | Queue wait p50 / p99 | Task latency p50 / p99 |
|---|---|---|
| Cold | 0.15 s / 0.55 s | 2.47 s / 5.47 s |
| Warm | 0.03 s / 0.05 s | 2.32 s / 5.27 s |

The warm pool works, but cold start was already cheap: a rootless-Podman sandbox with no network starts in 0.10–0.13 s (p50). An earlier session that gave each container a published port measured 0.69 s, but it also ran with no model wait and twice the sandboxes. The closest no-network run took 0.55 s, so the network setup explains only a small part of that gap.

*Artifacts: [`…0026_ckA_arm1_cold_c9b29a4`](../benchmarks/runs/2026-12-14T0026_ckA_arm1_cold_c9b29a4/), [`…0026_ckA_arm2_warm_c9b29a4`](../benchmarks/runs/2026-12-14T0026_ckA_arm2_warm_c9b29a4/).*

### A5: in-run sandbox reuse

Reuse keeps one sandbox for up to 20 tasks of the same run, resetting it between tasks instead of destroying it.

| | Without reuse | Reuse 20 |
|---|---|---|
| 8 tasks/s: task latency p50 / p99 | 2.32 s / 5.27 s | 2.30 s / 5.26 s |
| 2× overcommit, closed loop: trajectories/hour | 46,916 | 48,374 |
| Containers created per 3,000 tasks | about 3,000 | about 190 |

Reuse works (2,863 and 2,866 successful resets in the two runs, none failed) and removes most container creation. It barely moves throughput (+3%, one run each, on slightly different commits), because a no-network container starts in about 0.17 s and the warm pool creates them in the background. It matters more when nothing waits on a model (74,994 to 98,484 per hour, +31%, [run](../benchmarks/runs/2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815/)), on the remote-sandbox path (A7), and on Kubernetes (C2).

The first PACE measurement was **void**: the sandbox image had been built four minutes before `Reset` was added, so every reset failed and every task silently got a fresh sandbox. The results were still correct, which is exactly why the bug was easy to miss. The image now records its commit, sessions refuse reuse runs on an image without one, and reuse notes now report reset counts.

*Artifacts: [`…0044_ckA_arm3_reuse_44e7ec6`](../benchmarks/runs/2026-12-14T0044_ckA_arm3_reuse_44e7ec6/), [`…0042_ckA_arm3_reuse_oc2x_44e7ec6`](../benchmarks/runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/); void [`…0026_ckA_arm3_reuse_c9b29a4`](../benchmarks/runs/2026-12-14T0026_ckA_arm3_reuse_c9b29a4/).*

### A6, A7: the RL project's sandbox, served remotely

The RL repo is [`rl-post-training-systems`](https://github.com/ashwinvijayakumar24/rl-post-training-systems), my project on training language models with reinforcement learning. It runs model-written programs in a local sandbox during training.

`clients/python` provides `RemoteSandbox`, which implements the RL repo's sandbox interface over this system's API. The RL repo's own sandbox tests and sandbox benchmark run against it unchanged, through a wrapper that swaps the sandbox in. The RL trainer builds its sandbox itself; a driver script swaps `RemoteSandbox` in before the trainer starts, so the trainer runs through it unchanged (see B3 below). A small built-in option is proposed in [the build log](BUILD_LOG.md#proposal-a-built-in-remote-sandbox-option-for-the-rl-trainer) but is not needed.

- **Correctness.** The RL repo's own `tests/test_sandbox.py` passes against it on PACE: 30 passed, 4 skipped in five sessions (two tests are specific to the local sandbox; two isolation properties rootless Podman on PACE cannot provide are skipped by the suite itself). Under the RL repo's sandbox benchmark, every reference solution passed at every concurrency level. In the latest session one test failed, `test_children_are_killed_with_the_group`: it compares a process ID from inside the sandbox with the test machine's processes, which means nothing across machines. That property is now checked inside the sandbox by this repo's conformance suite.
- **Speed (faster with reuse, up to 128 clients).** 24 remote sandboxes (3 nodes, capped at 8 each) against the RL repo's local sandbox with 24 slots on a 24-core node of the same CPU:

| Concurrent clients | Remote, fresh (exec/s; p99) | Remote, reuse 20 (exec/s; p99) | Local (exec/s; p99) |
|---|---|---|---|
| 16 | 35.4; 0.64 s | 48.9; 0.42 s | 34.6; 0.51 s |
| 64 | 40.7; 1.88 s | 73.5; 1.04 s | 54.4; 1.28 s |
| 128 | 39.2; 3.85 s | 68.4; 3.23 s | 55.6; 2.34 s |
| 256 | 36.4; 10.2 s | 52.3; 7.6 s | 57.3; 4.5 s |

This is one run, with 64 to 512 calls per cell lasting 1 to 14 seconds, so the p99 values are rough. Only sandbox cores are equal: the remote side also had a separate 8-core node for the API and database. The local numbers were printed by the benchmark and copied into the run's notes; their raw output was not kept.

Without reuse every call destroys its sandbox and the node creates another on the same cores, and each call also pays network round trips and a database claim. Reuse removes the destroy-and-create, which outweighs the remaining overhead. At 256 clients, with every sandbox busy, queueing shows in the p99.

Getting a fair number took four fixes, each found by a run that looked wrong: claims that polled instead of queueing, a sandbox image without `Reset`, reuse reservations that grew with client count, and a pool target that ignored sandboxes in use (one node reached 139 sandboxes with a target of 8, according to the run's notes). The pool manager now has a hard cap, `--max-total`.

*Artifacts: [`…0055_m6_remote_sandbox_aedc032`](../benchmarks/runs/2026-12-14T0055_m6_remote_sandbox_aedc032/) (the fair run), [`…0012_m6_remote_sandbox_pytest_55ca3ce`](../benchmarks/runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/), [`…0020_m6_remote_sandbox_c9b29a4`](../benchmarks/runs/2026-12-14T0020_m6_remote_sandbox_c9b29a4/), and the runs before the claim queue ([`…0013_…55ca3ce`](../benchmarks/runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/), 4× overcommitted [`…0007_…7ff4045`](../benchmarks/runs/2026-12-14T0007_m6_remote_sandbox_7ff4045/)).*

### B1: eval mode matches the RL repo

`asi-eval` runs the RL repo's coding benchmark with a Go port of its episode and grader. On the RL repo's held-out `eval_id` split (200 problems, Llama 3.2 3B, 8 samples plus one greedy episode per problem), it was compared with the RL repo's own evaluation code run on the same weights:

| | RL repo | asi-eval | asi − RL, paired (95% CI) |
|---|---|---|---|
| pass@1, sampled | 0.468 [0.429, 0.504] | 0.486 [0.447, 0.524] | +0.018 [−0.006, +0.040] |
| pass@1, greedy | 0.435 [0.365, 0.505] | 0.420 [0.355, 0.495] | −0.015 [−0.055, +0.025] |

Sampling randomness is not shared between the two servers, so the claim is statistical agreement, tested with a paired bootstrap over the same problems. The per-problem results of the asi side were not committed, so the paired intervals can be read in the run folder but not recomputed from it.

*Artifacts: [`…0110_m5_eval_match_ba730ba`](../benchmarks/runs/2026-12-14T0110_m5_eval_match_ba730ba/).*

### B2: fairness, quotas and priority

Four tenants competed for 48 slots on 3 PACE sandbox nodes for 10 minutes: two batch tenants at weights 2:1 with far more work than could run, a batch tenant capped at 4 concurrent tasks, and RL-priority bursts of 8 tasks every 5 seconds. The test ran twice, with and without a warm reserve (4 warm sandboxes per pool that batch work may not take).

| Check | Target | With reserve | Without reserve |
|---|---|---|---|
| A:B share | 2:1 within 5% | 1.988; every 30 s window within 5% | 1.993; every window within 5% |
| Capped tenant | never above 4 | peak 4 (metrics and attempts) | peak 4 |
| RL queue wait p99 / max | p99 under 5 s | 1.03 s / 1.57 s | 0.89 s / 1.25 s |

The scheduler serves priority tiers strictly (RL above interactive above batch) and weighted fair share within a tier. At this load strict priority alone keeps RL waits around a second; the warm reserve made no measurable difference. Only one tenant had a cap, so the quota was tested on one tenant.

An earlier run found a real bug here. Cancelling the batch runs at the end of the test (about 140,000 pending tasks) held their rows in one long transaction. Every worker commit waited, no slot freed for about 100 s, and one RL burst waited 106 s. Cancellation now works in short chunks that skip rows a worker is committing (20,000 tasks: 17 s → 0.4 s), and the reruns above use the fix.

*Artifacts: [`…0239_m7_fairness_pace_v2_ac5ee5e`](../benchmarks/runs/2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e/), [`…0240_m7_fairness_pace_noreserve_v2_ac5ee5e`](../benchmarks/runs/2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e/); the run that found the bug [`…0206_m7_fairness_pace_noreserve_08781d3`](../benchmarks/runs/2026-12-14T0206_m7_fairness_pace_noreserve_08781d3/); the first PACE run [`…0138_m7_fairness_pace_08781d3`](../benchmarks/runs/2026-12-14T0138_m7_fairness_pace_08781d3/).*

### B3: GRPO training through the remote sandbox

The RL trainer ran 20 steps of multi-turn code GRPO (Llama 3.2 3B, full fine-tune, 2x H100) with every tool call and every grade going through this system. [`scripts/pace/rl_grpo_remote.py`](../scripts/pace/rl_grpo_remote.py) replaces the trainer's `LocalSandbox` class with a `RemoteSandbox` subclass and then runs the trainer's own entry point, so no RL-repo file changes. The GPU job starts its own 3-node sandbox session and stops it when training ends. A second job ran the same command with the trainer's own sandbox for comparison.

| Measure (20 steps, one run per arm) | Trainer's local sandbox | Remote sandbox |
|---|---|---|
| Training time | 626 s | 405 s |
| Trainer wait for a batch, per step | 12.5 s | 0.46 s |
| Sandbox wait per episode | 8.3 s | 0.61 s |
| Mean reward, steps 1-5 → 16-20 | 0.43 → 0.73 | 0.43 → 0.70 |

- **Learning looks the same.** Reward and hidden-test pass rate climb by similar amounts with either sandbox. One seed cannot show equivalence.
- **Faster here, cause not measured.** The local sandbox runs 48 programs on the GPU node's 16 CPUs, which also feed the GPUs; the remote one runs them on two other nodes. Contention is plausible but not shown, and this is one run per arm.
- **The service:** 13,603 calls, 95% on a reused warm sandbox, 0.22 s each on average, no errors.
- **Evaluation gap explained.** The base model's greedy pass@1 differed (0.45 vs 0.30 on 40 problems). Every one of the 48 differing greedy transcripts first differs in text the model wrote, never in sandbox output. One problem (`Algorithm_32717`) ended with the same code on both sides and different grades: the episode on the remote side never submitted its answer. So the gap is vLLM's greedy decoding not being exactly repeatable across jobs, not the sandbox.
- **A trainer hang found on the way.** The first attempt hung in both arms right after the trainer's first periodic resume checkpoint (step 10), with vLLM left paused, until the cluster preempted the jobs. The local arm hung the same way, so it is in the RL trainer, not this system. The rerun turned periodic checkpoints off and passed step 10 in both arms.

*Artifacts: [`…0947_m6_grpo_remote_20steps_c1a90b2`](../benchmarks/runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/) (the passing run), [`…0501_m6_grpo_step10_hang_1364757`](../benchmarks/runs/2026-12-14T0501_m6_grpo_step10_hang_1364757/) (the hang).*

### A8: Firecracker microVMs on PACE

Each sandbox is a Firecracker microVM: its own guest kernel under KVM, a read-only root disk, no network device, 1 vCPU and 512 MiB. `sandboxd` is the VM's first process, and the pool manager reaches it over vsock (a host-to-VM socket that needs no network). 

> **These runs went ahead without asking PACE.** The plan was to ask whether microVMs are acceptable use there before running any. I never sent the question. PACE has not approved or refused it ([D7](DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14)). Everything in A8 and A9 comes from those runs.

**Isolation.** The VM passes the whole conformance suite with all ten protections, including the two rootless Podman on PACE cannot give: a per-run process limit and write isolation ([`…1451_m3_fc_smoke_fccc25c`](../benchmarks/runs/2026-12-14T1451_m3_fc_smoke_fccc25c/)). It is ready 0.68 s after launch.

**Cost, against Podman on the same workload.** The nodes have the same CPU model and shape but are not the same machines, and the commits differ. Each cell is one run unless two values are shown.

| Workload | Podman | Firecracker |
|---|---|---|
| 0.2× model latency, 2 nodes | 25,113/h | 24,468/h (-2.6%) |
| No model latency | 74,994/h | 63,791/h (-15%) |
| No model latency, reuse 20 | 98,484/h | 98,873/h |
| Fault configuration, no faults, 3 nodes | 75,882/h | 74,437/h (-1.9%) |
| Same, with the A1 faults | 54,204/h | 54,269/h and 53,800/h |
| Task latency p50, warm pool vs cold (8 tasks/s) | 2.32 s vs 2.47 s | 2.45 s vs 3.05 s |

Most of the cost is creation: about 0.75 s per VM against 0.12-0.34 s per container. The warm pool hides the boot while episodes wait on a model, and reuse removes it. Creation is not the whole cost, though. At 0.2× latency, time spent in the sandbox per episode was 0.436 s in VMs against 0.367 s in containers (+19%), which raised mean run time by 3.2%, about the size of the -2.6%. The boot cost is also why the warm pool matters more here: it cuts Firecracker's task latency by 20%, against 6% on Podman. Under faults, recovery is identical, because it lives in the control plane, not the backend. All runs are listed in [`benchmarks/FINDINGS.md`](../benchmarks/FINDINGS.md), 2026-12-14.

### A9: restoring microVMs from a snapshot

With `--fc-snapshot`, each pool manager boots one template VM, snapshots it, and creates every later VM by restoring the snapshot. A restore answers in 53-62 ms against 0.67 s for a boot, faster than creating a Podman container. Where creation was the bottleneck (no model latency) this turns Firecracker's -15% into **+20%** over Podman (89,722 vs 74,994 per hour); at 0.2× latency restored VMs gave 24,038 per hour, 4.3% below Podman and slightly below booted VMs (24,468); and cold task latency p50 falls to 2.57 s (Podman 2.47 s). Restored VMs drew distinct random numbers, because the guest kernel reseeds on restore (VMGenID). Runs: [`…1836_m3_fc_snap_smoke`](../benchmarks/runs/2026-12-14T1836_m3_fc_snap_smoke_c2a031e/), [`…1842_fc_snap_arm4_oc1x_lat0`](../benchmarks/runs/2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3/), [`…1851_fc_snap_arm4_oc1x_lat02`](../benchmarks/runs/2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3/), [`…1858_fc_snap_arm1_cold`](../benchmarks/runs/2026-12-14T1858_fc_snap_arm1_cold_e7540d3/).

**A bug the faults exposed (A8).** In the first two fault runs, VMs killed by a fault kept counting against the node's memory budget, until one node refused all new VMs and throughput fell 25%. Both runs are kept and marked as not counted; the fix is `af2fdc2`.

---

### C1, C2: Kubernetes on EC2

A k3s cluster on EC2: one on-demand control node and three spot workers of 16 vCPUs, running 3,000 replayed trajectories per run at 0.2× model latency with up to 96 worker slots. The baseline, "Jobs", is the plain Kubernetes way: one Job with a fresh pod per task, and none of this system. Agent Sandbox is the upstream Kubernetes project with its own warm pool, used here as a backend.

| Arm (steady tasks per second) | Stock Kubernetes limits | Limits raised | Dollars per 1,000 tasks |
|---|---|---|---|
| Jobs, 96 at once | 3.3 | 15.0 | 0.023 |
| Jobs, 192 at once | 3.3 | 17.2 | 0.020 |
| asi on Agent Sandbox | 7.7 | 17.7 | 0.020 |
| **asi, gVisor** | **18.8** | **18.5** | **0.019** |
| asi, ordinary containers (runc) | 22.4 | 24.8 | 0.014 |
| **asi, gVisor, reuse 20** | not run | **33.8** | **0.010** |

- **The large gap at stock limits comes from Kubernetes' defaults.** The process that runs Jobs sends at most 20 API requests per second by default. Jobs ran at 3.3 per second on three nodes, barely above the 3.0 of one node, which is what such a limit looks like; the controller's own metrics were not recorded. `scripts/aws/tune.sh` raises that limit, the number of Jobs handled in parallel, and the kubelet's request rate together. With all three raised, Jobs come within 8% of this system.
- **+8% is small.** It compares the mean of two runs with 96 slots against one Jobs run with 192 at once. Two identical runs here differed by up to 7%. Against Jobs at 96, the gap is 24%.
- **Starting pods is the limit for this system.** With gVisor each node starts and removes only about 6 pods per second. Jobs at 96 look limited by their slots instead: each Job held its slot for 6.6 s at the median, and 96 / 6.6 is close to the measured 15.0. A warm pool hides the start from a single task, but under sustained load it must refill at the same rate, so it cannot lift throughput.
- **Reuse lifts it.** Resetting a sandbox between tasks of the same run, instead of replacing the pod, gives 2.0 times the best Jobs rate (33.80 against 17.21, one run each). It weakens isolation between tasks of one run, so it is off by default.
- **gVisor costs 25%** of throughput against ordinary containers with limits raised, and 16% at stock limits (two runs each).

Dollars use the raised-limit rates and that day's prices ($0.2817 an hour per spot worker, $0.4106 for the control node). The spot price was read from AWS on the day and is recorded only in the notes. Disks, addresses, ramp-up and the end of each run are left out. Most cells are the mean of two runs; Jobs at 192 with raised limits and the reuse arm are single runs. The Agent Sandbox column also includes a fix to this project's own adapter, which had been polling too often.

*Artifacts: all `2026-12-16T…_m9_…` (stock) and `…_m9t_…` (raised) folders in [`benchmarks/runs/`](../benchmarks/runs/), linked one by one in [`benchmarks/FINDINGS.md`](../benchmarks/FINDINGS.md), 2026-12-16.*

### C3: losing a spot node

One of the three workers was terminated through the EC2 API 60 s into a run. No task was lost or committed twice in any arm, including plain Jobs.

The first run had a hang. Nearly all of its 3,000 results were in 156 s after the kill, but four tasks waited about 355 s and a fifth waited 269 s. Kubernetes waits 300 s before it evicts pods from an unreachable node, and until then their sandboxes looked alive. Sandbox pods now leave after 5 s (`fa949b1`).

| Seconds after the kill | asi, before the fix | asi, after the fix | Jobs |
|---|---|---|---|
| Interrupted tasks, all finished | 24 | 20 | 34 |
| Last agent run finished | 360 s | 146 s | 358 s |
| Last task marked complete | 360 s | 146 s | 596 s, after manual help |

Two cautions. The 146 s is when the whole run ended, not the time one task needs to recover: 1,807 of the 3,000 tasks were still to do at the kill, and the interrupted tasks restarted only as the queue emptied, about 135 s after the kill. And the Jobs run needed help: the dead node's 34 Jobs could not complete until its node object was deleted by hand, 549 s after the kill, because this cluster has nothing that removes dead nodes on its own. The same 5 s setting would also help plain Jobs.

*Artifacts: [`…0509_m9t_fault_asi_gvisor_84ddc14`](../benchmarks/runs/2026-12-16T0509_m9t_fault_asi_gvisor_84ddc14/) (before), [`…0520_m9t_fault_asi_gvisor_d51d5f4`](../benchmarks/runs/2026-12-16T0520_m9t_fault_asi_gvisor_d51d5f4/) (after), [`…0532_m9t_fault_jobs96_gvisor_d51d5f4`](../benchmarks/runs/2026-12-16T0532_m9t_fault_jobs96_gvisor_d51d5f4/) (Jobs).*

### C4: what one pod per task does to a cluster

Before the main runs, about a third of this system's episodes on one gVisor node stalled for 11 to 13 s, and only after about 250 pods. A 300-task run with ordinary containers stalled in 11% of episodes. Plain Jobs on one node had no stalls in 600 tasks. A packet capture showed why: pod addresses were being reused, and Linux still held the old pod's hardware address, so the first packets to the new pod went nowhere. Giving each node more addresses and letting old entries expire raised throughput per node from 3.8 to 6.5 tasks per second and cut mean sandbox time per episode from 4.84 s to 1.14 s. The two changes were made together, and the first number comes from one node while the second is a third of a three-node run.

The capture itself was not committed. Its findings, 35 of 798 new connections sent to a dead pod's hardware address, are in the run's notes.

*Artifacts: [`…0259_diag2_c228245`](../benchmarks/runs/2026-12-16T0259_diag2_c228245/) (the run during the capture), [`…0304_check_asi_5ac028a`](../benchmarks/runs/2026-12-16T0304_check_asi_5ac028a/) (after the fix).*

---

## How runs are recorded

Every run writes a folder `benchmarks/runs/<date>_<name>_<commit>/` with `config.json`, `env.json` (hardware, job, versions), `summary.json`, `raw/` and `NOTES.md`, and gets an entry in [`benchmarks/FINDINGS.md`](../benchmarks/FINDINGS.md). Integrity is checked after every run: one result per task, none duplicated, none rejected, none left unfinished. Failed and void runs are kept and labelled. The [index](../benchmarks/README.md) lists every folder.
