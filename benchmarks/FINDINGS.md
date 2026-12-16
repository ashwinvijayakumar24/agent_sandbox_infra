# Findings

An append-only log with one dated entry per benchmark or measurement run, including failed and aborted runs. Each entry gives the question, the headline numbers, what was learned, and a link to the run folder under `benchmarks/runs/`. Entries are never deleted; a wrong conclusion is corrected by a later entry.

Codes such as A4 or C1 are sections of [`docs/RESULTS.md`](../docs/RESULTS.md); entries written before 2026-12-16 call them README claims. The milestones (M0 to M9) and arms come from the [original plan](../docs/PLAN.md), and the [build log](../docs/BUILD_LOG.md) explains them. The [index](README.md) lists every run folder.

## 2026-12-13: PACE compute-node capability probe

- **Question:** can an `embers` CPU job run microVMs, containers, or Kubernetes?
- **Run:** Slurm job 17101468, node atl1-1-02-002-27-2, 4 CPUs, 187 GB node memory.
- **Results:** `/dev/kvm` read-write; unprivileged user and network namespaces work; the job's cgroup directory is root-owned and not writable; rootless Podman failed because `XDG_RUNTIME_DIR` was unset; outbound HTTPS to PyPI returned 200.
- **Learned:** Firecracker is possible on PACE; Kubernetes is not. This fixed the two-backend design (`docs/DECISIONS.md` D1).

## 2026-12-13: PACE two-node probe (M0)

- **Question:** do cross-node networking, local disk and rootless Podman work in `embers` CPU jobs?
- **Run:** [`2026-12-13T2138_pace_probe_m0_5ce5790`](runs/2026-12-13T2138_pace_probe_m0_5ce5790/), Slurm job 17120845, two Xeon Gold 6226 nodes.
- **Results:** cross-node TCP connects in 1.85 ms and streams 9.87 Gbit/s; `/tmp` is 1.4 TB local scratch; rootless Podman works once `XDG_RUNTIME_DIR` is set, using a single-UID mapping because there are no subuid entries.
- **Learned:** a multi-node session with the control plane on node 0 is viable. Podman gives a container backend on PACE that does not depend on PACE accepting microVMs, so it is used as the first real PACE backend (`docs/DECISIONS.md` D4) and as the runc arm of arm 4 later.

## 2026-12-13: M1 conformance matrix and sandboxd replay smoke

- **Question:** does `sandboxd` behave like the local executor, and does it enforce what it claims?
- **Runs:** [conformance](runs/2026-12-13T2112_m1_conformance_e7ed9bb/), [replay on local](runs/2026-12-13T2110_m1_replay_local_e7ed9bb/), [replay on sandboxd in Docker](runs/2026-12-13T2110_m1_replay_sandboxd_e7ed9bb/).
- **Results:** every portable check passes on all three executors. In Docker, `sandboxd` also enforces memory limits and write isolation (commands run as an unprivileged user). Process limits are not claimed in Docker because its cgroup mount is read-only. Replaying 300 synthetic episodes gave 0 mismatches and 0 errors on both executors. Median sandbox call: 35 ms on the macOS local executor, 6.6 ms inside the Linux container (p99 is the 2 s adversarial timeouts in both).
- **Learned:** traces recorded on macOS replay identically on Linux. Process creation on macOS is about 5 times slower than in a Linux container, so laptop timings must never be quoted as sandbox overhead; only Linux numbers count.

## 2026-12-13: M2 chaos test, 1,000 tasks under injected faults (laptop)

- **Question:** does the lease, heartbeat, reaper and fencing protocol give exactly one result per task when workers, the scheduler leader, sandboxes and a node agent are killed mid-run?
- **Run:** [`2026-12-13T2125_m2_chaos_laptop_1601b35`](runs/2026-12-13T2125_m2_chaos_laptop_1601b35/).
- **Results:** 1,000/1,000 tasks succeeded with 1,000 result rows and 0 duplicates. Faults: 4 worker kills, 1 leader kill, 6 `sandboxd` kills, 1 pool-manager kill. 100 tasks were hit by a fault; all 100 recovered. An earlier unrecorded run of the same test also rejected one stale commit through the fencing check.
- **Learned:** the M2 "done when" check holds on the laptop. Queue wait dominates task latency here (p50 18 s of 22 s) because 1,000 tasks were submitted at once into 64 worker slots; that is expected for a batch and is not a scheduler cost. The same test now runs in CI at 200 tasks on every push.

## 2026-12-13: M2 on the Docker backend, and a reconciliation race (laptop)

- **Question:** does the control plane run cleanly on real containers, and where is the bottleneck?
- **Run:** [`2026-12-13T2131_m2_docker_backend_5ce13d0`](runs/2026-12-13T2131_m2_docker_backend_5ce13d0/).
- **Results:** 300/300 tasks succeeded with 0 infra failures. Container creation p50 is 1.55 s against a task run time p50 of 0.12 s, so pool refill bounds throughput at about 13,000 trajectories per hour.
- **Learned:** two pool-manager bugs, both fixed with tests. (1) Reconciliation listed containers before reading rows, so a sandbox turning warm in between looked "vanished" and its attempt was failed: 8 of 308 attempts in the first try. (2) Shutdown leaked containers that were still being created. Fresh-container-per-task is expensive on Docker; that is the cost Firecracker snapshots (M3) target.

## 2026-12-13: in-run sandbox reuse removes the container-creation bottleneck (laptop, Docker)

- **Question:** how much of the per-task cost is sandbox creation, and what does in-run reuse (PLAN.md section 2.5, arm 3) buy?
- **Runs:** [`2026-12-13T2206_m4_laptop_docker_reuse0_89211ac`](runs/2026-12-13T2206_m4_laptop_docker_reuse0_89211ac/) (fresh sandbox per task) and [`2026-12-13T2206_m4_laptop_docker_reuse20_89211ac`](runs/2026-12-13T2206_m4_laptop_docker_reuse20_89211ac/) (one sandbox serves up to 20 tasks of the run).
- **Results:** throughput went from about 10,600 to about 84,500 trajectories per hour (8.0×); queue wait p50 from 60 s to 5 s; task run time unchanged at 0.12 s; 0 observation mismatches in both. 24 containers served all 300 tasks.
- **Learned:** with short tasks, creating sandboxes is the whole bottleneck (section 3.4's first hypothesis holds on Docker). Reuse fixes throughput at the cost of weaker isolation within a run, so it stays opt-in and per run. A warm pool sized to the claim rate, or Firecracker snapshot restore, are the ways to get there without reuse.

## 2026-12-13: replaying 2,000 real RL episodes on PACE (M0 validation)

- **Question:** do recorded RL episodes replay with identical observations, so replay can be trusted as a benchmark workload and as a sandbox correctness check?
- **Runs:** recordings [`2026-12-13T2208_m0_record_rl_v1`](runs/2026-12-13T2208_m0_record_rl_v1/) and [`2026-12-13T2244_m0_record_rl_v2`](runs/2026-12-13T2244_m0_record_rl_v2/); replays [`2234`](runs/2026-12-13T2234_m0_replay_rl_pace_local_nogit/), [`2244`](runs/2026-12-13T2244_m0_replay_rl_pace_local_88dd11c/), [`2259`](runs/2026-12-13T2259_m0_replay_rl_pace_local_1714d9a/) (v1 traces, each with a `sandboxd` twin) and the final [`2304 local`](runs/2026-12-13T2304_m0_replay_rl_pace_local_89211ac/) / [`2305 sandboxd`](runs/2026-12-13T2305_m0_replay_rl_pace_sandboxd_89211ac/) (v2 traces).
- **Results:** the first replay had 14 mismatches in 6,218 steps. After the fixes below, the v2 traces (6,327 steps) replay with 0 mismatches through `sandboxd` and 1 in process, plus 2 steps correctly classified as nondeterministic programs. In-process and `sandboxd` replays agreed at every stage.
- **Learned:** every mismatch came from the programs or the environment, never from the sandbox. Three causes: (1) the standard-library path in tracebacks differs because the RL repo runs `realpath(sys.executable)` and PACE storage is a symlink, so normalization now maps any Python library path to `<PYLIB>`; (2) object memory addresses differ between machines, now mapped to `0x<ADDR>`; (3) some programs are genuinely nondeterministic (printing sets under hash randomization, or using `random`), which replay now detects by rerunning a mismatching step. A side finding for the RL repo: for at least one problem the same code passed in one run and failed in another, so a small part of its reward signal is noise from set ordering.

## 2026-12-13: adaptive pool sizing (laptop, Docker)

- **Question:** does the section 2.5 sizing rule (claim rate × p90 create time × 1.5, growing while tasks wait) track demand?
- **Run:** [`2026-12-13T2211_m4_laptop_docker_autosize_8e2fa51`](runs/2026-12-13T2211_m4_laptop_docker_autosize_8e2fa51/).
- **Results:** the target went 2 → 40 in seven 2-second steps while tasks were pending, and decayed 40 → 12 after the queue emptied. 300/300 succeeded, 0 mismatches, about 17,000 trajectories per hour at 1× model latency.
- **Learned:** sizing works, but with a burst arrival the limit is how fast the backend can create sandboxes (about 4 per second on Docker Desktop), so creation speed (or reuse, or snapshots) decides burst latency. The growth rule is needed because the claim rate alone can never exceed what a too-small pool allows.

## 2026-12-13: first multi-node PACE session on rootless Podman (M2.5)

- **Question:** does the control plane run across PACE nodes, with Postgres on one node and Podman sandboxes on others, and keep exactly one result per task?
- **Run:** [`2026-12-13T2316_m25_podman_3node_af37c92`](runs/2026-12-13T2316_m25_podman_3node_af37c92/).
- **Results:** 3,000/3,000 results, 0 duplicates, 0 infrastructure failures, about 65,700 trajectories per hour on 2 sandbox nodes with 8 cores each. Podman container creation p50 0.69 s. 7 observation mismatches, 5 of them known nondeterministic programs and 1 episode still to explain.
- **Learned:** the M2.5 path works on PACE without Firecracker. Rootless Podman needs node-local storage and `ignore_chown_errors`, and cannot enforce memory or process limits there. Fresh-container-per-task throughput is bounded by creation, as on the laptop. The session script had a shutdown-order bug (database stopped before the sandbox nodes finished), now fixed.

## 2026-12-13: M8 gVisor on kind on Apple Silicon

- **Question:** can gVisor run in kind's node containers on an Apple Silicon Mac with Docker Desktop, or must the Kubernetes backend fall back to runc?
- **Run:** no run folder; `scripts/kind/install-gvisor.sh` and `scripts/kind/check-gvisor.sh` on kind v0.32.0 (node image v1.36.1, containerd 2.3.1), Docker Desktop 28.5.1 (linuxkit kernel 6.11.11, arm64).
- **Results:** it works. gVisor release 20261207.4 for aarch64 runs pods with `runtimeClassName: gvisor`; inside, `uname` reports `4.19.0-gvisor` and `dmesg` shows gVisor's boot lines. Two install details were needed: releases now ship one tarball (`gvisor.tar.bz2` with a SHA-512 file) rather than loose `runsc` binaries, and `runsc` needs its `gvisor-bin` helper directory (for example `gvisor_sentry`) next to it.
- **Learned:** the laptop can run the real isolation tier, so the Kubernetes backend keeps gVisor rather than runc. `kubectl port-forward` does not reach a gVisor pod's listeners, because gVisor has its own network stack, so tests reach sandboxes from inside the cluster.

## 2026-12-13: M8 conformance suite against sandbox pods (runc and gVisor)

- **Question:** does a sandbox pod pass the conformance suite, including the Kubernetes checks (outbound connections blocked by NetworkPolicy, no service-account token)?
- **Run:** [`2026-12-13T2240_m8_conformance_k8s_55e0e8c`](runs/2026-12-13T2240_m8_conformance_k8s_55e0e8c/).
- **Results:** every check passes under both runc and gVisor, including `no_network`, `no_service_account_token`, `fs_write_isolation` (read-only root filesystem), and memory and CPU limits. The kubelet's per-pod PID limit (512) stops a fork loop at 500 children under runc. Under gVisor it does not map one-to-one: `fork` fails with `ENOMEM` after about 228 children and then the gVisor kernel process exits, so the pod fails. The host is unaffected. Two attempts did not count: one where my script reused the runner pod's name while it was still being deleted (the runner was killed, exit 137), and one runc attempt that exposed the bug below.
- **Learned:** sandboxd was PID 1 in the pod and did not reap orphaned processes, so zombies kept holding PIDs until the pod limit was reached. Pods now share their process namespace, which makes the pause container PID 1 and reaps them. Under gVisor a fork bomb costs the sandbox rather than just the fork; that is safe here, because a failed pod is replaced and its task retried.

## 2026-12-13: M8 chaos test on kind, 20% of sandbox pods deleted every 10 s

- **Question:** with the control plane and gVisor sandboxes on Kubernetes, does every task still get exactly one result when sandbox pods are deleted mid-run?
- **Run:** [`2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5`](runs/2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5/).
- **Results:** 1,000/1,000 tasks succeeded with 1,000 results and 0 duplicates. 15 rounds deleted 60 pods, 37 of them claimed. 13 attempts failed for infrastructure reasons and all 12 affected tasks recovered; the fencing check rejected 2 stale commits.
- **Learned:** the M8 chaos "done when" check holds. Most deleted claimed pods were warm sandboxes not yet in use, so reconciliation absorbed them without touching a task.

## 2026-12-13: M8 replay equivalence, Docker backend versus Kubernetes backend

- **Question:** does the same replay run produce the same results on the Docker backend and the Kubernetes backend?
- **Runs:** [Kubernetes, gVisor](runs/2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5/) and [Docker, runc](runs/2026-12-13T2239_m8_replay_docker_ab164d5/).
- **Results:** 300/300 tasks succeeded on each, with 515 steps compared and 0 mismatches on each, and all 300 task outputs identical between the two. Task run time p50 is 0.20 s under gVisor against 0.075 s under runc. Throughput was higher on Kubernetes (about 27,400 against 16,400 per hour) because claiming a running pod is faster than creating a container, although the two setups were not sized identically.
- **Learned:** the M8 equivalence check holds. gVisor's system-call interception roughly triples the time of a short Python program on this laptop; that is the isolation cost to quote, not the pool's.

## 2026-12-13: first PACE fault-injection session failed (two bugs)

- **Run:** [`2026-12-13T2316_m4_pace_faults_FAILED_af37c92`](runs/2026-12-13T2316_m4_pace_faults_FAILED_af37c92/) (Slurm 17124766, cancelled).
- **What happened:** progress stopped at 4,541 of 6,000 tasks. The session's fault loop re-ran every fault each second because it matched its own `*.done` markers, and the pool manager on one node panicked on an empty `podman port` result from a container killed at start.
- **Learned:** a fault harness needs its own tests: this one turned a 60 s worker-kill schedule into a once-per-second one. The panic was a real backend bug that only a fault at exactly the wrong moment exposes. Both are fixed; the session is rerunning.

## 2026-12-13: PACE fault injection, every guarantee held (M4)

- **Question:** with workers, containers, the scheduler leader and the API killed on a schedule, and one sandbox node lost entirely, does every task still end with exactly one result, and does a result-stream consumer miss nothing?
- **Run:** [`2026-12-13T2351_m4_pace_faults_0dd3cf7`](runs/2026-12-13T2351_m4_pace_faults_0dd3cf7/) (4 nodes, 6,000 real-trace tasks, 29 faults).
- **Results:** 6,000/6,000 results, 0 duplicates, 0 rejected commits; 227 tasks retried, 227 recovered (100%); leader failover in 0.78 s; the stream consumer received 6,000 results with 0 gaps and 0 duplicates across 5 reconnects. About 54,200 trajectories per hour.
- **Learned:** the fencing and lease design holds under every planned PACE fault. Containers with no network are created about 4× faster on PACE (0.18 s versus 0.69 s), so isolation and speed point the same way here. A lost pool manager can leave containers whose creation was in flight; a startup cleanup of dead agents' containers is a follow-up.

## 2026-12-13: fairness, quotas and RL priority hold (M7, laptop)

- **Question:** do two saturating tenants at weights 2:1 get 2:1 shares, is a tenant cap never exceeded, and does RL-priority work wait under 5 s at p99 while batch work saturates the cluster?
- **Run:** [`2026-12-13T2303_m7_fairness_laptop_process_03190ab`](runs/2026-12-13T2303_m7_fairness_laptop_process_03190ab/) (10 minutes, 24 slots).
- **Results:** share ratio 1.972 (1.4% from 2:1; every 30 s window within 5%); capped tenant peaked at exactly its cap of 4; RL p99 queue wait 0.83 s across 976 tasks, while batch tasks waited a median of 314 s.
- **Learned:** strict priority tiers plus weighted fair share inside a tier meet all three targets. Whether the warm reserve is needed was not tested: this run used `--reserve-warm 4` throughout, and a run without it is a follow-up.

## 2026-12-14: RemoteSandbox on PACE, and a claim-path flaw (M6)

- **Runs:** [`…0007_m6_remote_sandbox_7ff4045`](runs/2026-12-14T0007_m6_remote_sandbox_7ff4045/) (4× overcommitted), [`…0013_m6_remote_sandbox_55ca3ce`](runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/) (1×), [`…0012_m6_remote_sandbox_pytest_55ca3ce`](runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/) (test suite).
- **Results:** the RL repo's own sandbox test suite passes against RemoteSandbox on PACE (30 passed, 4 skipped, with the network tests running). Under the RL repo's M5 benchmark every reference solution passed at every load. At 1×, execution time matched LocalSandbox, but throughput was 43 against 57 executions per second and p99 latency 12.4 s against 4.5 s at 256 clients.
- **Learned:** the gap came from `RunOnce` claims polling Postgres with independent backoff: freed sandboxes idled and requests were not served in order. A FIFO dispatcher per pool replaces it. The 4× run also showed the overcommit effect directly: in-sandbox p99 rose from 0.6 s to 2.3 s.

## 2026-12-14: replacing binaries on PACE storage killed four running sessions

- **What happened:** four Checkpoint A sessions (cold, warm, reuse, 1× overcommit) died at 00:14 with SIGBUS in the Go runtime, at the moment new binaries were synced to project storage.
- **Learned:** PACE project storage is a network file system; replacing a file that a process on another node is executing invalidates its pages. Jobs now run node-local copies of the binaries, and `sync.sh` uploads each build to its own release directory behind an atomically switched symlink, never overwriting a file. The four arms were resubmitted.

## 2026-12-14: Checkpoint A arms on PACE (cold, warm, overcommit)

- **Runs:** [`…0026_ckA_arm1_cold_c9b29a4`](runs/2026-12-14T0026_ckA_arm1_cold_c9b29a4/), [`…0026_ckA_arm2_warm_c9b29a4`](runs/2026-12-14T0026_ckA_arm2_warm_c9b29a4/), [`…0027_ckA_arm5_oc1x_c9b29a4`](runs/2026-12-14T0027_ckA_arm5_oc1x_c9b29a4/), [`…0012_ckA_arm5_oc2x_7ff4045`](runs/2026-12-14T0012_ckA_arm5_oc2x_7ff4045/), [`…0010_ckA_arm5_oc4x_7ff4045`](runs/2026-12-14T0010_ckA_arm5_oc4x_7ff4045/); arm 3 [`…0026_ckA_arm3_reuse_c9b29a4`](runs/2026-12-14T0026_ckA_arm3_reuse_c9b29a4/) is void.
- **Cold vs warm at 8 tasks/s:** both kept up with the arrivals (28.2k trajectories/hour each). Cold start added 0.12 s to the median queue wait (0.15 s against 0.03 s) and 0.5 s at p99 (0.55 s against 0.05 s), about 5% of the 2.3 s median episode. No-network Podman creates at 0.10 to 0.13 s p50 are what keep cold start this cheap.
- **Overcommit (closed loop, 3,000 tasks on 24 sandbox cores):** 1× gave 25.1k trajectories/hour, 2× 46.9k (1.87×), 4× 68.6k (2.73×). Run time p50 went 2.25 → 2.37 → 3.24 s and p99 5.22 → 5.27 → 7.03 s. Sandbox vCPU-hours per 1,000 trajectories: 0.96, 0.51, 0.35.
- **Learned:** an agent episode spends most of its time waiting on the model (here a sleep at one fifth of the recorded latency), so its sandbox's core sits idle. 2× overcommit nearly doubles throughput for a 5% slower median; 4× costs 44% at the median. With full model latency the idle share is larger, so these ratios are a lower bound on the headroom.
- **Replay mismatch explained:** the single failure in four arms, `kodcode/Taco_69682_I#3`, is a model-written program that asserts on unseeded `random.randint` output. The recording was a lucky pass. The recheck misses it because it compares reruns with each other (all fail alike), not with the recording.

## 2026-12-14: the PACE sandbox image predated Reset, voiding both reuse arms

- **What happened:** the image was built at 21:59 Central, four minutes before commit 89211ac added sandboxd's `Reset`. Every reset in Checkpoint A arm 3 and in the M6 reuse-20 run failed with HTTP 404, and each task silently got a fresh sandbox.
- **Learned:** a fallback that keeps results correct can hide a feature that never ran. The image now carries an `asi.commit` label, sessions record it, and a session refuses a reuse run on an image without one. Reuse arms are rerun on a rebuilt image.

## 2026-12-14: FIFO claim queue for RunOnce (M6)

- **Run:** [`…0020_m6_remote_sandbox_c9b29a4`](runs/2026-12-14T0020_m6_remote_sandbox_c9b29a4/).
- **Result:** p99 at 256 clients fell from 12.4 s to 10.3 s and at 128 from 5.6 s to 3.7 s; throughput unchanged at about 41 executions/s against LocalSandbox's 57.
- **Learned:** the ceiling is time a sandbox is held but not executing: a `RunOnce` holds its sandbox about 0.59 s for 0.42 s of execution, and 24 / 0.59 ≈ 41/s. The remote path's fixed overhead per call, plus destroying and recreating each sandbox on the same cores, is the gap; working reuse is the next measurement.

## 2026-12-14: correction — the Checkpoint A arms used 2 sandbox nodes, not 3

- **What was wrong:** the 2026-12-14 Checkpoint A entry above, the arms' NOTES and README v1 said 3 sandbox nodes and 24 cores. The arms were 3-node Slurm jobs, and one node is the control node, so they ran on **2 sandbox nodes (16 cores)**. Each arm's `config.json` says so, and `raw/tasks.jsonl` peaks at 16, 32 and 64 concurrent tasks at 1×, 2× and 4×. Found while cross-checking evidence for `benchmarks/checkpoints/checkpoint-a.md`.
- **Corrected numbers:** sandbox vCPU-hours per 1,000 trajectories are **0.64, 0.34 and 0.23** at 1×, 2× and 4× (not 0.96, 0.51, 0.35). Throughputs and the ratios between overcommit levels are unchanged. The fault run and the M6 runs did use 3 sandbox nodes.

## 2026-12-14: in-run reuse, measured properly (Checkpoint A arm 3)

- **Runs:** [`…0044_ckA_arm3_reuse_44e7ec6`](runs/2026-12-14T0044_ckA_arm3_reuse_44e7ec6/) (8 tasks/s), [`…0042_ckA_arm3_reuse_oc2x_44e7ec6`](runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/) (2× overcommit, closed loop). Resets verified from worker metrics: 2,863 and 2,866 full, 0 failed.
- **Result:** creates per 3,000 tasks fell from about 3,000 to about 190. Below capacity, latency was unchanged (p99 5.26 s against 5.27 s). At 2× overcommit, throughput rose 3% (48,374 against 46,916 trajectories/hour).
- **Learned:** with no-network containers starting in about 0.17 s and created in the background, reuse saves work rather than time. Its payoff should be on paths where creation is slow or on the critical path.
- **Also found:** RunOnce reuse-key reservations grew with client concurrency and were not counted toward the pool target (139 warm sandboxes on a node with target 8 in the M6 reuse run), and reuse keys were not scoped by tenant. Both fixed in d00d4b9.

## 2026-12-14: RemoteSandbox with reuse beats LocalSandbox on equal cores (M6)

- **Run:** [`…0055_m6_remote_sandbox_aedc032`](runs/2026-12-14T0055_m6_remote_sandbox_aedc032/), with the pool capped at 8 sandboxes per node (`--max-total`); the earlier reuse runs `…0038_…44e7ec6` and `…0049_…ba279da` grew to 30–139 sandboxes per node and are void as comparisons.
- **Result:** with reuse, 48.9 / 73.5 / 68.4 / 52.3 executions/s at 16 / 64 / 128 / 256 clients, against LocalSandbox's 34.6 / 54.4 / 55.6 / 57.3 on 24 cores of the same CPU; without reuse 35–41. Every reference solution passed. p99 at 256 clients is 7.6 s against 4.5 s.
- **Learned:** on the remote path, destroying and recreating a sandbox after every call costs more than the network and database overhead; reuse removes it. And a pool target that counts only idle sandboxes is unbounded for callers with no scheduler in front of them: every resource a client can hold needs a hard cap.
- **Also:** the RL suite's `test_children_are_killed_with_the_group` checks a sandbox PID on the test machine, which is meaningless across machines and PID namespaces (it failed once with EPERM, passed before by luck). The Go conformance suite now checks grandchild survival from inside the sandbox.

## 2026-12-14: eval-match passes (M5)

- **Run:** [`…0110_m5_eval_match_ba730ba`](runs/2026-12-14T0110_m5_eval_match_ba730ba/) (asi job 17127344, RL job 17128305).
- **Result:** on 200 held-out problems with Llama 3.2 3B, sampled pass@1 0.486 (asi) against 0.468 (RL repo), greedy 0.420 against 0.435; the paired difference CI contains 0 for sampled pass@1, greedy pass@1 and the valid-protocol rate.
- **Learned:** the Go port of the episode and grader, checked first against golden vectors from the RL repo's own code, also agrees end to end with a real model. The RL-side failures were the RL repo's keep-alive race, already fixed there (a86c569); the frozen copy moved to that commit after confirming the eval-protocol files are byte-identical.

## 2026-12-14: fairness holds on PACE (M7)

- **Run:** [`…0138_m7_fairness_pace_08781d3`](runs/2026-12-14T0138_m7_fairness_pace_08781d3/), 3 sandbox nodes, 48 slots, saturated for 10 minutes.
- **Result:** weighted shares 1.989 against a 2:1 target (0.55% off, every 30 s window within 5%); the capped tenant peaked at its cap of 4; RL-priority p99 queue wait 0.93 s while batch tenants waited a median 424 s.
- **Also closed:** `Data_Structure_49543_I#5`, the replay mismatch open since M2.5, is a model-written program that asserts on unseeded `random.randint` output, like `Taco_69682_I#3`. The recheck misses both because it compares reruns with each other, and a rare-outcome program fails the same way on almost every rerun.

## 2026-12-14: cancelling a large run stalled the whole cluster for ~100 s (fixed)

- **Run:** [`…0206_m7_fairness_pace_noreserve_08781d3`](runs/2026-12-14T0206_m7_fairness_pace_noreserve_08781d3/), the M7 fairness run without the warm reserve.
- **What happened:** the last RL burst waited 106 s, while RL p99 was 1.15 s. Nothing was assigned to anyone for ~100 s, exactly while `asi-fair` cancelled three batch runs of ~47,000 pending tasks each.
- **Cause:** `CancelRun` was a single transaction holding every task row and the run's cursor row while it inserted one result per task. Workers finishing tasks of that run blocked on those rows, so no slot freed.
- **Fix:** `cb9f2db` cancels in chunks of 1,000, each its own transaction, skipping rows another transaction holds. 20,000 tasks now take 0.4 s instead of 17 s locally. `TestCancelLargeRunDoesNotBlockCommits` (old code: a commit waited 16.9 s) and `TestCancelSkipsHeldRows` both fail on the old code.
- **Meaning for M7:** the earlier run with the reserve avoided the stall by timing only. Both fairness arms are rerun on the fixed build.

## 2026-12-14: stale binaries under a new release name (no result affected)

- **What happened:** two fairness reruns (Slurm jobs 17131024 and 17131025) stopped after 10 s: `asi-fair` rejected `--scrape`. `scripts/pace/sync.sh` uploaded whatever was in `bin/linux_amd64` and named the release after HEAD, but it never built. The binaries were from 23:53 CST (commit `aedc032`), so release `d0b19c7` held old code.
- **Earlier results:** not affected. Every PACE run recorded so far used code that was in that build. The only Go changes after it are the conformance grandchild check (`4bb835f`, which no PACE run uses), the tenant metrics (`849922f`) and the cancellation fix (`cb9f2db`). Nothing before the reruns depended on those.
- **Fix:** `sync.sh` now runs `make linux` itself, so a release always contains the code it is named after.

## 2026-12-14: M7 reruns on the fixed build; the warm reserve is not needed at this load

- **Runs:** [`…0239_m7_fairness_pace_v2_ac5ee5e`](runs/2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e/) (with `--reserve-warm 4`) and [`…0240_m7_fairness_pace_noreserve_v2_ac5ee5e`](runs/2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e/) (without), both on 48 slots for 10 minutes with chunked cancellation.
- **Shares:** 1.988 and 1.993 for a 2:1 target. **Quota:** the capped tenant peaked at 4 both from attempt intervals and from the `asi_tenant_active` metric. **RL queue wait p99:** 1.03 s with the reserve, 0.89 s without; maximum 1.57 s and 1.25 s.
- **Meaning:** the 106 s outlier is gone with the cancellation fix. With and without the reserve, RL waits are within run-to-run noise of each other. At this load strict priority alone does the work, and the reserve's benefit is not measurable. That answers the open question from the M7 laptop entry. These are now the M7 headline runs; `…0138` stays valid but predates the fix.

## 2026-12-14: first GRPO run on the remote sandbox hung at step 10, in the RL trainer (both arms)

- **Run:** [`…0501_m6_grpo_step10_hang_1364757`](runs/2026-12-14T0501_m6_grpo_step10_hang_1364757/), check 6.3. The RL trainer (commit `a86c569`, code task, Llama 3.2 3B, 2x H100) ran with its own sandbox (job 17130100) and with `RemoteSandbox` swapped in by `scripts/pace/rl_grpo_remote.py` (job 17130127).
- **What happened:** both arms trained 10 steps, then wrote their first periodic resume checkpoint in full and never resumed the vLLM engine. They sat idle for 112 and 164 minutes until `embers` preempted them. The local arm does not use this project at all, so the hang is in the trainer's checkpoint path. Cause not isolated; one candidate is the `/resume` request waiting on aiohttp's 100-connection pool while up to 256 paused generation requests hold it.
- **What the 10 steps show:** the remote sandbox worked inside real training, with no errors. 4,784 sandbox calls, 94.9% on a reused warm sandbox, 0.20 s each on average. The share of rollout time spent waiting on the sandbox was 0.048 remote and 0.485 local (sandbox wait per episode 0.29 s against 8.3 s). Step time was 25.1 s against 32.0 s. Mean reward was 0.468 against 0.485. That is one run per arm, and the cause of the local arm's slowness (CPU contention on the GPU node is plausible) is not measured.
- **Next:** rerun with `--set checkpoint.enabled=false` (jobs 17142731 local, 17142732 remote). The hang is reported to the user for the RL repo, which this project does not change.

## 2026-12-14: the RL trainer trains through the remote sandbox (check 6.3 passed)

- **Run:** [`…0947_m6_grpo_remote_20steps_c1a90b2`](runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/), jobs 17142732 (remote, with serve session 17147202) and 17142731 (local), both with `checkpoint.enabled=false`.
- **Result:** both arms finished 20 steps and the base evaluation. The remote arm made 13,603 sandbox calls (95.0% on a reused sandbox, 0.22 s mean) with no errors. Training time was 405 s remote and 626 s local, with the trainer waiting 0.46 s per step for a batch against 12.5 s. Reward rose from 0.43 to 0.70 (remote) and 0.43 to 0.73 (local) between steps 1-5 and 16-20. One run per arm; the cause of the local arm's slowness is not measured.
- **Evaluation gap is not the sandbox:** greedy pass@1 on in-distribution problems was 0.30 remote and 0.45 local. All 48 differing greedy transcripts (of 130) first differ in model-written text, never in sandbox output, and no identical program was graded differently. The gap is generation nondeterminism across jobs.
- **Step-10 hang:** with periodic checkpoints off, both arms passed step 10. That supports the trainer's checkpoint path as the cause of the earlier hang but does not prove it.

## 2026-12-14: at zero model latency, overcommit buys nothing and reuse buys 31%

- **Runs:** [`…1026_ckA_arm5_oc1x_lat0_d818815`](runs/2026-12-14T1026_ckA_arm5_oc1x_lat0_d818815/), [`…1026_ckA_arm5_oc2x_lat0_d818815`](runs/2026-12-14T1026_ckA_arm5_oc2x_lat0_d818815/), [`…1029_ckA_arm5_oc1x_lat0_reuse_d818815`](runs/2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815/): the Checkpoint A overcommit arms repeated at latency scale 0 on 16 PACE sandbox cores.
- **Results:** 1× 74,994 trajectories/hour (run time p50 0.66 s); 2× 75,459 (p50 1.37 s); 1× with reuse 98,484 (p50 0.47 s, 2,857 full resets). All 3,000 tasks succeeded in each arm.
- **Meaning:** PLAN 3.4 prediction 5 holds in both halves: overcommit is nearly free with model wait and worthless without it. Container creation, which barely mattered at latency scale 0.2 (+3% from reuse), takes a real share of CPU when sandboxes never idle (+31%). One run per arm.

## 2026-12-14: Reset did not kill stray processes on Kubernetes (fixed)

- **Found by:** reading the code while writing `docs/DESIGN.md`. Sandbox pods share a process namespace (so the pause container reaps zombies), which means `sandboxd` is not PID 1, and `Reset` only killed strays as PID 1. With in-run reuse on Kubernetes, a process escaped from one task could survive into the next task of the same run. No benchmark had used reuse on Kubernetes, so no recorded result is affected.
- **Fix:** `43638da` adds `sandboxd --pod-pid-namespace`, set only by the pod spec; `Reset` then kills everything except itself and PID 1. An envtest check requires the flag whenever the namespace is shared.
- **Run:** [`…1530_m8_conformance_k8s_reset_43638da`](runs/2026-12-14T1530_m8_conformance_k8s_reset_43638da/): `TestRemoteResetKillsStrays` passes on kind under gVisor and runc; the rest of the suite passes too.

## 2026-12-14: Firecracker on PACE matches Podman once its boot time is hidden or reused

- **Runs:** smoke test [`…1451_m3_fc_smoke_fccc25c`](runs/2026-12-14T1451_m3_fc_smoke_fccc25c/); arm 4 [`…1500_fc_arm4_oc1x_lat02_fccc25c`](runs/2026-12-14T1500_fc_arm4_oc1x_lat02_fccc25c/), [`…1455_fc_arm4_oc1x_lat0_fccc25c`](runs/2026-12-14T1455_fc_arm4_oc1x_lat0_fccc25c/), [`…1504_fc_arm4_oc1x_lat0_reuse_fccc25c`](runs/2026-12-14T1504_fc_arm4_oc1x_lat0_reuse_fccc25c/). Run without asking PACE whether it is acceptable use (`docs/DECISIONS.md` D7; wording corrected 2026-12-16).
- **Isolation:** a microVM passes the whole conformance suite with all ten protections, including the per-run process limit and write isolation that rootless Podman on PACE cannot give.
- **Speed:** a VM is ready 0.68 s after launch; the pool's create p50 is 0.73-0.77 s against 0.12-0.34 s for a container. Throughput against Podman on the same 16 cores: -2.6% at latency 0.2 (24,468 vs 25,113 per hour), -15% at latency 0 (63,791 vs 74,994), and equal with reuse at latency 0 (98,873 vs 98,484). Run time inside the VM is no slower than in a container.
- **Meaning:** the cost of microVM isolation here is boot time only. The warm pool hides it while episodes wait on a model, and reuse removes it. One run per arm.

## 2026-12-14: on Firecracker the warm pool cuts task latency 20%, against 6% on Podman

- **Runs:** [`…1523_fc_arm1_cold_fccc25c`](runs/2026-12-14T1523_fc_arm1_cold_fccc25c/), [`…1530_fc_arm2_warm_21f811e`](runs/2026-12-14T1530_fc_arm2_warm_21f811e/), the A4 pair (8 tasks/s, latency 0.2) on the Firecracker backend.
- **Result:** queue wait p50 0.68 s cold, 0.03 s warm (24-fold); task latency p50 3.05 s cold, 2.45 s warm (-20%). On Podman the same pair gave 2.47 s and 2.32 s (-6%).
- **Meaning:** prediction 3's payoff grows with creation cost, as BOTTLENECKS.md said it would. Warm Firecracker is within 6% of warm Podman. One run per arm.

## 2026-12-14: Firecracker fault runs hit a memory-budget leak (fixed in af2fdc2)

- **Runs:** [`…1516_fc_m4_pace_faults_fccc25c`](runs/2026-12-14T1516_fc_m4_pace_faults_fccc25c/) (40,540/h) and [`…1547_fc_m4_pace_faults_21f811e`](runs/2026-12-14T1547_fc_m4_pace_faults_21f811e/) (53,545/h), with no-fault baselines [`…1535_fc_m4_nofaults_21f811e`](runs/2026-12-14T1535_fc_m4_nofaults_21f811e/) (74,437/h) and [`…1540_podman_m4_nofaults_21f811e`](runs/2026-12-14T1540_podman_m4_nofaults_21f811e/) (75,882/h).
- **What happened:** the first Firecracker fault run came out 25% below Podman's. Without faults the backends differ by only 1.9%, so the faults had to be the trigger. Completions per 20 s matched the second run until 180 s and then fell, and one node finished 227 attempts against 1,585 on the other. Its pool manager had refused 696 creates: "41 VMs x 512 MiB would exceed 20480 MiB", with about 32 running.
- **Cause:** a VM killed by a fault stayed in the backend's table. Reconciliation marks a vanished sandbox dead but never calls `Destroy`, because the backend no longer lists it, and only `Destroy` removed the entry. Each kill leaked 512 MiB of budget until a node could create nothing.
- **Fix (`af2fdc2`):** when a VM's process exits, the backend drops it, closes its forwarder and removes its directory; the budget counts only running VMs. Destroy's pid-file fallback now checks that the pid is still the VM's Firecracker before killing it.
- **Status:** both runs kept and not counted for throughput; their integrity results (every task committed once) stand. Recounting on `af2fdc2`.
- **Also:** session folders had been committing `raw/session/dsn`, which holds the job's throwaway Postgres password (the database is deleted with the job). It is now ignored, and the 9 committed copies are untracked; they remain in git history.

## 2026-12-14: Firecracker under PACE faults matches Podman (after the budget-leak fix)

- **Runs:** [`…1600_fc_m4_pace_faults_af2fdc2`](runs/2026-12-14T1600_fc_m4_pace_faults_af2fdc2/), [`…1608_fc_m4_pace_faults_af2fdc2`](runs/2026-12-14T1608_fc_m4_pace_faults_af2fdc2/).
- **Result:** 54,269 and 53,800 trajectories per hour against 54,204 for Podman under the same faults; 230 and 222 retries, all recovered; every task committed once; all 20 VM kills per run landed.
- **Budget refusals:** about 235 per run, all at the 40-VM ceiling and in the seconds after a worker kill (a dead worker's VMs stay claimed until their leases expire). The cap works as intended and cost no measurable throughput.
- **Meaning:** recovery is a control-plane property and carries over to a new backend unchanged. Two runs.

## 2026-12-14: snapshot restore makes Firecracker faster to create than a container (arm 6)

- **Runs:** smoke [`…1836_m3_fc_snap_smoke_c2a031e`](runs/2026-12-14T1836_m3_fc_snap_smoke_c2a031e/); arms [`…1842_fc_snap_arm4_oc1x_lat0_e7540d3`](runs/2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3/), [`…1851_fc_snap_arm4_oc1x_lat02_e7540d3`](runs/2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3/), [`…1858_fc_snap_arm1_cold_e7540d3`](runs/2026-12-14T1858_fc_snap_arm1_cold_e7540d3/).
- **Restore:** 53-62 ms to a ready `sandboxd` in the smoke test against 0.67 s for a boot; create p50 27-52 ms in the pool, below Podman's 0.10-0.34 s. 8 restored VMs drew 8 distinct random numbers (VMGenID reseeding), and conformance passed on a restored VM.
- **Throughput:** no model latency 89,722/h (boot 63,791, Podman 74,994: +41% and +20%); 0.2× latency 24,038/h (boot 24,468, Podman 25,113: all within 4%). Cold task latency p50 2.57 s (boot 3.05 s, Podman 2.47 s).
- **Meaning:** microVM isolation costs nothing in throughput on PACE once VMs are restored from a snapshot; where creation is the bottleneck it is now cheaper than a container. One run per arm.

## 2026-12-15: 50,000 trajectories on 132 cores; the slow part was submitting them, not running them

- **Run:** [`…0121_scale_podman_11n_oc2x_e7540d3`](runs/2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/), the plan's headline PACE benchmark: 11 Podman sandbox nodes of 12 cores (264 slots) plus a control node, 50,000 replayed trajectories at 0.2x model latency. An earlier request for 8 whole 24-core nodes waited about 6 hours with no idle nodes in the partition and was cancelled unstarted; 132 sandbox cores is below the plan's 150-250.
- **Result:** 49,986 of 50,000 succeeded (the 14 failures are the known unseeded-random episode), no retries, integrity check passed. 365,043 trajectories per hour over the whole run; 121.8 results per second (438,517 per hour) in steady state, against a ceiling of 125.8 for 264 slots, so slots were 97% busy. Assignment to start p50 32 ms; 2.7 ms per scheduler claim, about 6 tasks per claim.
- **Bottleneck found:** nothing ran for the first 76 s (15% of the run). The submit transaction wrote about 2 GB because each task stored its whole 42 KB episode, 25 copies of each of 2,000 episodes, and Postgres checkpointed twice during it.
- **Fix (`f034561`):** each distinct spec is stored once in `task_specs` and tasks hold its SHA-256. On the laptop ([`…0026_submit_inline_3cd21e7`](runs/2026-12-15T0026_submit_inline_3cd21e7/) vs [`…0029_submit_dedup_f034561`](runs/2026-12-15T0029_submit_dedup_f034561/)): 50,000 tasks submit in 5.07 s instead of 40.22 s, and take 60 MB instead of 1,070 MB.
- **Meaning:** at about 120 tasks per second the control plane has headroom; more throughput needs more sandbox slots. Per-slot throughput (0.46 per second) matches the 16-slot session (0.44), so scaling from 16 to 264 slots was about linear. One run; a re-run on `f034561` is queued.

## 2026-12-15: storing specs once cuts the scale run's submit from 76 s to 12 s; a slow node exposes a heartbeat bug

- **Run:** [`…0141_scale_podman_11n_oc2x_dedup_f034561`](runs/2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561/), the same 50,000-trajectory session on `f034561`.
- **Result:** the first task could start 12 s after submission (76 s before) and Postgres forced no checkpoints (2 before). 416,095 trajectories per hour over the whole run, +14%; the steady state is unchanged (120.8 results per second, slots 97% busy). Integrity check passed, no duplicates.
- **Degraded node:** one node created sandboxes 24 times slower than the others (4.57 s against about 0.19 s). Its pool manager heartbeated from its control loop, behind those calls, was more than 10 s late about 25 s into the run, and was declared dead while still alive. 3 tasks were requeued and committed elsewhere, and the late commit of one first attempt was fenced. The other ten nodes' warm pools covered the gap. Why the node was slow is not known.
- **Fix (`7542a59`):** the pool manager's heartbeat runs on its own goroutine; a new test fails on the old structure and passes now. Workers were already safe: their loop only polls the database.
- **Meaning:** a liveness signal should say only that the process is alive. Tied to a loop that can be slow, it turned one slow node into lost work. One run; a third session on `7542a59` is queued.

## 2026-12-15: the heartbeat fix holds on the same slow machine

- **Run:** [`…0154_scale_podman_11n_oc2x_hb_7542a59`](runs/2026-12-15T0154_scale_podman_11n_oc2x_hb_7542a59/), the 50,000-trajectory session on `7542a59`.
- **Result:** 414,643 trajectories per hour (previous run 416,095), steady state 120.3 results per second with slots 97% busy, submit 12 s, integrity check passed, no duplicates. No retries and no rejected commits.
- **Natural experiment:** Slurm again placed the run on `atl1-1-02-004-21-2`, the machine whose pool manager was falsely declared dead in the previous run. It was just as slow (4.25 s per create against 0.19-0.37 s elsewhere), but with the heartbeat on its own goroutine it was never declared dead and lost no work.
- **Meaning:** the bug and its fix were both observed on the same hardware. The scale numbers are now settled: about 415,000 trajectories per hour on 132 sandbox cores, 97% slot utilization, with the control plane not the limit. Three runs on two node sets.

## 2026-12-16: EC2 setup, and 10% false failures from the wrong Python version

- **Setup (M9):** k3s v1.37.3 on EC2, one c7a.2xlarge control node and spot c6a.4xlarge workers, gVisor 20261207.4, Agent Sandbox v1.0.14. The plan named c7a.xlarge and c7a.4xlarge; the control node is one size larger and the workers are the plan's fallback type, because there was no c7a.4xlarge spot capacity in us-east-1a.
- **Runs:** [`…0213_smoke_jobs_gvisor_e0807a0`](runs/2026-12-16T0213_smoke_jobs_gvisor_e0807a0/), [`…0215_smoke_asi_gvisor_e0807a0`](runs/2026-12-16T0215_smoke_asi_gvisor_e0807a0/), [`…0217_smoke_agent-sandbox_gvisor_e0807a0`](runs/2026-12-16T0217_smoke_agent-sandbox_gvisor_e0807a0/), [`…0218_smoke_asi_runc_e0807a0`](runs/2026-12-16T0218_smoke_asi_runc_e0807a0/); repeat [`…0225_smoke2_asi_gvisor_c228245`](runs/2026-12-16T0225_smoke2_asi_gvisor_c228245/).
- **Result:** the same 29 of 300 tasks mismatched in every arm. The image had Python 3.11 and the traces were recorded under 3.12. With 3.12 there were none in 600.
- **Conformance** ([`…0155_m9_conformance_ec2_e0807a0`](runs/2026-12-16T0155_m9_conformance_ec2_e0807a0/)): runc passes everything; under gVisor the fork bomb is contained but takes its own sandbox down, as on kind.
- **Meaning:** a failure rate identical across backends points at the workload, not at any backend.

## 2026-12-16: reused pod addresses plus stale neighbour entries stalled a third of episodes for 11-13 s

- **Symptom:** one node stayed at about 3.8 tasks/s whatever the pool size ([`…0229_tune_pool48_c228245`](runs/2026-12-16T0229_tune_pool48_c228245/), [`…0232_tune_pool96_c228245`](runs/2026-12-16T0232_tune_pool96_c228245/)), with host daemons stopped ([`…0242_tune_nodaemons_c228245`](runs/2026-12-16T0242_tune_nodaemons_c228245/)), and with 39% of CPU idle ([`…0236_prof_c228245`](runs/2026-12-16T0236_prof_c228245/), [`…0239_prof2_c228245`](runs/2026-12-16T0239_prof2_c228245/)). It also happened under runc, and only after about 250 pods.
- **Cause**, from a packet capture ([`…0259_diag2_c228245`](runs/2026-12-16T0259_diag2_c228245/)): 35 of 798 new connections in 25 s sent their first packet to the MAC address of a dead pod. Each node had a /24, so addresses came round again after about 250 pods. Linux never expires neighbour entries while there are fewer than `gc_thresh1` (128) of them, so the old entry was still there.
- **Fix (`5ac028a`):** a /21 per node and `gc_thresh1=0`. On three nodes ([`…0304_check_asi_5ac028a`](runs/2026-12-16T0304_check_asi_5ac028a/)) the steady rate per node rose from 3.8 to 6.5 tasks/s and mean sandbox time per episode fell from 4.84 s to 1.14 s.
- **Meaning:** one fresh pod per task is an unusual load, and it reaches limits that ordinary services never meet. All earlier one-node asi and Agent Sandbox rates on EC2 are affected and not counted.

## 2026-12-16: at stock limits plain Jobs run 5.7 times slower, and most of that is one Kubernetes flag

- **Runs (stock limits, 3 nodes, 3,000 tasks, 2 rounds):** Jobs, 96 at once: [`…0316_m9_jobs96_gvisor_5ac028a`](runs/2026-12-16T0316_m9_jobs96_gvisor_5ac028a/), [`…0417_m9_jobs96_gvisor_5ac028a`](runs/2026-12-16T0417_m9_jobs96_gvisor_5ac028a/). Jobs, 192 at once: [`…0343_m9_jobs192_gvisor_5ac028a`](runs/2026-12-16T0343_m9_jobs192_gvisor_5ac028a/), [`…0404_m9_jobs192_gvisor_5ac028a`](runs/2026-12-16T0404_m9_jobs192_gvisor_5ac028a/). asi with gVisor: [`…0320_m9_asi_gvisor_5ac028a`](runs/2026-12-16T0320_m9_asi_gvisor_5ac028a/), [`…0420_m9_asi_gvisor_5ac028a`](runs/2026-12-16T0420_m9_asi_gvisor_5ac028a/). asi with runc: [`…0323_m9_asi_runc_5ac028a`](runs/2026-12-16T0323_m9_asi_runc_5ac028a/), [`…0423_m9_asi_runc_5ac028a`](runs/2026-12-16T0423_m9_asi_runc_5ac028a/). Agent Sandbox: [`…0330_m9_agentsandbox_gvisor_5ac028a`](runs/2026-12-16T0330_m9_agentsandbox_gvisor_5ac028a/), [`…0350_m9_agentsandbox_gvisor_5ac028a`](runs/2026-12-16T0350_m9_agentsandbox_gvisor_5ac028a/).
- **Steady rates per second:** Jobs 3.33 and 3.32 (96), 3.29 and 3.29 (192); asi 18.96 and 18.73; asi with runc 22.19 and 22.56; Agent Sandbox 7.67 and 7.63. All four Jobs runs hit the 12 minute limit with 601 to 663 Jobs unfinished.
- **Why Jobs were flat:** kube-controller-manager sends at most 20 requests per second by default. During a run 178 Jobs waited in the Job controller's queue while about 8 pods ran, and three nodes were barely faster than one ([`…0246_tune_jobs_c228245`](runs/2026-12-16T0246_tune_jobs_c228245/), 2.97).
- **Why Agent Sandbox was slow:** not upstream's limit (it sets none). Our adapter read each pending claim every 25 ms, about 197 reads per task. That was fixed and the limits raised at the same time, so the two effects are not separated.
- **Decision (D9):** the planned third round became two rounds with raised limits. The 5.7 times is not claimed as the value of this system.

## 2026-12-16: with raised limits the fresh-sandbox arms are close; reuse is what doubles throughput

- **Runs (`scripts/aws/tune.sh`: 500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs; 3 nodes, 3,000 tasks):**

| Arm | Steady per second, each run | Mean | Slots running | vCPU-h per 1,000 | Dollars per 1,000 |
|---|---|---|---|---|---|
| 7. Jobs, 96 at once | 15.21, 14.75 | 14.98 | 39 of 96 | 0.89 | 0.023 |
| 7. Jobs, 192 at once | 17.21 | 17.21 | 47 of 192 | 0.77 | 0.020 |
| 9. asi on Agent Sandbox | 17.73, 17.71 | 17.72 | 50 of 96 | 0.75 | 0.020 |
| 8. asi, gVisor | 18.69, 18.38 | 18.54 | 52 of 96 | 0.72 | 0.019 |
| 10. asi, runc | 25.66, 23.90 | 24.78 | 55 of 96 | 0.54 | 0.014 |
| asi, gVisor, reuse 20 | 33.80 | 33.80 | 94 of 96 | 0.39 | 0.010 |

- **Links:** [`…0432_m9t_jobs96_gvisor_84ddc14`](runs/2026-12-16T0432_m9t_jobs96_gvisor_84ddc14/), [`…0454_m9t_jobs96_gvisor_84ddc14`](runs/2026-12-16T0454_m9t_jobs96_gvisor_84ddc14/), [`…0442_m9t_jobs192_gvisor_84ddc14`](runs/2026-12-16T0442_m9t_jobs192_gvisor_84ddc14/), [`…0436_m9t_agentsandbox_gvisor_84ddc14`](runs/2026-12-16T0436_m9t_agentsandbox_gvisor_84ddc14/), [`…0450_m9t_agentsandbox_gvisor_84ddc14`](runs/2026-12-16T0450_m9t_agentsandbox_gvisor_84ddc14/), [`…0439_m9t_asi_gvisor_84ddc14`](runs/2026-12-16T0439_m9t_asi_gvisor_84ddc14/), [`…0447_m9t_asi_gvisor_84ddc14`](runs/2026-12-16T0447_m9t_asi_gvisor_84ddc14/), [`…0428_m9t_asi_runc_84ddc14`](runs/2026-12-16T0428_m9t_asi_runc_84ddc14/), [`…0457_m9t_asi_runc_84ddc14`](runs/2026-12-16T0457_m9t_asi_runc_84ddc14/), [`…0516_m9t_asi_gvisor_reuse20_d51d5f4`](runs/2026-12-16T0516_m9t_asi_gvisor_reuse20_d51d5f4/).
- **Prices:** worker spot price that day $0.2817 an hour, control node $0.4106 on demand, so $1.256 an hour for the cluster. vCPU-hours count the 48 worker vCPUs. Both use the steady rate.
- **The limit is pod churn.** Every fresh-sandbox arm with gVisor ends at about 5 to 6 pods per second per node. Under that load the kubelet's `run_podsandbox` takes 1.6 to 2.1 s in the asi arms, against 0.13 s in the lightly loaded stock Jobs runs. A warm pool hides a pod's start from one task, but under sustained load the pool must refill at the same rate, so it cannot raise throughput past what the nodes can start.
- **Reuse removes the limit:** 1.8 times the fresh-sandbox rate and 2.0 times the best Jobs rate, with 94 of 96 slots running. It is then limited by slots. One run, and reuse weakens isolation between tasks of the same run.
- **gVisor costs 25%** of throughput against runc on this path.
- **Known waste on our side:** pool managers race for the same warm pods, with about 16 rejected claims per task. It was not fixed; the API server was not the limit.
- **Failures:** every failed task in these runs is the known unseeded-random episode `kodcode/Taco_69682_I#3`. The stock-limit run `0417` has one more mismatch, `kodcode/Filter_80484_I#6`, which happened once and is not explained.

## 2026-12-16: client-go's default rate limit cuts throughput by 83%

- **Run:** [`…0501_m9t_asi_gvisor_qps5_84ddc14`](runs/2026-12-16T0501_m9t_asi_gvisor_qps5_84ddc14/): 600 tasks with 5 requests per second and bursts of 10 on our controller and pool managers.
- **Result:** 3.15 tasks per second against 18.54 without the limit. Sandbox create p50 was 7.2 s against 1.6 s, and fewer than 9 of 96 slots ran.
- **Meaning:** the trap the plan named is real, but it is no longer set by default: controller-runtime v0.25.3 turns the client-side limit off. The same kind of limit did bite in kube-controller-manager (above). One run.

## 2026-12-16: terminating a worker loses no tasks, and exposed a 5 minute hang

- **Runs:** one of three spot workers terminated through the EC2 API 60 s into 3,000 tasks. asi before the fix: [`…0509_m9t_fault_asi_gvisor_84ddc14`](runs/2026-12-16T0509_m9t_fault_asi_gvisor_84ddc14/); after it: [`…0520_m9t_fault_asi_gvisor_d51d5f4`](runs/2026-12-16T0520_m9t_fault_asi_gvisor_d51d5f4/); plain Jobs: [`…0532_m9t_fault_jobs96_gvisor_d51d5f4`](runs/2026-12-16T0532_m9t_fault_jobs96_gvisor_d51d5f4/).

| | asi, before | asi, after | Jobs |
|---|---|---|---|
| Interrupted tasks, all recovered | 24 | 20 | 34 |
| Duplicate results | 0 | 0 | 0 |
| Last result after the kill | 360 s | 146 s | 358 s |

- **The hang:** 4 tasks waited about 355 s in sandboxes on the dead node. Kubernetes evicts pods from an unreachable node only after 300 s, and until then the sandbox looked alive.
- **Fix (`fa949b1`):** sandbox pods tolerate an unreachable or not-ready node for 5 s.
- **Jobs** waited the same 300 s, and then could not complete because the dead node's pods stayed `Terminating`. This cluster has no cloud controller to remove the node, so it was deleted by hand at 596 s. The same toleration would speed up Jobs too.
- **Meaning:** exactly-once held throughout; recovery time came from a Kubernetes default, not from the leases. One run each, and the three runs lost different nodes.

## 2026-12-16: AWS session closed

- **Cost:** an estimated $4.46 from launch times, the day's spot price and an allowance for disks and addresses. The limit was $20. The bill itself was not checked.
- **Cleanup:** all six instances are terminated, and no volumes, security group or key pair of this session remain.

## 2026-12-16: corrections after checking every published number against its raw data

Almost every headline number was recomputed from `raw/` and matched. These statements were wrong or said more than the data shows. They are corrected in the README, `docs/RESULTS.md`, `docs/BOTTLENECKS.md` and the checkpoint files. The entries above keep their original text.

**Wrong**

- **Asking PACE about Firecracker.** Several documents said the runs happened "before PACE answered the email". No email was ever sent. The runs went ahead without asking (`docs/DECISIONS.md` D7).
- **Reuse on PACE (A5)** cut container creation about 16-fold (3,000 to about 190), not 10-fold.
- **Firecracker against Podman (A8).** The two sides ran on different machines of the same type and on different commits, not "on the same nodes".
- **Firecracker's cost is not boot time alone (A8).** At 0.2× latency an episode spent 0.436 s in the sandbox against 0.367 s under Podman, which raised the mean run time 3.2%.
- **Snapshots at 0.2× latency (A9)** gave 24,038 trajectories per hour, 4.3% below Podman's 25,113, so "within 4%" was wrong.
- **The remote sandbox before the claim queue** ran 38.5 executions per second at 256 clients, not 43 ([run](runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/)). The queue fix improved the p99 (12.4 s to 10.3 s), not the throughput.
- **The dead node in the Jobs node-loss run (C3)** was deleted by hand 549 s after the kill. 596 s is when the last Jobs were marked complete.
- **The evaluation gap (B3).** One program was graded differently on the two sides with identical final code. The remote episode never submitted it.

**Overstated**

- **Published ports (A4).** The 0.69 s creation time came from a session with no model wait and twice the sandboxes per core. The closest no-network run took 0.55 s, so the network setup is not what makes cold starts cheap.
- **Scaling (A10).** 0.46 against 0.44 results per second per slot compared a steady rate with a whole-run average. In steady state at 2 sandboxes per core it is 0.461 against 0.456. Slots were 97% busy in steady state; over the whole run it was 81% to 93%.
- **"A whole node was killed" (A1).** Every process of this system on that node was killed. The machine stayed up. No late commit arrived, so that run did not exercise the check that rejects them.
- **Node loss on Kubernetes (C3).** 146 s is when the whole run ended, with 1,807 of 3,000 tasks still to do at the kill. It is not the recovery time of a task. Interrupted tasks restarted after about 135 s, as the queue emptied. Before the fix, a fifth task waited 269 s besides the four that waited about 355 s.
- **Pod starts as the limit for Jobs (C1).** Shown for this system's own runs. Jobs at 96 look limited by their slots.
- **"One setting" (C1, D9).** Three Kubernetes limits were raised together, so their separate effects are unknown.
- **The 8% lead over Jobs (C1)** compares the mean of two runs at 96 slots with one Jobs run at 192. Identical runs differed by up to 7%.
- **gVisor's 25% cost** holds with limits raised. At stock limits it was 16%.
- **Stalls from reused addresses (C4)** hit a third of this system's gVisor episodes on one node, 11% in one small run with ordinary containers, and none in plain Jobs on one node.

**Based on notes, with no raw file in the repository**

- The packet capture (C4), the 178 waiting Jobs and the 39% idle CPU.
- The local side of the remote-sandbox comparison and the 139 sandboxes (A7).
- The 6-hour queue wait and the heartbeat's 10 s delay (A10).
- The spot price and the estimated AWS cost.
- asi's per-problem results in the eval comparison (B1).

Most results are one run per setup. `docs/RESULTS.md` says where there are more.
