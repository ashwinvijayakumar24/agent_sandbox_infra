# M6 check 6.3, first attempt: GRPO with the remote sandbox (hung at step 10)

## What this run was for

Checkpoint B check 6.3 asks for 20 GRPO training steps in which the RL trainer
runs its code through this project's sandbox service instead of its own local
sandbox. The driver `scripts/pace/rl_grpo_remote.py` swaps the trainer's
`LocalSandbox` class for a `RemoteSandbox` subclass before the trainer starts,
so no file in the RL repo changes. Two arms ran the same command on the same
GPU node at different times:

- **local** (job 17130100): the trainer's own sandbox, 48 concurrent programs
  on the 16 CPUs of the GPU node.
- **remote** (job 17130127): the remote sandbox, served by a 3-node CPU
  session (job 17136103) that the GPU job submitted for itself.

## What happened

Both arms trained 10 steps normally. Then both stopped making progress, and
the cluster later preempted them (the `embers` QOS lets higher-priority jobs
evict it). The local arm sat idle for 112 minutes and the remote arm for 164
minutes before eviction.

The stop happened in the RL trainer, not in the sandbox:

- Step 10 is when the trainer writes its first periodic resume checkpoint
  (`checkpoint.every: 10`). The checkpoint save pauses the vLLM engine, writes
  the model and optimizer state (40.1 GB here), then resumes the engine.
- The checkpoint was written in full in both arms. The `COMPLETE` marker is
  there, 32 seconds after step 10.
- The trainer never printed its `[resume] checkpoint at step 10` line, which
  comes after the engine is resumed.
- The vLLM log ends with `setting pause state to PAUSED_ALL` and has no
  `UNPAUSED` after it. The engine stayed paused until eviction.
- The same thing happened in the local arm, which does not touch this
  project's code at all.

So the trainer's `/resume` request to vLLM never took effect. **Cause not
isolated.** One possible explanation: the code task sends one HTTP request
per episode (up to 256 open at once), while aiohttp's connection pool allows
100 connections by default. While vLLM is paused, the open requests cannot
finish, so the `/resume` request may wait forever for a free connection. The
user's own resume drill (math task, one request per group) checkpointed
normally, which is consistent with this but does not prove it. This is
reported to the user; the RL repo is read-only for this project.

The rerun turns periodic checkpoints off (`--set checkpoint.enabled=false`).
That gets the 20 steps check 6.3 needs, and if it passes step 10 it also
points at the checkpoint path.

## Numbers from the 10 steps (means over steps 1-10, one run per arm)

| Measure | Local | Remote |
|---|---|---|
| Share of rollout time spent waiting on the sandbox (`tool_wait_frac`) | 0.485 (0.34-0.60) | 0.048 (0.01-0.11) |
| Sandbox wait per episode | 8.30 s | 0.29 s |
| Tool calls per episode | 1.87 | 1.82 |
| Trainer wait for a batch (`wait_s`), steps 2-10 | 6.58 s | 1.54 s |
| Step time (`total_s`) | 32.0 s | 25.1 s |
| Training time for 10 steps | 321.9 s | 252.2 s |
| Mean reward | 0.485 | 0.468 |
| Hidden-test pass rate | 0.552 | 0.537 |

Sandbox service side (remote arm, API metrics): 4,784 `RunOnce` calls, of
which 4,538 (94.9%) reused a warm sandbox and 246 started fresh. The mean
call took 0.199 s and claiming a sandbox session took 0.57 ms on average. No
task errors. 149 podman sandboxes were created and 125 destroyed.

How to read these numbers:

- The remote sandbox cut the sandbox wait per episode from 8.3 s to 0.29 s,
  and the trainer spent less time waiting for batches. This is one 10-step
  run per arm, so it is a single measurement, not a confidence interval.
- Why the local sandbox is this slow is not measured here. The local arm runs
  48 programs on the same 16 CPUs that also feed the GPUs; the remote arm runs
  them in 24 slots on two 8-CPU worker nodes elsewhere. Contention is a plausible cause, not a
  shown one.
- Reward and pass rate are close between the arms and both rise over the 10
  steps. With one seed and 10 steps that says the remote sandbox does not
  obviously change what the trainer learns; it does not show equivalence.

## Files

- `raw/local_17130100/`, `raw/remote_17130127/`: the trainer's `trace.jsonl`,
  `run.json`, `rl_commit.txt`, vLLM `server0.log`, the resume `state.json`,
  and the Slurm output (`job.out`).
- `raw/serve_session_17136103/`: the whole serve session folder (API,
  scheduler, pool manager and worker logs and metrics, database dump).

Counts: partial (10 of 20 steps per arm; both hung after the step-10 resume
checkpoint, then were preempted). Check 6.3 not passed by this run; superseded
by the rerun with checkpoints off (jobs 17142731 local, 17142732 remote).
