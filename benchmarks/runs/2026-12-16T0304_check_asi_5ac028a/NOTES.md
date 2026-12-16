# First three-node run after the stale-neighbour fix (`5ac028a` (`check_asi`)

## Setup

First three-node run after the stale-neighbour fix (`5ac028a`: a /21 per node and `gc_thresh1=0`).

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 1,799 |
| Wall time | 96 s |
| Trajectories per hour, whole run | 67,506 |
| Steady state (middle 60% of completions) | 19.39 per second; 55.5 tasks running of 56.2 slots held |
| Run time p50 | 3.05 s |
| Sandbox create p50 | 1.40 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

Throughput per node rose from about 3.8 to 6.5 tasks/s and the stalls disappeared.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: as the check of the fix.
