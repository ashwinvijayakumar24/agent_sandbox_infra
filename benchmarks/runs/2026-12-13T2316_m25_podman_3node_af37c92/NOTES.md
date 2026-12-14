# M2.5: first multi-node session on PACE with rootless Podman (Slurm job 17124376)

Three `embers` `cpu-small` nodes (Xeon Gold 6226), 8 cores and 24 GB each. Node 0 ran Postgres 16 (conda, node-local disk, password auth), two schedulers and the API; nodes 1 and 2 each ran a Podman pool manager (16 warm containers, at most 8 created at once, no memory or pids limit because rootless Podman on PACE cannot set cgroup limits) and a worker with 16 slots. 3,000 replay tasks cycled through the 2,000 real RL episodes (v2 traces) with model latency at zero. Times in this folder are US Eastern.

Results:

- 3,000 tasks, 3,000 result rows, 0 duplicates, 0 non-terminal: the integrity check passed. Every attempt committed; there were no infrastructure failures.
- About 65,700 trajectories per hour over 164 s. Container creation p50 was 0.69 s, about half of Docker Desktop's time on the laptop.
- Queue wait dominates (p50 80 s) because all 3,000 tasks were submitted at once into 32 slots, and every task needs a fresh container: throughput is bounded by creation, as on the laptop.
- 7 observation mismatches in 6 episodes. Five are the programs already known to be nondeterministic (set ordering, `random`). The sixth, `Data_Structure_49543_I#5`, is not yet explained: this session's worker did not rerun mismatching steps or save their output. Both are added for the next session.
- After the run, node 0 stopped Postgres before the sandbox nodes finished shutting down, so their logs show connection errors after 23:16:34. This happened after the benchmark ended and does not affect the results; the session script now waits for each node to finish first. No containers were left on either node.

Raw: `raw/tasks.jsonl.gz` (per-task timeline), `raw/session/` (component logs, metrics snapshots, warm-pool count at start). The database dump stays on PACE.

Counts: valid run for M2.5 (integrity), with the one mismatch left to explain.
