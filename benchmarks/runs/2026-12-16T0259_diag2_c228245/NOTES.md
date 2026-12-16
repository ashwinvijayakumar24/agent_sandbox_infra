# One-node run with a packet capture, looking for 11-13 s stalls in about a third of episodes (`diag2`)

## Setup

One-node run with a packet capture, looking for 11-13 s stalls in about a third of episodes.

k3s v1.37.3 on EC2 us-east-1a: one on-demand c7a.2xlarge control node (Postgres, schedulers, controllers, workers, benchmark client) and 1 spot c6a.4xlarge worker node(s) (16 vCPU each) for the sandbox pods. Replayed RL trajectories at latency scale 0.2, all submitted at once. Exact settings are in `config.json` (its `note` field) and the cluster state in `raw/nodes.txt`.

**Kubernetes limits:** stock.

## Results

| Measure | Value |
|---|---|
| Tasks by state | SUCCEEDED 600 |
| Wall time | 192 s |
| Trajectories per hour, whole run | 11,261 |
| Steady state (middle 60% of completions) | 3.83 per second; 27.1 tasks running of 27.2 slots held |
| Run time p50 | 4.33 s |
| Sandbox create p50 | 0.64 s |
| Retried tasks; observation mismatches | 43; 0 |
| Duplicate results | 0 |

## What it means

The first SYN to a reused pod address went to the MAC address of a dead pod. 35 of 798 new connections in 25 s did this. Linux keeps neighbour entries without expiry below `gc_thresh1` (128), and a /24 per node reuses addresses after about 250 pods.

Files: `raw/tasks.jsonl`, kubelet and API server counters before and after the run, component logs and metrics.

Counts: as a diagnosis; not for throughput.
