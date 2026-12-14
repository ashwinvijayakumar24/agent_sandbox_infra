# PACE probe, M0 (job 17120845)

Two `embers` `cpu-small` nodes, 4 CPUs each, 30-minute limit; ran for 13 seconds after a short queue wait.

- Both nodes: Xeon Gold 6226 (24 cores), 187 GB, RHEL 9 kernel 5.14, `/dev/kvm` world-read-write.
- `/tmp` is a 1.4 TB local scratch volume, so VM root filesystems and per-run work directories can live on local disk.
- Rootless Podman runs an Alpine container once `XDG_RUNTIME_DIR` points at a private directory. There are no `/etc/subuid` entries, so Podman falls back to a single-UID user namespace; that is enough for one-user sandboxes but means containers cannot use multiple UIDs.
- Cross-node TCP: 1.85 ms to connect, 9.87 Gbit/s for a 2 GiB stream (Python, one connection). The control plane on node 0 can serve workers on other nodes.
- Not yet tested: TCP from a GPU job to a CPU job (done in the trace-recording job).

Counts: valid run.
