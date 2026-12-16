# Arm 7 again with the Kubernetes limits raised (`m9t_jobs96_gvisor`)

## Setup

Arm 7 again with the Kubernetes limits raised.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 3,000 |
| Wall time | 217 s |
| Trajectories per hour, whole run | 49,797 |
| Steady state (middle 60% of completions) | 14.75 per second; 38.8 tasks running of 96.0 slots held |
| Run time p50 | 2.95 s |
| Job create to agent start p50 | 1.00 s |
| Agent end to Job done p50 | 2.78 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

With the limit gone, Jobs are limited by how fast nodes start and remove pods.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid.
