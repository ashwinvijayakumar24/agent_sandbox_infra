# In-run reuse (`m9t_asi_gvisor_reuse20`)

## Setup

In-run reuse: a sandbox serves up to 20 tasks of the run, with a reset between tasks.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 102 s |
| Trajectories per hour, whole run | 106,188 |
| Steady state (middle 60% of completions) | 33.80 per second; 93.9 tasks running of 94.9 slots held |
| Run time p50 | 3.06 s |
| Sandbox create p50 | 0.08 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

Removes most pod starts, which are the limit in the other arms.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid (one run).
