# Conformance on kind after the Kubernetes Reset fix

## Result

`TestRemoteResetKillsStrays` passes against a real sandbox pod under both
gVisor and runc. A process that escaped its command's process group with
`setsid` was killed by `Reset` (2 processes killed, the leftover file
removed). The rest of the suite also passes: gVisor 16 passed, 2 skipped;
runc 17 passed, 1 skipped; no failures.

## Why this run exists

Sandbox pods share one process namespace, so the pod's pause container is
PID 1. `sandboxd` used to kill stray processes during `Reset` only when it was
PID 1 itself. On Kubernetes it never is, so with in-run reuse a process left
behind by one task could keep running into the next task of the same run.
The design review that wrote `docs/DESIGN.md` found this by reading the code.

The fix (`43638da`) adds `sandboxd --pod-pid-namespace`, set only by the pod
spec. With it, `Reset` kills every visible process except itself and PID 1.
The envtest pod test now fails if the shared namespace is set without the
flag (checked by removing the flag: the test failed as intended).

**No recorded "before" run.** The M8 conformance run
(`2026-12-13T2240_m8_conformance_k8s_55e0e8c`) predates this test. The claim
that the test would have skipped on the old code comes from the code: without
the flag `Reset` reports `full: false`, and the test skips on that.

## Setup

- kind v0.32.0 cluster `asi` (Kubernetes v1.36.1) on the laptop, created by
  `scripts/kind/up.sh`, with the gVisor RuntimeClass. Images built from the
  working tree that became `43638da`.
- `scripts/kind/conformance.sh` creates a one-replica `SandboxPool` (the
  production pod spec and NetworkPolicy) and a runner pod, then runs
  `TestRemote*` from inside the cluster.
- gVisor ran with `PIDS_LIMIT=0`, which skips `pod_pids_limit`. Under gVisor
  that fork probe kills the whole pod, as recorded in M8. The first gVisor
  attempt kept the check, lost its pod exactly that way, and every later test
  failed to connect (`raw/sandbox_pod_gvisor_with_pod_pids_check.jsonl`).
  `process_limit` skips on both runtimes because neither claims it.

## Files

- `raw/sandbox_pod_gvisor.jsonl`, `raw/sandbox_pod_runc.jsonl`: the counted
  runs (test2json).
- `raw/sandbox_pod_gvisor_with_pod_pids_check.jsonl`: the first gVisor
  attempt.
- `raw/up_and_first_run.log`: cluster setup and the first attempt's output.

Counts: valid (gVisor and runc runs); the first gVisor attempt is kept as a
known failure of the pod_pids check, not counted.
