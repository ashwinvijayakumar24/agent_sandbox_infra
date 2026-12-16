# Arm 7 again with the Kubernetes limits raised (`m9t_jobs192_gvisor`)

## Setup

Arm 7 again with the Kubernetes limits raised.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 184 s |
| Trajectories per hour, whole run | 58,821 |
| Steady state (middle 60% of completions) | 17.21 per second; 46.5 tasks running of 192.0 slots held |
| Run time p50 | 3.05 s |
| Job create to agent start p50 | 4.35 s |
| Agent end to Job done p50 | 3.72 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

With the limit gone, Jobs are limited by how fast nodes start and remove pods.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid.
