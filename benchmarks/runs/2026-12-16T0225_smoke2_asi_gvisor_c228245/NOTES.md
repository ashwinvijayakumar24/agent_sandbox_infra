# Repeat of the smoke run with Python 3 (`smoke2_asi_gvisor`)

## Setup

Repeat of the smoke run with Python 3.12 in the image.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 1 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 600 |
| Wall time | 173 s |
| Trajectories per hour, whole run | 12,481 |
| Steady state (middle 60% of completions) | 3.74 per second; 16.7 tasks running of 16.7 slots held |
| Run time p50 | 3.91 s |
| Sandbox create p50 | 3.11 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

No false mismatches any more. Slowed by the stale neighbour entries found later.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: for the Python fix only; not for throughput (stale neighbour entries).
