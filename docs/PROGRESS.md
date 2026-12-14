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
