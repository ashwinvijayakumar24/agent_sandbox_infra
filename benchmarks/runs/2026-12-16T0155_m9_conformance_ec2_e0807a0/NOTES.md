# Conformance of the sandbox pod on EC2 (`m9_conformance_ec2`)

## Setup

The Go conformance suite against one sandbox pod on a c6a.4xlarge k3s worker, first with runc and then with gVisor. The image still had Python 3.11 (see the smoke runs), which these checks do not depend on.

## Results

| Runtime | Pass | Fail | Skip |
|---|---|---|---|
| runc | 17 | 0 | 1 (`process_limit`, a cgroup check that pods replace with `pod_pids_limit`) |
| gVisor | 13 | 4 (one cause) | 1 |

Counts include the parent test. Under gVisor the fork bomb in `pod_pids_limit` hits the pod's process limit (the kernel logged "fork rejected by pids controller"), and that takes the whole sandbox down. `concurrent_runs` and `TestRemoteResetKillsStrays` run after it against the dead sandbox and fail with it, and the parent test is the fourth.

## What it means

The bomb is contained: it cannot reach the node or other pods. But under gVisor it costs its own sandbox, where runc only fails the fork. The control plane treats that as a lost sandbox and retries the task elsewhere. The same behaviour was recorded on kind.

Counts: valid.
