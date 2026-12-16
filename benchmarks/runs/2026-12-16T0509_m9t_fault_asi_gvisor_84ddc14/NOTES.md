# Arm 8 while one spot worker was terminated through the EC2 API 60 s into the run (`raw/fault (`m9t_fault_asi_gvisor`)

## Setup

Arm 8 while one spot worker was terminated through the EC2 API 60 s into the run (`raw/fault.json`).

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** raised with `scripts/aws/tune.sh` (500 requests/s for kube-controller-manager and kubelet, 50 parallel Job syncs).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 421 s |
| Trajectories per hour, whole run | 25,630 |
| Steady state (middle 60% of completions) | 13.77 per second; 38.3 tasks running of 57.5 slots held |
| Run time p50 | 3.15 s |
| Sandbox create p50 | 1.93 s |
| Retried tasks; observation mismatches | 24; 1 |
| Duplicate results | 0 |

## What it means

All 24 interrupted tasks were retried and recovered, with no duplicates. 17 of the lost attempts ended within about 13 s of the kill (16 by lease expiry), but 7 were held by surviving workers talking to pods on the dead node: 3 ended when the connection timed out (136 to 269 s after assignment) and 4 only when Kubernetes evicted the pods, about 355 s after assignment. 2,995 of 3,000 results were in 156 s after the kill; the last came 360 s after it. Fixed in `fa949b1`: sandbox pods now leave an unreachable node after 5 s instead of the default 300.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid (one run).
