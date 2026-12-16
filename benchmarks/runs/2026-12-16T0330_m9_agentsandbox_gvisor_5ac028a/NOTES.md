# Arm 9 (`m9_agentsandbox_gvisor`)

## Setup

Arm 9: our control plane over the upstream Agent Sandbox warm pool.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock (kube-controller-manager 20 requests/s, kubelet 50 requests/s).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 374 s |
| Trajectories per hour, whole run | 28,849 |
| Steady state (middle 60% of completions) | 7.67 per second; 21.2 tasks running of 21.4 slots held |
| Run time p50 | 3.10 s |
| Sandbox create p50 | 0.57 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

Our adapter read every pending claim each 25 ms (about 197 reads per task). Both that and the stock limits were changed before the tuned runs, so their effects are not separated.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: for stock limits with the polling adapter; superseded by the tuned runs.
