# Arm 8 (`m9t_asi_gvisor`)

## Setup

Arm 8: our control plane and warm pool with gVisor.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 3,000 |
| Wall time | 169 s |
| Trajectories per hour, whole run | 63,753 |
| Steady state (middle 60% of completions) | 18.69 per second; 52.6 tasks running of 53.2 slots held |
| Run time p50 | 3.13 s |
| Sandbox create p50 | 1.58 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

Limited by how fast nodes start and remove pods, not by the control plane.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid.
