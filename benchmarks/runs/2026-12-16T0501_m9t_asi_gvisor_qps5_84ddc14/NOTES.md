# The trap the plan named (`m9t_asi_gvisor_qps5`)

## Setup

The trap the plan named: client-go's default of 5 requests/s with bursts of 10, applied to our controller and pool managers.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 600 |
| Wall time | 162 s |
| Trajectories per hour, whole run | 13,339 |
| Steady state (middle 60% of completions) | 3.15 per second; 8.6 tasks running of 8.7 slots held |
| Run time p50 | 3.10 s |
| Sandbox create p50 | 7.21 s |
| Retried tasks; observation mismatches | 0; 0 |
| Duplicate results | 0 |

## What it means

Sandbox supply, not the nodes, becomes the limit. controller-runtime no longer applies this default by itself, so it was set by hand.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid.
