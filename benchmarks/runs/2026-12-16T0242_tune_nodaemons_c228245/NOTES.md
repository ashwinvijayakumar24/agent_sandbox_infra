# One-node tuning (`tune_nodaemons`)

## Setup

One-node tuning: larger pools, then host daemons stopped, to find what held throughput near 3.8 tasks/s.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 1 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 600 |
| Wall time | 156 s |
| Trajectories per hour, whole run | 13,837 |
| Steady state (middle 60% of completions) | 3.80 per second; 27.2 tasks running of 27.3 slots held |
| Run time p50 | 4.69 s |
| Sandbox create p50 | 0.87 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

Neither changed the rate. The cause was stale neighbour entries, found in `diag2`.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: as a diagnosis; not for throughput (stale neighbour entries).
