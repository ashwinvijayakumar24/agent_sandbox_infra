# M2 chaos test on the laptop

`asi-chaos` launched the control plane as separate processes against Postgres 16 in Docker: two schedulers (leader plus standby on the advisory lock), two pool managers on the process backend (24 warm sandboxes each), and four workers with 16 slots each. It submitted 1,000 replay tasks (300 synthetic episodes cycled, model latency scaled to 0.2x, 3 s leases) and injected faults while the run was in flight:

- `kill -9` a random worker every 10 s, restarting it 1 s later under a new id;
- `kill -9` the scheduler leader once at 20 s (the standby took over);
- `kill -9` a random `sandboxd` every 7 s (reconciliation finds the vanished sandbox and fails its attempt);
- `kill -9` one pool manager at 35 s and replace it with a new agent id (a node-agent loss: its sandboxes are declared dead when its heartbeat goes stale).

Result: 1,000 of 1,000 tasks succeeded, 1,000 result rows, 0 duplicates, 0 non-terminal tasks. 100 tasks had at least one attempt lost to a fault, and all 100 reached a valid result. The previous unrecorded run of the same test also had one late commit rejected by the fencing check, which is the guard working as designed.

Throughput (about 76,000 trajectories per hour here) is a laptop number with short synthetic tasks and macOS process costs; it is not a capacity claim. The point of this run is the integrity check. Raw per-task timelines are in `raw/tasks.jsonl` and the fault log in `raw/faults.json`.

Counts: valid run.
