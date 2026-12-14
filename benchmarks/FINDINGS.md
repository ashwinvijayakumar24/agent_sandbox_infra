# Findings

An append-only log with one dated entry per benchmark or measurement run, including failed and aborted runs. Each entry gives the question, the headline numbers, what was learned, and a link to the run folder under `benchmarks/runs/`. Entries are never deleted; a wrong conclusion is corrected by a later entry.

## 2026-12-13: PACE compute-node capability probe

- **Question:** can an `embers` CPU job run microVMs, containers, or Kubernetes?
- **Run:** Slurm job 17101468, node atl1-1-02-002-27-2, 4 CPUs, 187 GB node memory.
- **Results:** `/dev/kvm` read-write; unprivileged user and network namespaces work; the job's cgroup directory is root-owned and not writable; rootless Podman failed because `XDG_RUNTIME_DIR` was unset; outbound HTTPS to PyPI returned 200.
- **Learned:** Firecracker is possible on PACE; Kubernetes is not. This fixed the two-backend design (`docs/DECISIONS.md` D1).
