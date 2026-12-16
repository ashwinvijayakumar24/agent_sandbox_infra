# Arm 8 while one spot worker was terminated through the EC2 API 60 s into the run (`raw/fault (`m9t_fault_asi_gvisor`)

## Setup

Arm 8 while one spot worker was terminated through the EC2 API 60 s into the run (`raw/fault.json`).

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 209 s |
| Trajectories per hour, whole run | 51,634 |
| Steady state (middle 60% of completions) | 14.64 per second; 41.3 tasks running of 56.8 slots held |
| Run time p50 | 3.14 s |
| Sandbox create p50 | 1.92 s |
| Retried tasks; observation mismatches | 20; 1 |
| Duplicate results | 0 |

## What it means

The same fault with the eviction fix (`fa949b1`). All 20 interrupted tasks recovered, with no duplicates, and the last result came 146 s after the kill instead of 360 s. Two worker nodes did the rest of the work.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid (one run).

*Corrected on 2026-12-16: 146 s is when the whole run ended, not the recovery time of one task. The 20 interrupted tasks restarted about 135 s after the kill, as the queue emptied.*
