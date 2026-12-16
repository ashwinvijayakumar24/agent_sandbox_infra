# Arm 8 (`m9_asi_gvisor`)

## Setup

Arm 8: our control plane and warm pool with gVisor.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock (kube-controller-manager 20 requests/s, kubelet 50 requests/s).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, SUCCEEDED 2,999 |
| Wall time | 167 s |
| Trajectories per hour, whole run | 64,829 |
| Steady state (middle 60% of completions) | 18.96 per second; 53.6 tasks running of 54.3 slots held |
| Run time p50 | 3.17 s |
| Sandbox create p50 | 1.44 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

Limited by how fast nodes start and remove pods, not by the control plane.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: valid.
