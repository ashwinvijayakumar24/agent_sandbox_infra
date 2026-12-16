# Arm 7, the baseline (`m9_jobs192_gvisor`)

## Setup

Arm 7, the baseline: one Kubernetes Job per task, no control plane of ours.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 3 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock (kube-controller-manager 20 requests/s, kubelet 50 requests/s).

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 1, INCOMPLETE 661, SUCCEEDED 2,338 |
| Wall time | 720 s |
| Trajectories per hour, whole run | 11,698 |
| Steady state (middle 60% of completions) | 3.29 per second; 7.8 tasks running of 192.0 slots held |
| Run time p50 | 2.56 s |
| Job create to agent start p50 | 28.55 s |
| Agent end to Job done p50 | 26.08 s |
| Retried tasks; observation mismatches | 0; 1 |
| Duplicate results | 0 |

## What it means

Hit the 12 minute limit, so some Jobs were unfinished. The rate was flat because the Job controller was limited to 20 API requests per second: during a run 178 Jobs waited in its queue while only about 8 pods ran. The rate describes stock settings, not what Jobs can do.

The failed task is checked against the known unseeded-random episode in the FINDINGS entry.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: for the rate at stock limits; the run itself is incomplete.
