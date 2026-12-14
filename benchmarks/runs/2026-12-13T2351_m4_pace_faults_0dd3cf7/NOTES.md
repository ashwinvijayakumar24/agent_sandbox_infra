# M4: fault-injection session on PACE (Slurm job 17125666)

**Result: every guarantee held under the PACE fault schedule.** 6,000 of 6,000 tasks ended with exactly one result, no result was duplicated or lost, every task whose attempt was killed was retried and recovered, and a client following the result stream through the API received all 6,000 results in order despite the API being killed.

## Setup

Four `embers` `cpu-small` nodes (Intel Xeon Gold 6226, 8 cores and 24 GB each). Node 0 ran Postgres 16, two schedulers (one leader, one standby) and the API. Nodes 1 to 3 each ran a rootless-Podman pool manager (16 warm containers, created with **no network**: sandboxd is reached through a forwarded Unix socket) and a worker with 16 slots. 6,000 replay tasks cycled through the 2,000 real RL episodes (trace v2), with model latency scaled to 0.2× of the recording. Times here are US Eastern.

## Faults (`raw/session/node0/faults.txt`, 29 events)

- Every 20 s, `kill -9` of a random sandbox container on a random live sandbox node.
- Every 60 s, `kill -9` of the worker on a random live sandbox node (restarted 1 s later).
- At 45 s, `kill -9` of the scheduler leader. The standby became leader 0.78 s later (killed 23:45:31.51, standby leading 23:45:32.29) and the killed scheduler was restarted as the new standby.
- At 75 s, `kill -9` of `asi-api` while `asi-bench --stream-api` followed results through it; restarted after 2 s.
- At 100 s, node 3 was lost: its pool manager, worker and every container killed with `kill -9`, and nothing restarted.

## Results (`summary.json`)

| Measure | Value |
|---|---|
| Results / tasks | 6,000 / 6,000 |
| Duplicate results, rejected late commits | 0, 0 |
| Tasks retried after an infrastructure failure | 227, all recovered |
| Lost leases (worker killed mid-task) | 193 |
| Infrastructure failures reported by workers | 34 (10 "sandbox vanished", 24 connection errors, mostly to the lost node) |
| Stream: received, duplicates, gaps, reconnects | 6,000, 0, 0, 5 |
| Throughput | about 54,200 trajectories per hour (398 s), on two surviving sandbox nodes for most of the run |
| Container creation p50 | 0.18 s (0.69 s in the earlier session, which published a port per container) |
| Observation mismatches | 3, all in `Taco_69682_I#3`, which asserts on `random.randint`; 11 other steps were classified nondeterministic by rechecking |

Queue wait (p50 178 s) reflects submitting all 6,000 tasks at once into 32 to 48 slots, not slowness under faults.

## Observations

- **Creating containers without a network is about 4× faster** on PACE (0.18 s versus 0.69 s at p50): rootless Podman skips setting up the user-mode network and port forwarding.
- **The lost node left 3 containers running** (`raw/session/node3/containers_left.txt`). They were being created by `podman run` processes that the pool manager had started before it was killed; `kill -9` of the pool manager does not kill those child processes. On a real lost node this does not matter, but a pool manager restarted on the same machine under a new id would not clean them up. Follow-up: a pool manager should remove containers of dead agents on its node at startup.
- Most infrastructure failures (connection refused to 172.27.145.101) are tasks assigned to node 3's warm sandboxes in the seconds before the reaper declared its agent dead. They were retried elsewhere, as designed.

Counts: valid M4 fault-tolerance run.
