# Agent Sandbox Infra

[![CI](https://github.com/ashwinvijayakumar24/agent_sandbox_infra/actions/workflows/ci.yml/badge.svg)](https://github.com/ashwinvijayakumar24/agent_sandbox_infra/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Go 1.26](https://img.shields.io/badge/go-1.26-blue.svg)

AI agents write code and run it. That code can crash, loop forever, or try things it
should not, so each agent needs a *sandbox*: a small isolated machine that is created
for it, limits what it can do, and is wiped or thrown away afterwards. One sandbox is
easy. Thousands per hour, on machines that can disappear at any moment, is a systems
problem.

This project is the system that handles it, written in Go. It starts sandboxes, hands
them to tasks, retries work when machines die, and records exactly one result per task.
It serves two kinds of work: *evals*, which score an agent on a set of problems, and
*reinforcement learning* (RL), where a model improves by practising and needs thousands
of short sandboxed runs per training job.

**Short on time?** Read the [results](#results), then [the bugs](#bugs-worth-reading-about).
**Want the full story?** Read the [write-up](docs/WRITEUP.md).

## Results

I measured it on up to 12 nodes of Georgia Tech's PACE cluster, using a free queue
whose jobs can be stopped at any time, and on a small Kubernetes cluster on Amazon EC2.
Most rows are **one run**. "Replayed" means real recorded agent runs, executed again
with every command really run and the model's thinking time shortened to one fifth; see
[limits](#limits).

| What I built | What it did | Evidence |
|---|---|---|
| Exactly one result per task | 6,000 of 6,000 tasks got one result while workers, sandboxes, the scheduler, the API and one node's processes were being killed; all 227 interrupted tasks recovered (one run, replayed) | [A1](docs/RESULTS.md#a1-a2-fault-tolerance-on-preemptible-nodes) |
| Standby scheduler | Took over 0.78 s after the active one was killed (same run) | [A2](docs/RESULTS.md#a1-a2-fault-tolerance-on-preemptible-nodes) |
| Scale | 50,000 agent runs on 132 cores at about 415,000 per hour, with no duplicates (two runs after a fix, replayed) | [A10](docs/RESULTS.md#a10-50000-trajectories-at-scale) |
| Remote sandboxes for RL training | 20 training steps of a 3B model with all 13,603 sandbox calls served remotely and no errors; 405 s against 626 s with the trainer's own sandbox, cause not measured (one run each) | [B3](docs/RESULTS.md#b3-grpo-training-through-the-remote-sandbox) |
| Eval mode | Scored a model at 48.6% where my RL project's own evaluation gave 46.8%, a difference within noise (one run each) | [B1](docs/RESULTS.md#b1-eval-mode-matches-the-rl-repo) |
| Fair sharing and priority | Two tenants weighted 2:1 got 1.99:1; RL tasks waited about 1 s at the 99th percentile on a full cluster (two runs, replayed) | [B2](docs/RESULTS.md#b2-fairness-quotas-and-priority) |
| Sandbox reuse on Kubernetes | 33.8 tasks per second, twice the best rate of plain Kubernetes Jobs, at the price of weaker isolation between tasks (one run each, replayed) | [C2](docs/RESULTS.md#c1-c2-kubernetes-on-ec2) |
| Surviving a lost cloud machine | All 20 interrupted tasks finished with no duplicates after a spot (discounted, reclaimable) machine was terminated mid-run (one run, replayed) | [C3](docs/RESULTS.md#c3-losing-a-spot-node) |

### Reusing sandboxes doubles throughput on Kubernetes

Starting a fresh Kubernetes pod (a group of containers) for every task is the limit, and
keeping spare pods ready does not raise it. Cleaning a sandbox and reusing it for later
tasks of the same run does.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/figures/kubernetes_throughput_dark.svg">
  <img alt="Tasks finished per second on Kubernetes. This system with sandbox reuse 33.8, with fresh sandboxes 18.5, Agent Sandbox warm pool 17.7, plain Jobs with 192 at once 17.2, plain Jobs with 96 at once 15.0." src="docs/figures/kubernetes_throughput_light.svg">
</picture>

### Agents wait a lot, so cores can be shared

An agent spends most of its time waiting for its model, and its sandbox is idle
meanwhile. Two sandboxes per core gave 1.9 times the throughput with a 5% slower median
run. Four gave 2.7 times, with a 44% slower one.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/figures/cpu_overcommit_dark.svg">
  <img alt="Agent runs finished per hour on the same 16 cores. One sandbox per core 25,113, two 46,916, four 68,648." src="docs/figures/cpu_overcommit_light.svg">
</picture>

### The slow part of 50,000 tasks was submitting them

In the first large run nothing could start for 76 s, because every task stored its own
copy of a long description. Storing each distinct description once fixed it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/figures/submit_stall_dark.svg">
  <img alt="Wait before the first of 50,000 tasks could start. Before the fix 76 seconds; after it 12 seconds in both runs." src="docs/figures/submit_stall_light.svg">
</picture>

### What did not help much

- **Fresh sandboxes on Kubernetes beat plain Jobs by only 8%**, 18.5 against 17.2 tasks
  per second. Identical runs differed by up to 7%, so this is close to noise
  ([C1](docs/RESULTS.md#c1-c2-kubernetes-on-ec2)).
- **Keeping sandboxes ready in advance (a warm pool) barely mattered on PACE.** A
  container there starts in about 0.1 s, so the median task finished 6% sooner
  ([A4](docs/RESULTS.md#a4-warm-pool-versus-cold-start)).
- **Reuse gained only 3% on PACE**, for the same reason
  ([A5](docs/RESULTS.md#a5-in-run-sandbox-reuse)).
- **The remote sandbox loses to a local one at high load.** With 256 clients it ran 52
  programs per second against 57, and it needs reuse to win below that
  ([A7](docs/RESULTS.md#a6-a7-the-rl-projects-sandbox-served-remotely)).
- **Holding back spare sandboxes for urgent work** changed nothing at the load tested.
  Strict priority was enough ([B2](docs/RESULTS.md#b2-fairness-quotas-and-priority)).

## Bugs worth reading about

- **Dead machines' addresses.** On EC2, a third of agent runs on one node stalled for 11
  to 13 s. New pods were reusing the network addresses of deleted ones, and Linux was still
  sending packets to the old owner. It took a packet capture to see it
  ([C4](docs/RESULTS.md#c4-what-one-pod-per-task-does-to-a-cluster)).
- **An unfair baseline.** Plain Kubernetes Jobs first looked 5.7 times slower than this
  system. The flat rate looked suspicious, and much of the gap came from Kubernetes' default
  request limits. I raised them for everyone and reran: the gap fell to 8%
  ([D9](docs/DECISIONS.md#d9-report-kubernetes-at-stock-limits-and-at-raised-limits-2026-12-16)).
- **A healthy node declared dead.** One machine created sandboxes 24 times slower than the
  rest, and its "I am alive" message waited behind that slow work
  ([A10](docs/RESULTS.md#a10-50000-trajectories-at-scale)).
- **A cancel that froze everyone.** Cancelling a large run held its rows in one long
  database transaction, so no worker could save a result for about 100 s
  ([B2](docs/RESULTS.md#b2-fairness-quotas-and-priority)).
- **Sandboxes that could reach the internet.** My RL project's tests opened a connection to
  `example.com` from inside one. Containers now start with no network
  ([findings](benchmarks/FINDINGS.md)).
- **A feature that silently never ran.** Reuse was measured on an image built minutes before
  the reset call existed. Every reset failed, every task quietly got a fresh sandbox, and the
  results still looked right ([A5](docs/RESULTS.md#a5-in-run-sandbox-reuse)).

## Architecture

```mermaid
flowchart TD
    C[Eval runs, benchmarks,<br/>RL trainer via a Python client] --> A[API]
    A --> P[(Postgres<br/>tasks, leases, results, sandboxes)]
    S[Scheduler and standby<br/>fair sharing, priority, retries] <--> P
    subgraph node[On every sandbox node]
      W[Worker<br/>runs agents, saves results]
      M[Pool manager<br/>keeps sandboxes ready]
      D[Sandbox<br/>container, gVisor pod or microVM<br/>with the sandboxd daemon inside]
    end
    P <--> W
    P <--> M
    M -- creates and destroys --> D
    W -- runs commands --> D
    A -- direct sandbox calls --> D
```

Postgres is the single source of truth, so every other process can be killed at any time.
A worker holds a task through a *lease*, a claim that expires unless it is renewed. Each
retry gets a new attempt number, and a result is accepted only from the current attempt. A
worker that was presumed dead and wakes up cannot overwrite the retry's result.

**What is built here and what is not.** The API, scheduler, workers, pool manager,
in-sandbox daemon, Kubernetes controller, eval grader, Python client and benchmark harness
are in this repo. The isolation itself comes from existing software:
[Podman](https://podman.io/) containers, [gVisor](https://gvisor.dev/) (a safer layer
between a container and the Linux kernel) and
[Firecracker](https://firecracker-microvm.github.io/) (very small virtual machines).
[Postgres](https://www.postgresql.org/) stores the state and
[Kubernetes](https://kubernetes.io/) runs the pods. The RL trainer is my
[`rl-post-training-systems`](https://github.com/ashwinvijayakumar24/rl-post-training-systems),
which runs here unchanged.

| Path | Contents |
|---|---|
| [`internal/store`](internal/store), [`scheduler`](internal/scheduler), [`worker`](internal/worker) | Leases, retries, one result per task, fair sharing, running agents |
| [`internal/poolmgr`](internal/poolmgr), [`backend`](internal/backend), [`k8s`](internal/k8s) | Keeping sandboxes ready; process, container, Kubernetes and microVM backends |
| [`internal/sandboxd`](internal/sandboxd), [`conformance`](internal/conformance) | The daemon inside each sandbox, and the tests of its protections |
| [`internal/eval`](internal/eval), [`agent`](internal/agent), [`clients/python`](clients/python) | Eval mode, agent loops, the sandbox client for RL training |
| [`benchmarks`](benchmarks) | Raw data and notes for every run |
| [`scripts`](scripts), [`deploy`](deploy) | Cluster scripts, analysis, figures, Kubernetes manifests, dashboard |

## Try it

You need Go 1.26. The first commands need nothing else: they build everything and replay
200 made-up agent runs, checking that each command gives the recorded output.

```bash
git clone https://github.com/ashwinvijayakumar24/agent_sandbox_infra.git
cd agent_sandbox_infra
make smoke
```

With Docker you can watch it recover from faults. This runs 200 tasks while killing
workers, sandboxes, a pool manager and the scheduler, and takes under a minute:

```bash
docker run -d --rm --name asi-demo -p 127.0.0.1:15433:5432 \
  -e POSTGRES_USER=asi -e POSTGRES_PASSWORD=asi postgres:16-alpine
sleep 5
./bin/asi-chaos --dsn "postgres://asi:asi@127.0.0.1:15433/asi?sslmode=disable" \
  --traces /tmp/asi_synth.jsonl --tasks 200 --kill-worker-every 5s \
  --kill-sandbox-every 4s --kill-leader-at 8s --kill-poolmgr-at 12s --runs ""
docker stop asi-demo
```

Look for `"integrity_pass": true`: 200 tasks, 200 results, no duplicates. Here sandboxes
are plain processes on your machine, which run only the generated test programs.
[`scripts/kind`](scripts/kind) sets up the Kubernetes version on a laptop.

## Testing

```bash
go test -race ./...    # database and Kubernetes tests skip unless configured
golangci-lint run
```

CI runs these on every push with a real Postgres and a real Kubernetes API server, plus
the replay, the fault test above and the Python client tests. Every sandbox type is also
meant to pass one conformance suite, which tries a fork bomb, a memory hog, an escape from
the working directory and an outside connection. A protection that a sandbox cannot enforce
is reported as missing rather than assumed ([where it has run](docs/DESIGN.md#54-the-conformance-suite)).

## Limits

- **Most benchmarks replay recorded agent runs.** The sandbox work is real. The model's
  thinking time is a pause, cut to 0.2 times its recorded length. No run used the full
  wait. Only the eval and RL training results used a live model.
- **Most claims rest on one run.** Repeats on EC2 differed by up to 7%, so differences of a
  few percent are not findings. [Detailed results](docs/RESULTS.md) give the count for each.
- **Free, preemptible nodes.** PACE runs had 16 to 132 sandbox cores, on nodes shared with
  other people's jobs.
- **The Kubernetes cluster was small:** three 16-vCPU spot machines and a control node, on
  one day, costing an estimated $4.46. It ran k3s, a compact Kubernetes, and not Amazon's
  managed service.
- **Containers on PACE are weaker sandboxes.** The cluster does not allow limits on
  process count, and code can write outside its folder inside its own container.
- **One Postgres is a single point of failure**, and there is no real authentication. This
  is not ready for hostile users.
- **Some observations survive only as notes**, such as the packet capture.
  [The audit](benchmarks/FINDINGS.md#2026-12-16-corrections-after-checking-every-published-number-against-its-raw-data)
  lists them and every claim it corrected.

## Documentation

| Document | What it covers |
|---|---|
| [Write-up](docs/WRITEUP.md) | The full story in plain language: questions, results, causes |
| [Detailed results](docs/RESULTS.md) | Every result, table and caveat, including the microVM backend |
| [Run index](benchmarks/README.md), [findings](benchmarks/FINDINGS.md) | What is in every run folder, and what each run taught |
| [Bottlenecks](docs/BOTTLENECKS.md) | Five predictions made in advance, and which ones held |
| [Design](docs/DESIGN.md), [eval mode](docs/eval_mode.md) | How it works, with the file behind each mechanism |
| [Decisions](docs/DECISIONS.md) | Why things are the way they are, with the alternatives |
| [Build log](docs/BUILD_LOG.md), [original plan](docs/PLAN.md) | How it was built, and what was planned |
| [Data sources](docs/DATA_SOURCES.md) | Datasets quoted in the results, and their licenses |

## License

The code is [MIT](LICENSE). Some results and test data quote public datasets, which keep
their own licenses; the KodCode problems are for non-commercial use only. See
[data sources](docs/DATA_SOURCES.md).
