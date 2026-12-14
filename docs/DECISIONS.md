# Decisions

Each entry records a non-obvious choice, the alternatives, and the evidence behind it.

## D1. Two sandbox backends: Firecracker on PACE, gVisor on Kubernetes (2026-12-13)

PACE compute nodes expose `/dev/kvm` read-write but do not let jobs manage cgroups, so Kubernetes cannot run there while Firecracker microVMs can. The scale benchmark runs on PACE for free; a short AWS run (about $10) covers the Kubernetes behavior. See `PLAN.md` sections 0 and 2.9.

## D2. Postgres holds work, backends only provide capacity (2026-12-13)

Tasks, attempts and results live in Postgres with `SELECT ... FOR UPDATE SKIP LOCKED` claiming. This keeps thousands of fast-changing objects out of etcd and makes the scheduler identical across backends. See `PLAN.md` section 2.4.

## D3. The RL repo is read-only until the end of M6 (2026-12-13)

The Python client (`RecordingSandbox`, `RemoteSandbox`) lives in this repo under `clients/python/asi_sandbox/`. The RL repo is still under active development, so it is run from a frozen checkout, and only one small, approved commit is made to it at the end of M6.
