# Progress

A dated log of what was done in each working session. Newest entries at the bottom.

## 2026-12-13

- Wrote and revised `PLAN.md`: PACE-first design, three phases with checkpoints, Claude Code builds everything, RL repo stays read-only until the end of M6.
- Probed one PACE `embers` compute node (job 17101468): `/dev/kvm` is read-write, user namespaces work, cgroups are not writable, outbound HTTPS works. Details in `PLAN.md` section 2.9.
- Started M0.
- M0: repository, CI (Go vet, lint, race tests, replay smoke; Python client tests), local executor, trace format with hashed observations, replay agent, synthetic trace generator, benchmark run-folder recorder.
- M0: PACE two-node probe (cross-node TCP 9.9 Gbit/s, 1.4 TB local scratch, rootless Podman works). GPU-job-to-CPU-job TCP works (5.4 ms connect).
- M0: Python client with `RecordingSandbox` and an RL trace recorder that drives the RL repo's own episode code from a frozen checkout. Smoke recording on an H200 worked (8 episodes); the full 2,000-episode recording is running.
- M1: `sandboxd` (Connect/gRPC over TCP, Unix socket, or Firecracker vsock), shared `proc` package for limits (uid drop, cgroup v2 per command with `CLONE_INTO_CGROUP`, rlimits), conformance suite, sandbox image. Passes in Docker on macOS.
- M2: control plane. Postgres store (leases, heartbeats, reaper, fencing-token commits, advisory-lock leader election), weighted fair-share scheduler, workers running the replay agent, pool manager over the process and container backends, `asi-api` (RunService), Prometheus metrics, `asi-bench`, and `asi-chaos`. The 1,000-task chaos test passes on the laptop with 0 duplicates; a 200-task version runs in CI.
- M2: the Docker backend run found two pool-manager bugs (a reconciliation race that failed healthy sandboxes, and leaked containers on shutdown). Both are fixed with a test that reproduces the race.
- M0: the full trace recording finished on an H200 (1,976 episodes, 6,218 sandbox calls, 7.5 min). Replay on PACE found 14 mismatches: 9 from the interpreter's symlinked path in tracebacks, 5 from programs that print sets under hash randomization. Trace format v2 normalizes Python paths and stores output text; replay now reruns a mismatching step to classify nondeterministic programs. Re-recording as v2.
- M2.5 started: Postgres 16 conda env on PACE, a PACE sandbox image built with rootless Podman, and a multi-node session script.
- M8: Kubernetes backend on kind. `SandboxPool` CRD and controller (warm pods, dead-pod replacement, orphan cleanup, resize, outdated-pod rollover, reclaiming pods of vanished agents) with envtest tests; `KubernetesBackend` claims warm pods by label with optimistic locking (`docs/DECISIONS.md` D6); hardened pods with a deny-all-egress NetworkPolicy; gVisor installed in kind on Apple Silicon. The control plane runs inside the cluster because the macOS host cannot reach pod IPs (`scripts/kind/up.sh`, `scripts/kind/deploy.sh`). Conformance passes under runc and gVisor, the 20%-pod-deletion chaos run gives 0 duplicates, and replay results are identical on Docker and Kubernetes. `PLAN.md` section 2.7 now reflects the Agent Sandbox source.
- M2.5: the replay agent's trace v2 recording (2,000 episodes) replays on PACE through rootless Podman with 0 mismatches beyond known nondeterministic programs. First 3-node session (job 17124376): 3,000 tasks, 0 duplicates, about 65,700 trajectories per hour; container creation p50 0.69 s.
- M4 groundwork: in-run sandbox reuse with a reset RPC (8× throughput on the laptop at `reuse_max=20`), adaptive warm-pool sizing, a generated Grafana dashboard, a result-stream consumer that survives an API restart, and a fault-injection mode for PACE sessions. The first PACE fault session failed on two bugs (a fault loop that repeated faults every second, and a pool-manager panic on a container killed at start); both are fixed and the session reran.
- M6 groundwork: `SandboxService` (RunOnce, sessions with TTLs, reuse keys) and the Python `RemoteSandbox`. The RL repo's own sandbox test suite passes against it (30 passed, 4 skipped on Docker Desktop). Running that suite found that container sandboxes had network access; on Linux, containers now have no network and sandboxd is reached through a forwarded Unix socket.
- M7: priority is a strict tier across tenants, with weighted fair share inside a tier, and a warm reserve that batch work cannot take. `asi-fair` measures shares, quotas and RL queue wait; a 3-minute laptop trial passed all three checks (ratio 1.98 for a 2:1 target, cap never exceeded, RL p99 wait 0.73 s).
- M5: eval mode. Go port of the RL repo's code episode and grader with golden vectors from the RL repo's own code, an OpenAI-compatible model client with a shared rate limiter and retries, the `code_llm` agent, and `asi-eval` (run, report, compare) with a bit-exact port of the RL repo's cluster bootstrap. See `docs/eval_mode.md`. The PACE eval-match run is still to do.

## 2026-12-14

- M4 / Checkpoint A: PACE fault session passed (6,000/6,000, 0 duplicates, 227/227 retried tasks recovered, failover 0.78 s). Checkpoint A arms recorded: cold vs warm, reuse, and 1×/2×/4× overcommit on 2 sandbox nodes. README v1 and `benchmarks/checkpoints/checkpoint-a.md` written; tagged `checkpoint-a`. Incidents recorded in FINDINGS: SIGBUS from overwriting binaries on PACE storage (now versioned releases), and a reuse arm voided by an image without `Reset` (images now carry their commit).
- M6: RunOnce claims served FIFO; reuse-key reservations bounded and scoped by tenant; pool manager `--max-total` cap. With the cap, RemoteSandbox plus reuse beats LocalSandbox on equal cores up to 128 clients. The RL suite's host-PID test is local-only now; the Go conformance suite checks grandchild survival inside the sandbox. The RL-repo commit is proposed in `docs/rl_repo_change.md` and waits for approval (B2).
- M5: eval-match passed on PACE: sampled pass@1 0.486 (asi) vs 0.468 (RL repo), paired difference CI contains 0. The frozen RL checkout moved to a86c569 for the RL repo's keep-alive fix (eval-protocol files byte-identical).
- M7: PACE fairness run passed (ratio 1.989 for 2:1, capped tenant peak 4, RL p99 0.93 s). The scheduler now exports per-tenant active counts and caps as metrics, and `asi-fair --scrape` checks the quota from them.
- CI: three timing-dependent tests fixed; the leader lock is now keyed by schema.
- M6 check 6.3 / Checkpoint B: the RL trainer ran 20 GRPO steps through `RemoteSandbox` with no RL-repo change (13,603 sandbox calls, 0 errors; training 405 s vs 626 s with the local sandbox). The first attempt hung in the trainer's step-10 resume checkpoint in both arms (an RL-trainer issue); the rerun disabled periodic checkpoints. All 11 Checkpoint B checks pass; tagged `checkpoint-b`. B2 no longer blocks anything.
- M9 (the parts that need neither AWS nor Firecracker): `docs/DESIGN.md` (plan 2.4-2.6 as built) and `docs/BOTTLENECKS.md` (PACE half of the predictions). Zero-latency arms on PACE: 2× overcommit +0.6%, reuse +31%.
- Reset now kills stray processes on Kubernetes (`sandboxd --pod-pid-namespace`), verified on kind under gVisor and runc.
- M3 / A8: Firecracker on PACE, by the owner's decision before PACE's answer (D7). `sandboxd --vm-init`, a read-only ext4 root built from the sandbox image, and a `Firecracker` backend in the pool manager. Conformance 10/10 protections; ready 0.68 s. Against Podman: -2.6% at 0.2× latency, -15% with no latency, equal with reuse, equal under the A1 faults. The warm pool cuts Firecracker task latency 20% (Podman 6%).
- Bug found by the Firecracker fault runs: killed VMs leaked memory budget until a node stopped creating (fixed in `af2fdc2`; two runs kept, not counted).
- Arm 6 (stretch goal): Firecracker snapshot restore. Restore to ready 53-62 ms (boot 0.67 s); with no model latency 89,722/h, +20% over Podman and +41% over booted Firecracker; within 4% of both at 0.2× latency. Restored VMs reseed their random generator (VMGenID). New `asi-exec` command for checking one sandbox by hand.
- Still blocked: the AWS run (B3, credentials); `v1.0` waits for B3.

## 2026-12-15

- Headline scale session (A10): 50,000 replayed trajectories on 11 Podman nodes (132 cores, 264 slots), 365,043/h overall and 438,517/h in steady state, slots 97% busy, no duplicates. An 8-node whole-node request waited about 6 hours and was cancelled unstarted; half-node requests started about 15 minutes after submission.
- Bottleneck found by it: the submit transaction (76 s, 2 GB of inline episode specs). Fixed in `f034561` with a content-addressed `task_specs` table; new `asi-submitbench` measures submit alone (50,000 tasks: 40 s to 5 s on the laptop). Re-run on PACE: submit 12 s, whole run 416,095/h (+14%).
- The re-run landed on a degraded machine (sandbox creation 24x slower) whose pool manager was declared dead while alive, because its heartbeat shared the control loop; 3 tasks retried, one late commit fenced, exactly-once held. Heartbeat moved to its own goroutine (`7542a59`). Third run, on the same machine: no false death, no retries, 414,643/h.
- M9 tooling: `asi-k8s-jobs` (the Job-per-task baseline), an Agent Sandbox backend, client-side rate-limit flags, and `scripts/aws/` (start, deploy, run, tune, fault, tear down). Smoke-tested on kind with 60 tasks per arm.

## 2026-12-16 (UTC)

- M9 / phase 3: the EC2 session, k3s with gVisor on spot workers (D8). Estimated cost $4.46 of the $20 limit; everything terminated.
- Setup faults fixed on the way: a Python 3.11 image replaying 3.12 traces, a kubelet flag that no longer exists, an image server that never started.
- Stale neighbour entries on reused pod addresses found with a packet capture and fixed (`5ac028a`): 3.8 to 6.5 tasks/s per node.
- Main comparison at stock limits, then again with limits raised, because the Jobs baseline was held by a stock 20 requests/s limit (D9). Tuned: asi 18.5, Agent Sandbox 17.7, Jobs 17.2, runc 24.8, reuse 33.8 tasks/s.
- client-go's default limit, set by hand: -83%.
- Worker terminated mid-run: nothing lost; a 355 s hang found and fixed (`fa949b1`).
- README v3, DESIGN, BOTTLENECKS and the final checkpoint written; `v1.0` tagged.
