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
