# Bottleneck analysis: which predictions held

The [original plan](PLAN.md), section 3.4, wrote down five predictions before any measurement, so the
results could confirm or refute them. This file checks each one against what
was measured, on PACE, on the laptop, and on a Kubernetes cluster on EC2.
PACE is Georgia Tech's shared cluster. The Firecracker runs there went ahead
without asking PACE whether microVMs are acceptable use
([D7](DECISIONS.md#d7-firecracker-ran-on-pace-without-asking-first-2026-12-14)).
Codes such as A4 refer to sections of [RESULTS.md](RESULTS.md).

## Summary

| Prediction | Verdict so far |
|---|---|
| 1. Sandbox creation is the first bottleneck, not CPU | **Refuted on PACE with a 0.2× model wait; held on Kubernetes**, where starting pods is the limit |
| 2. Firecracker beats Kubernetes on creation; gVisor slower on file-heavy work | **First half held, across different hardware**: VM restore 0.03-0.05 s, gVisor pod start seconds under load. File-heavy half not tested |
| 3. Warm claims are 10-100× faster than cold starts | **Held** for the claim itself; end-to-end effect 6% on Podman, 20% on Firecracker |
| 4. Reuse raises throughput substantially | **Mixed**: +3% at latency 0.2, +31% at zero latency, +38-81% on the remote-sandbox path |
| 5. 2× CPU overcommit is nearly free with real model latency, not at zero | **Held** in both halves |

The short version: on PACE with rootless Podman, starting a sandbox is so cheap
(about 0.1 s) that the plan's main worry, sandbox creation, never became the
limit. CPU was the first limit the benchmarks reached. The expensive problems
that did show up were in coordination, not in sandboxes: a database lock held
during cancellation, a claim path that polled, and a pool that overshot its
target. They are listed at the end. The 50,000-trajectory scale session
added one more of the same kind: submitting the run held up every task
for its first 76 s.

## 1. "Sandbox creation will be the first bottleneck, not CPU"

**Refuted on PACE.** A no-network rootless Podman container starts in
0.10-0.13 s at the median (RESULTS A4). Two measurements show creation was not
what limited throughput:

- **Removing creation barely helped.** In-run reuse cut container creation
  about 16-fold (3,000 to about 190 per 3,000 tasks) and raised throughput by
  only 3% (46,916 to 48,374 trajectories per hour at 2× overcommit; RESULTS A5,
  run [`…0042_ckA_arm3_reuse_oc2x_44e7ec6`](../benchmarks/runs/2026-12-14T0042_ckA_arm3_reuse_oc2x_44e7ec6/)).
- **Adding CPU load did hurt.** At 4 sandboxes per core the median run time
  rose 44% (2.25 s to 3.24 s; RESULTS A3). CPU is where the system started to
  push back.

Creation is slower under load. With no model wait and 2 sandboxes per core it
took 0.55 s at the median. An earlier session that gave each container a
published port took 0.69 s, under a similar load, so the no-network design
helps a little but is not what makes creation cheap.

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
So creation is not free; the model wait hides it, even at one fifth of its
real length. The limit is still CPU, and creation is one of the things using it.

**Held on Kubernetes (EC2, M9).** With gVisor, every arm that uses a fresh pod
per task ends at about 5 to 6 pods per second per 16-vCPU node, whether the
pods come from plain Jobs (17.2 tasks per second on three nodes), Agent Sandbox
(17.7) or this system's controller (18.5). Only 39 to 52 tasks were running at
a time, against 94 with reuse. Jobs with 96 at once (15.0) look limited by
their slots instead, because each Job held a slot for 6.6 s. Reuse, which skips the pod start, reached 33.8.
In the asi arms the kubelet's `run_podsandbox` step alone took 1.6 to 2.1 s
under this load. A warm pool does not help here: it hides a pod's start from
one task, but under sustained load it must refill at the same rate.

**The rate-limit trap is real, in a different place.** The plan expected
client-go's default of 5 requests per second to bite our controller.
controller-runtime v0.25.3 no longer sets it. Set by hand, it cut throughput
83%, from 18.5 to 3.15 tasks per second, in one short run of 600 tasks
([`…0501_m9t_asi_gvisor_qps5_84ddc14`](../benchmarks/runs/2026-12-16T0501_m9t_asi_gvisor_qps5_84ddc14/)).
The limit that bit without anyone setting it was in Kubernetes' own Job
controller, which held plain Jobs at 3.3 tasks per second. Its default is 20
requests per second. Three settings were raised together to remove it, so the
share of each is not known.

## 2. "Firecracker will beat Kubernetes on creation per node; gVisor will cost more on file-heavy tasks"

**The creation half held, with a caveat about hardware.** Restoring a
Firecracker VM from a snapshot took 27-52 ms at the median on PACE, and booting
one about 0.75 s. Starting a gVisor pod on EC2 took about 1.1 s on lightly
loaded nodes and about 5.4 s under this system's sustained load (kubelet pod
start time; Jobs at 96 took 1.6 to 1.7 s). The two ran on different CPUs, node sizes and workloads, so this
shows an order of magnitude, not a ratio. The file-heavy half was not tested.
The closer comparison is Firecracker against rootless Podman on PACE nodes of
the same type (different machines and commits, one run each; arm 4, 2 sandbox nodes, 8 cores each, 3,000 replayed
episodes):

| Arm | Podman per hour | Firecracker per hour | Difference |
|---|---|---|---|
| Model latency 0.2× | 25,113 | 24,468 | -2.6% |
| No model latency | 74,994 | 63,791 | -15% |
| No model latency, reuse 20 | 98,484 | 98,873 | equal |

- **Creation is most of the cost.** A VM's create p50 is 0.73-0.77 s against
  0.12-0.34 s for a container. Code in the VM is also somewhat slower: at 0.2×
  latency an episode spent 0.436 s in the sandbox against 0.367 s.
- **Hidden while episodes wait on a model.** The warm pool boots VMs in the
  background, so at 0.2× latency the gap is under 3%.
- **Visible when nothing waits.** With no model latency, boots compete with
  tasks for the same cores and the pool falls behind: -15%.
- **Removed by reuse.** Resetting a VM in place (2,856 full resets) instead
  of booting a new one brings Firecracker level with Podman.

So on PACE, microVM isolation (all ten conformance protections, against eight
for Podman) costs mainly boot time, and the system's warm pool and reuse make
that cost small. Snapshots (restoring a booted VM instead of booting it) were
tried next (arm 6) and cut the boot cost: a restore answers in 53-62 ms,
faster than creating a container, and with no model latency snapshot-restored
Firecracker runs 89,722 per hour, 20% above Podman and 41% above booted
Firecracker. At 0.2× latency snapshots did not help: 24,038 per hour,
4.3% below Podman and slightly below booted VMs. On PACE, then, the
prediction's real question (is microVM creation fast enough?) is answered
yes, provided VMs are restored rather than booted
([`…1842_fc_snap_arm4_oc1x_lat0`](../benchmarks/runs/2026-12-14T1842_fc_snap_arm4_oc1x_lat0_e7540d3/),
[`…1851_fc_snap_arm4_oc1x_lat02`](../benchmarks/runs/2026-12-14T1851_fc_snap_arm4_oc1x_lat02_e7540d3/),
[`…1858_fc_snap_arm1_cold`](../benchmarks/runs/2026-12-14T1858_fc_snap_arm1_cold_e7540d3/)).
Runs: [`…1500_fc_arm4_oc1x_lat02`](../benchmarks/runs/2026-12-14T1500_fc_arm4_oc1x_lat02_fccc25c/),
[`…1455_fc_arm4_oc1x_lat0`](../benchmarks/runs/2026-12-14T1455_fc_arm4_oc1x_lat0_fccc25c/),
[`…1504_fc_arm4_oc1x_lat0_reuse`](../benchmarks/runs/2026-12-14T1504_fc_arm4_oc1x_lat0_reuse_fccc25c/).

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
  0.55 s to 0.05 s, an 11-fold drop (RESULTS A4).
- **End to end.** Task latency p50 moved only from 2.47 s to 2.32 s (6%),
  because a cold start is a small part of a multi-second episode.

So the prediction is right about the mechanism but the payoff depends on how
expensive creation is. On a backend where creation takes seconds (gVisor pods,
microVMs without snapshots), the same ratio would matter much more.

**Firecracker confirms it.** The same pair on Firecracker, where a create
takes about 0.74 s instead of 0.10-0.13 s: queue wait p50 0.68 s cold
against 0.03 s warm (24-fold), and task latency p50 3.05 s against 2.45 s,
a 20% cut instead of 6%. Warm Firecracker comes within 6% of warm Podman
(2.45 s vs 2.32 s): the warm pool hides most of the cost of stronger
isolation
([`…1523_fc_arm1_cold`](../benchmarks/runs/2026-12-14T1523_fc_arm1_cold_fccc25c/),
[`…1530_fc_arm2_warm`](../benchmarks/runs/2026-12-14T1530_fc_arm2_warm_21f811e/)).

## 4. "Reuse will raise throughput substantially"

**Mixed: it depends on whether creation sits on the critical path.**

- **Scheduler path, latency scale 0.2: +3%.** The pool manager creates
  sandboxes in the background, ahead of demand, so a task rarely waits for
  one. Reuse removes work that was already hidden (RESULTS A5).
- **Scheduler path, zero latency: +31%.** With no model wait to hide it,
  creation's CPU cost shows (section 1).
- **Remote-sandbox path: +38% to +81%.** When the RL repo's sandbox calls go
  through `RemoteSandbox` without reuse, every call destroys its sandbox and
  the node creates another on the same cores. With reuse of 20, throughput
  was 48.9 against 35.4 executions per second at 16 clients (+38%), 73.5
  against 40.7 at 64 (+81%) and 68.4 against 39.2 at 128 (+74%) (RESULTS A7,
  run [`…0055_m6_remote_sandbox_aedc032`](../benchmarks/runs/2026-12-14T0055_m6_remote_sandbox_aedc032/)).

The plan's isolation cost is real but bounded. Reuse happens only between
tasks of the same run and tenant, and the reset is checked: every reuse run
reports its reset count, and a run on an image without `Reset` is refused
after one such run silently fell back to fresh sandboxes (RESULTS A5).

## 5. "2× CPU overcommit will be nearly free at 1× model latency"

**Held, under a harder condition than predicted.** The overcommit runs used
one fifth of the recorded model latency (`latency_scale` 0.2), so sandboxes
were idle less often than in real use. Even so:

- **2×:** throughput 1.87 times higher (25,113 to 46,916 trajectories per
  hour) with the median run time 5% slower (2.25 s to 2.37 s).
- **4×:** 2.73 times the throughput (68,648 per hour), with the median 44%
  slower.

At the real latency the cores would sit idle even more, so the headroom is
probably larger. No run used the full model wait.

**The second half held too.** At zero model latency, 2× gave 75,459
trajectories per hour against 74,994 at 1× (+0.6%), and the run time p50
doubled from 0.66 s to 1.37 s
([`…1026_ckA_arm5_oc2x_lat0_d818815`](../benchmarks/runs/2026-12-14T1026_ckA_arm5_oc2x_lat0_d818815/)).
With every core already busy, a second sandbox per core only waits behind the
first. Overcommit pays exactly to the extent that sandboxes wait on the model.

## Bottlenecks that were not predicted

These were found by runs that looked wrong, and each is now fixed. All are in
coordination code or cluster settings rather than in sandboxes.

| Bottleneck | Effect | Fix |
|---|---|---|
| Cancelling a large run in one transaction | Workers' commits blocked; one RL burst waited 106 s | Cancel in chunks that skip held rows (`cb9f2db`) |
| Claims that polled Postgres with independent backoff | Freed sandboxes sat idle; remote sandbox at 256 clients: 38.5 vs 57 exec/s, p99 12.4 s vs 4.5 s | One first-in, first-out dispatcher per pool: p99 10.3 s, throughput unchanged at 38.5 |
| Reuse reservations not counted toward the pool target | One node reached 139 warm sandboxes with a target of 8 | Count them (`d00d4b9`), plus a hard cap `--max-total` |
| Every task stored its 42 KB episode inline | A 50,000-task run spent its first 76 s (15% of wall time) in one 2 GB submit transaction | Store each distinct spec once (`f034561`): 40 s to 5 s on the laptop |
| Pool manager heartbeat sent from its control loop | On a machine 24x slower to create sandboxes, the agent was declared dead while alive; 3 tasks retried | Heartbeat on its own goroutine (`7542a59`); same machine, next run: nothing lost |
| Reused pod addresses with stale neighbour entries (EC2) | A third of this system's episodes on one gVisor node stalled 11-13 s; 3.8 tasks/s per node | A /21 per node and `gc_thresh1=0` (`5ac028a`): 6.5 per node |
| Stock request limits in Kubernetes' Job controller | Plain Jobs flat: 3.0 tasks/s on one node, 3.3 on three | Raise them (`scripts/aws/tune.sh`): 15-17 tasks/s |
| Our Agent Sandbox adapter read pending claims every 25 ms | About 197 API reads per task | Back off between reads (`84ddc14`): about 9 |
| Pods on an unreachable node stay for 300 s | Four tasks hung about 355 s after a node loss | Leave after 5 s (`fa949b1`) |

**The control plane at scale.** The headline session ran 50,000 replayed
trajectories on 11 sandbox nodes (264 slots on 132 cores) at 0.2× latency
([`…0121_scale_podman_11n_oc2x_e7540d3`](../benchmarks/runs/2026-12-15T0121_scale_podman_11n_oc2x_e7540d3/)).
In steady state it completed 121.8 tasks per second against a ceiling of
125.8 for that many slots, so slots were 97% busy. A task started 32 ms
(p50) after it was assigned, and the scheduler assigned about 6 tasks per
2.7 ms claim. At this rate one Postgres and one scheduler are not the limit;
more throughput needs more sandbox slots. Only the submit, above, was slow;
with it fixed, two more runs gave 416,095 and 414,643 trajectories per hour
([`…0141_…_dedup_f034561`](../benchmarks/runs/2026-12-15T0141_scale_podman_11n_oc2x_dedup_f034561/),
[`…0154_…_hb_7542a59`](../benchmarks/runs/2026-12-15T0154_scale_podman_11n_oc2x_hb_7542a59/)).

One more slow path is outside this project. In the GRPO runs, the RL
trainer's own local sandbox made each episode wait about 8.3 s on the sandbox,
against 0.29-0.61 s through the remote sandbox
([`…0947_m6_grpo_remote_20steps_c1a90b2`](../benchmarks/runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/)).
The local sandbox shares the GPU node's 16 CPUs with the trainer. Contention
there is a plausible cause but has not been measured.

## Not measured

- **Firecracker and Kubernetes on the same hardware.** Firecracker ran only on
  PACE and the Kubernetes benchmark only on EC2.
- **File-heavy tasks under gVisor.** The replayed episodes are short programs.
  On them gVisor cost 25% of throughput against runc with limits raised, and
  16% at stock limits.
- **Claim contention.** Pool managers race for the same warm pods (about 16
  rejected claims per task). It was not the limit here and was not fixed.
