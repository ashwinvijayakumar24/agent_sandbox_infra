# Design: retries, sandbox lifecycle and security boundaries, as built

This document describes how the system works today. It covers the ground that sections 2.4, 2.5 and 2.6 of the [original plan](PLAN.md) set out: the lease and commit protocol, the sandbox lifecycle and claim path, pool sizing and reuse, and the security boundaries with their conformance tests. Every mechanism names the file and function that implements it. Where the build differs from the plan, a short "Differs from the plan" note says how, and why when the code or `docs/DECISIONS.md` records a reason.

Numbers come only from [RESULTS.md](RESULTS.md) (where codes such as A7 and C1 are explained) and the run folders in `benchmarks/runs/`, and each one links to its run. Statements marked "not verified" are ones the code does not settle and no run measured.

## 1. The shape of the system

Postgres is the single source of truth. Every process around it is stateless and can be killed at any time; its work is recovered from the database. This is decision D2 in `docs/DECISIONS.md`.

- **`asi-scheduler`** (`internal/scheduler`) runs as a leader and a standby. The leader reaps lost work and assigns pending tasks to workers and warm sandboxes.
- **`asi-worker`** (`internal/worker/worker.go`) runs assigned attempts: it drives the agent against the sandbox, renews the lease, and commits the result.
- **`asi-poolmgr`** (`internal/poolmgr`) is the node agent. It keeps a target number of warm sandboxes on its node, publishes them to Postgres, destroys used ones, and reconciles the database against reality.
- **`sandboxd`** (`cmd/sandboxd`, `internal/sandboxd`) runs inside every sandbox. It executes commands, writes and reads files, resets the sandbox, and reports which protections it actually enforces.
- **`asi-api`** (`internal/api`) is the client front door: `RunService` for batch runs and `SandboxService` for direct sandbox use by the RL trainer's `RemoteSandbox` (`clients/python/asi_sandbox/remote.py`).
- **`asi-k8s-controller`** (`internal/k8s/poolctl`) keeps warm sandbox pods for each `SandboxPool` on Kubernetes.

Every SQL statement of the protocol lives in one package, `internal/store`, so the scheduler, workers, API and pool managers cannot disagree about it. The schema is in `internal/store/migrations/001_init.sql` to `003_sessions.sql`.

**Backends.** A backend only creates, lists and destroys sandboxes (`internal/backend/backend.go`, interface `Backend`). Six are built: plain processes for a laptop (`process.go`), Docker and rootless Podman (`container.go`, type `Container`), Kubernetes (`internal/backend/kube/kube.go`), Agent Sandbox (`agentsandbox.go`, the same package), and Firecracker microVMs (`firecracker.go`).

> **Differs from the plan.** The plan's PACE backend was Firecracker microVMs. On PACE the system first ran **rootless Podman** instead (decision D4). Firecracker followed on 2026-12-14, without asking PACE whether it is acceptable use (D7), so both now exist: the `Firecracker` backend (`internal/backend/firecracker.go`, section 3.7) and Podman. Every Checkpoint A arm except arm 4 used Podman.

## 2. Retries, leases and the commit protocol (plan section 2.4)

The protocol gives **at-least-once execution and exactly-once results**. A task may run twice if a lease expires during a slow but healthy attempt, but only one result row per task is ever committed. The key idea is the **fencing token**: a number that identifies which attempt currently owns a task, checked on every write, so a stale attempt's writes are refused.

### 2.1 Tables involved

- `tasks.current_attempt` is the fencing token. It starts at 0 and goes up by one on every assignment.
- `attempts` has one row per `(task_id, attempt)`, with a state and a `lease_expires_at` time. A **lease** is a time-limited claim on a task that its holder must keep renewing.
- `results` has `task_id` as its primary key, so a second result for the same task cannot be inserted.
- `rejected_commits` records every commit that the fencing check refused, so none is lost silently.

### 2.2 The four steps

1. **Assignment** (`store.Assign` in `internal/store/lease.go`). In one transaction per scheduling tick, for each decision the scheduler locks a warm sandbox (`claimable`, using `FOR UPDATE SKIP LOCKED`), increments `tasks.current_attempt` to *k* while moving the task from `PENDING` to `ASSIGNED`, inserts the attempt row with `lease_expires_at = now() + heartbeat_s`, and marks the sandbox `claimed` with that task and attempt. If the task is no longer `PENDING` (cancelled meanwhile), it is skipped and the sandbox stays warm.
2. **Start and heartbeat.** The worker polls for its assigned attempts (`store.PollAssigned`). `store.StartAttempt` moves both the task and the attempt to `RUNNING` and renews the lease; both updates must change exactly one row. A goroutine in `Worker.attempt` then calls `store.Heartbeat` every `heartbeat_s / 3`. The heartbeat's `UPDATE` matches only if the task's `current_attempt` is still *k* and the task is still `RUNNING`. If zero rows change, it returns `ErrFenced`; the worker cancels the agent and abandons the attempt.
3. **Expiry** (`store.Reap`, step 2). The leader runs the reaper on every tick. It finds attempts whose lease has passed and calls `failAttempt`, which marks the attempt `LOST`, sends its sandbox to `draining`, and either re-queues the task (`PENDING`, `infra_failures + 1`) or, once `infra_failures` exceeds the run's `infra_retries`, marks it `ERRORED` and writes an error result.
4. **Commit** (`store.Commit`). The worker locks the task row, checks that `current_attempt = k` and that the task is `RUNNING`, inserts the result, and moves the task to `SUCCEEDED` or `FAILED`, all in one transaction. A unique-key violation on `results.task_id` is also treated as fenced. A fenced commit returns `ErrFenced` and adds a `rejected_commits` row.

A worker that was presumed dead and wakes up cannot commit, because the task now belongs to attempt *k + 1*. The primary key on `results.task_id` is a second, independent guard.

**Infrastructure failures reported by the worker.** If the agent returns an error (for example, the sandbox stopped answering), the worker calls `store.InfraFail`, which uses the same `failAttempt` path with state `INFRA_FAILED`. A sandbox that a pool manager finds gone goes through `store.MarkDead`, which fails its attempt the same way.

**Task timeouts** (`store.Reap`, step 3). A `RUNNING` attempt older than the run's `task_timeout_s` ends the task as `TIMED_OUT` with a result row. This counts as the task's fault and is not retried.

**Integrity check.** `store.CheckRun` counts tasks, results, non-terminal tasks, duplicate results and rejected commits for a run. Benchmarks run it after every session.

### 2.3 Node loss and leader failover

- **Losing a node** (`store.Reap`, step 1). Each pool manager heartbeats its `agents` row every second (`Manager.Run`). When an agent is silent for longer than `--agent-stale` (default 10 s, `cmd/asi-scheduler/main.go`), the reaper marks all its sandboxes `dead`, fails every attempt running on them as `LOST` with reason "node agent lost", and deletes the agent row.
- **Leader election** (`store.TryLead`). The scheduler takes a Postgres **advisory lock** (a named lock that Postgres releases automatically when the holding connection ends) on a dedicated connection. The leader checks that connection every second (`Leader.Check`); the standby retries the lock every second (`Scheduler.Run`).

### 2.4 What was measured

- Under a fault schedule on PACE (random container kills every 20 s, worker kills every 60 s, the scheduler leader at 45 s, the API at 75 s, a whole sandbox node at 100 s): **6,000 / 6,000** results, **0** duplicates, **227** retried tasks all recovered, and leader failover in **0.78 s**. Run: [`2026-12-13T2351_m4_pace_faults_0dd3cf7`](../benchmarks/runs/2026-12-13T2351_m4_pace_faults_0dd3cf7/).
- Under deletion of 20% of sandbox pods every 10 s on kind with gVisor: **1,000 / 1,000** results, 0 duplicates, and the fencing check rejected **2** stale commits. Run: [`2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5`](../benchmarks/runs/2026-12-13T2237_m8_k8s_chaos_gvisor_ab164d5/).

### 2.5 Where the build differs from the plan

- **The lease length is `heartbeat_s` itself.** The run's `heartbeat_s` is both the lease duration and the basis of the renewal period (`heartbeat_s / 3`). The plan's spec example used 15 s, and so does the schema default; the API's `SubmitRun` defaults it to **10 s** when the client sends none (`internal/api/api.go`).
- **A fenced worker does not release its sandbox itself.** It cancels the agent and returns. The sandbox is drained later by whichever path fenced it: `failAttempt` when the reaper expires the lease, or `MarkDead` when the sandbox vanished.
- **Only infrastructure retries exist.** The plan's spec had `retries: {infra: 3, task: 0}`. Only `infra_retries` is implemented; a task that fails on its own merits is committed as `FAILED` and never retried. The plan's `queue_s` timeout is not implemented (no code reads it).
- **Cancellation is chunked** (`store.CancelRun`). It cancels up to 1,000 tasks per transaction and skips task rows another transaction holds (`SKIP LOCKED`), retrying after 20 ms until none are left. The code comment records why: one transaction over a whole run held every task row and the run row, which blocked every worker commit for about 100 s on PACE, so an RL burst waited 106 s. The fix cut cancelling 20,000 tasks from **17 s to 0.4 s** ([`…0206_m7_fairness_pace_noreserve_08781d3`](../benchmarks/runs/2026-12-14T0206_m7_fairness_pace_noreserve_08781d3/) found the bug). A running attempt of a cancelled task fails its next heartbeat and stops; its sandbox drains when its lease expires and the reaper finds it fenced.
- **Results are streamed by a gap-free cursor.** Every result insert (`insertResult` in `internal/store/store.go`) takes the next `runs.next_seq` under the run-row lock, so a reader that follows a run (`Server.StreamResults`) never sees result *N + 1* before *N*. Submission is idempotent through `runs.client_request_id` (`store.CreateRun`). The plan did not detail these; they are additions.

## 3. Sandbox lifecycle and the claim protocol (plan section 2.5)

### 3.1 Sandbox states

A sandbox row (`sandboxes` table) moves through these states:

| State | Meaning |
|---|---|
| `creating` | Row inserted; backend is starting it |
| `warm` | `sandboxd` answered its health check; claimable |
| `claimed` | Held by one attempt or one session |
| `resetting` | Being wiped for in-run reuse (section 3.5) |
| `draining` | Done; the pool manager will destroy it |
| `dead` | Gone |

The pool manager inserts the row as `creating` before calling the backend (`store.InsertSandbox`), and the backend's `Create` returns only after `sandboxd`'s `Health` call succeeds (`backend.WaitHealthy`). Then `store.MarkWarm` publishes the endpoint.

### 3.2 The claim

There are two claim paths, and both are a locked `UPDATE` of a warm row in Postgres.

- **Batch tasks** are claimed inside the scheduler's assignment transaction (`store.Assign` and `claimable`). A decision first takes a sandbox reserved for its own run (in-run reuse), then an unreserved one, oldest `ready_at` first, with `SKIP LOCKED` so concurrent claimers never block each other. It never takes a sandbox reserved for another run.
- **Direct sandbox use** (`SandboxService.RunOnce` and `CreateSession` in `internal/api/sandbox.go`) claims through `store.ClaimSession`, which also writes a `sessions` row with a time-to-live. A session that is not touched before its TTL ends is closed by the reaper (`reapSessions`), which drains its sandbox, so a crashed caller cannot leak one.

After use, a sandbox normally goes to `draining`, and the pool manager destroys it and creates a replacement.

> **Differs from the plan: claims queue in arrival order.** The plan described a claim as one database round trip. For `SandboxService`, waiting callers now queue (`claimQueue` in `internal/api/claimq.go`). One dispatcher per pool claims for waiters in order, is woken at once when this API server releases a sandbox, and otherwise retries every 5 ms. It looks at most 8 waiters past the head, so a waiter whose reuse key cannot be served does not block everyone behind it. The comment records why: in the first version every waiter polled Postgres with its own backoff, freed sandboxes sat idle, and p99 latency at 256 clients was 12.4 s against 4.5 s locally ([`…0013_m6_remote_sandbox_55ca3ce`](../benchmarks/runs/2026-12-14T0013_m6_remote_sandbox_55ca3ce/)).

> **Claim latency, partly verified.** The plan set a target of under 10 ms per claim. The scheduler records the assignment transaction's duration in a metric (`SchedAssignSeconds`), and [BOTTLENECKS.md](BOTTLENECKS.md) reports 2.7 ms for a tick that assigns about 6 tasks. The time of a single claim was not measured on its own.

> **Note: direct claims bypass the scheduler.** `ClaimSession` does not consult tenant caps or fair share, and the API has no authentication; `tenant` is a request field. The scheduler's `--reserve-warm` (section 4) exists partly so that these claims still find warm sandboxes while batch work saturates the pool.

### 3.3 The pool manager and reconciliation

The pool manager's control loop (`Manager.Run` and `Manager.step` in `internal/poolmgr/poolmgr.go`) runs every 200 ms:

1. It destroys every sandbox in `draining` (`Manager.destroy`, which calls the backend's `Destroy` and then `store.MarkDead`).
2. It computes the deficit: target minus unreserved warm sandboxes minus sandboxes being created. Claimed sandboxes do not count, so every claim triggers a replacement.
3. It creates sandboxes to fill the deficit, at most `--max-creating` at once (default 8).

**Reconciliation** (`Manager.reconcile`, every 5 s) compares rows with what the backend lists. A `warm`, `claimed` or `resetting` row whose sandbox is gone is marked dead, which fails any attempt using it. A live sandbox with no row is destroyed. Rows are read before and again after the backend listing, so a sandbox created between the two reads is neither "vanished" nor "orphaned".

**Orphans from dead pool managers** (`Manager.collectOrphans`). At start-up, a container backend lists containers labelled by other pool managers on the same machine and removes those whose agent is no longer alive. The comment says this was found in the PACE fault session: containers whose creation was in flight when a pool manager was killed were left behind.

> **Differs from the plan: a hard cap, `--max-total`.** `Config.MaxTotal` caps every live sandbox of a pool manager (creating, warm, claimed and resetting). The target counts only idle sandboxes, so a caller that holds sandboxes without a scheduler in front of it (`RunOnce` with many clients) made the pool create replacements without bound. The comment in `poolmgr.go` records one PACE node reaching 60 sandboxes with a target of 8; the comment on `store.SandboxRow` records another reaching 139. On PACE, `scripts/pace/session_node.sh` sets the cap equal to the target for `m6` and `serve` sessions and leaves it off otherwise.

### 3.4 Warm pool sizing

By default the target is a fixed number (`--target`, default 16; PACE sessions use 32 unless `ASI_TARGET` says otherwise). Adaptive sizing is opt-in with `--auto` (`Sizing.Next` in `internal/poolmgr/sizing.go`):

- The base rule is the plan's: `target = claim rate per agent × p90 create time × 1.5`.
- The claim rate is the count of claims in the pool over the last 30 s, divided by 30, from Postgres (`store.PoolDemand`). The p90 create time comes from this pool manager's last 200 creates, held in memory, with a 2 s default before any create finishes.
- While tasks are pending, the target also grows by half per update. The comment explains why: a pool that is too small caps its own claim rate, so the formula alone can never catch up.
- When the queue is empty, the target decays toward the formula by at most a quarter per update.
- The result is clamped to `--min` and `--max`.

`--on-demand` is the benchmark's cold arm: the target is this agent's share of waiting tasks, with no headroom, so no sandbox exists before a task waits for one.

> **Differs from the plan.** The plan called for an exponentially weighted moving average of the claim rate and a bound by tenant quota. The build uses a 30-second sliding window and bounds only by `--min` and `--max`. The resize runs every 2 s (every 200 ms in on-demand mode).

**Measured.** On a laptop with Docker, the target went 2 → 40 in seven 2-second steps while tasks were pending, then decayed 40 → 12 ([`2026-12-13T2211_m4_laptop_docker_autosize_8e2fa51`](../benchmarks/runs/2026-12-13T2211_m4_laptop_docker_autosize_8e2fa51/)). On PACE, a warm pool of 16 per node cut queue-wait p99 from **0.55 s to 0.05 s** at 8 tasks/s, but cold start was already cheap: a no-network Podman sandbox starts in 0.10–0.13 s at p50 ([cold](../benchmarks/runs/2026-12-14T0026_ckA_arm1_cold_c9b29a4/), [warm](../benchmarks/runs/2026-12-14T0026_ckA_arm2_warm_c9b29a4/)).

### 3.5 Reuse

The plan said sandboxes are never returned to the pool, and listed reuse within a run as an experiment that is off by default. Both forms of reuse are built, and both are off unless the caller asks.

**In-run reuse** (a run sets `reuse_max > 0`; migration `002_reuse.sql`).

1. When an attempt commits and the sandbox has served fewer than `reuse_max` tasks, `store.Commit` moves it to `resetting` and sets `reserved_run` to the run's id instead of draining it.
2. The worker calls `sandboxd`'s `Reset` (`Worker.resetAndReturn`). On success, `store.ReturnSandbox` puts it back as `warm`, reserved for that run only. On failure, `store.DrainSandbox` destroys it.
3. The reaper drains reserved sandboxes whose run has ended, and resets stuck for more than 60 s (a worker died mid-reset).
4. Run-reserved sandboxes do not count toward the pool's warm target, because they cannot serve other runs.

**Reuse keys for `RunOnce`** (`reuse_key` and `reuse_max` in the request). After a successful run, the API resets the sandbox and `store.CloseSession` returns it to `warm`, reserved for the key (stored as `rk:<tenant>/<key>`) for 30 s by default (`SandboxServer.ReuseIdle`). Keys are scoped by tenant (`scopedKey`), so two tenants choosing the same key never share a sandbox. Unlike run reservations, key reservations count toward the target. A waiter that finds no free sandbox evicts one idle reservation of another key (`store.EvictReservation`), which is destroyed rather than handed over. The `store.SandboxRow` comment explains the counting: key reservations grow with client concurrency and would otherwise grow the pool with them.

**What `Reset` does** (`Server.Reset` in `internal/sandboxd/reset.go`). It takes every concurrency slot so no call is running, then empties the session and run directories. Only when `sandboxd` is PID 1 of its own process namespace, or runs with `--pod-pid-namespace` in a Kubernetes pod, does it also kill every other process; it reports this as `full`. On a shared host, killing "everything else" would kill unrelated processes.

> **Reset on Kubernetes (fixed 2026-12-14).** Sandbox pods set `shareProcessNamespace: true` (`BuildPod` in `internal/k8s/poolctl/podspec.go`), which makes the pause container PID 1, so `sandboxd` is not PID 1 there. Until this fix, `Reset` therefore emptied the directories but could not kill stray processes on Kubernetes. The pod spec now passes `--pod-pid-namespace`, which tells `sandboxd` that every visible process except PID 1 belongs to its own pod, so `Reset` kills all of them except itself and the pause process (`killTargets` in `reset.go`). The flag is set only by the pod spec, because on a shared host the same rule would kill unrelated processes. `TestRemoteResetKillsStrays` now passes on kind under both gVisor and runc (a stray `setsid` process is killed). On PACE Podman, `sandboxd` is the container's entrypoint (PID 1), and the reuse runs recorded full resets.

**Measured on PACE.** Reuse of up to 20 tasks cut container creates per 3,000 tasks from about **3,000 to about 190**, with 2,863 and 2,866 full resets and none failed. It raised throughput only **3%** at 2× overcommit, because creation was already cheap ([`…0044_ckA_arm3_reuse_44e7ec6`](../benchmarks/runs/2026-12-14T0044_ckA_arm3_reuse_44e7ec6/), [`…0042_ckA_arm3_reuse_oc2x_44e7ec6`](../benchmarks/runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/)). On the `RunOnce` path, reuse lifted `RemoteSandbox` to **49–74** executions/s at 16–128 clients, against **35–56** for the RL repo's local sandbox and **35–41** without reuse ([`…0055_m6_remote_sandbox_aedc032`](../benchmarks/runs/2026-12-14T0055_m6_remote_sandbox_aedc032/)). Reuse weakens isolation between tasks of the same run or key, which is why it is opt-in.

### 3.6 On PACE: rootless Podman

The `Container` backend (`internal/backend/container.go`) runs each sandbox as a container from the sandbox image (`images/sandbox/Containerfile.pace`), labelled with its pool manager's id.

- **No network.** With `--no-network` (the default on Linux), the container starts with `--network none`. `sandboxd` listens on a Unix socket in a host directory mounted into the container, and the pool manager forwards a TCP port on the node's address to that socket (`Container.forward`), so workers and the API on other nodes can reach it. The reason: the first design used Docker's default bridge network, and the RL suite's network test reached `example.com`.
- **No resource caps at the container level.** `scripts/pace/session_node.sh` passes `--memory-mb 0 --pids-limit 0`, because PACE does not delegate cgroups to jobs. Limits come only from `sandboxd`'s per-command rlimits (section 4.2).
- **Code runs as the container's root user.** The PACE image's comment explains that rootless Podman there has no `/etc/subuid` entry, so only UID 0 inside the container maps to the user. The entrypoint passes `--user ''` and `--cgroup-root off`.

### 3.7 On PACE: Firecracker microVMs

The `Firecracker` backend (`internal/backend/firecracker.go`) boots one microVM per sandbox. It was built after Checkpoint B (D7) and is selected with `ASI_BACKEND=firecracker`.

- **Guest.** A read-only ext4 root filesystem built from the PACE sandbox image plus the current `sandboxd` (`scripts/pace/fc_rootfs.sh`, 141 MB), and Firecracker's CI guest kernel 6.18.65. Both are copied to the node's local disk at job start.
- **sandboxd is init.** The kernel starts `sandboxd --vm-init` as PID 1 (`cmd/sandboxd/vminit_linux.go`). It mounts `/proc`, `/sys`, cgroup v2 and memory-backed `/run`, `/tmp` and `/work`, starts the real `sandboxd` as its child with `--pod-pid-namespace` (so Reset kills every stray in the VM), reaps orphans, and powers the VM off when the child exits. Commands run as UID 1000 with a per-run cgroup.
- **No network.** The VM has no network device, only a vsock device. The pool manager listens on a TCP port of the node and relays each connection to the VM's vsock socket with Firecracker's `CONNECT 7000` handshake (`forwardTo`), so workers on other nodes reach `sandboxd`.
- **Memory budget.** Each VM's memory is fixed at boot (512 MiB by default). `Create` refuses a VM once the sum would pass `--fc-mem-budget-mb`, which the session sets to the job's memory minus 4 GiB. Without it, Slurm's out-of-memory killer would pick a VM or the pool manager.
- **No jailer.** The jailer needs root, so each Firecracker process runs as the PACE user with Firecracker's default seccomp filter, in its own process group so `Destroy` can kill it whole.
- **Cost.** A VM is ready about 0.68 s after launch, and the pool's create p50 is about 0.75 s against 0.12-0.34 s for a Podman container. That is most of the throughput difference from Podman (`docs/BOTTLENECKS.md`, prediction 2).
- **Snapshot mode (`--fc-snapshot`, arm 6).** The first `Create` boots a template VM, runs Python once in it, pauses it and takes a full snapshot to `Dir/_snap`; every later VM is a Firecracker process started with an API socket that loads that snapshot and resumes. The vsock path in the VM config is relative (`v.sock`) and each Firecracker runs in its own directory, so every VM restored from the one snapshot gets its own socket. Restored VMs map the memory file copy-on-write and report the template's id in `Health` (nothing checks it). The guest kernel has `CONFIG_VMGENID`, so it reseeds its random generator on restore. Create p50 falls to 27-52 ms.

### 3.8 On Kubernetes: gVisor pods

Decision D6 in `docs/DECISIONS.md` describes this design. In short:

- **The controller keeps pods warm** (`Reconciler.Reconcile` in `internal/k8s/poolctl/controller.go`). It keeps `spec.replicas` unclaimed pods per `SandboxPool`, built by `BuildPod` with `runtimeClassName` from the pool spec (`deploy/k8s/runtimeclass.yaml` maps `gvisor` to `runsc`). It deletes dead pods, pods not owned by the pool, outdated pods whose spec hash changed, and claimed pods whose claiming agent's pod is gone. Pod listings bypass the cache, so a stale cache cannot cause over-creation.
- **The pool manager claims pods instead of creating them** (`Backend.Create` and `claimOne` in `internal/backend/kube/kube.go`). It picks a ready, unclaimed pod at random and adds the sandbox id as a label with a merge patch guarded by the pod's `resourceVersion` (optimistic locking: the write fails if anyone changed the pod since it was read). Two agents can therefore never claim the same pod, and the controller's resize deletes use the same precondition.
- **The task's claim still goes through Postgres.** The pool manager publishes the claimed pod as a `warm` row, and the scheduler claims that row exactly as on PACE.

> **Differs from the plan.** The plan had the controller insert the `sandboxes` row when a pod became ready, and delete unrowed pods after a grace period. In the build, the controller never touches Postgres. The pool manager inserts the row after claiming a pod, and orphans are handled in two places: the pool manager's reconcile destroys its own labelled pods that have no row, and the controller deletes pods of vanished agents. D6 records the cost: two buffers (the pool manager's `--target` and the pool's `replicas`).

**On node loss,** a sandbox pod leaves an unreachable or not-ready node after 5 s (`nodeLossSeconds` in `podspec.go`) instead of Kubernetes' default 300. Until the pod is evicted the pool manager still lists its sandbox as alive, so a task in it hangs.

**A second Kubernetes backend** (`internal/backend/kube/agentsandbox.go`) claims sandboxes from the upstream Agent Sandbox project's warm pool through `SandboxClaim` objects. It exists for comparison (RESULTS C1).

Both ran on EC2 with gVisor (RESULTS C1 to C4). On kind (Kubernetes in Docker) on a laptop, the same 300 replayed tasks produced identical outputs on Docker and on Kubernetes with gVisor, and gVisor roughly tripled a short program's run time (p50 0.20 s against 0.075 s under runc) ([gVisor](../benchmarks/runs/2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5/), [Docker](../benchmarks/runs/2026-12-13T2239_m8_replay_docker_ab164d5/)).

## 4. Scheduling policy

The plan's sections 2.4 to 2.6 do not cover scheduling policy, but it decides which task gets the next claim, so it is summarized here. `scheduler.Decide` in `internal/scheduler/decide.go` is a pure function of the state that `store.LoadSchedState` reads each tick (every 50 ms by default).

- **Strict priority tiers.** RL (20) is served before interactive (10), which is served before batch (0). The next slot always goes to the highest tier that has an eligible task. The code comment accepts that this can starve lower tiers, because RL tasks are short and the trainer stalls on every wait, and notes that run and tenant caps bound it in practice.
- **Weighted fair share within a tier.** Among tenants in the top tier, the slot goes to the one with the lowest `(active tasks) / weight`, counting tasks assigned earlier in the same tick.
- **Caps.** A tenant at its `max_concurrent` (`tenants` table, set by `store.SetTenant`) is skipped, and so is a run at its own `max_concurrent`.
- **Warm reserve** (`--reserve-warm` on `asi-scheduler`). Tasks below interactive priority may not take a pool's last *N* warm sandboxes. The comment says this keeps warm sandboxes for bursts of higher-priority work and for `SandboxService` claims, which bypass the scheduler.
- **Placement.** Each decision goes to the live worker with the most free slots.

**Measured on PACE** (four tenants on 48 slots for 10 minutes): weights 2:1 gave shares of **1.988** and **1.993** with and without the reserve; the capped tenant peaked at exactly **4 / 4**; RL queue-wait p99 was **1.03 s / 0.89 s**. The warm reserve made no measurable difference at this load ([with reserve](../benchmarks/runs/2026-12-14T0239_m7_fairness_pace_v2_ac5ee5e/), [without](../benchmarks/runs/2026-12-14T0240_m7_fairness_pace_noreserve_v2_ac5ee5e/)).

## 5. Security boundaries (plan section 2.6)

The threat model is unchanged from the plan: the agent's code is untrusted and may be adversarial, because an RL policy under optimization pressure will find any exploit that raises its reward.

### 5.1 How protections are reported

Every sandbox reports a **capability set**: a list of the protections it actually enforces, returned by `sandboxd`'s `Health` call. A protection that is not enforced is absent from the list, never assumed.

- `proc.Options.Capabilities` (`internal/sandbox/proc/proc.go`) always reports `wall_timeout`, `cpu_limit`, `file_size_limit`, `clean_env`, `fresh_workdir` and `output_cap`. On Linux it adds `memory_limit`; with a writable cgroup root it adds `process_limit`; when `sandboxd` drops to an unprivileged user it adds `fs_write_isolation`.
- `cmd/sandboxd/main.go` adds `no_network` when no non-loopback interface is up (`hasNetwork`), and adds anything passed in `--external-capabilities`, for protections enforced outside `sandboxd`.
- `SandboxService.Capabilities` asks one warm sandbox and caches the answer for a minute; `RemoteSandbox.capabilities` exposes it to the RL repo's code.

### 5.2 What `sandboxd` enforces per command

`proc.Run` applies these to every command:

- **Wall timeout.** The command runs in its own process group (`Setpgid`). On timeout, and again after every normal exit, the whole group is killed, plus the command's cgroup when one exists.
- **CPU, memory, file size and open files** are set with `ulimit` in a wrapper shell before the real command runs (`ulimitWrapper`). The memory limit is `ulimit -v`, a per-process cap on virtual memory, not a per-sandbox cap. `RLIMIT_NPROC` is deliberately not used, because it counts all of a user's processes and would break unrelated work on a shared machine.
- **Process limit.** Only through a per-command cgroup (`newCgroup` in `cgroup_linux.go`), so only where `sandboxd` can write a cgroup tree.
- **Clean environment.** The command gets a fixed environment (`PATH`, `HOME`, `TMPDIR`, locale and two Python settings), never the caller's. Proxy variables point at a dead port as defense in depth.
- **Fresh working directory and safe paths.** `Run` uses a new directory per call. `WriteFiles` rejects paths that escape it and refuses to write through a symlink.

### 5.3 Boundaries per backend

The table marks each boundary as **enforced**, **not enforced** or **not run**. The Podman column rests on the capability set that PACE sandboxes reported (`clean_env`, `cpu_limit`, `file_size_limit`, `fresh_workdir`, `memory_limit`, `no_network`, `output_cap`, `wall_timeout`, recorded in [`…0038_m6_remote_sandbox_44e7ec6`](../benchmarks/runs/2026-12-14T0038_m6_remote_sandbox_44e7ec6/) `raw/bench_reuse0.log`) and on the RL repo's sandbox suite, which passed 30 and skipped 4 ([`…0012_m6_remote_sandbox_pytest_55ca3ce`](../benchmarks/runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce/)). The gVisor column rests on the Go conformance suite run against sandbox pods on kind ([`2026-12-13T2240_m8_conformance_k8s_55e0e8c`](../benchmarks/runs/2026-12-13T2240_m8_conformance_k8s_55e0e8c/)).

| Boundary | Podman on PACE | gVisor on Kubernetes (kind, EC2) | Firecracker on PACE |
|---|---|---|---|
| Sandbox → host kernel | Not enforced: shared kernel, namespaces only | Enforced: gVisor user-space kernel | Enforced: own guest kernel under KVM |
| Outbound network | Enforced: `--network none` | Enforced: deny-all egress policy | Enforced: no network device, vsock only |
| Writes outside workdir | **Not enforced**: code runs as container root | Enforced: read-only root filesystem | Enforced: read-only root, UID 1000 |
| Process count per command | **Not enforced**: no cgroups | Not enforced per command | Enforced: per-run cgroup in the guest |
| Process count per sandbox | Not enforced (`--pids-limit 0`) | Enforced: kubelet `podPidsLimit` 512 | Bounded only by the VM's fixed memory |
| Memory | Per process only (`ulimit -v`) | Enforced: per process and pod limit | Enforced: VM size fixed at boot, plus per-command limit |
| CPU time and wall time | Enforced (rlimit, group kill) | Enforced (rlimit, group kill, pod limit) | Enforced (rlimit, group kill), 1 vCPU |
| Service-account token | Not applicable | Enforced: not mounted | Not applicable |
| Model API keys | Enforced: keys stay in the worker | Enforced: same | Enforced: same |
| Grader separation | Partial: reset, not a fresh sandbox | Partial: same | Partial: same |
| Privilege | Container root, mapped to the PACE user | UID 1000, no capabilities, seccomp | UID 1000 in the guest; Firecracker as the PACE user, no jailer |

The two bold rows are the two isolation properties RESULTS.md (A6) says rootless Podman on PACE cannot provide. The RL suite skips them because `sandboxd` does not claim `fs_write_isolation` or `process_limit` there. The cause is the same for both: PACE's rootless Podman maps only one user id and does not delegate cgroups.

Notes on the rows:

- **Host kernel.** gVisor running is confirmed on kind: inside a pod, `uname` reports a gVisor kernel (`benchmarks/FINDINGS.md`, 2026-12-13 entry on gVisor on kind; no run folder). Whether Podman's default seccomp filter applies on PACE is not verified.
- **Writes outside the working directory on PACE** land in the container's own writable layer, which is destroyed with the container. Within one sandbox, though, the code can modify the image's files and `sandboxd`'s own binary, because it runs as the same user as `sandboxd`. With reuse on, such a change survives `Reset`, which only empties the working directories.
- **Process count under gVisor.** The kubelet's limit does not map one-to-one to guest processes. A fork loop fails after about 228 children, and then the gVisor kernel process exits and the pod fails. The host is unaffected, and the controller replaces the pod; the task retries. The counted conformance run skips that check under gVisor for this reason (it passes under runc at 500 children).
- **Memory on PACE.** `memory_limit` is reported because `ulimit -v` applies, but nothing bounds the sandbox as a whole, so many processes together can exceed any single limit. The `Containerfile.pace` comment says memory limits are reported as missing; the code and the recorded capability set show `memory_limit` is in fact reported.
- **Model API keys.** The agent loop runs in the worker (`internal/agent/codellm/codellm.go` reads the key from the worker's environment through `APIKeyEnv`), and commands get a clean environment. With `RemoteSandbox`, keys stay in the RL trainer.
- **Grader separation.** The plan wanted the verifier to run in a fresh sandbox. The build grades in the **same sandbox after `Reset`** (`Episode.Finish` in `internal/agent/codeenv/episode.go`, with `resetFunc` in `codellm.go`). `docs/eval_mode.md` explains that the grader sends code and tests over standard input and writes no files, so "only the final code" holds by construction. The reset is full only where `sandboxd` is PID 1, which excludes Kubernetes pods (section 3.5).
- **Sandbox → control plane.** Neither backend gives sandboxed code a network route to Postgres or the API. In the other direction, `sandboxd` has no authentication. On Kubernetes, the pool's NetworkPolicy admits ingress only from worker and pool-manager pods (`BuildNetworkPolicy`). On PACE, the forwarded port listens on the node's address, so any process that can reach that node could call `sandboxd`; nothing in the code restricts this.

### 5.4 The conformance suite

The suite is `conformance.Run` in `internal/conformance/conformance.go`. It runs against any `sandbox.Runner`: the local executor (`local_test.go`) or a running `sandboxd` (`TestRemote` in `remote_test.go`, pointed at it by `ASI_CONFORMANCE_ADDR`).

- **Always run:** files and stdin, exit codes and stderr, Python grading, wall timeout killing the whole group (checked from inside the sandbox through a grandchild marker file), output caps, rejection of escaping paths, fresh working directory, clean environment, 16 concurrent runs, and the absence of a Kubernetes service-account token.
- **Run only when claimed:** `cpu_limit`, `memory_limit`, `process_limit`, `fs_write_isolation`, `no_network`. An unclaimed protection is skipped and shows up as missing.
- **Run when configured:** `pod_pids_limit`, with `ASI_CONFORMANCE_POD_PIDS_LIMIT`.
- **Reset:** `TestRemoteResetKillsStrays` starts a process that escapes its group with `setsid` and checks that `Reset` kills it and removes files. It skips when `Reset` reports it could not kill processes (`full` false). It passes on kind under gVisor and runc since the `--pod-pid-namespace` fix.

**Differs from the plan.** The plan listed a fork bomb, an output flood, a memory hog, an infinite loop, a `setsid()` escape, a write outside the working directory, an outbound connection and a service-account-token read. All are present, with two differences. The `setsid` escape is tested only against `Reset`, not against the per-command timeout. And the fork bomb is bounded by a 16-process limit, or by the pod limit plus 32, so it cannot wedge the machine running the test.

**Where it has run:**

| Executor | Run | Result |
|---|---|---|
| Local, `sandboxd` over TCP, `sandboxd` in Docker (laptop) | [`2026-12-13T2112_m1_conformance_e7ed9bb`](../benchmarks/runs/2026-12-13T2112_m1_conformance_e7ed9bb/) | Portable checks pass; Docker adds memory and write isolation |
| Sandbox pod, runc and gVisor (kind) | [`2026-12-13T2240_m8_conformance_k8s_55e0e8c`](../benchmarks/runs/2026-12-13T2240_m8_conformance_k8s_55e0e8c/) | All claimed checks pass |
| Podman on PACE | none | The Go suite has not run on PACE |
| Firecracker microVM on PACE | [`2026-12-14T1451_m3_fc_smoke_fccc25c`](../benchmarks/runs/2026-12-14T1451_m3_fc_smoke_fccc25c/) | All ten capabilities claimed; 16 pass, 1 skip (`pod_pids_limit`, Kubernetes only); Reset kills strays |

The Podman-on-PACE evidence comes from the RL repo's own sandbox suite run through `RemoteSandbox`, not from this suite. `benchmarks/FINDINGS.md` notes that the later grandchild check (commit `4bb835f`) was used by no PACE run.

## 6. Choices that shape the rest

These come from the [original plan](PLAN.md) and still hold.

### 6.1 For RL, the trainer keeps the agent loop

The trainer generates tokens in its own process and needs their ids and probabilities back for learning. Moving the agent loop into this system's workers would mean sending all of that over the network, and the trainer would lose its cache of shared prompt prefixes. So for RL this system supplies only the sandboxes, through `RemoteSandbox`, which implements the RL repo's sandbox interface. For evals, where text in and text out is enough, the workers run the whole episode.

### 6.2 What PACE allows, and what follows

A probe job on 2026-12-13 found what an ordinary user can do on a compute node ([run](../benchmarks/runs/2026-12-13T2138_pace_probe_m0_5ce5790/)):

| Fact | Consequence |
|---|---|
| Jobs cannot manage cgroups, the Linux feature that limits a group of processes | Kubernetes cannot run there, and Podman cannot cap a container's memory or process count |
| `/dev/kvm` is readable and writable by every user | MicroVMs work technically. Whether PACE wants this use was never asked (D7) |
| Rootless Podman works, with one user id mapped | Code runs as the container's root user; Postgres comes from conda, not from a container |
| TCP works between nodes, including from a GPU job to a CPU job | One control node can serve many sandbox nodes, and a trainer can use remote sandboxes |
| `embers` jobs can be stopped at any time | Losing a node must be a normal event for the control plane |

### 6.3 A controller of its own, with Agent Sandbox as a comparison

The upstream project `kubernetes-sigs/agent-sandbox` also keeps warm pods and hands them out. Its source was read in December 2026 (commit `fc1fc81`). The differences are deliberate:

- **Where a claim lives.** Upstream records each claim as a Kubernetes object. Here it is a row in Postgres, and Kubernetes sees only a label on the pod. That keeps thousands of short-lived claims out of the cluster's database.
- **What the pool holds.** Upstream pools `Sandbox` objects that each own a pod, with suspend, volumes and stable names. This system pools bare pods, so a claim is one write, and has none of those features.
- **Network.** Upstream allows public internet access by default. Here all outgoing traffic is denied, because the model keys and the agent loop stay in the worker.
- **Dead pods.** Upstream recreates a sandbox's pod. Here the sandbox is gone and the task retries.

### 6.4 Left out on purpose

- Kata Containers, and gVisor on PACE: one isolation method per backend is enough.
- The Firecracker jailer (it needs root) and VM networking (sandboxes need no network).
- GPU sandboxes, browser or desktop sandboxes, and long-lived sandboxes that pause and resume.
- Adding or removing nodes during a run. The pool adapts inside a fixed set of nodes.
- A highly available Postgres. There is one, and losing it stops the system.
- Real authentication. `tenant` is a field in the request, used only for quotas and fairness.
- General workflows. One task is one agent run plus one check of its answer.

## 7. Summary of differences from the plan


| Plan | As built | Reason recorded |
|---|---|---|
| Firecracker on PACE | Rootless Podman for most runs; Firecracker built and run for arm 4 | D4, then D7 (ran without asking PACE) |
| Never reuse sandboxes | Opt-in in-run reuse and `RunOnce` reuse keys | Remote path performance (A5, A7) |
| One claim round trip | FIFO claim queue for `RunOnce` | Polling idled sandboxes (`claimq.go`) |
| Pool bounded by min, max, quota | Adds `--max-total`; no quota bound | Unbounded growth on PACE (`poolmgr.go`) |
| EWMA claim rate | 30 s window; adaptive sizing opt-in | Not recorded |
| Fair share (implied) | Strict tiers, weighted share, caps, `--reserve-warm` | `decide.go` comment |
| Single cancel transaction (implied) | Chunked `CancelRun` | 106 s RL stall (`store.go`) |
| Task retries and queue timeout | Only infra retries; no queue timeout | Not recorded |
| Verifier in a fresh sandbox | Same sandbox after `Reset` | `docs/eval_mode.md` |
| Controller inserts rows | Pool manager claims pods and inserts rows | D6 |
