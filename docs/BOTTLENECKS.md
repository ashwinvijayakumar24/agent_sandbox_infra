# Bottleneck analysis: which predictions held

PLAN.md section 3.4 wrote down five predictions before any measurement, so the
results could confirm or refute them. This file checks each one against what
was measured. **It covers PACE and the laptop only.** The Kubernetes half at
scale needs the AWS run (blocker B3), and Firecracker needs PACE's
acceptable-use answer (blocker B1); those parts are marked pending, not
guessed.

## Summary

| Prediction | Verdict so far |
|---|---|
| 1. Sandbox creation is the first bottleneck, not CPU | **Refuted on PACE at realistic latency**; creation costs 31% at zero latency; Kubernetes part pending |
| 2. Firecracker beats Kubernetes on creation; gVisor slower on file-heavy work | **Not tested** (Firecracker blocked); one laptop data point on gVisor |
| 3. Warm claims are 10-100× faster than cold starts | **Held** for the claim itself; small end-to-end effect |
| 4. Reuse raises throughput substantially | **Mixed**: +3% at latency 0.2, +31% at zero latency, +38-81% on the remote-sandbox path |
| 5. 2× CPU overcommit is nearly free with real model latency, not at zero | **Held** in both halves |

The short version: on PACE with rootless Podman, starting a sandbox is so cheap
(about 0.1 s) that the plan's main worry, sandbox creation, never became the
limit. CPU was the first limit the benchmarks reached. The expensive problems
that did show up were in coordination, not in sandboxes: a database lock held
during cancellation, a claim path that polled, and a pool that overshot its
target. They are listed at the end.

## 1. "Sandbox creation will be the first bottleneck, not CPU"

**Refuted on PACE.** A no-network rootless Podman container starts in
0.10-0.13 s at the median (README A4). Two measurements show creation was not
what limited throughput:

- **Removing creation barely helped.** In-run reuse cut container creation
  about 10-fold (3,000 to about 190 per 3,000 tasks) and raised throughput by
  only 3% (46,916 to 48,374 trajectories per hour at 2× overcommit; README A5,
  run [`…0042_ckA_arm3_reuse_oc2x_44e7ec6`](../benchmarks/runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/)).
- **Adding CPU load did hurt.** At 4 sandboxes per core the median run time
  rose 44% (2.25 s to 3.24 s; README A3). CPU is where the system started to
  push back.

The no-network choice matters here. Giving each container a published port
made creation 0.69 s instead of about 0.1 s (README A4), which would have
moved creation much closer to being the limit.

**Where creation was the limit.** On the laptop, Docker Desktop created only
about 4 containers per second, so burst arrivals waited on creation
([FINDINGS](../benchmarks/FINDINGS.md), pool sizing entry). That is a
property of Docker Desktop's VM, not of the design, but it shows the
prediction is right for slow backends.

**At zero model latency creation does cost something.** With the model wait
removed, every core is busy running tasks, and creating containers competes
with them for CPU. Reuse then raised throughput 31% (74,994 to 98,484
trajectories per hour) and cut the run time p50 from 0.66 s to 0.47 s
([`…1029_ckA_arm5_oc1x_lat0_reuse_d818815`](../benchmarks/runs/2026-12-14T1029_ckA_arm5_oc1x_lat0_reuse_d818815/)).
So creation is not free; it is hidden by the model wait at realistic
latencies. The limit is still CPU, and creation is one of the things using it.

**Pending (AWS).** The specific Kubernetes trap the plan named, client-go's
default limit of 5 requests per second with bursts of 10, has not been
measured. The M8 runs on kind used 300 tasks, too few to reach it.

## 2. "Firecracker will beat Kubernetes on creation per node; gVisor will cost more on file-heavy tasks"

**Not tested.** Firecracker has not run on PACE (blocker B1), and the
Kubernetes backend has not run at scale (blocker B3).

One related laptop measurement exists. On kind, short Python programs ran
slower under gVisor than under Docker with runc: run time p50 0.20 s against
0.075 s, for identical outputs
([`…2238_m8_replay_k8s_gvisor_ab164d5`](../benchmarks/runs/2026-12-13T2238_m8_replay_k8s_gvisor_ab164d5/)).
gVisor handles every system call in its own user-space kernel, so it adds a
fixed start-up cost to each short program. These were not the file-heavy tasks
the prediction is about, and the two setups were not sized alike, so this is
a hint, not a test.

## 3. "Warm claims will be one to two orders of magnitude faster than cold starts"

**Held for the claim itself, with a small end-to-end effect.**

- **The claim step.** Claiming a warm sandbox session took 0.57 ms and
  2.34 ms on average in the two GRPO runs (API metric
  `asi_session_claim_seconds`), against 0.10-0.13 s to start a container. That
  is roughly 50-200 times faster, two orders of magnitude.
- **Queue wait.** At 8 tasks per second, the warm pool cut queue wait p99 from
  0.55 s to 0.05 s, an 11-fold drop (README A4).
- **End to end.** Task latency p50 moved only from 2.47 s to 2.32 s (6%),
  because a cold start is a small part of a multi-second episode.

So the prediction is right about the mechanism but the payoff depends on how
expensive creation is. On a backend where creation takes seconds (gVisor pods,
microVMs without snapshots), the same ratio would matter much more.

## 4. "Reuse will raise throughput substantially"

**Mixed: it depends on whether creation sits on the critical path.**

- **Scheduler path, latency scale 0.2: +3%.** The pool manager creates
  sandboxes in the background, ahead of demand, so a task rarely waits for
  one. Reuse removes work that was already hidden (README A5).
- **Scheduler path, zero latency: +31%.** With no model wait to hide it,
  creation's CPU cost shows (section 1).
- **Remote-sandbox path: +38% to +81%.** When the RL repo's sandbox calls go
  through `RemoteSandbox` without reuse, every call destroys its sandbox and
  the node creates another on the same cores. With reuse of 20, throughput
  was 48.9 against 35.4 executions per second at 16 clients (+38%), 73.5
  against 40.7 at 64 (+81%) and 68.4 against 39.2 at 128 (+74%) (README A7,
  run [`…0055_m6_remote_sandbox_aedc032`](../benchmarks/runs/2026-12-14T0055_m6_remote_sandbox_aedc032/)).

The plan's isolation cost is real but bounded. Reuse happens only between
tasks of the same run and tenant, and the reset is checked: every reuse run
reports its reset count, and a run on an image without `Reset` is refused
after one such run silently fell back to fresh sandboxes (README A5).

## 5. "2× CPU overcommit will be nearly free at 1× model latency"

**Held, under a harder condition than predicted.** The overcommit runs used
one fifth of the recorded model latency (`latency_scale` 0.2), so sandboxes
were idle less often than in real use. Even so:

- **2×:** throughput 1.87 times higher (25,113 to 46,916 trajectories per
  hour) with the median run time 5% slower (2.25 s to 2.37 s).
- **4×:** 2.73 times the throughput (68,648 per hour), with the median 44%
  slower.

At the real latency the cores would sit idle even more, so these ratios
understate the headroom.

**The second half held too.** At zero model latency, 2× gave 75,459
trajectories per hour against 74,994 at 1× (+0.6%), and the run time p50
doubled from 0.66 s to 1.37 s
([`…1026_ckA_arm5_oc2x_lat0_d818815`](../benchmarks/runs/2026-12-14T1026_ckA_arm5_oc2x_lat0_d818815/)).
With every core already busy, a second sandbox per core only waits behind the
first. Overcommit pays exactly to the extent that sandboxes wait on the model.

## Bottlenecks that were not predicted

These were found by runs that looked wrong, and each is now fixed. All are in
coordination code rather than in sandboxes, which is the main lesson of the
PACE half.

| Bottleneck | Effect | Fix |
|---|---|---|
| Cancelling a large run in one transaction | Workers' commits blocked; one RL burst waited 106 s | Cancel in chunks that skip held rows (`cb9f2db`) |
| Claims that polled Postgres with independent backoff | Freed sandboxes sat idle; remote sandbox at 256 clients: 43 vs 57 exec/s, p99 12.4 s vs 4.5 s | One first-in, first-out dispatcher per pool |
| Reuse reservations not counted toward the pool target | One node reached 139 warm sandboxes with a target of 8 | Count them (`d00d4b9`), plus a hard cap `--max-total` |

One more slow path is outside this project. In the GRPO runs, the RL
trainer's own local sandbox made each episode wait about 8.3 s on the sandbox,
against 0.29-0.61 s through the remote sandbox
([`…0947_m6_grpo_remote_20steps_c1a90b2`](../benchmarks/runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/)).
The local sandbox shares the GPU node's 16 CPUs with the trainer. Contention
there is a plausible cause but has not been measured.

## Still to do

- **AWS (B3):** predictions 1 and 2 on Kubernetes at scale, including the
  client-go rate limit, measured at its default first and then raised.
- **PACE Firecracker (B1):** prediction 2, and prediction 3 on a backend where
  creation is expensive.
