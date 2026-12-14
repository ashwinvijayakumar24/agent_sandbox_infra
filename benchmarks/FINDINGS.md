# Findings

An append-only log with one dated entry per benchmark or measurement run, including failed and aborted runs. Each entry gives the question, the headline numbers, what was learned, and a link to the run folder under `benchmarks/runs/`. Entries are never deleted; a wrong conclusion is corrected by a later entry.

## 2026-12-13: PACE compute-node capability probe

- **Question:** can an `embers` CPU job run microVMs, containers, or Kubernetes?
- **Run:** Slurm job 17101468, node atl1-1-02-002-27-2, 4 CPUs, 187 GB node memory.
- **Results:** `/dev/kvm` read-write; unprivileged user and network namespaces work; the job's cgroup directory is root-owned and not writable; rootless Podman failed because `XDG_RUNTIME_DIR` was unset; outbound HTTPS to PyPI returned 200.
- **Learned:** Firecracker is possible on PACE; Kubernetes is not. This fixed the two-backend design (`docs/DECISIONS.md` D1).

## 2026-12-13: PACE two-node probe (M0)

- **Question:** do cross-node networking, local disk and rootless Podman work in `embers` CPU jobs?
- **Run:** [`2026-12-13T2138_pace_probe_m0_5ce5790`](runs/2026-12-13T2138_pace_probe_m0_5ce5790/), Slurm job 17120845, two Xeon Gold 6226 nodes.
- **Results:** cross-node TCP connects in 1.85 ms and streams 9.87 Gbit/s; `/tmp` is 1.4 TB local scratch; rootless Podman works once `XDG_RUNTIME_DIR` is set, using a single-UID mapping because there are no subuid entries.
- **Learned:** a multi-node session with the control plane on node 0 is viable. Podman gives a container backend on PACE that does not wait on the Firecracker acceptable-use answer, so it is used as the first real PACE backend (`docs/DECISIONS.md` D4) and as the runc arm of arm 4 later.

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
