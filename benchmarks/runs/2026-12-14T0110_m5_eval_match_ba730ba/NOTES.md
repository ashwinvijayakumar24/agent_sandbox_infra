# M5: eval-match — asi-eval reproduces the RL repo's own eval of the base model

**Result: match.** On the RL repo's held-out `eval_id` split (200 problems), asi-eval's pass@1 lies inside the RL repo's 95% confidence interval, and the paired difference over the same 200 problems has a confidence interval containing 0, for sampled pass@1, greedy pass@1 and the valid-protocol rate.

| | RL repo (its own code) | asi-eval | asi − RL, paired (95% CI) |
|---|---|---|---|
| pass@1, sampled | 0.468 [0.429, 0.504] | 0.486 [0.447, 0.524] | +0.018 [−0.006, +0.040] |
| pass@1, greedy | 0.435 [0.365, 0.505] | 0.420 [0.355, 0.495] | −0.015 [−0.055, +0.025] |
| pass@8 | 0.905 | 0.895 | — |
| valid-protocol rate | 0.168 | 0.176 | +0.008 [−0.009, +0.024] |

## What each side ran

- **RL side (Slurm 17128305):** `scripts/pace/rl_base_eval.py`, which imports the frozen RL checkout and makes exactly the calls the RL trainer makes for its "base" evaluation: the RL repo's config loader on `configs/code_multi.yaml`, its vLLM launcher, `HTTPEngine`, `LocalSandbox`, episode settings and `code_task.evaluate_checkpoint`. Only `eval_id` is evaluated, and sandbox concurrency is 24 (a resource setting, matched to the asi side's 8 cores). 219 s of generation.
- **asi side (Slurm 17127344):** `asi-eval run` with `benchmarks/specs/m5_code_eval_id_llama3b.json` against a vLLM server of the same local weights; the episode and grader are the Go port (`internal/agent/codeenv`), checked against golden vectors produced by the RL repo's code; sandboxes from the process backend (capacity 24). Then `asi-eval report`, and `asi-eval compare` on a laptop copy of the run's database.
- Both: Llama 3.2 3B Instruct, one H100, 8 CPUs, 8 sampled episodes (temperature 1.0) plus one greedy per problem, at most 5 turns and 3 tool calls, 768 tokens per turn, 4,096 in total, 4 s per test, 1,000 bootstrap resamples with seed 0 (the RL repo's bootstrap, ported bit-exactly).

The two sides do not share random seeds for sampling (vLLM's sampling differs between servers), so episodes are not identical one by one; the claim is statistical agreement, which is what the paired bootstrap tests.

## How it got here

- The first RL-side attempt ran the RL trainer itself (job 17126677) and the driver's first attempt (17127345) both died when the RL code shut its own vLLM server down after `ServerDisconnectedError`. The cause was a keep-alive race (the client kept idle connections 15 s, the server closed them after 5 s), which the RL repo had already fixed in commit a86c569. The frozen copy was moved from 969c73c to a86c569; between them the grader, episode, data (sha256 unchanged), sandbox and config files are byte-identical.
- The asi side's first attempts failed for environment reasons: wrong model path (17126681), and no `ninja` on `PATH`, which killed vLLM at startup (17126947). Both eval jobs now use the RL repo's job environment.

## Files

`summary.json` is `asi-eval compare`'s output. `raw/asi/` holds the asi report, spec and logs; `raw/rl/` holds the RL repo's `metrics.json`, `per_item_eval_id.jsonl`, episodes and audit, and the driver's settings.

Counts: valid.
