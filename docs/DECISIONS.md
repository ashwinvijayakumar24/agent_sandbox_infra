# Decisions

Each entry records a non-obvious choice, the alternatives, and the evidence behind it.

## D1. Two sandbox backends: Firecracker on PACE, gVisor on Kubernetes (2026-12-13)

PACE compute nodes expose `/dev/kvm` read-write but do not let jobs manage cgroups, so Kubernetes cannot run there while Firecracker microVMs can. The scale benchmark runs on PACE for free; a short AWS run (about $10) covers the Kubernetes behavior. See `PLAN.md` sections 0 and 2.9.

## D2. Postgres holds work, backends only provide capacity (2026-12-13)

Tasks, attempts and results live in Postgres with `SELECT ... FOR UPDATE SKIP LOCKED` claiming. This keeps thousands of fast-changing objects out of etcd and makes the scheduler identical across backends. See `PLAN.md` section 2.4.

## D3. The RL repo is read-only until the end of M6 (2026-12-13)

The Python client (`RecordingSandbox`, `RemoteSandbox`) lives in this repo under `clients/python/asi_sandbox/`. The RL repo is still under active development, so it is run from a frozen checkout, and only one small, approved commit is made to it at the end of M6.

## D4. Rootless Podman is the first PACE backend; Firecracker follows the acceptable-use answer (2026-12-13)

The M0 probe showed rootless Podman works in `embers` jobs once `XDG_RUNTIME_DIR` is set. Firecracker is gated on PACE support's answer (`docs/BLOCKERS.md` B1), which needs the owner to send an email. Building a Podman backend first lets the control plane run real multi-node sessions on PACE immediately, and it is needed anyway for arm 4 (Firecracker versus runc) and as the fallback if PACE says no. Isolation tier is weaker (namespaces, not a VM), and every result produced with it says so.

## D5. Recorded traces come from the RL repo's own episode code, injected from outside (2026-12-13)

The RL repo passes sandbox objects directly into `run_code_episode` and `evaluate_checkpoint`, and its training CLI imports `LocalSandbox` inside `run()`. So the recorder calls those library functions with a `RecordingSandbox` that wraps `LocalSandbox`, and the GRPO test later swaps the class at import time. No change to the RL repo is needed. The RL harness sends `cmd[0] = sys.executable`, so replay rewrites recorded Python paths to the target's interpreter.
