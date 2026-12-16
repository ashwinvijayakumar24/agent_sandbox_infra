# Arm 9 with raised limits and the adapter backing off between reads (`m9t_agentsandbox_gvisor`)

## Setup

Arm 9 with raised limits and the adapter backing off between reads.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 178 s |
| Trajectories per hour, whole run | 60,805 |
| Steady state (middle 60% of completions) | 17.71 per second; 50.0 tasks running of 50.5 slots held |
| Run time p50 | 3.15 s |
| Sandbox create p50 | 0.84 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

About 9 reads per task instead of 197.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid.
