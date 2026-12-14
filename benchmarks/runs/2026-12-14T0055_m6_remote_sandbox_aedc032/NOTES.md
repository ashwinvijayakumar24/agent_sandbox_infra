# M6: RemoteSandbox with the sandbox cap — the first fair comparison with reuse (Slurm job 17127967)

**Result: with reuse, the remote sandbox beats the RL repo's local sandbox on equal cores at 16 to 128 concurrent clients (49–74 against 35–56 executions/s) and comes within 9% at 256. Without reuse it stays slower (35–41/s).** Every reference solution passed at every level.

## Setup

4 `embers` nodes (Xeon Gold 6226, 8 cores each): node 0 runs Postgres, the schedulers, `asi-api` and the RL repo's benchmark client; nodes 1 to 3 each hold **at most 8 sandboxes** (`asi-poolmgr --target 8 --max-total 8`), so 24 sandboxes on 24 cores, against LocalSandbox's 24 slots on one 24-core node of the same CPU model. The cap is what makes this run fair: every sandbox node ended with exactly 8, where the two previous runs grew to 30–139 per node. Workload: the RL repo's own `pts.bench.m5_sandbox` (frozen commit 969c73c), unchanged, with `RemoteSandbox` swapped in.

## Results (executions/s; latency p50 / p99)

| Clients | Remote, fresh | Remote, reuse 20 | Local (24 slots) |
|---|---|---|---|
| 16 | 35.4; 0.37 / 0.64 s | 48.9; 0.26 / 0.42 s | 34.6; 0.38 / 0.51 s |
| 64 | 40.7; 1.41 / 1.88 s | 73.5; 0.68 / 1.04 s | 54.4; 0.94 / 1.28 s |
| 128 | 39.2; 2.94 / 3.85 s | 68.4; 1.11 / 3.23 s | 55.6; 1.95 / 2.34 s |
| 256 | 36.4; 6.07 / 10.18 s | 52.3; 3.48 / 7.62 s | 57.3; 4.13 / 4.51 s |

`asi_runonce_total`: 1,514 reused, 1,102 fresh, 2 failed (the API retries once; neither surfaced as a benchmark error). 22 idle reservations were evicted for other callers; no claim timed out.

## Reading it

- **Why reuse wins.** A fresh call destroys its sandbox and the node must create a new one on the same cores; with reuse the sandbox is reset and handed back. On these nodes that difference is larger than the remote path's per-call overhead, so remote-with-reuse passes local, which pays neither cost but caps at 24 slots.
- **The 256-client tail.** p99 is 7.6 s against 4.5 s locally: with every sandbox busy, requests queue in the API's FIFO and some are served by a fresh sandbox after an eviction. Throughput at 256 (52 against 57) is the honest weak point.
- **Do not compare the in-sandbox time columns** between remote and local in the raw files: the two sandboxes measure "execution" at different boundaries (sandboxd's own wall time against LocalSandbox's process spawn and wait). The end-to-end throughput and latency above are measured identically, by the same client code.

## The RL test suite in this run

`raw/pytest_remote.txt`: 29 passed, 1 failed, 4 skipped. The failure, `test_children_are_killed_with_the_group`, is the test's assumption, not the sandbox: it checks a process ID printed inside the sandbox against the *test machine's* processes. The sandbox's process lives on another node in its own PID namespace, so on node 0 the number named an unrelated process owned by another user (`PermissionError`); earlier runs passed by luck. The property is now checked from inside the sandbox by the Go conformance suite (`wall_timeout_kills_group` gained a grandchild-survival check, shown to fail when only the top process is killed), and the RL test is listed as local-only in the wrapper with that reason.

Counts: valid (both arms).
