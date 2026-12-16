# One-node run while profiling the worker node with pidstat and perf (`prof2`)

## Setup

One-node run while profiling the worker node with pidstat and perf.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 1 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 600 |
| Wall time | 159 s |
| Trajectories per hour, whole run | 13,546 |
| Steady state (middle 60% of completions) | 3.80 per second; 27.4 tasks running of 27.6 slots held |
| Run time p50 | 4.67 s |
| Sandbox create p50 | 0.35 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

The node was 39% idle, so CPU was not the limit. The cause was stale neighbour entries, found in `diag2`.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: as a diagnosis; not for throughput.
