# M8 chaos test on kind: deleting 20% of sandbox pods every 10 seconds

**Result: 1,000 of 1,000 tasks succeeded with exactly 1,000 result rows and 0 duplicates, while 60 sandbox pods were deleted in 15 rounds.** This run counts for the M8 "done when" item.

## Setup

- kind cluster `asi` (one control-plane node and one worker node) on Docker Desktop, Apple Silicon. Sandbox pods run under gVisor.
- In the cluster: the SandboxPool controller, two schedulers (leader and standby), two pool managers on the kubernetes backend (each keeps 6 claimed sandboxes warm in Postgres), and two workers with 8 slots each. The `SandboxPool` keeps 8 unclaimed pods.
- Postgres runs on the host (database `asi_k8s`); pods reach it through `host.docker.internal`.
- `asi-k8s-chaos` ran on the host. It submitted 1,000 replay tasks cycling through 300 synthetic episodes (`asi-tracegen -n 300 -seed 21`) with model latency scaled to 0.2. Starting 5 s after submission and every 10 s after that, it deleted a random 20% of the pool's live pods (rounded up), warm and claimed alike, with no grace period.

## Results

| Metric | Value |
|---|---|
| Tasks succeeded | 1,000 / 1,000 |
| Result rows / duplicates | 1,000 / 0 |
| Kill rounds / pods deleted | 15 / 60 |
| Deleted pods that were claimed | 37 |
| Attempts that failed for infrastructure reasons | 13 (12 tasks; all recovered) |
| Stale commits rejected by the fencing check | 2 |
| Throughput | about 23,800 trajectories per hour |

Each round found 13 to 22 live pods, so it deleted 3 to 5. Only 13 attempts failed even though 37 claimed pods were deleted. A claimed pod is often still a warm sandbox in Postgres, published but not yet handed to a task. When it vanishes, the pool manager's reconciliation marks the row dead and no task is affected. When the pod was in use, the worker's call failed, the attempt was marked as an infrastructure failure, and the task was retried on another sandbox.

The two rejected commits are the fencing check doing its job. An attempt whose lease had already been reassigned tried to commit and was refused, so no task got a second result.

Queue wait dominates task latency (p50 70 s of 72 s) because all 1,000 tasks were submitted at once into 16 worker slots. That is expected for a batch and is not a Kubernetes cost.

Counts: valid run.
