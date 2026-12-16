# Agent Sandbox Infra: Project Plan

A Go control plane that runs thousands of agent trajectories in parallel, each inside an isolated sandbox, with retries, quotas, timeouts, and metrics. It serves two kinds of users:

1. **Eval runs.** Submit a benchmark of agent tasks, score each one with a verifier, and get a report.
2. **RL rollouts.** Stream trajectories and rewards to a trainer, or give the trainer remote sandboxes for the tool calls inside its own agent loop.

Sandboxes run on two kinds of capacity behind one Go interface:

- **Firecracker microVMs on PACE**, Georgia Tech's Slurm cluster, using the free `embers` queue. This is where the scale benchmark runs, at no cost.
- **gVisor pods on Kubernetes.** This runs on kind on your laptop for development, and on a small AWS cluster for one short run (about $10) that measures the Kubernetes-specific behavior.

Status: plan only. First version 2026-12-13; rewritten the same day after probing a PACE compute node (section 2.9), and again so that Claude Code builds the whole system (section 4). No implementation code yet.

Working name used below: **`asi`** (agent sandbox infra). Rename freely.

---

## 0. The plan in one page

**What gets built.** An API server, a scheduler, and stateless workers, all in Go, backed by Postgres. Sandboxes come from one of two backends:

- **The PACE backend.** A node agent runs inside a Slurm job and keeps a pool of booted Firecracker microVMs (minimal virtual machines, each with its own Linux kernel).
- **The Kubernetes backend.** A Kubernetes controller keeps a pool of warm gVisor pods.

Either way, a small Go daemon, `sandboxd`, runs inside each sandbox and executes commands. The worker runs the agent loop outside the sandbox, so the sandbox needs no network access and holds no API keys.

**Why two backends.** Two different facts drive this:

- PACE compute nodes give every user read-write access to `/dev/kvm`, the Linux device for hardware virtualization. So microVMs run there for free.
- PACE does not let a job manage cgroups, the Linux feature that limits each container's CPU and memory, so Kubernetes cannot run there.

The result: scale, fault tolerance, and fairness get measured on PACE for free, and the Kubernetes behavior gets measured on a small cloud cluster for about $10. The second backend is not wasted effort, because it proves the backend interface is real and not shaped around one system.

**The central design decisions.** Each one is explained in section 2.

- Postgres holds all *work* (tasks, attempts, results). The backends only provide *capacity* (sandboxes). On Kubernetes this also keeps thousands of fast-changing task objects out of etcd, the database behind the Kubernetes API, which is not built for that.
- Tasks run **at least once**. Results are committed **effectively once**: a unique constraint per task plus a fencing token (an attempt number that a stale worker cannot overwrite) means a retried task can never produce two results.
- Sandboxes are **created in advance and never reused** across tasks by default. Reuse within one run is a measured experiment.
- Isolation is **Firecracker on PACE** (each sandbox has its own guest kernel behind hardware virtualization) and **gVisor on Kubernetes** (a user-space kernel that intercepts the sandbox's system calls).

**What makes it defensible.** One large benchmark on PACE of about 20,000 to 50,000 replayed trajectories on roughly 150 to 250 cores. Because `embers` jobs can be preempted, node loss happens naturally, and more is injected on purpose. It reports:

- trajectories per hour,
- cold versus warm sandbox start,
- p50 and p99 latency,
- failure recovery rate,
- duplicate results (target: zero), and
- vCPU-hours per 1,000 trajectories, converted to dollars at a stated cloud price.

A separate short AWS run measures the Kubernetes path against a Job-per-task baseline.

**Cost.** PACE `embers` costs nothing, and you have committed to `embers` only for personal projects, never the charged `inferno` queue. Expected cloud cost is **about $10, with a hard ceiling of $20**, all for the Kubernetes run. The model API for one small real-model validation run adds about $3 to $8.

**How it plugs into your RL repo.** A ~150-line Python `RemoteSandbox` class implements the existing `pts.sandbox.base.Sandbox` protocol. The RL repo's `CodeEpisode`, grader, and trainer do not change. Because the trainer and the sandboxes can both run on PACE, a real GPU training run through `RemoteSandbox` is now possible. Section 2.8 explains why the agent loop must stay in the trainer for RL.

**First gate.** Before building the Firecracker backend, email PACE support and confirm that running Firecracker microVMs inside `embers` jobs is acceptable use. Everything else in this plan is fallback-safe if the answer is no (section 7).

**Who builds it.** Claude Code writes all of the code, runs every test and benchmark, and commits to a public GitHub repository after each medium-sized piece of work, about 45 to 70 commits in total. Every benchmark run, including failed ones, is saved to files and logged in `benchmarks/FINDINGS.md`. You learn the system afterwards from a study guide written at each checkpoint (sections 4 and 5).

**Timeline.** About 16 to 26 working days, or roughly 3 to 5 calendar weeks, in 10 milestones grouped into three phases. Writing code is no longer the slow part. The timeline is set by PACE queue waits, Firecracker debugging on real nodes, hours-long benchmark sessions, and a few things only you can do. Each milestone has a "done when" check, and each phase ends at a tagged checkpoint where the project is finished and benchmarked (section 6).

---

## 1. How real systems do this

This section summarizes design choices from existing systems and says which ones this project copies. Performance numbers from vendors are their own claims; where an independent measurement exists it is listed next to the claim.

### 1.1 The systems, briefly

| System | Isolation | Startup trick | What to borrow |
|---|---|---|---|
| E2B | Firecracker microVM | Restore from VM snapshot | In-VM daemon; snapshot as template; the PACE backend's shape |
| Modal Sandboxes | gVisor | Memory snapshots; lazy page loading | gVisor for the Kubernetes backend |
| Daytona | Containers (Sysbox), Kata optional | Warm pools, images on local NVMe | Warm pools; image locality |
| OpenHands runtime | Docker container | Prebuilt runtime images | Action server inside sandbox; host drives the loop |
| SWE-bench harness | Docker container | 3-layer image cache | Image layering; per-instance logs; clean-image verification |
| k8s Agent Sandbox | gVisor or Kata via RuntimeClass | `SandboxWarmPool` | CRD shape: template, pool, claim |
| Kubernetes Jobs | Whatever the pod uses | None | `podFailurePolicy` failure taxonomy |
| Ray | None (process) | Long-lived actors | Actor pools for rollouts; not a sandbox |
| Temporal | None | None | Timeout taxonomy; heartbeats; durable state |

Details for each:

**E2B.** Each sandbox is a Firecracker microVM. E2B's own infra docs say "creating" a sandbox means restoring a snapshot, which is why it is fast. E2B states about 150 ms from a snapshot; one independent test measured about 660 to 720 ms for create and resume. Inside the VM, a daemon called `envd` serves process and filesystem APIs. **Borrow:** the PACE backend is a small E2B. It has a host agent that manages Firecracker VMs, a daemon inside each VM, and snapshot restore as a later optimization.

**Firecracker itself.** Firecracker is the virtual machine monitor AWS built for Lambda. It is a single process per VM, with a minimal device model: a block device, a network device, a vsock device (a direct socket between the VM and its host), and a serial console. Its own boot test reports up to 125 ms from start to the guest's init process. It can snapshot and restore a running VM. It requires Linux and `/dev/kvm`. Its "jailer" wrapper (which chroots the process, drops privileges, and applies cgroup limits) needs root.

**Modal Sandboxes.** Modal runs sandboxes under gVisor (`runsc`). Modal says gVisor can boot a sandbox in about 25 ms with 12 MB of overhead, and that it can checkpoint a whole sandbox (processes, files, sockets) and restore it elsewhere. Restore is lazy: pages load on first touch. **Borrow:** gVisor as the Kubernetes backend's isolation. **Skip:** gVisor checkpointing.

**Daytona.** Daytona runs sandboxes as containers using the Sysbox runtime by default, with Kata available when VM isolation is needed. It advertises sub-90 ms creation. One independent test measured about 200 ms for create, run, and clean up, and noted that 90 ms is a best case with images already on the node. **Borrow:** warm pools, and the lesson that image locality dominates cold start. On PACE that means keeping VM root filesystems on node-local disk, not on the shared network filesystem.

**OpenHands runtime.** The agent controller runs on the host. Each sandbox is a Docker container running an action execution server (a small HTTP server). The host sends actions (run a command, edit a file) and gets observations back. The newer version calls this a "sandbox service" that polls the server's `/alive` endpoint before marking a sandbox ready and authenticates with per-session keys. **Borrow:** exactly this split. The agent loop and the model calls live outside the sandbox. The sandbox only executes.

**SWE-bench harness.** Evaluation builds Docker images in three layers: a base image, about 60 environment images (one per Python configuration), and one instance image per task. A `--cache_level` flag picks which layers are kept; keeping every instance image costs about 2 TB. Epoch AI's public registry has all 2,290 images in 67 GiB after layer optimization. Every instance writes its own log, test output, and `report.json`. Verification applies the model's patch to a clean image and runs the tests there. **Borrow:** layered images, per-attempt artifact directories, and verifying in a clean sandbox that the agent never touched.

**Kubernetes Agent Sandbox (`kubernetes-sigs/agent-sandbox`).** This is a SIG Apps subproject, written up on the Kubernetes blog in March 2026, that does part of what this project's Kubernetes backend does. It defines a `Sandbox` resource, a `SandboxTemplate`, a `SandboxWarmPool`, and a `SandboxClaim`. A claim against a template hands over a pre-warmed pod. Google says assignment takes under a second on GKE. Isolation comes from gVisor or Kata through RuntimeClass. Section 2.7 decides what to do about this overlap.

**Kubernetes Jobs.** The built-in way to run batch work. The useful parts are `backoffLimit` (retry count), `activeDeadlineSeconds` (a wall-clock limit), and `podFailurePolicy`. That last one can tell "the container exited with code 1" (the task's fault: do not retry) apart from "the pod was evicted or its node disappeared" (the infrastructure's fault: retry without counting it). That distinction is the core of this project's retry logic. **Use as the naive baseline** in the AWS run: one Job per task.

**Ray.** A distributed runtime of tasks and actors (long-lived stateful workers) with retries and a shared object store. Many RL frameworks use Ray actors to orchestrate rollouts. Ray does not isolate untrusted code; it assumes the code is yours. **Borrow nothing structural.** This project does not use Ray, because Ray does not isolate untrusted code and its scheduler is not aware of tenants or quotas; this system would end up writing its own scheduler on top of Ray's anyway.

**Temporal.** A durable-execution engine. Workflows are code whose every step is recorded, so a crashed worker resumes where it left off. Its activities have four distinct timeouts: schedule-to-start (time waiting in the queue), start-to-close (time running), schedule-to-close (total), and heartbeat (time since the worker last said it was alive). **Borrow:** this timeout taxonomy and the heartbeat-plus-lease model, implemented directly on Postgres.

### 1.2 The design choices that matter

**Isolation model.** There are three tiers:

1. *Plain containers (runc).* They share the host kernel, so a kernel bug lets code escape into the host and every other sandbox on it.
2. *User-space kernel (gVisor).* The sandbox's system calls go to gVisor's own kernel written in Go. Escape requires a gVisor bug plus a host-kernel bug through a much smaller surface. The cost is slower system calls and file I/O.
3. *MicroVMs (Firecracker, Kata).* Each sandbox has its own guest kernel behind hardware virtualization. This is the strongest boundary, and it needs KVM.

This project uses tier 3 on PACE, where KVM is available, and tier 2 on Kubernetes, where it is not (your Mac and ordinary EC2 instances have no KVM). Running both tiers gives a real measurement of what each costs, instead of quoting vendors.

**Startup latency and warm pools.** A cold start has several parts. For a pod, they are scheduling, image pull, container start, and readiness of the daemon inside. For a microVM, they are copying or attaching the root filesystem, booting the guest kernel, and readiness of the daemon. Warm pools hide all of them by creating sandboxes before anyone asks. The cost is idle capacity, so the pool size should follow demand. Little's law (average items in a system = arrival rate × average time each spends there) gives the target: pool size ≈ claim rate × time to create one sandbox, plus a safety margin. Snapshot restore (E2B, Modal) is the next step beyond warm pools. On Firecracker it is cheap enough to try as a stretch arm.

**Scheduling and fairness.** Real systems have several users competing for one pool of sandboxes. The usual tools are:

- per-tenant quotas (hard caps on concurrent sandboxes),
- weighted fair sharing (each tenant gets capacity in proportion to a weight when there is contention), and
- priority (RL rollouts block a trainer and should go ahead of batch evals).

For agent work there is a second scarce resource besides CPU: the **model API's rate limit** in tokens per minute. An eval that starts 2,000 trajectories at once against a 1M tokens-per-minute limit just produces 429 errors. The scheduler must admit work against both budgets.

**Failure handling.** The key question is *whose fault was it?*

- *Task failures* are the agent's fault: wrong answer, crash, timeout. They are results, not errors. They should not be retried.
- *Infrastructure failures* are the system's fault: a lost node, a preempted Slurm job, an evicted pod, a `sandboxd` crash, a model API 5xx. They should be retried and should not count against the task.

Everything else follows from a lease: a worker owns a task only while it keeps heartbeating. If it stops, the lease expires and another worker retries the task.

**State and log capture.** Every attempt should leave a self-contained record: the full trajectory (every model call and tool call with timing), the sandbox's stdout and stderr (capped), the verifier's output, and a terminal status with a reason. SWE-bench's per-instance directory is the right shape. Large blobs go to a file or object store. Only metadata and a pointer go into the database.

---

## 2. Architecture

### 2.1 Components

```
                     ┌──────────────────────────────────────────────┐
  eval CLI / trainer │  asi-api (Go, Connect RPC: gRPC + HTTP/JSON) │
  ─────────────────▶ │  submit / status / stream results / sessions │
                     └──────────────┬───────────────────────────────┘
                                    │ SQL
                     ┌──────────────▼──────────────┐      ┌──────────────────┐
                     │ Postgres: runs, tasks,      │      │ Artifact store   │
                     │ attempts, results, sandboxes│      │ (PACE project    │
                     └──────▲───────────────▲──────┘      │  storage / MinIO)│
                  lease /   │               │ commit      └──────▲───────────┘
                  heartbeat │               │                    │
   ┌────────────────────────┴───┐   ┌───────┴────────────────────┴───┐
   │ asi-scheduler (leader-     │──▶│ asi-worker ×N (stateless Go)   │──▶ model gateway
   │ elected): fairness, quotas,│   │ runs agent loop, calls model,  │    (hosted API or
   │ admission, retry policy    │   │ drives sandbox, runs verifier  │    llm_serving_layer)
   └────────────┬───────────────┘   └───────────────┬────────────────┘
                │ claims (Postgres rows)            │ gRPC Exec
        ┌───────┴────────────────────┐              │
        ▼                            ▼              ▼
 ┌───────────────────────┐   ┌──────────────────────────────────────────┐
 │ PACE backend          │   │ Kubernetes backend                       │
 │ asi-nodeagent per     │   │ asi-controller: SandboxPool CRD,         │
 │ Slurm node: warm pool │   │ reconcile loop, warm gVisor pods         │
 │ of Firecracker VMs,   │   │ ─▶ pod: sandboxd, no network, no token   │
 │ proxies Exec ─vsock─▶ │   └──────────────────────────────────────────┘
 │ sandboxd in each VM   │
 └───────────────────────┘
```

**`asi-api`.** A stateless API server. It validates run specs, expands a run into task rows, serves status, and streams results. It uses [Connect](https://connectrpc.com/) for Go, which serves gRPC and plain HTTP/JSON from one Protobuf definition. That keeps Python and `curl` clients easy.

**Postgres.** The source of truth for all work. The queue is a table read with `SELECT … FOR UPDATE SKIP LOCKED`, which lets many workers each grab different rows without blocking each other. Postgres comfortably handles thousands of task updates per second on one node, far more than this workload needs. On PACE, Postgres runs without root from a conda environment (section 2.9 covers where).

**`asi-scheduler`.** The core of the system. It runs as one active leader plus a standby. Leadership comes from a Postgres advisory lock (a named lock that only one session can hold), so leader election works the same on both backends without needing Kubernetes. Each scheduling tick, it:

1. picks which pending tasks run next (fair share across tenants, then priority, then age),
2. checks quotas (concurrent sandboxes per tenant, model tokens per minute per run),
3. claims a warm sandbox for each task from the right pool, and
4. assigns the task plus sandbox to a worker by writing a lease row.

It also turns expired leases back into pending tasks and decides retry or fail.

*Why a separate scheduler instead of workers pulling work themselves?* Pull-based workers can't enforce global fairness or quotas without coordinating anyway. One scheduler with a global view is simpler to reason about and easy to measure. The risk is that it becomes the bottleneck. The benchmark measures its decisions per second to check.

**`asi-worker`.** Stateless and horizontally scaled. One worker process runs hundreds of trajectories at once, one goroutine (a lightweight Go thread) per trajectory. For each assignment it:

1. runs the agent loop (the mock replay agent, or a real model),
2. sends tool calls to the sandbox's endpoint,
3. heartbeats the lease,
4. runs the verifier in a *fresh* sandbox,
5. writes artifacts, and
6. commits the result using its fencing token.

On PACE, workers run inside the same Slurm job as the node agents, so tool calls stay on the cluster's internal network.

**`sandboxd`.** A small static Go binary inside every sandbox. It offers `Exec` (with streaming output), `WriteFiles`, `ReadFile`, `Snapshot` (tar the working directory), and `Health`. For each command it enforces a wall-clock timeout by killing the whole process group, caps output bytes, and runs in a fresh working directory. Its transport differs by backend: gRPC over vsock inside a Firecracker VM, and gRPC over a pod port on Kubernetes. Both use the same service definition. This is the Go counterpart of the RL repo's `LocalSandbox`, and it must pass the same test suite (section 2.6).

**The `Backend` interface.** Everything above talks to sandboxes through one small Go interface: list pools, report pool health, claim, release, and give an endpoint for a claimed sandbox. There are three implementations:

- **`DockerBackend`**, for laptop development and CI.
- **`FirecrackerBackend`**, on PACE (section 2.5).
- **`KubernetesBackend`**, on kind and AWS (section 2.5).

Writing the interface first, and the Docker version against it in Milestone 2, is what keeps the two real backends from leaking into the scheduler.

**`asi-nodeagent` (PACE backend).** One per Slurm node. It plays the role a kubelet plays in Kubernetes (the per-node agent that runs pods). It:

- keeps a warm pool of booted Firecracker VMs,
- reports them to Postgres as `warm` sandbox rows,
- proxies `Exec` calls from workers to each VM's `sandboxd` over vsock,
- destroys VMs after use, and
- enforces the node's memory budget, so the Slurm job is never killed for running out of memory.

This is the VM lifecycle, the hardest part of the PACE backend.

**`asi-controller` (Kubernetes backend).** A Kubernetes controller built with `controller-runtime`. It reconciles one custom resource, `SandboxPool`, meaning it repeatedly compares desired state with actual state and fixes the difference. A pool names a template (image, RuntimeClass, resource limits) and a target number of warm pods. The controller creates pods, watches their readiness, replaces dead ones, deletes finished ones, and resizes the pool from demand. Claims go through Postgres, not the Kubernetes API, to keep the claim path fast.

**Model gateway.** A small module in the worker, not a separate service at first. It is an OpenAI-compatible client with a token bucket per run (tokens per minute) and retries on 429 and 5xx with jittered backoff. It can point at a cheap hosted API or at `llm_serving_layer`'s `/v1/chat/completions`. PACE compute nodes can make outbound HTTPS calls (verified), so both work from PACE.

**Artifact store.** One directory per attempt: `runs/{run}/tasks/{task}/attempts/{n}/{trajectory.jsonl, sandbox.log, verifier.log, result.json}`. Behind a small interface: PACE project storage (`$ASI_PACE_STORAGE`) on PACE, MinIO locally, S3 on AWS.

**Observability.** Prometheus metrics from every component, a Grafana dashboard, and structured JSON logs carrying `run_id`, `task_id`, and `attempt`. On PACE, Prometheus and Grafana run inside the control-plane job and you reach Grafana through an SSH tunnel. Every attempt also records a timeline of spans (queued, claimed, sandbox ready, each model call, each tool call, verifier, committed), like the span tracing in the RL repo. The benchmark's latency breakdown comes from these spans.

### 2.2 Data model and state machine

Tables, described in prose (no SQL yet):

- **`runs`**: id, tenant, kind (`eval` or `rl`), spec (JSON), priority, quotas, created and finished times, status.
- **`tasks`**: id, run id, task spec (a pointer to a benchmark item), state, attempts used, infra retries used, deadline.
- **`attempts`**: task id, attempt number, worker id, sandbox id, `lease_expires_at`, state, failure class, timings.
- **`results`**: task id as the **primary key** (so only one result can ever exist per task), winning attempt number, a per-run sequence number used as the streaming cursor, score, verifier output pointer, artifact pointer.
- **`sandboxes`**: id, backend, pool, node, state (`warm`, `claimed`, `draining`, `dead`), endpoint, created and claimed times.

Task states:

```
PENDING ──schedule──▶ ASSIGNED ──sandbox ready──▶ RUNNING ──agent done──▶ VERIFYING ──▶ SUCCEEDED
   ▲                     │                          │                        │       └─▶ FAILED      (task's fault: wrong answer)
   │                     └────── lease expired / infra error ────────────────┘
   └──────── retry if infra_retries < budget, else ERRORED ──────────────────────────▶ ERRORED     (infra's fault, out of retries)
                                                 deadline hit ─────────────────────▶ TIMED_OUT   (task's fault)
                                                 user cancel ──────────────────────▶ CANCELLED
```

`SUCCEEDED` and `FAILED` both mean "a valid result exists". For an eval, a failed task is a zero score, not an error. Only `ERRORED` means the infrastructure could not produce an answer, and it is reported separately so it never silently lowers a benchmark score.

### 2.3 The API

All RPCs are defined once in Protobuf. Two services:

**`RunService`** (for evals and batch RL):

- `SubmitRun(RunSpec) → Run`. Idempotent: the client sends a `client_request_id`, and a resubmit with the same id returns the existing run instead of creating a second one.
- `GetRun(run_id) → Run` with counts by state, throughput, and estimated time remaining.
- `ListTasks(run_id, filter, page)`.
- `CancelRun(run_id)`.
- `StreamResults(run_id, after_seq) → stream TaskResult`. A server-streaming call. Each result carries its per-run `seq`. A client that disconnects reconnects with the last `seq` it processed and misses nothing. The server reads from the `results` table, so streaming survives an API server restart.

**`SandboxService`** (for RL, where the trainer runs the agent loop):

- `CreateSession(template, limits, ttl, tenant) → session_id`. Claims a warm sandbox.
- `Exec(session_id, cmd, files, stdin, limits) → ExecResult`, plus `ExecStream` for incremental output.
- `WriteFiles`, `ReadFile`, `CloseSession`.
- `RunOnce(files, cmd, stdin, limits) → ExecResult`. Claims, runs, and releases in one call. This maps exactly onto the RL repo's stateless `Sandbox.run()`.

Sessions have a time-to-live and get garbage-collected when it expires, so a trainer that crashes does not leak sandboxes.

An example eval run spec (YAML, submitted with `asi eval run bench.yaml`):

```yaml
name: code-multiturn-heldout-llama3b
tenant: ashwin
kind: eval
priority: batch            # batch | interactive | rl
benchmark:
  source: jsonl://benchmarks/code_heldout_v1.jsonl   # task specs, pinned by sha256
  sample: {n: 500, seed: 0}
  repeats: 4                                         # samples per task, for pass@k
agent:
  type: replay             # replay | llm
  traces: file://traces/code_multi_v1/               # for replay
  # model: {endpoint: https://..., name: ..., max_tokens_per_turn: 768, temperature: 1.0}
  max_turns: 5
sandbox:
  template: py311-slim@sha256:...      # pinned by digest; built as a VM rootfs and an OCI image
  backend: firecracker                 # firecracker | kubernetes | docker
  limits: {vcpus: 1, memory: 1Gi, pids: 128, disk: 2Gi, exec_wall_s: 30}
verifier:
  type: hidden_tests       # runs in a fresh sandbox with only the final code copied in
timeouts: {queue_s: 3600, task_s: 600, heartbeat_s: 15}
retries: {infra: 3, task: 0}
quotas: {max_concurrent: 400, model_tpm: 2000000}
```

### 2.4 Retries, leases, and the commit protocol

This is the subtlest part of the system, so it is precise here.

1. **Assignment.** The scheduler writes an `attempts` row with `attempt = k` and `lease_expires_at = now + heartbeat_timeout`, and moves the task to `ASSIGNED` with `current_attempt = k`, all in one transaction.
2. **Heartbeat.** The worker extends the lease every `heartbeat_s / 3`. The update includes `WHERE task_id = ? AND current_attempt = k`. If zero rows change, the worker has lost the task, so it stops work and releases its sandbox.
3. **Expiry.** The scheduler's reaper finds expired leases, marks the attempt `LOST`, classifies it as an infrastructure failure, and either re-queues the task with `attempt = k+1` or marks it `ERRORED`.
4. **Commit.** The worker inserts into `results` and moves the task to its terminal state in one transaction that again checks `current_attempt = k`. The attempt number is the **fencing token**: a worker that was presumed dead (say, paused for 40 seconds by a long GC or a network partition) and then wakes up cannot commit, because the task now belongs to attempt `k+1`. The primary key on `results.task_id` is a second, independent guard.

The result: execution is **at-least-once** (a task may run twice when a lease expires during a slow but healthy attempt), and committed results are **exactly once per task**. The benchmark checks this directly: after a chaos run, the number of result rows must equal the number of tasks. Every late commit that was rejected is counted in a metric, so none is lost silently.

### 2.5 Sandbox lifecycle and the claim protocol

The claim protocol is the same on both backends:

- A backend inserts a `sandboxes` row in state `warm` once the sandbox's `sandboxd` health check passes.
- The scheduler claims one by updating a warm row to `claimed` with `SKIP LOCKED`. A claim is one database round trip, with a target under 10 ms.
- After use, the worker marks the sandbox `draining`. The backend destroys it and creates a replacement. Sandboxes are never returned to the pool, so no state leaks from one task to the next.
- **Pool sizing.** The target is `claim_rate × p90 create time × 1.5`, bounded by the pool's min, max, and tenant quota. Claim rate is an exponentially weighted moving average taken from Postgres.

**On PACE (Firecracker).** Each node agent manages VMs on its own node.

- *Root filesystem.* Each template is built once into a read-only ext4 image: export the container image's filesystem with Podman or Apptainer, then run `mkfs.ext4 -d` (which fills an image from a directory without root). The image is copied to node-local disk at job start. Every VM attaches it read-only and gets a small private writable disk for `/work`, plus a tmpfs for `/tmp`. The private disks are created ahead of time as part of the warm pool, so no copying happens on the claim path.
- *Guest kernel.* Use a minimal guest kernel from Firecracker's published CI artifacts, pinned by checksum.
- *No network device.* VMs get no network interface at all, only vsock. "No network" is then a property of the VM's hardware, not a firewall rule that could be wrong.
- *Limits.* Each VM's vCPU count and memory size are fixed at boot. Inside the guest, `sandboxd` runs as root of the VM and can use the guest's own cgroups and rlimits for per-command limits. This matters because the host job's cgroup is not writable.
- *The host-side memory budget.* All VMs on a node share the Slurm job's memory limit. If they overcommit it, Slurm's out-of-memory killer may kill an arbitrary VM, or the node agent itself. So the node agent never lets the sum of VM memory sizes exceed the job's memory minus a reserve. It does allow CPU overcommit, because sandboxes spend most of their time waiting on the model. The benchmark measures what that overcommit costs.
- *Reconciliation.* The node agent compares its running Firecracker processes with the `sandboxes` rows for its node on every pass. A row whose VM is gone is marked dead, and the attempt using it fails with an infrastructure error. A VM with no row is killed.
- *Losing a node.* If a Slurm job is preempted, its node agent stops heartbeating. The scheduler marks all of that node's sandboxes dead, and their attempts get retried elsewhere.
- *No jailer.* Firecracker's jailer needs root, so it is skipped. The Firecracker process runs as your user with seccomp filters, which Firecracker applies by default. Section 2.6 states what this gives up.

**On Kubernetes (gVisor pods).** The controller creates pods from a pool's template with the label `asi/state=warm`, and inserts the row when the readiness probe passes. It reconciles both ways: a row whose pod is gone is marked dead, and a pod with no row is deleted after a grace period. The claim never touches the Kubernetes API, so it avoids both API-server latency and client rate limits.

**Experiment: reuse within a run.** Between tasks from the *same run and tenant*, `sandboxd` can kill every process, restore the working directory, and return the sandbox to the warm pool. This takes sandbox creation off the critical path, which is likely the real bottleneck at scale (section 3.4). It weakens isolation, because a task could leave something behind. It is off by default and measured as one benchmark arm on both backends.

**Stretch: Firecracker snapshot restore.** Boot one VM per template, wait until `sandboxd` is ready, snapshot it, and create new sandboxes by restoring the snapshot instead of booting. This is how E2B gets its numbers. It is cheap to try on PACE once the boot path works.

### 2.6 Security boundaries

The threat model: the agent's code is untrusted and may be adversarial, because an RL policy under optimization pressure will find any exploit that raises reward. Your RL repo's reward-hacking checks are evidence of exactly this.

| Boundary | PACE (Firecracker) | Kubernetes (gVisor) |
|---|---|---|
| Sandbox → host kernel | Hardware virtualization; separate guest kernel | gVisor user-space kernel |
| Sandbox → other sandboxes | Separate VMs | Separate pods; per-pod cgroup limits |
| Sandbox → network | No network device; vsock only | Default-deny egress NetworkPolicy |
| Sandbox → control plane | Can reach only its own vsock to the node agent | No service-account token mounted |
| Sandbox → model API keys | Keys live only in the worker | Same |
| Sandbox → grader | Verifier runs in a fresh sandbox | Same |
| Resource exhaustion | Fixed VM size; guest cgroups; host memory budget | CPU, memory, PID, disk limits |
| Privilege | Agent code runs as non-root inside the guest | Non-root, read-only root filesystem, no caps, seccomp |

The most important line is the API keys one. Because the agent loop runs in the worker, the sandbox never sees a model key or needs network access. A compromised sandbox has nothing to steal and nowhere to send it.

The verifier boundary matters for RL. If the agent could edit the test files or the grading script in the same sandbox where grading happens, a policy could learn to pass tests without solving the task. The verifier therefore starts a clean sandbox from the task's pinned template and copies in only the agent's final artifact (a file or a patch). The RL repo's nonce-stamped harness (hidden tests sent over stdin, results stamped with a secret nonce) carries over unchanged, because it travels through `Exec` as `stdin`.

**What skipping the jailer gives up.** The Firecracker process is the boundary between the guest and the host. Without the jailer, that process is not chrooted and runs as your normal user. A guest that escaped through a Firecracker bug would land in your PACE account with your file access. Firecracker's default seccomp filter still limits what that process can call. For a research project on code your own model wrote, this is acceptable. For hostile multi-tenant use it is not, and the write-up should say so.

**Conformance tests.** Port the RL repo's `tests/test_sandbox.py` cases into a Go test suite that runs against `sandboxd` on every backend. The cases are: a fork bomb, an output flood, a memory hog, an infinite loop, a `setsid()` escape from the process group, a write outside the working directory, an outbound connection, and (on Kubernetes) a read of the service-account token path. Each backend reports a `capabilities` set, as the RL repo already does. A protection that is not enforced is reported missing, never assumed.

### 2.7 Build versus reuse: Kubernetes Agent Sandbox

`kubernetes-sigs/agent-sandbox` already provides `SandboxTemplate`, `SandboxWarmPool`, and `SandboxClaim`. Using it would skip the controller entirely.

**Decision: write your own `SandboxPool` controller, and use Agent Sandbox as a comparison in the AWS run if it installs in under a day.** The reasons:

1. Writing a reconcile loop is one of the gaps this project exists to close. Installing someone else's does not close it.
2. Your claim path goes through Postgres, not through creating a `SandboxClaim` object in the API server. That is a real design difference to measure: claims per second and claim latency at the same pool size.
3. Saying "I know the upstream project exists, here is how mine differs, and here is the measured difference" is far stronger in a write-up or design review than not knowing it exists.

The Firecracker backend also shrinks the overlap. Agent Sandbox targets Kubernetes only, while `asi` schedules across a Kubernetes cluster and a Slurm cluster through one interface.

**What the source shows (read in M8, commit `fc1fc81`, 2026-12-12).** The earlier "Unsure" note is now settled. The project is at release v1.0.2 with a `v1beta1` API, so it is further along than this plan assumed.

*What it provides.* There are four resources in two API groups:

- `Sandbox` (group `agents.x-k8s.io`) owns exactly one pod. It can also own a headless Service, which gives the sandbox a stable DNS name, and persistent volume claims. It supports suspend and resume: suspending deletes the pod but keeps the volumes, and resuming starts a new pod on them.
- `SandboxTemplate`, `SandboxWarmPool` and `SandboxClaim` (group `extensions.agents.x-k8s.io`) add pooling on top. A template is a pod blueprint plus a NetworkPolicy. A warm pool keeps N `Sandbox` objects (not bare pods) built from a template. A claim names a warm pool and receives one of its sandboxes.

*How a claim is served.* The claim controller keeps an in-memory queue of adoptable sandboxes per pool, fed by watch events. It prefers ready ones and spreads claims across nodes. Adoption is two API writes: it annotates the claim with the sandbox's name, then rewrites the sandbox's labels and owner reference to point at the claim, guarded by a resourceVersion precondition (optimistic locking, which makes the write fail if anyone else changed the object first). If no warm sandbox has a pod IP within 2 seconds, the claim falls back to creating a sandbox from scratch. The project's own measurements are about 300 claims per second in a burst at p90 under 200 ms, and 70 to 85 per second sustained with refill. Their pod cold start was 42 to 50 seconds, which is why the warm pool exists at all.

*Isolation.* The controller sets no RuntimeClass itself; gVisor and Kata appear only in examples. For templated sandboxes it does apply secure defaults: no service-account token, a NetworkPolicy that admits ingress only from its router and allows egress to the public internet but not to private address ranges, and public DNS servers instead of cluster DNS. Clients reach sandboxes through a `sandbox-router` reverse proxy keyed by a header.

**How `asi`'s design relates.** The overall shape is the same: a controller keeps warm pods, and a claim takes one with an optimistic-lock write. The differences are deliberate:

1. *Where the claim lives.* Upstream records a claim as a `SandboxClaim` object in etcd. `asi` records it as a row in Postgres, and the Kubernetes side only sees a label patch on the pod (`docs/DECISIONS.md` D6). That keeps thousands of short-lived claims per minute out of etcd, which matters for RL workloads that use a fresh sandbox per task.
2. *What the pool holds.* Upstream pools `Sandbox` objects, each owning a pod, so one claim touches two objects. `asi` pools bare pods, so a claim is one patch. The cost is that `asi` has no suspend, no volumes and no stable DNS name per sandbox, none of which a stateless RL tool call needs.
3. *Egress.* Upstream allows public egress by default because its agents browse and install packages. `asi` denies all egress, because the agent loop and the model keys stay in the worker (section 2.6).
4. *Dead pods.* Upstream recreates a sandbox's pod under the same name, since the sandbox is long-lived. `asi` never restarts a claimed sandbox: its state is gone, so the pool manager marks it dead and the task retries from Postgres.
5. *Over-creation.* Upstream guards against creating too many pods from a stale cache with ReplicaSet-style "expectations". `asi`'s controller lists pods uncached on every reconcile instead, which is simpler and cheap at this scale.

The decision above stands. The comparison run in the stretch goals should measure claim latency and claims per second for both at the same pool size, because upstream's numbers (p90 under 200 ms at 300 per second) are the bar to beat.

### 2.8 How it plugs into `rl-post-training-systems`

Reading the RL repo settles one design question. In `pts/rollout/agentic.py`, the episode loop generates tokens from vLLM **in the trainer's process**, token-in and token-out. It keeps the sampled ids and behavior log-probs, and it reuses vLLM's prefix cache across turns. If the agent loop moved into `asi` workers, the workers would need token ids and log-probs back from the inference engine, and the trainer would lose the prefix-cache reuse it is built around.

**So for RL, the trainer keeps the agent loop, and `asi` supplies the sandboxes.** There are two levels of integration.

**Level 1: `RemoteSandbox` (the main integration).** A new Python class, `pts/sandbox/remote.py`, implements the existing protocol in `pts/sandbox/base.py`:

- `run(files, cmd, limits, stdin)` calls `SandboxService.RunOnce`. The episode's calls are stateless today (each `grade()` writes files into a fresh directory), so no session is needed.
- `capabilities` returns what the remote backend reports. For Firecracker that would be something like `{"wall_timeout", "memory_limit", "process_limit", "no_network", "fs_write_isolation", "kernel_isolation"}`.
- `close()` closes the connection.
- It uses Connect's Python client or plain `httpx` with HTTP/JSON. Calls are async, which fits the repo's asyncio code.

`ExecLimits` maps field by field onto the Protobuf `Limits` message. `ExecResult` comes back with `stdout` and `stderr` already truncated, exactly as the RL repo's contract requires. `CodeEpisode`, `grade()`, `make_rollout_fn`, and the trainer do not change. The only change outside the new file is a `sandbox: {backend: remote, endpoint: ...}` switch in the YAML configs.

*What this buys the RL repo.* `LocalSandbox` caps concurrency at one machine's cores; the RL repo's M5 benchmark measured 34 to 54 executions per second on 24 PACE cores. Its docstring also lists gaps it cannot fix without stronger isolation: processes that escape with `setsid()`, approximate process counting, and no memory limit on macOS. `RemoteSandbox` on Firecracker removes the single-machine cap and closes all three, because each sandbox is a whole VM.

**Level 2: trajectory streaming (for agents that do not need token-level outputs).** For eval-style agents that call a chat-completions API (where text in and text out is enough), `asi` runs the whole episode and streams finished trajectories through `StreamResults`. A Python adapter turns each result into a `pts.core.trajectory.Trajectory` and puts it on the existing `TrajectoryQueue`. Two details have to be right:

- **GRPO groups.** GRPO computes advantages within a group of G samples of one prompt, so a partial group is useless. A run spec can declare `group_size: G`. The stream then emits a group only when all G members have committed. If any member ends `ERRORED`, the group is dropped and counted, never emitted short.
- **Backpressure.** The trainer pulls with a cursor. `asi` stops admitting new tasks for a run when the count of committed-but-unconsumed groups exceeds a bound. This mirrors `TrajectoryQueue`'s `capacity_groups`, so a slow trainer slows rollouts instead of filling the database.

**A real training run.** Both pieces can now live on PACE. The trainer runs in a GPU job on `embers`, and the sandboxes run in a CPU job on `embers`. A short multi-turn GRPO run that uses `RemoteSandbox` for every tool call is in scope (Milestone 6). It needs the GPU job to reach the CPU job's API over PACE's internal network. That should work, but Milestone 0 tests it explicitly. If it fails, the fallback is the RL repo's fake engine (`pts/testing/fake_engine.py`) against `asi`, which proves the interface but not GPU-side throughput.

**`llm_serving_layer`** is an optional backend for the model gateway, since it serves an OpenAI-compatible `/v1/chat/completions`. It runs on PACE GPUs and is now reachable from `asi` workers on PACE. For the scale benchmark use replay, and for the real-model validation use either a cheap hosted API or your serving layer on an `embers` GPU.

### 2.9 Where everything runs, and what the PACE probe found

**The probe.** On 2026-12-13, a 5-minute `embers` job on a `cpu-small` node (`atl1-1-02-002-27-2`) found:

- `/dev/kvm` exists with mode `crw-rw-rw-`, and the job could read and write it. The login node is the same.
- Unprivileged user namespaces with a private network namespace work (`unshare --user --map-root-user --net`).
- `podman` and `apptainer` are installed. Podman failed at first only because `XDG_RUNTIME_DIR` was unset; pointing it at a job-local directory should fix that.
- The job's cgroup directory is owned by root and not writable. This is why Kubernetes, which must create cgroups, cannot run in a job.
- Outbound HTTPS works (pypi.org returned 200).
- The node had an Ethernet and an InfiniBand interface on private addresses.

Not yet tested: TCP between two compute nodes in one job, TCP between a GPU job and a CPU job, node-local disk size, the hardware model and core count of typical `embers` CPU nodes, and how often `embers` jobs are actually preempted. Milestone 0 covers these.

**The PACE layout.** All of it runs on `embers`, which is free and preemptible with an 8-hour wall limit. Use one multi-node Slurm job for a benchmark session:

- **Node 0** runs the control plane: Postgres (from conda, data directory on node-local disk, with a `pg_dump` to project storage at the end), `asi-api`, the scheduler and its standby, Prometheus, and Grafana.
- **Nodes 1 to N** each run one `asi-nodeagent` and one `asi-worker`.
- The trainer, for the RL integration, runs in a separate GPU job.

Nothing listens on a public address. You reach Grafana and the API from your laptop through an SSH tunnel over the GT VPN.

*The control-plane node can be preempted too.* That loses the run's in-progress state unless Postgres data survives. For a benchmark session that is acceptable: the session restarts, and the run's correctness is checked from the data that was committed. If preemption of node 0 turns out to be frequent, there are two options. One is to put the Postgres data directory on project storage and accept slower writes. The other is to move only the control plane to a small always-on cloud VM, about $0.04 an hour, which PACE nodes can reach over outbound HTTPS. Decide after measuring preemption in Milestone 0.

**Development without PACE.** Firecracker needs Linux with KVM, so it does not run on your Mac directly. Develop everything except the Firecracker backend on your Mac with the Docker backend and kind. Develop the Firecracker backend in interactive `embers` jobs (`salloc`). **Unsure:** if your Mac has an M3 or newer chip, a Linux VM in UTM on macOS 15 can expose nested KVM, which would let you run Firecracker locally. That is worth one hour to try, not more.

**AWS layout.** Only for the Kubernetes measurements: k3s on one on-demand control-plane instance plus three spot workers (section 3.5).

### 2.10 What to leave out

Each item below is a reasonable feature that would double the project's length without closing one of your stated gaps.

- **Kata Containers.** Firecracker on PACE already covers the microVM tier.
- **The Firecracker jailer and VM networking.** The jailer needs root, and the sandboxes need no network.
- **gVisor on PACE.** gVisor can run rootless, but one isolation technology per backend is enough.
- **Checkpoint and restore for gVisor or CRIU.** Firecracker snapshot restore is the one stretch arm.
- **GPU sandboxes.** Not needed for agent tool execution.
- **Node autoscaling** (Cluster Autoscaler, Karpenter, or growing the Slurm allocation mid-run). Use a fixed size for each run. Pool autoscaling within the fixed size stays in scope.
- **Multi-region and high-availability Postgres.** One Postgres instance; state the single point of failure plainly.
- **A web UI.** Grafana plus a CLI is enough.
- **Real authentication and multi-tenancy.** Static bearer tokens per tenant. Tenants exist only for quotas and fairness.
- **Browser or desktop sandboxes.** Same mechanism, much heavier images.
- **Long-lived, pause-and-resume sandboxes.** Sessions have a TTL and die.
- **The full SWE-bench image set.** It is 67 GiB of images. Optionally use 10 to 20 SWE-bench Lite instances on PACE as a "heavy image" workload; converting them to VM root filesystems is itself a useful test. Do not make it core.
- **A general workflow engine.** No user-defined graphs of steps. One task is one trajectory plus one verification.

---

## 3. The scale benchmark

### 3.1 The workload

**The mock agent.** The worker's `replay` agent reads a recorded trace and replays it. A trace is a list of steps. Each step has the model's latency and token counts as originally measured, and the tool call it made: an `Exec`, a `WriteFiles`, or a `ReadFile`. The replay agent sleeps for the recorded model latency (so no model is called and nothing is spent) and then sends the real tool call to a real sandbox.

Two details make replay more than a load generator:

1. **Each trace stores a hash of every tool observation.** If replay gets a different stdout or exit code, the sandbox behaved differently from the original. That catches nondeterminism, resource starvation, and corruption. The benchmark reports an "observation mismatch rate", which should be zero for tasks that were not killed.
2. **Model latency can be scaled.** Replaying at 0× model latency stresses the sandbox path alone. Replaying at 1× is realistic. The benchmark runs both.

**Where traces come from.** A `RecordingSandbox` wrapper lives in this repo's Python client package (it implements the RL repo's `Sandbox` protocol and logs every call with timing). A recording script in this repo imports the RL repo's code, wraps its sandbox, and runs the existing multi-turn code task eval, so the RL repo itself is not changed. Record about 2,000 episodes. That yields real tool calls (running tests through the nonce harness) and real model timings from vLLM on PACE. Recording uses Llama 3.2 on `embers`, as the RL repo already does. Add three synthetic classes on top:

| Class | Share | What it does | Typical sandbox time |
|---|---|---|---|
| Short code | 70% | Recorded RL episodes: write code, run tests | ~0.4 s per exec, 1–5 execs |
| Medium repo | 20% | Small repo plus `pytest` (prebaked in the template) | 10–30 s |
| Adversarial | 5% | Infinite loop, fork bomb, memory hog, output flood | Until killed |
| Heavy template | 5% | Large root filesystem (~2 GB) not pre-staged on the node | Cold-start stress |

The adversarial share exists to show that misbehaving tasks do not hurt their neighbors' latency.

**Faults.** They run during the main benchmark, not as a separate test.

- *Natural:* `embers` preemptions, counted and reported as they happen.
- *Injected on PACE:*
  - `scancel` one worker node's Slurm job step mid-run, standing in for node loss;
  - `kill -9` random `asi-worker` processes every 60 seconds;
  - `kill -9` random Firecracker processes;
  - kill the scheduler leader once (the standby must take over the advisory lock);
  - restart `asi-api` once while a client is streaming results.
- *Injected on AWS:* terminate one spot worker through the EC2 API.

### 3.2 The metrics, precisely defined

| Metric | Definition |
|---|---|
| Trajectories per hour | Terminal results committed per hour, steady state, adversarial excluded |
| Cold start | Create request → `sandboxd` ready; split by template staged vs not |
| Warm claim | Claim request → first `Exec` accepted |
| Task latency p50 / p99 | Submit → result committed; also queue wait and run time separately |
| Failure recovery rate | Tasks hit by a fault (natural or injected) that still reach a valid result |
| Duplicate commits | Result rows minus tasks (must be 0); rejected late commits counted |
| Resource cost | vCPU-hours per 1,000 trajectories |
| Dollar cost | Resource cost × a stated cloud price per vCPU-hour |
| Scheduler capacity | Scheduling decisions per second at saturation |
| Fairness | Jain's fairness index across tenants under contention |
| Noisy-neighbor impact | p99 of normal tasks with vs without the adversarial 5% |
| Isolation overhead | Same task, Firecracker vs gVisor vs runc |

Some notes on these definitions:

- *Cold start* is broken into its parts (on Firecracker: disk attach, kernel boot, guest init, `sandboxd` ready; on Kubernetes: scheduling, image pull, container start, `sandboxd` ready), so it shows which part dominates.
- *Failure recovery rate* is reported with the median extra latency the recovery added.
- *Dollar cost* uses c7a spot pricing (about $0.33 an hour for 16 vCPUs, so about $0.02 per vCPU-hour) so the PACE number means something outside PACE. Model cost is reported separately, computed from recorded token counts at a stated price.
- *Jain's fairness index* is a number from 1/n to 1, where 1 means every tenant got exactly its weighted share.
- *Isolation overhead* is measured on the same hardware where possible. Firecracker and runc both run on PACE. gVisor and runc both run on AWS. runc appears in both places so the two comparisons connect.

### 3.3 The arms (what gets compared)

On PACE (free, full scale):

1. **`asi`, cold.** Warm pool size 0, so every task boots a VM.
2. **`asi`, warm.** The default configuration.
3. **`asi`, warm, with in-run reuse.** The experiment from section 2.5.
4. **Firecracker versus runc through Podman** on the same nodes, to measure what the microVM boundary costs. This assumes rootless Podman works in jobs; skip it if it doesn't.
5. **CPU overcommit levels** (1×, 2×, 4× vCPUs per core), measuring p99 latency of normal tasks.
6. **Stretch: snapshot restore** instead of boot.

On AWS (about $10, smaller scale):

7. **Naive baseline: one Kubernetes Job per task.** No warm pool, no custom scheduler, `backoffLimit` for retries. This is what most people build first, and it is the number the Kubernetes backend has to beat.
8. **`asi` Kubernetes backend, warm, gVisor.**
9. **`asi` Kubernetes backend, warm, runc**, for gVisor's cost.
10. **Agent Sandbox's warm pool and claims**, if it installs in under a day.

The AWS run uses the same trace mix at a smaller size, so the two backends can be compared per vCPU.

### 3.4 What I expect to find (to be checked, not promised)

These hypotheses are written down before measuring, so the results can confirm or refute them.

- **Sandbox creation rate will be the first bottleneck, not CPU.** With no reuse, every trajectory creates and destroys one sandbox. On Kubernetes, that means pod create and delete calls through the API server, plus kubelet work on each node. One specific trap: client-go, the Go Kubernetes client, defaults to **5 requests per second with bursts of 10**. Left at the default, the controller caps pod creation at about 5 per second, roughly 18,000 trajectories an hour, no matter how many nodes exist. Find this by measurement first, then raise it, and record both numbers. On Firecracker there is no central API server, so creation scales with node count. I expect the limit there to be per-node, from boot CPU time and disk preparation.
- **Firecracker will beat Kubernetes on sandbox creation rate per node** for the reason above, and gVisor will cost more than Firecracker on file-heavy tasks. A 1.2× to 2× gVisor slowdown on the medium-repo class would not be surprising.
- **Warm claims will be one to two orders of magnitude faster than cold starts** on both backends.
- **Reuse will raise throughput substantially** by taking creation off the critical path. The cost is weaker isolation between tasks of the same run.
- **CPU overcommit of 2× will be nearly free at 1× model latency**, because sandboxes mostly wait on the model. At 0× model latency it will not be.

### 3.5 The setup and its cost

**Laptop (free, most development).** kind or k3d on Docker Desktop. Give the Docker VM 6 to 8 CPUs and 12 to 16 GB of memory. Expect roughly 50 to 100 small sandbox containers at once. That is enough to test every code path and fault, but not enough for a throughput claim.

**PACE (free, the scale benchmark).** One `embers` job per session, with 4 to 8 CPU nodes, whatever the queue grants. The probe node had 187 GB of memory. Record the exact core counts and CPU model in every result file, since `embers` hands out mixed hardware. Plan on three or four sessions of up to 8 hours each, plus interactive jobs for development. No money, but queue wait time is the real cost. Submit early, and pack several arms into one session.

**AWS (about $10, the Kubernetes measurements).**

| Role | Instance | Pricing | ~$/hour |
|---|---|---|---|
| Control plane: k3s server, Postgres, scheduler, API, Prometheus | 1 × c7a.xlarge (4 vCPU, 8 GB) | On-demand | ~0.21 |
| Sandbox nodes | 3 × c7a.4xlarge (16 vCPU, 32 GB) | Spot | ~1.00 |
| Storage and public IPv4 | EBS gp3, IPs | | ~0.10 |
| **Total** | 52 vCPU | | **~1.30** |

Prices: c7a.4xlarge spot in us-east-1 was about $0.29 to $0.35 an hour in late 2026 listings (on-demand $0.82); the c7a.xlarge on-demand figure is a quarter of the 4xlarge price. **Recheck both on launch day.**

Why this setup:

- **k3s on plain EC2 instead of EKS.** You control API server flags and client rate limits, which the bottleneck analysis needs. EKS adds a control-plane fee and managed limits that would confound the measurement. Provision it with one shell script.
- **Control plane on demand, workers on spot.** A spot interruption on a worker is a fault you want to measure. On the control plane it just ruins the run.
- **x86_64 everywhere except your Mac.** PACE and c7a are x86_64, so build images and root filesystems for both arm64 and amd64 from Milestone 1 (`docker buildx`).

**Budget.**

| Item | Hours | Cost |
|---|---|---|
| PACE sessions and development | Many | $0 |
| AWS bring-up and smoke test at 1 worker | ~2 | ~$1 |
| AWS benchmark session (arms 7 to 10) | ~5 | ~$7 |
| AWS storage, transfer, slack | | ~$2 |
| **AWS expected total** | | **~$10** |
| **AWS hard ceiling** (budget alarm plus auto-terminate) | | **$20** |
| Real-model validation (500 trajectories, hosted API) | | ~$3–8, or $0 with your serving layer on `embers` |

**AWS safety:** every instance gets a tag and a `shutdown -h +240` at boot, and an AWS Budgets alarm is set at $15. Spot instances left running overnight are the usual way a $10 project becomes a $100 one.

**PACE etiquette:** `embers` only, never `inferno`, because `inferno` draws on a 19-member group's shared allocation. Size jobs to what each arm needs, and end them with `scancel` when a session finishes early instead of holding nodes idle until the wall limit.

---

## 4. How the project gets built

**Claude Code builds everything.** That means all the Go code, the Python client package, tests, CI, scripts, Slurm jobs, benchmark runs, plots, and documentation. You write no code. You learn the system afterwards, from the code, the commit history, the docs, and a study guide written at each checkpoint, which is kept out of the public repository.

This changes what limits the timeline. Writing code is no longer the slow part. What stays slow is everything that depends on real hardware or on other people:

- **PACE queue waits** for multi-node `embers` jobs and GPU jobs.
- **Firecracker debugging on PACE.** It cannot run on your Mac, so every fix needs a real compute node.
- **Benchmark sessions** that run for hours by design.
- **Replies and access** that only you can provide (listed below).

**How Claude works through it.**

- Independent pieces run in parallel subagents. For example, in M2 the API server, the Postgres schema and the metrics can be built at the same time, while the scheduler is built in the main session because everything else depends on it.
- Every milestone is tested against its "done when" check before the next one starts. Unit and integration tests run on every medium-sized change, and the chaos tests run before each checkpoint.
- Work that does not depend on a blocker keeps going. If PACE support has not replied yet, for example, the Docker backend, the control plane and the Kubernetes backend all move forward.
- PACE jobs use the free `embers` queue only, never `inferno`, and are cancelled as soon as a session finishes.
- Anything Claude cannot do is written into `docs/BLOCKERS.md` with exactly what is needed from you.

**What only you can do.** These are one-off actions, each needed at a known point:

| When | What you do | Why Claude can't |
|---|---|---|
| Before M3 | Send the PACE support email (Claude drafts it in `docs/pace_support_email.md`) | It's a message from you to PACE |
| Before M9 | Set up AWS credentials on this Mac and an AWS Budgets alarm at $15 | It's your account and its billing settings |
| End of M6 | Approve one small commit to the RL repo that adds a `remote` sandbox option | It changes another project you are still working on |
| Any time | Read `docs/BLOCKERS.md` when a session stops | Only for things that need you |

**What you do afterwards: learning the system.** At each checkpoint Claude adds a section to the private study guide. Each section gives:

- the order to read the code in, starting with the files that matter most,
- the key design decisions and the reasoning behind them, linked to `docs/DECISIONS.md`,
- questions to test yourself with, with answers below them, and
- the Go and Kubernetes concepts that the new code uses, with short readings.

---

## 5. Repository, commits, and records

### The repository

- **Name:** `agent_sandbox_infra`, created on your GitHub account with `gh repo create`. This folder becomes the repository.
- **Visibility:** public, like your other project repos, so the commit history is visible to anyone reviewing it. Personal notes are gitignored from the first commit.
- **Branch:** work goes straight to `main` in small steps, and every push must pass CI (lint, `go test -race`, and the small chaos test once it exists).
- **The RL repo (`rl-post-training-systems`) is only read from until the end of M6.** The Python client (`RecordingSandbox`, `RemoteSandbox`) lives in this repo under `clients/python/asi_sandbox/`, the way a service ships its own SDK. The RL repo's `Sandbox` interface is a Python `Protocol`, so these classes satisfy it without living there. Trace recording and the GRPO test run use a frozen checkout of one RL repo commit (`$ASI_PACE_STORAGE/asi_rl_frozen/` on PACE), so your ongoing work there is never touched.
- **One small commit to the RL repo at the end of M6**, after you approve it: a config option to choose the `local` or `remote` sandbox, the client as an optional dependency, and a README note linking to the results. No long-lived branch.
- **Secrets:** API keys, AWS credentials and PACE details never get committed. They live in a gitignored `.env`, and a `.env.example` lists the names without values.

### How often to commit

**Commit and push after each medium-sized unit of work.** A unit is one working piece plus its tests. For example:

- "add lease heartbeats and the reaper, with tests"
- "boot Firecracker VMs from the warm pool"
- "add arm 2 results from PACE session 1"

A one-line fix or a typo doesn't get its own commit; it joins the next unit. A whole milestone never goes into one commit.

That works out to roughly 4 to 9 commits per milestone and about **45 to 70 commits** over the project.

| Milestone | Expected commits |
|---|---|
| M0 | 5–7 |
| M1 | 3–5 |
| M2 | 6–9 |
| M3 | 6–9 |
| M4 | 4–6 |
| M5 | 4–6 |
| M6 | 4–6 |
| M7 | 3–5 |
| M8 | 6–9 |
| M9 | 3–5 |

**Commit rules.**

- Tests pass locally before every commit, and CI passes after every push. A red CI run is fixed before new work starts.
- Messages use a short prefix and say what changed and why, for example `scheduler: fence late commits with the attempt number`.
- Each milestone ends with a commit that updates `docs/PROGRESS.md`.
- **Each checkpoint gets a git tag** (`checkpoint-a`, `checkpoint-b`, `v1.0` at the end). The tag marks the exact code that the checkpoint's tests and benchmarks ran against, so you can always show "this is what was tested".

### Benchmark records: nothing gets lost

**Every benchmark run is written to files and committed, including failed and aborted runs.** A failed run often explains a design change, so it is worth keeping.

Each run gets its own folder:

```
benchmarks/runs/2027-01-08_pace_arm2_warm_a1b2c3d/
  config.json       # the exact workload, arm, and settings
  env.json          # git SHA, Slurm job ID, node names, CPU model, core counts, memory, Go version
  raw/              # per-attempt timings (JSONL, compressed), Prometheus snapshots, logs
  summary.json      # the computed metrics from section 3.2
  plots/            # generated by a script, never by hand
  NOTES.md          # what happened, anything odd, and whether the run counts
```

Three documents tie the runs together:

- **`benchmarks/FINDINGS.md`** is an append-only log with one dated entry per run: the question it answered, the headline numbers, what was learned, and a link to the run folder. Entries are never deleted; a wrong conclusion gets a later entry correcting it.
- **`README.md`'s claims table** links every number to the run folder it came from.
- **`docs/PROGRESS.md`** records what was done each session, and **`docs/DECISIONS.md`** records each non-obvious design choice and the evidence behind it.

**Large files.** If a run's raw data is over about 50 MB, the full copy stays in PACE project storage (`$ASI_PACE_STORAGE/asi_runs/`), and git gets the summary, a sample, and a checksum of the full file.

**Test results at checkpoints.** Each checkpoint also commits a `benchmarks/checkpoints/<name>.md` file. It lists every "done when" check, whether it passed, and the command and run folder that prove it.

---

## 6. Phased milestones

Claude Code builds every milestone (section 4). The estimates are in **working days**: days on which a Claude Code session is running. They include waiting for PACE jobs, which is usually the larger share. Every milestone ends with its "done when" check passing, a pushed commit with green CI, a `docs/PROGRESS.md` entry, and a `docs/DECISIONS.md` entry for anything non-obvious.

### How the phases are ordered

The work is split into three phases. **Each phase ends at a checkpoint where the project is finished, benchmarked, and presentable, even if it stops there.** A checkpoint means four things:

- the README's claims table is filled in from measured results,
- every benchmark run is saved under `benchmarks/runs/` and logged in `benchmarks/FINDINGS.md`,
- a `benchmarks/checkpoints/<name>.md` file records every "done when" check and the evidence for it, and
- the commit is tagged (`checkpoint-a`, `checkpoint-b`, `v1.0`), with nothing half-built on `main`.

| Phase | Milestones | Working days | Waiting on | GPU hours | Ends with |
|---|---|---|---|---|---|
| 1. Core system on PACE | M0–M4 | 7–12 | PACE reply, CPU and GPU queues | ~3–5 | **Checkpoint A** |
| 2. Real users: evals and RL | M5–M7 | 5–8 | GPU queue | ~8–13 | **Checkpoint B** |
| 3. Kubernetes | M8–M9 | 4–6 | Your AWS setup | 0 | **Final (`v1.0`)** |
| **Total** | | **16–26** | | **~11–18** | |

The GPU hours in phase 1 are for recording about 2,000 agent traces with Llama 3.2 in M0, plus a short networking check. All GPU work uses the free `embers` queue.

**Why evals and RL come before Kubernetes.** Phases 2 and 3 don't depend on each other, so either could go second. Evals and RL go second for three reasons:

- They complete the project's central story: one system serving both an eval user and an RL user.
- They need no new infrastructure, while Kubernetes needs a new backend and an AWS run.
- The fairness and priority tests need an eval run and an RL run competing with each other, so they belong in phase 2.

If Kubernetes matters more, swap phases 2 and 3. Nothing else in the plan changes. With Claude building everything, the order matters less than before, because both phases are likely to get done.

Two pieces of work sit earlier than a naive ordering would put them, so that Checkpoint A is complete:

- **Metrics and spans are added in M2**, as the control plane is built, instead of in a late observability milestone.
- **The Firecracker security pass is part of M3.** A sandbox backend isn't finished until its isolation is tested.

---

### Phase 1: The core system on PACE (7–12 working days)

#### M0. Repo bootstrap, PACE gate, and traces (1–2 days)

- **Create the GitHub repository** (`agent_sandbox_infra`, public), with `.gitignore` covering personal notes and `.env`, and push the plan as the first commit.
- **Draft the PACE support email** in `docs/pace_support_email.md` for you to send. It describes running Firecracker microVMs on `/dev/kvm` inside `embers` jobs for a research sandbox and asks whether that is acceptable use. The answer goes in `docs/DECISIONS.md`.
- **Finish probing PACE** with one free 2-node `embers` job and one GPU job. Check:
  - TCP between two nodes,
  - TCP from the GPU job to the CPU job,
  - node-local disk size, CPU model, and core counts, and
  - whether rootless Podman runs with `XDG_RUNTIME_DIR` set.

  Also download a Firecracker release and boot its quickstart VM. Then start tracking `embers` preemptions across your jobs.
- Set up the Go module layout (`cmd/`, `internal/`, `api/`), `golangci-lint`, and GitHub Actions CI running `go test -race ./...`.
- Add `RecordingSandbox` to the Python client package, and a recording script that runs the frozen RL repo checkout with it. Record about 2,000 multi-turn code episodes on an `embers` GPU and convert them to the trace format. Also check, by reading the RL repo's code, whether the trainer can be given a custom sandbox without any code change, and record the answer. The traces are saved like a benchmark run (section 5), with the model, settings and job ID.
- Write the replay agent and a local executor that runs commands as plain processes.

While waiting on PACE jobs, the Go module layout, CI, and the replay agent get built in parallel.

**Done when:**

- The PACE email is drafted and sent, or listed in `docs/BLOCKERS.md`. M3's PACE runs wait for the answer; everything else does not.
- A Firecracker VM has booted in an `embers` job, and the probe results are written into section 2.9.
- `asi-replay --executor=local traces/` replays 200 traces on your Mac with an observation-mismatch rate of 0 for steps that did not time out.
- CI is green.

#### M1. `sandboxd` and the conformance suite (1 day)

- Build `sandboxd`'s gRPC `Exec`, `WriteFiles`, `ReadFile`, and `Health`, over TCP and over vsock.
- Implement process-group kill, wall timeout, output caps, and a fresh working directory.
- Build a multi-arch container image and port the conformance tests.

**Done when:** the conformance suite passes against `sandboxd` in Docker (runc) on your Mac, with every protection either enforced or explicitly reported missing in `capabilities`.

#### M2. Control plane, the `Backend` interface, and metrics (2–3 days)

- Build `asi-api` (`SubmitRun`, `GetRun`, `StreamResults`), the Postgres schema, the scheduler with advisory-lock leader election, and the workers.
- Implement leases, heartbeats, the reaper, the fencing-token commit, and retries.
- Define the `Backend` interface and implement `DockerBackend` against it.
- Add Prometheus metrics and the per-attempt span timeline from the start, in every component.

**Done when:**

- A chaos test submits 1,000 replayed tasks while randomly `kill -9`-ing workers every 10 seconds and killing the scheduler leader once.
- The run ends with exactly 1,000 results, 0 duplicates, and every task in a terminal state.
- The test also runs in CI at a smaller size of 200 tasks.
- `/metrics` on each component exposes task counts by state, lease expiries, rejected late commits, and claim latency.

#### M2.5. Multi-node sessions on PACE with rootless Podman (about 1 day; added during the build)

M3 waits on PACE's answer about microVMs (blocker B1), but the control plane does not need to. This step runs the M2 control plane across several `embers` nodes with the Podman backend, so the Slurm session script, cross-node networking and the scale benchmark harness are proven before Firecracker arrives. Decision D4 in `docs/DECISIONS.md` explains the choice.

- Postgres runs from a conda environment on node 0, because rootless Podman on PACE maps a single UID, which the `postgres` image cannot use.
- The sandbox image is built on PACE with every file owned by root, for the same reason. Rootless Podman there cannot set cgroup limits, so containers rely on `sandboxd`'s rlimits and report the missing protections in `capabilities`.

**Done when:** a Slurm session with one control-plane node and at least two sandbox nodes completes a replay run of the real RL traces with exactly one result per task, and its run folder and FINDINGS entry are committed.

#### M3. The Firecracker backend on PACE, with its security pass (2–4 days)

- Build the template pipeline (container image to ext4 root filesystem; pinned guest kernel).
- Build `asi-nodeagent`: VM boot, readiness over vsock, warm pool, `Exec` proxy, memory budget, reconciliation, and teardown.
- Write the Slurm session script that brings up the control plane on node 0 and agents and workers on the other nodes.
- Run agent code as a non-root user inside the guest, and write up the jailer trade-off from section 2.6.

**Done when:**

- The conformance suite passes against `sandboxd` inside a Firecracker VM on PACE, including no network in the guest and failed writes outside `/work`.
- A 2-node session runs 2,000 replayed tasks.
- Killing random Firecracker processes and one node agent mid-run leaves every task terminal with 0 duplicates.
- Warm claim p50 is reported next to cold boot p50, both measured.

#### M4. Checkpoint A: the first real benchmark (1–2 days)

- Write the fault-injection script for the PACE faults in section 3.1, runnable with one command.
- Build one Grafana dashboard showing the section 3.2 metrics that exist so far.
- Run one full-size PACE session (4 to 8 nodes) covering arms 1, 2, 3, and 5 from section 3.3: cold, warm, warm with reuse, and CPU overcommit levels.
- Write README v1 in the style of your `llm_serving_layer` README: a claims table saying which claims were earned and which were not, with every number linked to an artifact.

**Done when:**

- The PACE results are committed, with git SHA, node hardware, and core counts.
- The README reports trajectories per hour, cold versus warm start, p50 and p99 latency, failure recovery rate, duplicate commits, and vCPU-hours per 1,000 trajectories.
- `benchmarks/checkpoints/checkpoint-a.md` lists every phase 1 "done when" check with its evidence, and the commit is tagged `checkpoint-a`.
- The private study guide has its phase 1 section.

**If the project stops here,** it has a Go control plane with effectively-once results, a Firecracker sandbox backend, and a fault-tested benchmark on preemptible capacity. That is a complete project on its own. What's missing is the two real users and Kubernetes.

---

### Phase 2: Real users, evals and RL (5–8 working days)

#### M5. Eval mode end to end (2–3 days)

- Build the benchmark spec loader, the `hidden_tests` verifier (fresh sandbox), the LLM agent (OpenAI-compatible, through the model gateway with a token bucket), and an `asi eval report` that prints pass@1, pass@k, error counts, and cost.

**Done when:** running the RL repo's held-out code eval split through `asi` on PACE, with the same model and sampling settings, gives a pass@1 within the bootstrap confidence interval of the RL repo's own `evaluate_checkpoint` number. This is the correctness check for the whole system: if the two disagree, something in `asi` changes the task. Use your serving layer or vLLM on an `embers` GPU, or a cheap hosted model, on about 200 tasks.

#### M6. RL mode (2–3 days)

- Build `RemoteSandbox` in the Python client package, `SandboxService` sessions and `RunOnce`, and group-gated `StreamResults` with backpressure.
- Run the GRPO test from the frozen RL repo checkout, with the client plugged in from outside. If the trainer needs a small hook to accept a custom sandbox, write it as a proposal in `docs/rl_repo_change.md` rather than committing it.

**Done when:**

- The RL repo's `tests/test_sandbox.py` passes against `RemoteSandbox` (skipping tests specific to `LocalSandbox`).
- The RL repo's `m5_sandbox` benchmark runs against `RemoteSandbox` on PACE, with its numbers recorded next to the `LocalSandbox` numbers.
- A short multi-turn GRPO run (about 20 steps, Llama 3.2, `embers` GPU) completes with every tool call going through `RemoteSandbox`. If GPU-to-CPU job networking fails, the fallback is a fake-engine rollout.

#### M7. Fairness, quotas, and priority; Checkpoint B (1–2 days)

**Done when:**

- With two tenants at weights 2:1 saturating the cluster, measured shares come within 5% of 2:1 over 10 minutes.
- No tenant ever exceeds its concurrency quota, as checked from metrics.
- An RL-priority run's p99 queue wait stays under 5 seconds while a batch eval saturates the cluster.
- README v2 adds the eval-match result, the RL integration, and the fairness numbers.
- `benchmarks/checkpoints/checkpoint-b.md` is written, the commit is tagged `checkpoint-b`, and the study guide has its phase 2 section.
- The small RL repo commit (a `remote` sandbox option) is made after your approval, or is waiting in `docs/BLOCKERS.md`.

**If the project stops here,** it serves both of its intended users on real hardware, validated against your RL repo. Only the Kubernetes backend is missing. Say so plainly in the README rather than leaving it implied.

---

### Phase 3: Kubernetes (4–6 working days)

#### M8. The Kubernetes backend on kind (3–4 days)

- Read the Agent Sandbox source first and update section 2.7.
- Build the `SandboxPool` CRD and controller with `controller-runtime`, and `KubernetesBackend`.
- Install gVisor in the kind node containers and set up the `gvisor` RuntimeClass.
- Add security hardening: a default-deny egress NetworkPolicy, no service-account token, non-root, read-only root filesystem, seccomp, and PID and ephemeral-storage limits.

**Done when:**

- envtest unit tests (an in-process API server for controller tests) cover create, replace-dead-pod, orphan cleanup, and resize.
- On kind, deleting 20% of sandbox pods mid-run leaves every task terminal with 0 duplicates.
- The conformance suite passes under gVisor on kind, including blocking outbound connections and token reads.
- The same replay run produces the same results on `DockerBackend` and `KubernetesBackend`.

**Unsure:** whether kind's default network plugin (kindnet) enforces NetworkPolicy in your kind version. Recent releases added support, but verify. If it does not, install Calico.

#### M9. AWS benchmark and the final write-up (1–2 days)

> **Done 2026-12-16.** Run on k3s rather than EKS, with changes listed in [`benchmarks/checkpoints/final.md`](benchmarks/checkpoints/final.md).

- Run arms 7 to 10 from section 3.3 in one AWS session, after you have set up AWS credentials and the budget alarm.
- Run PACE arm 4 (Firecracker versus runc through Podman) if rootless Podman worked in M0.
- Finish README v3 and `docs/DESIGN.md` covering sections 2.4, 2.5, and 2.6.

**Done when:**

- All arms are run, with results committed alongside the git SHA, hardware, and prices on the day.
- The bottleneck analysis is written, including which hypotheses in section 3.4 held.
- AWS spend is under $20, and every instance is confirmed terminated.
- The final checkpoint file is written, the commit is tagged `v1.0`, and the study guide has its phase 3 section.

**Stretch goals, only after M9:**

- Firecracker snapshot restore (arm 6).
- Hard preemption of eval tasks.
- The Agent Sandbox comparison, if it was skipped.
- A 10-instance SWE-bench Lite heavy-template workload.

---

## 7. Risks

| Risk | Likelihood | Mitigation |
|---|---|---|
| PACE says no to microVMs | Low–Medium | Rootless Podman on PACE, or a larger AWS run (~$40) |
| `/dev/kvm` access changes mid-project | Low | Same fallback; record the date you verified it |
| `embers` queue waits are long | Medium | Submit early; pack arms into one session; develop on Docker meanwhile |
| `embers` preemption interrupts a session | Medium | Measured as a fault; restart the session; option to move control plane to a ~$0.04/h VM |
| Compute nodes can't talk over TCP | Low | Tested in M0; fall back to single-node sessions with more cores |
| Firecracker dev loop is slow (no Mac support) | High | Do all non-VM work on Docker; use interactive `salloc` sessions |
| Sandbox creation rate caps throughput | High | It is the finding, not a failure; reuse and snapshots are the answer |
| Scope creep (UI, autoscaling, Kata) | High | Section 2.10 is the contract |
| AWS spot capacity unavailable | Low | Two instance types in the request (c7a, c6a) |
| AWS cost overrun | Low with guards | Budget alarm, tags, auto-shutdown at boot |
| Agent Sandbox makes the Kubernetes half look redundant | Medium | Measure against it; the Slurm backend is not covered by it |
| You can't yet explain code Claude wrote | High at first | Study guide per checkpoint; `DECISIONS.md` gives the why behind each choice |
| Claude's code passes tests but hides a subtle bug | Medium | Chaos tests, the eval-match check in M5, and same-results checks across backends |
| Replayed traces under-represent real agents | Medium | M5 and M6 run a real model; report both |

A few of these need more than a table cell:

- **If PACE says no.** The plan still works with containers on PACE. Rootless Podman uses user namespaces, which already work there, though it needs `/etc/subuid` entries that M0 checks. Isolation drops to tier 1, and the write-up has to say so. The other option is to move the scale benchmark back to AWS, which costs about $40 as in the first version of this plan. Either way, the control plane, Kubernetes backend, and RL integration don't change.
- **gVisor in kind on your Mac** is plausible but unverified. The setup copies `runsc` into each kind node container and registers a RuntimeClass. gVisor publishes arm64 builds, and its default "systrap" mode needs no KVM. If it fails after a day, use runc locally and gVisor only on AWS.
- **Linux and KVM requirements, in one place:**
  - Firecracker needs Linux plus `/dev/kvm`: PACE yes, your Mac no (except maybe nested in UTM on M3 or newer), ordinary EC2 no.
  - gVisor needs Linux, which Docker Desktop's VM and EC2 provide.
  - Kubernetes needs cgroup control: your laptop through Docker Desktop yes, EC2 yes, PACE jobs no.
- **The PACE model rule.** Recording traces and the RL integration use Llama 3.2, as the RL repo already does, because Qwen and DeepSeek are not allowed on PACE.

---

## 8. Open questions and things I am unsure about

- **Whether PACE considers Firecracker microVMs in `embers` jobs acceptable use.** This is the first gate in M0.
- **Cross-node and GPU-to-CPU job networking on PACE.** It is very likely to work but is untested.
- **How often `embers` jobs get preempted, and how long the queue waits are** for multi-node CPU jobs.
- **Whether rootless Podman works in PACE jobs**, which arm 4 and the fallback plan depend on. It needs `/etc/subuid` entries for your user.
- **Agent Sandbox's current claim path and performance.** Read in M8 (section 2.7) and measured in M9 (README C1).
- **NetworkPolicy enforcement in kindnet** for your kind version. Check in M8; the fallback is Calico.
- **gVisor in kind on Apple Silicon.** Plausible, unverified; budget one day.
- **Throughput expectations in section 3.4 are estimates.** They are hypotheses, not commitments.
- **Spot prices** were taken from third-party listings without timestamps. Recheck on launch day.
- **Vendor startup numbers in section 1** (E2B 150 ms, Daytona 90 ms, Modal gVisor 25 ms, Firecracker 125 ms) are the vendors' own claims. Only E2B and Daytona have an independent measurement listed, and both were slower. This project produces its own Firecracker number.

## Sources

- Kubernetes Agent Sandbox: [GitHub](https://github.com/kubernetes-sigs/agent-sandbox), [docs](https://agent-sandbox.sigs.k8s.io/docs/), [Kubernetes blog, March 2026](https://kubernetes.io/blog/2026/03/20/running-agents-on-kubernetes-with-agent-sandbox), [Google Open Source blog](https://opensource.googleblog.com/2025/11/unleashing-autonomous-ai-agents-why-kubernetes-needs-a-new-standard-for-agent-execution.html)
- E2B and Firecracker: [E2B infra README](https://raw.githubusercontent.com/e2b-dev/infra/main/README.md), [E2B architecture doc](https://raw.githubusercontent.com/e2b-dev/infra/main/docs/ARCHITECTURE.md), [LogRocket comparison of E2B, Modal, and Daytona](https://blog.logrocket.com/comparing-ai-agent-sandbox-platforms-e2b-modal-daytona-and-more/), [What is Firecracker (Vercel)](https://vercel.com/i/what-is-firecracker)
- Modal: [memory snapshots](https://modal.com/blog/mem-snapshots), [Modal and gVisor](https://modal.com/blog/modal-gvisor-maintainer), [sandbox memory snapshots docs](https://modal.com/docs/guide/sandbox-memory-snapshots)
- Daytona: [architecture](https://www.mintlify.com/daytonaio/daytona/concepts/architecture), [Northflank vs Daytona](https://northflank.com/blog/northflank-vs-daytona), [Daytona vs microsandbox benchmark](https://pixeljets.com/blog/ai-sandboxes-daytona-vs-microsandbox/)
- OpenHands: [runtime architecture](https://docs.openhands.dev/usage/architecture/runtime), [sandboxes overview](https://docs.openhands.dev/openhands/usage/sandboxes/overview.md), [action execution server (DeepWiki)](https://deepwiki.com/All-Hands-AI/OpenHands/4.2-action-execution-server)
- SWE-bench: [harness reference](https://www.swebench.com/SWE-bench/reference/harness/), [evaluation guide](https://swebench.com/SWE-bench/guides/evaluation/), [Epoch AI image registry](https://epoch.ai/latest/swebench-docker)
- gVisor: [containerd quick start](https://gvisor.dev/docs/user_guide/containerd/quick_start), [Arm install guide (systrap)](https://learn.arm.com/install-guides/gvisor/), [gVisor in kind on Docker Desktop](https://coproduct-opensource.github.io/nucleus/quickstart/agent-sandbox.html), [gVisor in Docker Desktop](https://dev.to/rimelek/using-gvisors-container-runtime-in-docker-desktop-374m)
- Nested virtualization on Apple Silicon: [UTM issue 6700](https://github.com/utmapp/UTM/issues/6700), [Apple developer forum](https://developer.apple.com/forums/thread/860473)
- Pricing: [c7a.4xlarge (Holori)](https://calculator.holori.com/aws/ec2/c7a.4xlarge/us-east-1), [c7a.4xlarge (aws-pricing.com)](https://aws-pricing.com/c7a.4xlarge.html)
- PACE capabilities: probe job 17101468 on `embers`, 2026-12-13 (section 2.9).
- Integration points read locally: `rl-post-training-systems/pts/sandbox/base.py`, `pts/sandbox/local.py`, `pts/rollout/agentic.py`, `pts/rollout/buffer.py`, `pts/core/trajectory.py`, `pts/envs/code_env.py`, `results/m5_sandbox/`; `llm_serving_layer/README.md` and its `/v1/chat/completions` endpoints.
