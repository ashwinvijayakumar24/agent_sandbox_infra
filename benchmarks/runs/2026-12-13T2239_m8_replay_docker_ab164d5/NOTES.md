# M8 replay on the Docker backend, for comparison with Kubernetes

**Result: 300 of 300 tasks succeeded with 0 observation mismatches, and every task's output matches the Kubernetes run** (`2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5`, which holds the comparison and the discussion).

Setup: a local control plane on the laptop (one scheduler, one pool manager on the `docker` backend keeping 12 warm containers with at most 6 created at once, and one worker with 16 slots) against its own database `asi_m8_docker`. The traces and task list are the same as the Kubernetes run (`asi-tracegen -n 300 -seed 21`, 300 tasks, model latency 0). Containers use runc, 1 GiB memory and 256 PIDs each.

Counts: valid run.
