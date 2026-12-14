# M8 replay on the Kubernetes backend (gVisor), for comparison with Docker

**Result: 300 of 300 tasks succeeded with 0 observation mismatches, and every task's output is identical to the same run on the Docker backend** (`2026-12-13T2239_m8_replay_docker_ab164d5`). This pair counts for the M8 "done when" item on replay equivalence.

## Setup

Same control plane as the chaos run (`2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5`), without fault injection: 300 replay tasks, one per synthetic episode (`asi-tracegen -n 300 -seed 21`), with model latency set to 0 so the run measures the sandbox path alone. Sandbox pods run under gVisor.

## Comparison with the Docker run

`raw/compare_with_docker.txt` holds the comparison. Tasks were matched by index, so task *i* replays episode *i* on both backends.

| | Kubernetes (gVisor) | Docker (runc) |
|---|---|---|
| Succeeded | 300 / 300 | 300 / 300 |
| Steps compared / mismatches | 515 / 0 | 515 / 0 |
| Tasks whose output differs | 0 | 0 |
| Task run time p50 / p99 | 0.20 s / 2.06 s | 0.075 s / 2.05 s |
| Sandbox create (or claim) p50 | 0.97 s | 1.22 s |
| Throughput | about 27,400 per hour | about 16,400 per hour |

Two differences are worth reading correctly:

- *The run time p50 is higher under gVisor* (0.20 s against 0.075 s). gVisor intercepts every system call in its own user-space kernel, so short Python programs pay a fixed startup cost. This is the isolation cost, and it is the number to quote for gVisor on this laptop.
- *Throughput is higher on Kubernetes* even so. Docker creates a container per task (1.2 s), while the Kubernetes backend claims an already-running pod with one label patch. The 0.97 s "create" p50 on Kubernetes is mostly waiting for a warm pod when the buffer of 8 ran dry under the burst, not the claim itself.

The two setups are not sized identically (16 worker slots on each, but different sandbox buffers), so the throughput numbers are not a fair benchmark between backends. They are recorded only to explain the latency columns. The equivalence result does not depend on sizing.

Counts: valid run.
