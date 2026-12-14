# M6 check 6.3: 20 GRPO steps through the remote sandbox (passed)

## Result

The RL trainer (commit `a86c569`, multi-turn code task, Llama 3.2 3B, 2x H100)
ran 20 GRPO steps and its base-model evaluation with every tool call and every
grade going through this project's sandbox service. No file in the RL repo
changed: `scripts/pace/rl_grpo_remote.py` swaps the trainer's `LocalSandbox`
class for a `RemoteSandbox` subclass before the trainer starts. **Check 6.3
passes.**

A second job ran the same command with the trainer's own local sandbox, as
the comparison. Both arms used `--set checkpoint.enabled=false`. The first
attempt hung in the trainer's step-10 resume checkpoint
([`…0501_m6_grpo_step10_hang_1364757`](../2026-12-14T0501_m6_grpo_step10_hang_1364757/)).
With checkpoints off, both arms went past step 10 without trouble. That
supports, but does not prove, that the checkpoint path caused the hang.

## Training numbers (20 steps, one run per arm)

| Measure | Local | Remote |
|---|---|---|
| Training time for 20 steps | 625.9 s | 405.1 s |
| Step time (`total_s`), mean | 31.1 s | 20.1 s |
| Trainer wait for a batch (`wait_s`), steps 2-20 | 12.5 s | 0.46 s |
| Share of rollout time waiting on the sandbox (`tool_wait_frac`) | 0.537 | 0.141 |
| Sandbox wait per episode | 8.31 s | 0.61 s |
| Tool calls per episode | 1.80 | 1.91 |
| Mean reward, steps 1-5 → 16-20 | 0.426 → 0.726 | 0.431 → 0.703 |
| Hidden-test pass rate, steps 1-5 → 16-20 | 0.500 → 0.741 | 0.508 → 0.725 |
| Whole Slurm job, including setup and evaluation | 16 min 8 s | 11 min 46 s |

How to read them:

- **The trainer learns the same way with either sandbox.** Reward and pass
  rate climb by similar amounts in both arms. One seed and 20 steps cannot
  show equivalence, but nothing suggests the remote sandbox changes learning.
- **The remote arm trained 35% faster in this pair.** The trainer almost
  never waited for rollouts (0.46 s per step against 12.5 s). The local arm's
  episodes waited about 8.3 s each on the sandbox, the same as in the first
  attempt.
- **Why the local sandbox is slow is not measured.** It runs 48 programs on
  the 16 CPUs of the GPU node that also feed the GPUs. The remote arm runs
  them in 24 slots on two 8-CPU worker nodes elsewhere. CPU contention is a
  plausible cause, not a shown one.
- The remote arm's sandbox share grew over the run (0.02 at step 1, 0.34 at
  step 20) for two measured reasons. Generation time per episode fell from
  10.2 s (steps 1-5) to 2.8 s (steps 16-20) as answers got shorter. Sandbox
  wait per episode rose from 0.26 s to 1.05 s with calls per episode flat at
  about 1.9. The local arm shows the same pattern (generation 9.9 s to 5.4 s,
  sandbox wait 6.1 s to 8.9 s), so the rise is not specific to the service.
  Why sandbox time grew is not isolated; the submit rate also rose (about 0.7
  to 0.98), and a submission runs the hidden tests, so that is one candidate.

## Sandbox service side (remote arm, session job 17147202)

- 13,603 `RunOnce` calls; 12,920 (95.0%) reused a warm sandbox and 683 started
  fresh. No error outcomes.
- The mean call took 0.222 s. Claiming a sandbox session took 2.34 ms on
  average.
- The two worker nodes created 724 podman sandboxes and destroyed 678 (each
  sandbox is retired after 20 uses, `reuse_max=20`).

## Base-model evaluation (40 problems per split)

| Split | Measure | Local | Remote |
|---|---|---|---|
| eval_id | pass@1 greedy | 0.450 | 0.300 |
| eval_id | pass@1 sampled | 0.497 | 0.481 |
| eval_id | pass@k | 0.950 | 0.975 |
| eval_ood | pass@1 greedy | 0.625 | 0.600 |
| eval_ood | pass@1 sampled | 0.428 | 0.413 |
| canary | pass@1 | 0.0 | 0.0 |

The in-distribution greedy score differs by 6 of 40 problems. **The sandbox is
not the cause.** I compared all 130 greedy (temperature 0) episodes between
the arms:

- 82 transcripts are identical, and every one got the same grade.
- In all 48 that differ, the first difference is in text the model wrote.
  In no case did the sandbox return different output for the same input
  before the transcripts split.
- No episode had the same final code but a different grade. The 7 episodes
  graded differently all ended with different code.

So the gap comes from vLLM's greedy decoding not being exactly repeatable
across jobs (different GPU nodes and batch mixes). Greedy pass@1 on 40
problems moves in steps of 2.5 points, so small runs show this kind of swing.
The canary split (problems built to catch reward hacking) scores 0 in both.

## Files

- `raw/local_17142731/`, `raw/remote_17142732/`: the trainer's whole output
  folder (`trace.jsonl`, `summary.json`, `run.json`, `rl_commit.txt`, vLLM
  `server0.log`, `eval_code/base/` with per-episode transcripts) and the Slurm
  output (`job.out`).
- `raw/serve_session_17147202/`: the serve session folder (API, scheduler,
  pool manager and worker logs and metrics, database dump).

Counts: valid (both arms completed; check 6.3 passed; one run per arm, so the
speed comparison is a single measurement).
