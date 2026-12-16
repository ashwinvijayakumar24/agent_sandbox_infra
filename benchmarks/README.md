# Benchmark runs

Every run is kept, including the ones that failed. This page lists all 113, grouped by experiment. [FINDINGS.md](FINDINGS.md) is the dated log of what each taught, and [RESULTS.md](../docs/RESULTS.md) explains the results and their codes (A1 to C4).

A run with no status is valid for what it measured. **Failed** runs did not finish or did not pass their check, **void** runs did not measure what they were meant to, and **superseded** runs were replaced by a better one.

## What is in a run folder

Names follow `<date>T<time>_<name>_<commit>`. `nogit` marks two early runs outside a git checkout. Times in names follow the clock of the machine that made the folder; `env.json` has the start time in UTC.

| File | Contents |
|---|---|
| `config.json` | The workload and settings |
| `env.json` | Commit, machine or job, CPU, memory, versions |
| `summary.json` | The computed numbers |
| `raw/tasks.jsonl` | One line per task: when it was created, assigned, started and finished, and its attempts |
| `raw/session/`, `raw/node*`, `*.log`, `*.metrics` | Logs and Prometheus metrics from each process |
| `raw/` in test runs | Test output, for example from `go test -json` or pytest |
| `NOTES.md` | What happened, anything odd, and whether the run counts. Written by hand |

Not every run has every file. `NOTES.md` files are not raw data: three have a dated correction at the end.

`specs/` holds the eval definition, and `checkpoints/` the milestone reviews.

## First replays and recordings (2026-12-13)

Recording 2,000 real RL episodes and checking that replaying them gives the same output.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-13T2110_m1_replay_local_e7ed9bb`](runs/2026-12-13T2110_m1_replay_local_e7ed9bb/) | Replay of synthetic episodes as plain processes |  |
| [`2026-12-13T2110_m1_replay_sandboxd_e7ed9bb`](runs/2026-12-13T2110_m1_replay_sandboxd_e7ed9bb/) | The same through the sandbox daemon |  |
| [`2026-12-13T2208_m0_record_rl_v1`](runs/2026-12-13T2208_m0_record_rl_v1/) | First recording | superseded by v2 |
| [`2026-12-13T2244_m0_record_rl_v2`](runs/2026-12-13T2244_m0_record_rl_v2/) | Second recording, the one later benchmarks use |  |
| [`2026-12-13T2234_m0_replay_rl_pace_local_nogit`](runs/2026-12-13T2234_m0_replay_rl_pace_local_nogit/) | First replay of v1 on PACE, plain processes | failed |
| [`2026-12-13T2236_m0_replay_rl_pace_sandboxd_nogit`](runs/2026-12-13T2236_m0_replay_rl_pace_sandboxd_nogit/) | First replay of v1 on PACE, sandbox daemon | failed |
| [`2026-12-13T2244_m0_replay_rl_pace_local_88dd11c`](runs/2026-12-13T2244_m0_replay_rl_pace_local_88dd11c/) | Second replay of v1, plain processes | failed |
| [`2026-12-13T2246_m0_replay_rl_pace_sandboxd_88dd11c`](runs/2026-12-13T2246_m0_replay_rl_pace_sandboxd_88dd11c/) | Second replay of v1, sandbox daemon | failed |
| [`2026-12-13T2259_m0_replay_rl_pace_local_1714d9a`](runs/2026-12-13T2259_m0_replay_rl_pace_local_1714d9a/) | Third replay of v1, plain processes: 3 explained mismatches |  |
| [`2026-12-13T2300_m0_replay_rl_pace_sandboxd_1714d9a`](runs/2026-12-13T2300_m0_replay_rl_pace_sandboxd_1714d9a/) | Third replay of v1, sandbox daemon: 3 explained mismatches |  |
| [`2026-12-13T2304_m0_replay_rl_pace_local_89211ac`](runs/2026-12-13T2304_m0_replay_rl_pace_local_89211ac/) | Replay of v2, plain processes: 1 mismatch, from a random program |  |
| [`2026-12-13T2305_m0_replay_rl_pace_sandboxd_89211ac`](runs/2026-12-13T2305_m0_replay_rl_pace_sandboxd_89211ac/) | Replay of v2, sandbox daemon: no mismatches |  |

## Sandbox protections and cluster probes

The conformance suite tries to break out of a sandbox and reports what is enforced.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-13T2138_pace_probe_m0_5ce5790`](runs/2026-12-13T2138_pace_probe_m0_5ce5790/) | What a PACE compute node allows |  |
| [`2026-12-13T2112_m1_conformance_e7ed9bb`](runs/2026-12-13T2112_m1_conformance_e7ed9bb/) | Conformance on a laptop: processes, daemon, Docker |  |
| [`2026-12-13T2240_m8_conformance_k8s_55e0e8c`](runs/2026-12-13T2240_m8_conformance_k8s_55e0e8c/) | Conformance on laptop Kubernetes, with and without gVisor |  |
| [`2026-12-14T1530_m8_conformance_k8s_reset_43638da`](runs/2026-12-14T1530_m8_conformance_k8s_reset_43638da/) | The same after the reset fix; the first gVisor attempt is kept too |  |
| [`2026-12-16T0155_m9_conformance_ec2_e0807a0`](runs/2026-12-16T0155_m9_conformance_ec2_e0807a0/) | Conformance on EC2. Under gVisor a fork bomb is contained but ends its own sandbox | partly passed |

## Control plane on a laptop

| Run | What it is | Status |
|---|---|---|
| [`2026-12-13T2125_m2_chaos_laptop_1601b35`](runs/2026-12-13T2125_m2_chaos_laptop_1601b35/) | 1,000 tasks while workers and the scheduler are killed |  |
| [`2026-12-13T2131_m2_docker_backend_5ce13d0`](runs/2026-12-13T2131_m2_docker_backend_5ce13d0/) | The same control plane on Docker |  |
| [`2026-12-13T2206_m4_laptop_docker_reuse0_89211ac`](runs/2026-12-13T2206_m4_laptop_docker_reuse0_89211ac/) | Fresh sandbox per task |  |
| [`2026-12-13T2206_m4_laptop_docker_reuse20_89211ac`](runs/2026-12-13T2206_m4_laptop_docker_reuse20_89211ac/) | Each sandbox reused up to 20 times |  |
| [`2026-12-13T2211_m4_laptop_docker_autosize_8e2fa51`](runs/2026-12-13T2211_m4_laptop_docker_autosize_8e2fa51/) | Pool that sizes itself |  |
| [`2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5`](runs/2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5/) | Laptop Kubernetes while 20% of sandbox pods are deleted every 10 s |  |
| [`2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5`](runs/2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5/) | 300 tasks on Kubernetes with gVisor |  |
| [`2026-12-13T2239_m8_replay_docker_ab164d5`](runs/2026-12-13T2239_m8_replay_docker_ab164d5/) | The same 300 tasks on Docker |  |
| [`2026-12-15T0026_submit_inline_3cd21e7`](runs/2026-12-15T0026_submit_inline_3cd21e7/) | Submitting 50,000 tasks, before the fix |  |
| [`2026-12-15T0029_submit_dedup_f034561`](runs/2026-12-15T0029_submit_dedup_f034561/) | Submitting 50,000 tasks, after the fix |  |

## Fault tolerance on PACE (A1, A2, A8)

| Run | What it is | Status |
|---|---|---|
| [`2026-12-13T2316_m25_podman_3node_af37c92`](runs/2026-12-13T2316_m25_podman_3node_af37c92/) | First three-node session, no faults |  |
| [`2026-12-13T2316_m4_pace_faults_FAILED_af37c92`](runs/2026-12-13T2316_m4_pace_faults_FAILED_af37c92/) | First fault session, stalled on two bugs | failed |
| [`2026-12-13T2351_m4_pace_faults_0dd3cf7`](runs/2026-12-13T2351_m4_pace_faults_0dd3cf7/) | **The fault run behind A1 and A2** |  |
| [`2026-12-14T1516_fc_m4_pace_faults_fccc25c`](runs/2026-12-14T1516_fc_m4_pace_faults_fccc25c/) | Firecracker under faults, first attempt | throughput not valid (memory-budget bug) |
| [`2026-12-14T1547_fc_m4_pace_faults_21f811e`](runs/2026-12-14T1547_fc_m4_pace_faults_21f811e/) | Firecracker under faults, second attempt | throughput not valid (memory-budget bug) |
| [`2026-12-14T1535_fc_m4_nofaults_21f811e`](runs/2026-12-14T1535_fc_m4_nofaults_21f811e/) | Firecracker, same setup without faults |  |
| [`2026-12-14T1540_podman_m4_nofaults_21f811e`](runs/2026-12-14T1540_podman_m4_nofaults_21f811e/) | Podman, same setup without faults |  |
| [`2026-12-14T1600_fc_m4_pace_faults_af2fdc2`](runs/2026-12-14T1600_fc_m4_pace_faults_af2fdc2/) | Firecracker under faults after the fix, run 1 |  |
| [`2026-12-14T1608_fc_m4_pace_faults_af2fdc2`](runs/2026-12-14T1608_fc_m4_pace_faults_af2fdc2/) | Firecracker under faults after the fix, run 2 |  |

## Warm pool, reuse and cores on PACE (A3, A4, A5)

`oc2x` means 2 sandboxes per core, and `lat0` means no model wait.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-14T0026_ckA_arm1_cold_c9b29a4`](runs/2026-12-14T0026_ckA_arm1_cold_c9b29a4/) | Cold start, 8 tasks per second |  |
| [`2026-12-14T0026_ckA_arm2_warm_c9b29a4`](runs/2026-12-14T0026_ckA_arm2_warm_c9b29a4/) | Warm pool, 8 tasks per second |  |
| [`2026-12-14T0026_ckA_arm3_reuse_c9b29a4`](runs/2026-12-14T0026_ckA_arm3_reuse_c9b29a4/) | Reuse, on an image without the reset call | void |
| [`2026-12-14T0044_ckA_arm3_reuse_44e7ec6`](runs/2026-12-14T0044_ckA_arm3_reuse_44e7ec6/) | Reuse, 8 tasks per second |  |
| [`2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6`](runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/) | Reuse with 2 sandboxes per core |  |
| [`2026-12-14T0027_ckA_arm5_oc1x_c9b29a4`](runs/2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/) | 1 sandbox per core |  |
| [`2026-12-14T0012_ckA_arm5_oc2x_7ff4045`](runs/2026-12-14T0012_ckA_arm5_oc2x_7ff4045/) | 2 sandboxes per core |  |
| [`2026-12-14T0010_ckA_arm5_oc4x_7ff4045`](runs/2026-12-14T0010_ckA_arm5_oc4x_7ff4045/) | 4 sandboxes per core |  |
| [`2026-12-14T1026_ckA_arm5_oc1x_lat0_d818815`](runs/2026-12-14T1026_ckA_arm5_oc1x_lat0_d818815/) | 1 per core, no model wait |  |
| [`2026-12-14T1026_ckA_arm5_oc2x_lat0_d818815`](runs/2026-12-14T1026_ckA_arm5_oc2x_lat0_d818815/) | 2 per core, no model wait |  |
| [`2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815`](runs/2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815/) | 1 per core, no model wait, with reuse |  |

## 50,000 tasks on PACE (A10)

| Run | What it is | Status |
|---|---|---|
| [`2026-12-15T0121_scale_podman_11n_oc2x_e7540d3`](runs/2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/) | Run 1: found the 76 s submit |  |
| [`2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561`](runs/2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561/) | Run 2: submit fixed; found the false node death |  |
| [`2026-12-15T0154_scale_podman_11n_oc2x_hb_7542a59`](runs/2026-12-15T0154_scale_podman_11n_oc2x_hb_7542a59/) | Run 3: both fixed |  |

## Firecracker microVMs on PACE (A8, A9)

These ran without asking PACE first ([D7](../docs/DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14)). The fault runs are in their own section above.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-14T1446_m3_fc_smoke_2ccf06c`](runs/2026-12-14T1446_m3_fc_smoke_2ccf06c/) | First boot, from uncommitted code | superseded by the next run |
| [`2026-12-14T1451_m3_fc_smoke_fccc25c`](runs/2026-12-14T1451_m3_fc_smoke_fccc25c/) | First boot, clean commit: all ten protections |  |
| [`2026-12-14T1500_fc_arm4_oc1x_lat02_fccc25c`](runs/2026-12-14T1500_fc_arm4_oc1x_lat02_fccc25c/) | Throughput, 0.2× model wait |  |
| [`2026-12-14T1455_fc_arm4_oc1x_lat0_fccc25c`](runs/2026-12-14T1455_fc_arm4_oc1x_lat0_fccc25c/) | Throughput, no model wait |  |
| [`2026-12-14T1504_fc_arm4_oc1x_lat0_reuse_fccc25c`](runs/2026-12-14T1504_fc_arm4_oc1x_lat0_reuse_fccc25c/) | No model wait, with reuse |  |
| [`2026-12-14T1523_fc_arm1_cold_fccc25c`](runs/2026-12-14T1523_fc_arm1_cold_fccc25c/) | Cold start |  |
| [`2026-12-14T1530_fc_arm2_warm_21f811e`](runs/2026-12-14T1530_fc_arm2_warm_21f811e/) | Warm pool |  |
| [`2026-12-14T1836_m3_fc_snap_smoke_c2a031e`](runs/2026-12-14T1836_m3_fc_snap_smoke_c2a031e/) | Restoring VMs from a snapshot: first test |  |
| [`2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3`](runs/2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3/) | Snapshots, no model wait |  |
| [`2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3`](runs/2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3/) | Snapshots, 0.2× model wait |  |
| [`2026-12-14T1858_fc_snap_arm1_cold_e7540d3`](runs/2026-12-14T1858_fc_snap_arm1_cold_e7540d3/) | Snapshots, cold start |  |

## Evals, RL and fairness (A6, A7, B1, B2, B3)

| Run | What it is | Status |
|---|---|---|
| [`2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce`](runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/) | The RL project's sandbox tests against the remote sandbox |  |
| [`2026-12-14T0007_m6_remote_sandbox_7ff4045`](runs/2026-12-14T0007_m6_remote_sandbox_7ff4045/) | Remote sandbox benchmark with 4 sandboxes per core | not the fair comparison |
| [`2026-12-14T0013_m6_remote_sandbox_55ca3ce`](runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/) | Before calls were queued in order | superseded |
| [`2026-12-14T0020_m6_remote_sandbox_c9b29a4`](runs/2026-12-14T0020_m6_remote_sandbox_c9b29a4/) | With the queue | reuse part void |
| [`2026-12-14T0038_m6_remote_sandbox_44e7ec6`](runs/2026-12-14T0038_m6_remote_sandbox_44e7ec6/) | With working reuse | reuse part void (too many sandboxes) |
| [`2026-12-14T0049_m6_remote_sandbox_ba279da`](runs/2026-12-14T0049_m6_remote_sandbox_ba279da/) | With bounded reservations | reuse part void (too many sandboxes) |
| [`2026-12-14T0055_m6_remote_sandbox_aedc032`](runs/2026-12-14T0055_m6_remote_sandbox_aedc032/) | **The fair comparison behind A7** |  |
| [`2026-12-14T0110_m5_eval_match_ba730ba`](runs/2026-12-14T0110_m5_eval_match_ba730ba/) | **Eval match behind B1** |  |
| [`2026-12-13T2303_m7_fairness_laptop_process_03190ab`](runs/2026-12-13T2303_m7_fairness_laptop_process_03190ab/) | Fairness on a laptop |  |
| [`2026-12-14T0138_m7_fairness_pace_08781d3`](runs/2026-12-14T0138_m7_fairness_pace_08781d3/) | Fairness on PACE, first run |  |
| [`2026-12-14T0206_m7_fairness_pace_noreserve_08781d3`](runs/2026-12-14T0206_m7_fairness_pace_noreserve_08781d3/) | Without the warm reserve; found the 100 s cancel stall | waiting times superseded |
| [`2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e`](runs/2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e/) | **Fairness after the fix, with the reserve (B2)** |  |
| [`2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e`](runs/2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e/) | **Fairness after the fix, without it (B2)** |  |
| [`2026-12-14T0501_m6_grpo_step10_hang_1364757`](runs/2026-12-14T0501_m6_grpo_step10_hang_1364757/) | RL training, both sides hung at step 10 in the trainer | partial |
| [`2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2`](runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/) | **20 RL training steps (B3)** |  |

## Kubernetes on EC2: finding what was wrong (C4)

One worker node unless noted. Throughput in these runs does not count.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-16T0213_smoke_jobs_gvisor_e0807a0`](runs/2026-12-16T0213_smoke_jobs_gvisor_e0807a0/) | First test of plain Jobs, wrong Python version | not counted |
| [`2026-12-16T0215_smoke_asi_gvisor_e0807a0`](runs/2026-12-16T0215_smoke_asi_gvisor_e0807a0/) | First test of this system, wrong Python version | not counted |
| [`2026-12-16T0217_smoke_agent-sandbox_gvisor_e0807a0`](runs/2026-12-16T0217_smoke_agent-sandbox_gvisor_e0807a0/) | First test of Agent Sandbox, wrong Python version | not counted |
| [`2026-12-16T0218_smoke_asi_runc_e0807a0`](runs/2026-12-16T0218_smoke_asi_runc_e0807a0/) | First test without gVisor, wrong Python version | not counted |
| [`2026-12-16T0225_smoke2_asi_gvisor_c228245`](runs/2026-12-16T0225_smoke2_asi_gvisor_c228245/) | With the right Python version | not counted |
| [`2026-12-16T0229_tune_pool48_c228245`](runs/2026-12-16T0229_tune_pool48_c228245/) | 48 spare pods | diagnosis |
| [`2026-12-16T0232_tune_pool96_c228245`](runs/2026-12-16T0232_tune_pool96_c228245/) | 96 spare pods | diagnosis |
| [`2026-12-16T0236_prof_c228245`](runs/2026-12-16T0236_prof_c228245/) | While profiling the node | diagnosis |
| [`2026-12-16T0239_prof2_c228245`](runs/2026-12-16T0239_prof2_c228245/) | While profiling, again | diagnosis |
| [`2026-12-16T0242_tune_nodaemons_c228245`](runs/2026-12-16T0242_tune_nodaemons_c228245/) | With host services stopped | diagnosis |
| [`2026-12-16T0246_tune_jobs_c228245`](runs/2026-12-16T0246_tune_jobs_c228245/) | Plain Jobs on one node | diagnosis |
| [`2026-12-16T0259_diag2_c228245`](runs/2026-12-16T0259_diag2_c228245/) | During the packet capture | diagnosis |
| [`2026-12-16T0304_check_asi_5ac028a`](runs/2026-12-16T0304_check_asi_5ac028a/) | Three nodes after the fix | checks the fix |

## Kubernetes on EC2: default limits (`m9`, C1)

Two runs per setup. The four Jobs runs stopped at their 12-minute limit with about a fifth of their tasks unfinished, so they count for their rate only.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-16T0316_m9_jobs96_gvisor_5ac028a`](runs/2026-12-16T0316_m9_jobs96_gvisor_5ac028a/) | Plain Jobs, 96 at once |  |
| [`2026-12-16T0320_m9_asi_gvisor_5ac028a`](runs/2026-12-16T0320_m9_asi_gvisor_5ac028a/) | This system, gVisor |  |
| [`2026-12-16T0323_m9_asi_runc_5ac028a`](runs/2026-12-16T0323_m9_asi_runc_5ac028a/) | This system, ordinary containers |  |
| [`2026-12-16T0330_m9_agentsandbox_gvisor_5ac028a`](runs/2026-12-16T0330_m9_agentsandbox_gvisor_5ac028a/) | This system on Agent Sandbox |  |
| [`2026-12-16T0343_m9_jobs192_gvisor_5ac028a`](runs/2026-12-16T0343_m9_jobs192_gvisor_5ac028a/) | Plain Jobs, 192 at once |  |
| [`2026-12-16T0350_m9_agentsandbox_gvisor_5ac028a`](runs/2026-12-16T0350_m9_agentsandbox_gvisor_5ac028a/) | This system on Agent Sandbox |  |
| [`2026-12-16T0404_m9_jobs192_gvisor_5ac028a`](runs/2026-12-16T0404_m9_jobs192_gvisor_5ac028a/) | Plain Jobs, 192 at once |  |
| [`2026-12-16T0417_m9_jobs96_gvisor_5ac028a`](runs/2026-12-16T0417_m9_jobs96_gvisor_5ac028a/) | Plain Jobs, 96 at once |  |
| [`2026-12-16T0420_m9_asi_gvisor_5ac028a`](runs/2026-12-16T0420_m9_asi_gvisor_5ac028a/) | This system, gVisor |  |
| [`2026-12-16T0423_m9_asi_runc_5ac028a`](runs/2026-12-16T0423_m9_asi_runc_5ac028a/) | This system, ordinary containers |  |

## Kubernetes on EC2: raised limits (`m9t`, C1, C2)

These are the runs behind the published comparison.

| Run | What it is | Status |
|---|---|---|
| [`2026-12-16T0428_m9t_asi_runc_84ddc14`](runs/2026-12-16T0428_m9t_asi_runc_84ddc14/) | This system, ordinary containers |  |
| [`2026-12-16T0432_m9t_jobs96_gvisor_84ddc14`](runs/2026-12-16T0432_m9t_jobs96_gvisor_84ddc14/) | Plain Jobs, 96 at once |  |
| [`2026-12-16T0436_m9t_agentsandbox_gvisor_84ddc14`](runs/2026-12-16T0436_m9t_agentsandbox_gvisor_84ddc14/) | This system on Agent Sandbox |  |
| [`2026-12-16T0439_m9t_asi_gvisor_84ddc14`](runs/2026-12-16T0439_m9t_asi_gvisor_84ddc14/) | This system, gVisor |  |
| [`2026-12-16T0442_m9t_jobs192_gvisor_84ddc14`](runs/2026-12-16T0442_m9t_jobs192_gvisor_84ddc14/) | Plain Jobs, 192 at once |  |
| [`2026-12-16T0447_m9t_asi_gvisor_84ddc14`](runs/2026-12-16T0447_m9t_asi_gvisor_84ddc14/) | This system, gVisor |  |
| [`2026-12-16T0450_m9t_agentsandbox_gvisor_84ddc14`](runs/2026-12-16T0450_m9t_agentsandbox_gvisor_84ddc14/) | This system on Agent Sandbox |  |
| [`2026-12-16T0454_m9t_jobs96_gvisor_84ddc14`](runs/2026-12-16T0454_m9t_jobs96_gvisor_84ddc14/) | Plain Jobs, 96 at once |  |
| [`2026-12-16T0457_m9t_asi_runc_84ddc14`](runs/2026-12-16T0457_m9t_asi_runc_84ddc14/) | This system, ordinary containers |  |
| [`2026-12-16T0501_m9t_asi_gvisor_qps5_84ddc14`](runs/2026-12-16T0501_m9t_asi_gvisor_qps5_84ddc14/) | This system limited to 5 requests per second by hand |  |
| [`2026-12-16T0516_m9t_asi_gvisor_reuse20_d51d5f4`](runs/2026-12-16T0516_m9t_asi_gvisor_reuse20_d51d5f4/) | This system, reuse up to 20 times |  |

## Kubernetes on EC2: losing a machine (C3)

| Run | What it is | Status |
|---|---|---|
| [`2026-12-16T0509_m9t_fault_asi_gvisor_84ddc14`](runs/2026-12-16T0509_m9t_fault_asi_gvisor_84ddc14/) | This system, before the fix: five tasks hung |  |
| [`2026-12-16T0520_m9t_fault_asi_gvisor_d51d5f4`](runs/2026-12-16T0520_m9t_fault_asi_gvisor_d51d5f4/) | This system, after the fix |  |
| [`2026-12-16T0532_m9t_fault_jobs96_gvisor_d51d5f4`](runs/2026-12-16T0532_m9t_fault_jobs96_gvisor_d51d5f4/) | Plain Jobs; the dead node was removed by hand |  |

## Names that can confuse

- **Arm numbers.** Plan arm 9 is gVisor's comparison with ordinary containers and arm 10 is Agent Sandbox. The notes of the EC2 runs swap these two. Folder names say which is which.
- **`PLAN.md`** in older text is now [`docs/PLAN.md`](../docs/PLAN.md), and "README A1" means [`docs/RESULTS.md`](../docs/RESULTS.md) A1.

## Commit IDs

A run folder's name ends with the ID of the commit that was running, and `env.json` and the notes cite commits too.

The git history was rewritten on 2026-12-16, which gave every commit a new ID. The rewrite removed an automatic co-author line from the commit messages. It also removed two kinds of file from old versions: the `dsn` files, which held connection strings for temporary databases that no longer exist, and a draft email. No code, result, date or commit order changed.

Files and folder names keep the original IDs, because they record what was really run. To find one in today's history, look it up in [COMMIT_MAP.tsv](COMMIT_MAP.tsv), which lists the old and new ID of every commit cited in this repo. For example:

```bash
grep ^7542a59 benchmarks/COMMIT_MAP.tsv
```

IDs inside commit messages were updated by the rewrite. A few IDs in the notes belong to the [RL project](https://github.com/ashwinvijayakumar24/rl-post-training-systems) and are not in the map.
