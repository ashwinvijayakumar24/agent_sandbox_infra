# First smoke run of this arm, on one worker node (`smoke_agent-sandbox_gvisor`)

## Setup

First smoke run of this arm, on one worker node.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 1 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | FAILED 29, SUCCEEDED 271 |
| Wall time | 86 s |
| Trajectories per hour, whole run | 12,527 |
| Steady state (middle 60% of completions) | 4.26 per second; 18.6 tasks running of 18.8 slots held |
| Run time p50 | 4.35 s |
| Sandbox create p50 | 0.65 s |
| Retried tasks; observation mismatches | 0; 94 |
| Duplicate results | 0 |

## What it means

The sandbox image ran Python 3.11 but the traces were recorded under 3.12, so the same 29 tasks mismatched in every arm. Fixed in `c228245` by making the Python version a build argument.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: smoke test only; not counted for throughput or correctness.
