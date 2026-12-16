# First Firecracker microVM on PACE (M3 smoke test)

## Result

One Firecracker microVM booted on an `embers` CPU node and passed the whole
conformance suite over vsock. Launch to a ready `sandboxd` took **0.68 s**.
It claims all ten protections, including the two rootless Podman on PACE
cannot provide: `process_limit` (per-run cgroups inside the guest) and
`fs_write_isolation` (commands run as a non-root user on a read-only root).
`TestRemoteResetKillsStrays` passes too.

| Check | Result |
|---|---|
| Conformance (`TestRemote`) | 16 passed, 1 skipped (`pod_pids_limit`, Kubernetes only) |
| Reset kills a `setsid` stray | passed |
| Launch to `SANDBOXD_READY` | 0.68 s (0.65 s in the first attempt) |

This ran without a reply from PACE to the acceptable-use email; the owner
chose to go ahead on 2026-12-14 (recorded in `docs/DECISIONS.md` as D7).

## Setup

- Firecracker v1.18.0 from the official GitHub release, SHA-256 checked
  against the release's own checksum file. No jailer (it needs root);
  Firecracker's default seccomp filter applies.
- Guest kernel `vmlinux-6.18.65` from Firecracker's CI artifacts, fetched
  the way Firecracker's getting-started guide does, pinned here by SHA-256.
  Its config has vsock, virtio block, ext4, tmpfs, cgroups (memory, pids)
  and seccomp built in.
- Root filesystem: the PACE sandbox image (Python 3.12) plus the current
  `sandboxd`, packed by `scripts/pace/fc_rootfs.sh` into a 141 MB read-only
  ext4 image.
- One vCPU and 512 MiB per VM. No network device, only vsock.
- `sandboxd --vm-init` is the guest's init: it mounts `/proc`, cgroups and
  memory-backed `/run`, `/tmp` and `/work`, runs `sandboxd` as its child and
  reaps orphans as PID 1.

## Files

`raw/`: `env.txt` (node, `/dev/kvm`, versions), `console.log` (the guest's
serial console), `boot.txt`, `conformance.txt` (the full test output).
The earlier attempt, on an uncommitted build of the same code, is in
[`…1446_m3_fc_smoke_2ccf06c`](../2026-12-14T1446_m3_fc_smoke_2ccf06c/).

Counts: valid.

*Corrected on 2026-12-16: the question to PACE was drafted but never sent, so there was no reply to wait for. See D7 in `docs/DECISIONS.md`.*
