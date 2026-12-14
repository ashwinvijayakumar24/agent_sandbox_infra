# M1 replay smoke: 300 synthetic episodes on the sandboxd executor

Synthetic traces (`asi-tracegen -n 300 -seed 7`, 75% short, 20% medium, 5% adversarial loops and output floods), recorded on the macOS local executor, replayed at 0x model latency with 8 episodes in flight. Executor: sandboxd in one Docker Desktop container (linux/arm64, runc), over TCP.

Counts: valid run. Small and single-machine: this checks correctness and gives a per-call overhead number, not a throughput claim.
