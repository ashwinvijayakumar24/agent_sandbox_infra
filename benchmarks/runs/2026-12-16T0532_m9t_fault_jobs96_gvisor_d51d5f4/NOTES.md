# Arm 7 while one spot worker was terminated through the EC2 API 60 s into the run (`raw/fault (`m9t_fault_jobs96_gvisor`)

## Setup

Arm 7 while one spot worker was terminated through the EC2 API 60 s into the run (`raw/fault.json`).

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 3,000 |
| Wall time | 659 s |
| Trajectories per hour, whole run | 16,380 |
| Steady state (middle 60% of completions) | 10.93 per second; 27.8 tasks running of 96.0 slots held |
| Run time p50 | 2.90 s |
| Job create to agent start p50 | 0.86 s |
| Agent end to Job done p50 | 2.65 s |
| Retried tasks; observation mismatches | 34; 0 |
| Duplicate results | 0 |

## What it means

Kubernetes also lost nothing, but slowly: the 34 interrupted Jobs got replacement pods 347 s after the kill (about 40 s to mark the node, then the default 300 s before eviction) and finished work at 358 s. Their Jobs still could not complete, because the dead node's pods stayed `Terminating`. This cluster has no cloud controller to remove a dead node, so the node object was deleted by hand at 596 s (`raw/intervention.json`) and the Jobs completed at once. The wall time of 659 s includes that wait; count 358 s as the recovery. A pod-level toleration like the one in `fa949b1` would also speed up Jobs.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid (one run).

*Corrected on 2026-12-16: the node object was deleted 549 s after the kill (`raw/intervention.json`). 596 s is when the last Jobs were marked complete.*
