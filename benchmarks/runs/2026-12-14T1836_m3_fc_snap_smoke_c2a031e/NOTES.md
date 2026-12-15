# Firecracker snapshot restore on PACE (arm 6 smoke test)

## Result

Restoring a snapshot gives a ready `sandboxd` in **53-62 ms** (median 58 ms over 8 restores), against **0.67 s** to boot the same VM: about 11 times faster. The restored VMs work and are independent:

| Check | Result |
|---|---|
| Template boot to ready | 0.67 s |
| Snapshot (pause, then full snapshot) | 0.49 s, once; 512 MiB memory file, 14 KB state file |
| Restore to ready, 8 VMs one after another | 53-62 ms each |
| Random numbers drawn in each restored VM | 8 of 8 distinct (Python `random` and `os.urandom`) |
| Conformance against a restored VM | passed (only `pod_pids_limit` skipped, Kubernetes only) |
| Memory of 8 restored VMs | 349 MB total RSS for the 8 Firecracker processes |

## Why the checks matter

- **Random state.** A snapshot freezes the guest kernel's random generator. If restored VMs did not reseed, every sandbox would draw the same "random" numbers, which breaks any task that depends on randomness and makes generated secrets predictable. The guest kernel was built with `CONFIG_VMGENID`; Firecracker changes the VM generation id on restore, and the kernel reseeds. All 8 draws differed.
- **One socket per VM.** A snapshot records the vsock socket path. The template's path is relative (`v.sock`) and each restored VM's Firecracker runs in its own directory, so each gets its own socket from the same snapshot.
- **Memory.** Restored VMs map the one memory file copy-on-write: a page is copied only when a VM writes to it. The 349 MB RSS for 8 VMs counts shared, file-backed pages once per process, so the real footprint is lower; it was not measured more precisely.

## Setup

`scripts/pace/fc_snap_smoke.sh` on one `embers` node (job 17164799): boot a template VM (1 vCPU, 512 MiB, no network, read-only root with `sandboxd` from `fccc25c`), run `python3` once in it, pause, take a full snapshot to node-local `/tmp`, kill it, then restore 8 VMs from the snapshot one after another. Everything was under the job's `/tmp` and deleted at the end. An earlier attempt the same evening (job on `fdbc341`) restored VMs too but wrote no output because the output path was relative; it is not recorded.

Counts: valid (one run).
