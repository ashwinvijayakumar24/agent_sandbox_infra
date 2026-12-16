# Build log

How the project went, day by day, including what broke. Results are in [RESULTS.md](RESULTS.md), the reasons behind each choice in [DECISIONS.md](DECISIONS.md), and every benchmark run in [`benchmarks/FINDINGS.md`](../benchmarks/FINDINGS.md).

**Codes used here and in older notes.** `M0` to `M9` are the milestones of the [original plan](PLAN.md): phase 1 (`M0` to `M4`) is the core system on PACE, phase 2 (`M5` to `M7`) is evals, RL and fairness, and phase 3 (`M8`, `M9`) is Kubernetes. "Arm" means one setup in a comparison; the plan numbers them 1 to 10 (section 3.3). `A1` to `C4` are results in [RESULTS.md](RESULTS.md). `B1` to `B3` in older notes can also mean the [three blockers](#the-three-blockers) below.

PACE is Georgia Tech's shared computing cluster. `embers` is its free queue, where a job can be stopped at any time.

## 2026-12-13

- Wrote the plan and probed a PACE compute node: `/dev/kvm` is read-write, user namespaces work, outbound HTTPS works, and jobs cannot manage cgroups. The last point rules out Kubernetes there. A two-node probe measured 9.9 Gbit/s between nodes and confirmed that rootless Podman works.
- **M0:** repository, CI, trace format, replay agent, and the run-folder recorder. Recorded 2,000 real RL episodes on an H200. The first recording replayed with 14 mismatches: 9 from the interpreter's path in error messages and 5 from programs that print sets in random order. Trace format v2 normalises paths and re-runs a mismatching step to recognise programs that are not repeatable.
- **M1:** `sandboxd`, the daemon inside each sandbox, and a conformance suite that tests the protections it claims.
- **M2:** the control plane: Postgres store, scheduler, workers, pool manager, API and metrics. A test that kills workers during 1,000 tasks passes with no duplicates. Running on Docker found two pool-manager bugs: a race that failed healthy sandboxes, and containers left behind at shutdown.
- **M2.5:** first three-node session on PACE. It completed 3,000 tasks with no duplicates.
- **M8, first part:** the Kubernetes backend on a laptop cluster (kind), with gVisor. Deleting 20% of the sandbox pods every 10 s produced no duplicates.
- **M4, M6, M7 groundwork:** sandbox reuse with a reset, adaptive pool sizing, fault injection, and the Python `RemoteSandbox`. The RL project's own tests found that container sandboxes had network access. The first fault session failed on two bugs.

## 2026-12-14

- **M4, checkpoint A:** the fault session passed: 6,000 tasks, 6,000 results. Two incidents that day: replacing binaries on PACE storage killed four running sessions, and a reuse measurement was void because the sandbox image predated the reset call.
- **M5:** an eval run matches the RL project's own evaluation within its confidence interval.
- **M6:** `RunOnce` calls are served in arrival order, and the pool manager has a hard cap. With both, the remote sandbox with reuse is faster than the local one up to 128 clients.
- **M7:** fairness, quotas and priority hold on PACE. A first run found that cancelling a large run blocked every worker for about 100 s; fixed and rerun.
- **M6, checkpoint B:** the RL trainer ran 20 steps through the remote sandbox with no change to its code. The first attempt hung at step 10 in both the remote and the local setup, which puts the fault in the trainer.
- **M3:** Firecracker microVMs on PACE. This ran without asking PACE first; see [D7](DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14). Fault runs found that killed VMs leaked memory budget until a node stopped creating new ones. Restoring VMs from a snapshot came last.

## 2026-12-15

- **The 50,000-task session.** A request for eight whole nodes waited about 6 hours and was cancelled before it started; half-node requests started in about 15 minutes. The session itself showed that submitting the run took 76 s, because every task stored its whole episode. Storing each distinct episode once cut that to 12 s.
- The second run landed on a machine that created sandboxes 24 times slower than the others. Its pool manager was declared dead while still alive, because its heartbeat waited behind that slow work. The heartbeat now runs separately, and a third run on the same machine lost nothing.
- **M9 tooling:** the plain Kubernetes Jobs baseline, a backend for the upstream Agent Sandbox project, and scripts that start, measure and tear down an EC2 cluster.

## 2026-12-16 (UTC)

- **M9:** the EC2 session, estimated at $4.46. Setup faults fixed on the way: a Python 3.11 image replaying 3.12 traces, a kubelet flag that no longer exists, and an image server that never started.
- A third of episodes stalled for 11 to 13 s. A packet capture showed new pods reusing the addresses of dead ones; fixed in `5ac028a`.
- Plain Kubernetes Jobs first looked 5.7 times slower than this system. Much of that was a default rate limit in Kubernetes, so the comparison was rerun with limits raised for every setup ([D9](DECISIONS.md#d9-report-kubernetes-at-stock-limits-and-at-raised-limits-2026-12-16)).
- Terminating a worker mid-run lost no tasks but exposed a 5-minute hang, fixed in `fa949b1`. Tagged `v1.0`.
- **After `v1.0`:** an audit of every published number against its raw data. Corrections are the last entry of [`FINDINGS.md`](../benchmarks/FINDINGS.md). The documentation was reorganised, working notes were removed, and the git history was rewritten ([why](../benchmarks/README.md#commit-ids)).

## The three blockers

Older notes refer to a list of things that needed outside action.

- **B1, asking PACE about microVMs.** Never done. The runs went ahead on 2026-12-14 without asking ([D7](DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14)).
- **B2, an option in the RL project to choose the remote sandbox.** Not needed so far, because [`scripts/pace/rl_grpo_remote.py`](../scripts/pace/rl_grpo_remote.py) swaps the sandbox in from outside. The proposal is below.
- **B3, AWS credentials.** Resolved on 2026-12-15.

## Proposal: a built-in remote sandbox option for the RL trainer

Status: not applied. [`rl-post-training-systems`](https://github.com/ashwinvijayakumar24/rl-post-training-systems) would get one setting, with today's behaviour as the default:

```yaml
sandbox:
  backend: remote                      # default: local
  url: http://<asi-api host>:8080
  tenant: rl
  reuse_key: grpo-${run}               # optional: reuse sandboxes across executions
  reuse_max: 20
  concurrency: 48
  per_test_s: 4.0
```

It takes about 25 lines: build a `RemoteSandbox` instead of a `LocalSandbox` in `pts/train/grpo_async.py` when the setting says so, and add `"backend": "local"` to the defaults in `pts/train/code_task.py`. The client installs from this repository's `clients/python`.

- **Why:** sandboxes would move off the GPU node's 16 cores onto separate CPU nodes, and the containers have no network, which the local sandbox cannot enforce.
- **Why a reuse key:** without one, the remote sandbox is slower than the local one at 64 or more clients ([A7](RESULTS.md#a6-a7-the-rl-projects-sandbox-served-remotely)).
- **How to check it:** the RL project's tests with `backend: local`, then a short training run with `backend: remote` compared with the same steps on `local`.
