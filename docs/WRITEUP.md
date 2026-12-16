# Running thousands of untrusted agent programs: what was built and what it showed

An AI agent that writes code needs somewhere safe to run it. That place is a *sandbox*:
a small isolated machine, created for the agent and limited in what it can touch. This
project is the system around the sandboxes. It creates them, gives them work, notices
when something dies, retries, and makes sure each task ends with exactly one result.

It asked five questions:

1. **Can it lose machines without losing or repeating work?**
2. **What limits throughput when thousands of agents run at once?**
3. **Can other programs use it?** In particular an evaluation and a reinforcement
   learning (RL) trainer that I had already built.
4. **What does it add over plain Kubernetes?**
5. **What does stronger isolation cost?**

Each section below gives the result first, then the evidence, then its limits. The
[detailed results](RESULTS.md) have every table, and the codes in brackets (A1, C2) are
sections there. The [build log](BUILD_LOG.md) tells the same story by date.

---

## Read this first: what the numbers are and are not

- **Where.** Georgia Tech's PACE cluster, on the free `embers` queue, where any job can
  be stopped at any time; and for Kubernetes, four small Amazon EC2 machines for part of
  one night, at an estimated $4.46.
- **The workload is mostly replayed.** I recorded 2,000 real coding episodes from my RL
  project: a 3B Llama model writes a program, runs tests, and tries again. The benchmarks
  run those same commands again in real sandboxes and compare the output with the
  recording. The model itself is not called. Its thinking time becomes a pause, cut to
  one fifth (0.2×) of the recorded length. No benchmark used the full pause, so real
  agents would load the sandboxes less than these runs did.
- **Where a live model was used.** The evaluation match and the RL training run.
- **Repeats.** Most results are one run. The one setup repeated exactly on PACE differed
  by 0.35% between two runs. Repeats on EC2 differed by up to 7%. A difference of a few
  percent is therefore not a finding.
- **Corrections.** After the last run I checked every published number against its raw
  data. Nearly all matched. The wrong or overstated claims, and those that rest only on
  notes, are listed in [the findings log](../benchmarks/FINDINGS.md#2026-12-16-corrections-after-checking-every-published-number-against-its-raw-data).

---

## How it works, in one page

All state lives in one Postgres database: runs, tasks, attempts, results and sandboxes.
Every other process can be killed at any moment, because what it was doing can be read
back from the database.

1. A client submits a run, and each task becomes a row.
2. The **scheduler** gives each waiting task a worker and a ready sandbox. A standby copy
   takes over if it dies.
3. The **worker** runs the agent and sends its commands to the sandbox. While it works it
   renews a *lease*, a claim on the task that expires if nobody renews it.
4. The **pool manager** on each machine keeps sandboxes ready and destroys used ones.
5. The worker saves the result. The database accepts it only if this is still the task's
   current attempt.

Step 5 is the important one. A worker can stall, be presumed dead, and come back after
its task was given to someone else. Each attempt has a number, and a result from an old
number is refused. This is called *fencing*. So work may run twice, but a result is
recorded once.

For RL training the order is different. The trainer keeps the agent loop, because it
needs details from the model that would be slow to send around, and asks this system only
for sandboxes. [The design](DESIGN.md) covers both paths.

---

## 1. Losing machines without losing work

**Result: 6,000 tasks, 6,000 results, no duplicates, while the system was being killed
around them** (A1, one run).

The run used three sandbox machines and one control machine. A script killed a random
sandbox every 20 s and a random worker every 60 s. It also killed the active scheduler,
the API while a client was reading results from it, and finally every process on one of
the machines. In all, 227 tasks were interrupted, and all of them recovered. The standby
scheduler took over in 0.78 s (A2). The client reconnected five times and received every
result once.

On Kubernetes the same question was tested by terminating one of three cloud machines
mid-run (C3). All 20 interrupted tasks finished. The first attempt also exposed a hang:
Kubernetes waits five minutes before it gives up on an unreachable machine, so a few
tasks sat in dead sandboxes for that long. Sandboxes now give up after 5 s.

**Limits.** No worker in the main fault run came back late, so that run never tested the
refusal of old results. Two other runs did. Plain Kubernetes Jobs also lost no task in
the machine-loss test, so recovery by itself is not what this system adds.

---

## 2. What limits throughput

**Result on PACE: the CPU, and then my own coordination code. Not sandbox creation, which
is what I had predicted.**

A container with no network starts there in about 0.1 s. Since creation was cheap, the
two features meant to avoid it barely helped. Keeping sandboxes ready made the median
task 6% faster (A4), and reusing them added 3% (A5).

What did help was sharing cores. An agent mostly waits for its model, so its sandbox is
mostly idle. Two sandboxes per core gave 1.9 times the throughput, and four gave 2.7
times, though the median run was then 44% slower (A3). With the model pause removed
entirely, sharing gained nothing, which confirms the reason.

### 50,000 at once

The largest runs sent 50,000 tasks to 264 sandboxes on 132 cores (A10). Each of the three
found something.

- **Run 1** spent its first 76 s doing nothing. Every task stored its own 42 KB copy of
  the episode, 2 GB in one database transaction. Storing each distinct episode once cut
  the wait to 12 s.
- **Run 2** landed on a machine that created sandboxes 24 times slower than the others.
  Its pool manager sent its "I am alive" message from the same loop, so the message came
  late and a healthy machine was declared dead. Three tasks were retried, one late result
  was refused, and nothing was lost.
- **Run 3** had both fixes and landed on the same slow machine. Nothing went wrong. It
  finished about 415,000 agent runs per hour, as run 2 had, with sandboxes 97% busy in
  steady state.

One scheduler and one database were not the limit at about 120 tasks per second.

---

## 3. Can other programs use it?

**Result: yes, without changing them.** The test was my own
[RL project](https://github.com/ashwinvijayakumar24/rl-post-training-systems), which
trains language models to solve coding problems and has its own simple local sandbox.

**As a drop-in sandbox (A6, A7).** A Python client offers the same interface. The RL
project's sandbox tests pass against it, except for one that compares process numbers
across machines, which cannot work. On speed, the remote sandbox with reuse ran 49 to 74
programs per second against 35 to 56 for the local one, up to 128 clients. At 256 clients
it lost, 52 against 57. Without reuse it lost from 64 clients up. This is one run.

**In real training (B3).** The trainer ran 20 steps of *GRPO*, an RL method that samples
several answers to a problem and rewards the better ones, on a 3B model. All 13,603
sandbox calls went through this system without an error. Training took 405 s against 626 s
with the local sandbox. I did not measure why. The local sandbox shares 16 cores with the
trainer, so competition for the CPU is likely. Rewards rose by similar amounts, but one
run of each cannot prove that learning is the same.

**As an evaluation (B1).** I ported the RL project's grader to Go and scored the same
model on 200 problems with both. The pass rates were 48.6% and 46.8%. The gap is within
the noise of sampling, so there is no sign that this system changes the task.

**Sharing it fairly (B2).** Two heavy tenants weighted 2:1 received 1.99:1 over ten
minutes. A tenant limited to 4 tasks never ran a fifth. RL tasks, which have priority,
waited about a second at the 99th percentile while other work filled every slot.

---

## 4. What it adds over plain Kubernetes

**Result: with a fresh sandbox per task, almost nothing: 8%, which is close to noise. With
reuse, about twice the throughput** (C1, C2).

The baseline is what most people would build first: one Kubernetes Job, with a new pod,
per task. At default settings it finished 3.3 tasks per second against 18.8 for this
system. That looked like a great result, and it was misleading. The Jobs rate was exactly
flat whatever I changed, which suggests a limit and not a cost. Kubernetes' Job controller
sends at most 20 requests per second by default. I raised that and two related limits for
every setup and ran again:

| Setup (three machines, gVisor) | Tasks per second | Runs |
|---|---|---|
| Plain Jobs, 96 at once | 15.0 | 2 |
| Plain Jobs, 192 at once | 17.2 | 1 |
| This system using the upstream Agent Sandbox project | 17.7 | 2 |
| This system, fresh sandboxes | 18.5 | 2 |
| This system, each sandbox reused up to 20 times | 33.8 | 1 |

A machine can only start and remove about 6 of these pods per second. Keeping spare pods
ready hides that from one task, but under steady load the spares run out and must be
replaced at the same rate. Reuse avoids the pod start altogether. It has a price: tasks
of the same run share a sandbox that was cleaned, not replaced, so it is off by default.

### The best bug

Before those runs, throughput per machine was stuck at 3.8 tasks per second. A third of
agent runs stalled for 11 to 13 s, and only after about 250 pods had come and gone. The
CPU was partly idle and nothing logged an error.

The cause was in the network layer. Each machine had about 250 addresses for pods, so
after 250 pods they came round again. Linux remembers which device owns an address, and it
still remembered the dead pod. The first packets to each new pod went nowhere. Ordinary
services never hit this, because they do not create hundreds of pods per machine in a few
minutes. More addresses and faster forgetting raised the rate to 6.5 per machine (C4).

---

## 5. What stronger isolation costs

A plain container shares the host's kernel, so a kernel bug can let code escape. Two
stronger options were measured.

**gVisor**, which puts its own small kernel between the container and the host, cost 25% of
throughput on Kubernetes with limits raised, and 16% at default settings (C1).

**Firecracker**, which gives each sandbox a very small virtual machine, cost 2.6% on PACE
with the shortened model wait and 15% with none (A8). Most of that is start-up time: about
0.75 s for a VM against 0.1 to 0.3 s for a container. Restoring a saved VM instead of
starting one took 27 to 52 ms, and turned the 15% loss into a 20% gain over containers when
nothing waits on a model (A9). With the shortened wait it was 4% slower than containers.

> **I ran Firecracker on PACE without asking whether that is acceptable use.** My plan was
> to ask first, and I did not. PACE has not approved or refused it. [The decision
> record](DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14) says what
> was and was not known. Anyone repeating this should ask first.

**Limits.** gVisor and Firecracker never ran on the same hardware, so these numbers do not
compare them with each other.

---

## What the bugs taught

Most of the useful results started as a number that looked wrong.

| Bug | How it showed up | Lesson |
|---|---|---|
| Dead pods' addresses were reused | Throughput stuck, CPU idle | A new pod per task reaches limits that normal services never meet |
| Default request limit in Kubernetes | A baseline that stayed exactly flat | Check that the baseline is not held back before claiming a win |
| Each task stored its whole episode | 76 s of silence at the start | Measure the submit too, not only the steady state |
| Alive message sent from a busy loop | A healthy machine declared dead | Health signals need their own path |
| Cancelling in one long transaction | Nobody could save results for 100 s | Break large updates into pieces that let others through |
| Reuse ran on an image without the reset call | Results correct, no speedup | A safe fallback can hide that a feature never ran, so count its uses |
| Sandboxes had internet access | Another project's test suite | Run tests written by someone with different assumptions |
| Replacing a program file on shared storage | Four running sessions crashed at once | Run from a local copy, and publish new versions under new names |
| Killed VMs still counted against memory | A machine slowly stopped creating VMs | Track what exists, not only what you destroyed yourself |

---

## Predictions, checked

Before measuring anything I wrote down five predictions. Two were wrong or half wrong. The
[bottleneck analysis](BOTTLENECKS.md) has the detail.

| Prediction | What happened |
|---|---|
| Creating sandboxes is the first limit | Wrong on PACE, right on Kubernetes |
| MicroVMs are created faster than Kubernetes pods | Yes, by a wide margin, though on different hardware |
| Taking a ready sandbox is 10 to 100 times faster than starting one | Yes, but it matters only when starting one is slow |
| Reuse raises throughput substantially | 3% on PACE, about double on Kubernetes |
| Two sandboxes per core is nearly free while agents wait | Yes: 1.9 times the throughput, 5% slower median |

---

## What is left

- **Repeat the closest comparisons**, above all fresh sandboxes against plain Jobs.
- **Run with the full model wait**, and with a live model at scale.
- **Measure gVisor and Firecracker on the same machines.**
- **Try it on a managed Kubernetes service.** These runs used k3s on plain EC2 machines.
- **Remove wasted work on Kubernetes.** Pool managers compete for the same pods, with about
  16 refused claims per task.
- **Remove the single points of failure**: one Postgres, and no real authentication.
