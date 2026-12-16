# Plain Jobs on one node, for comparison with the tuning runs (`tune_jobs`)

## Setup

Plain Jobs on one node, for comparison with the tuning runs.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 1 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 600 |
| Wall time | 206 s |
| Trajectories per hour, whole run | 10,470 |
| Steady state (middle 60% of completions) | 2.97 per second; 8.1 tasks running of 32.0 slots held |
| Run time p50 | 3.14 s |
| Job create to agent start p50 | 3.64 s |
| Agent end to Job done p50 | 4.34 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

Later found to be limited by kube-controller-manager, not by the node.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: as a diagnosis; not for throughput.
