# Eval mode

Eval mode lets asi run the RL repo's multi-turn coding evaluation with a real model, so that the pass rate asi measures can be compared with the number the RL repo's own `evaluate_checkpoint` reports. If the two numbers disagree beyond sampling noise, asi changed the task somewhere. That makes fidelity to the RL repo's episode the most important property of this code, and most of the design below exists to protect it.

This document explains the pieces, the places where asi could still differ from the RL repo, and how to run the eval-match check on PACE.

## The pieces

An *episode* is one attempt by the model at one problem. The model sees the problem statement and one to three public tests, writes code in a fenced Python block, and ends each reply with an *action tag*: `<run_tests/>` runs the public tests and returns a pass/fail report, and `<submit/>` ends the episode. The submitted code is then graded on *hidden tests* (tests the model never saw). The reward is 1 if every hidden test passes and 0 otherwise, minus 0.1 if any action was malformed.

asi runs that episode with four packages:

- **`internal/agent/codeenv`** is a Go port of the episode and its grader (`pts/envs/code_env.py` and `pts/sandbox/grading.py`). The grading *harness* (the trusted Python program that runs each test in a fresh process and reports results stamped with a secret random *nonce*, so the solution cannot fake a pass) is not ported: `_harness.py` and `_runner.py` are embedded byte for byte from the RL repo, and `embed.go` names the commit they came from.
- **`internal/agent/llm`** is a small OpenAI-compatible chat-completions client. It has a token-bucket rate limiter shared by every task in a worker process (flags `--llm-rps` and `--llm-tps` on `asi-worker`) and retries with backoff on HTTP 429, 5xx and connection errors (`--llm-retries`).
- **`internal/agent/codellm`** is the `code_llm` agent that a worker runs for each task. It mirrors `pts.rollout.agentic.run_code_episode` turn for turn.
- **`internal/eval`** and **`cmd/asi-eval`** load a benchmark spec, submit one task per (problem, sample), and report the results.

### How a task's state is decided

A task ends `SUCCEEDED` when the hidden tests pass and `FAILED` otherwise. A wrong answer is a valid result with score 0, not an error. A model gateway that still fails after its retries, or a sandbox that cannot be reached, is an *infrastructure error*: the attempt is retried on a new sandbox, and after the run's retry budget the task ends `ERRORED`. The report leaves `ERRORED` tasks out of the score and counts them separately, so an outage never silently lowers pass@1. A task that runs past `timeouts.task_s` ends `TIMED_OUT`; docs/PLAN.md 2.2 treats that as the task's fault, so the report counts it as a failure and also prints pass@1 with timed-out tasks left out, to show whether the choice matters.

### The hidden-tests verifier

The [original plan](PLAN.md) asks for the final grading to happen in a fresh sandbox with only the final code copied in. The grader already sends the code and tests on the harness's standard input and writes no files, so "only the final code" holds by construction. Before the final grading the agent also calls sandboxd's `Reset`, which kills stray processes (when sandboxd is the sandbox's init process) and empties its working directories. The RL repo does not reset, but its `LocalSandbox` gives every run a fresh directory and kills the run's process group, so the reset only matters for a program that escaped its process group, which the RL repo's own docs list as a known gap.

`Reset` assumes the sandbox belongs to one task at a time, which is true for worker attempts. The end-to-end test found the converse the hard way: when many sandbox rows point at one shared sandboxd, one task's reset wipes another task's working directory. Production backends run one sandboxd per sandbox, so this only matters for tests.

## How fidelity is checked

**Golden vectors.** `scripts/analysis/gen_codeenv_vectors.py` imports the RL repo and writes `internal/agent/codeenv/testdata/vectors.json`. The Go tests reproduce every vector byte for byte. They cover:

- `make_prompt` for 22 real problems (held-out and canary rows) at `max_tool_calls` 3, 1 and 0;
- `TestCase.from_assert` on every test of those problems plus tricky sources;
- `parse_action` on 47 model outputs: no tag, a tag inside the code block, an unclosed fence, several blocks, a block that restates the tests after the solution, `py`/`python3`/upper-case fences, CRLF line endings, Unicode whitespace in the `def` line, near-miss tags, and submit without code;
- `harness_request` with fixed nonces, odd code (control characters, DEL, astral characters) and odd floats, and `default_limits`;
- `parse_harness_output` on real harness output and on forged, duplicated, out-of-range and malformed records;
- `format_feedback` on recorded and synthetic results, including truncation by code points;
- live grading of solutions that pass, fail, hang, call `sys.exit`, print forged nonce lines, or return objects with a rigged `__eq__`;
- ten scripted episodes, each under four turn and tool budgets, compared message by message;
- the per-turn sampling seeds, NumPy's random draws, the bootstrap weights and every CI endpoint.

The vectors already caught two real differences. Python's `json.dumps` escapes the DEL character as `\u007f`, and Go fused a multiply and an add into one instruction on arm64 (which the Go spec allows), so `default_limits` gave a wall limit of 8.6 s where Python gives 8.600000000000001 s.

**Reference solutions.** With `ASI_RL_REPO` set, `TestReferenceSolutionsPassHeldOut` grades all 200 reference solutions of the held-out split with the Go grader. All of them pass, as they did when the RL repo built the split.

## Where asi can still differ from the RL repo

Each item says what differs, why, and how it is covered.

1. **Token ids versus chat messages.** The RL repo generates token-in, token-out: each turn appends the model's sampled ids and the environment's reply ids to one growing sequence. asi sends chat messages and the server re-applies the chat template. The first turn's prompt is identical, because both render the same messages with the same template. Later turns can differ by a few tokens: the server re-tokenizes the model's text (a sampled tokenization is not always the canonical one), the Llama template trims whitespace around assistant text, and vLLM can sample one token past a stop string (Llama has a single token for `/>` followed by newlines), which the RL repo keeps in its ids but cuts from the text. These are context differences of a few tokens per turn, not changes to the task. If the check fails, compare `turn_log` and `transcript` from `raw/episodes.jsonl` with the RL repo's greedy transcripts first.
2. **Sampling seeds.** asi sends the same per-turn seeds as the RL repo (`GroupSeed`, `EpisodeSeed` and `TurnSeed` port `run_eval_episodes`, `episode_seed` and `turn_seed`, including Python's string-seeded Mersenne Twister). With the same vLLM build, the same first-turn prompt and the same seed, vLLM usually returns the same sample, but batch composition can change the logits slightly, so this is not guaranteed on either side. The vectors pin the seed derivation.
3. **The context budget.** The RL repo caps prompt plus completion at `max_total_tokens` (4096) using its exact token count. asi asks vLLM's `/tokenize` endpoint to count the next prompt with the server's own template, which can differ by the few tokens of item 1. If `/tokenize` is missing, asi estimates from the previous turn's usage and records `context_check: "estimate"`. Episodes rarely come near 4096 tokens with 768 tokens per turn, so this affects few episodes.
4. **The sandbox's Python.** The test report the model reads contains Python tracebacks, whose format changes between Python versions (3.11 added the `^^^^` markers, for example). Run the sandbox image with the same Python minor version as the RL repo's environment. `from_assert` also runs in the sandbox's Python, because Go cannot reproduce `ast.unparse`; its output is stable across recent versions, and the vectors check it.
5. **Time and memory limits.** The per-test timeout (4 s) and the memory limit are enforced by different mechanisms on different backends. A program that runs close to a limit can pass in one place and time out in the other, especially under heavy load. Both sides should run with similar sandbox concurrency per core (the RL configs use 48 concurrent executions on 12 cores).
6. **Python built-ins re-implemented in Go.** `str.strip`, `str.splitlines`, the regex class `\s`, `json.dumps` escaping and `repr(float)` follow CPython's rules, not Go's nearest equivalents. Each one is covered by the vectors.
7. **States the RL repo does not have.** The RL repo has no `ERRORED` or `TIMED_OUT`; asi excludes the first and counts the second as a failure. A run with many of either is not comparable and should be rerun.
8. **Retries.** A retried model request reuses its seed, so it asks for the same sample; no retry can bias the score toward easy problems.

## The benchmark spec

`asi-eval run spec.json` reads a JSON spec. `benchmarks/specs/m5_code_eval_id_llama3b.json` is the one for the eval-match check:

```json
{
  "name": "m5-code-eval-id-llama3b",
  "tenant": "ashwin",
  "benchmark": {
    "source": "jsonl://../rl-post-training-systems/data/code/eval_id.jsonl",
    "sha256": "078d92f717de58444c96b63efaf7596c03e87c7c808e2671deda722e234ad44e",
    "split": "eval_id", "split_index": 0,
    "sample": {"n": 0}, "repeats": 8, "greedy": true, "seed": 0, "n_boot": 1000
  },
  "agent": {
    "type": "code_llm",
    "model": {"base_url": "http://GPU_NODE:8000/v1", "name": "policy", "temperature": 1.0, "top_p": 1.0,
              "max_tokens_per_turn": 768, "max_total_tokens": 4096},
    "max_tool_calls": 3, "max_turns": 5, "per_test_s": 4.0, "python": "python3"
  },
  "sandbox": {"pool": "default"},
  "verifier": {"type": "hidden_tests"},
  "timeouts": {"task_s": 1800, "heartbeat_s": 15},
  "retries": {"infra": 3},
  "quotas": {"max_concurrent": 48}
}
```

The fields that matter for fidelity:

- `source` and `sha256` pin the benchmark file. The rows are the RL repo's own, passed to the agent unchanged. A relative path is resolved against the spec's folder, then the current directory.
- `sample.n: 0` evaluates every row. A positive `n` without a seed takes the first `n` rows, like the RL repo's `limit`; with a seed it takes a seeded subset.
- `repeats` is the RL repo's `eval.samples` (8), `greedy` adds its temperature-0 episode, and `seed` is its evaluation seed. `split_index` is the split's position in the RL repo's eval sets (`eval_id` 0, `eval_ood` 1, canaries 2), which the seeds depend on.
- The model settings are the RL repo's `code_multi.yaml`: temperature 1.0, top-p 1.0, 768 tokens per turn, 4096 in total, 3 tool calls, 5 turns, 4 s per test. `name` is `policy` because the RL repo's vLLM server uses `--served-model-name policy`. An API key, if the endpoint needs one, comes from the worker's environment variable named by `model.api_key_env`, never from the spec.

## The report

`asi-eval run` waits for the run, prints the report, and writes `benchmarks/runs/<date>_<name>_<sha>/` with `config.json`, `env.json`, `summary.json`, `eval_report.json`, and `raw/episodes.jsonl` (every episode's full output, transcripts included). `asi-eval report --run <id>` recomputes the report for any run.

- **pass@1 (sampled)** is the fraction of sampled episodes whose hidden tests passed, summed over problems: the RL repo's `pass1_sampled`. Its 95% confidence interval comes from a *cluster bootstrap*: resample whole problems with replacement 1,000 times, recompute pass@1 each time, and take the 2.5th and 97.5th percentiles. Resampling problems rather than episodes matters because the eight samples of one problem are correlated. The code is a bit-exact port of `pts.eval.bootstrap`, including NumPy's random number stream, so for the same seed asi resamples exactly the same problems as the RL repo.
- **pass@1 (greedy)** is the same for the temperature-0 episodes.
- **pass@k (unbiased)** uses the standard estimator 1 − C(n−c, k) / C(n, k) per problem (n samples, c passes), for k up to the number of repeats. At k = n it equals the RL repo's `pass_at_k` (the fraction of problems with any passing sample), which is also reported with its CI as `pass_at_k_any`.
- **valid protocol rate** is the fraction of episodes that submitted code and never made a malformed action, and **pass given valid** is pass@1 among those episodes; together they split pass@1 the way section 5.5 of the RL repo's docs/PLAN.md does.
- **Counts and cost**: tasks by state, `ERRORED` (excluded) and `TIMED_OUT` (counted as failures), prompt and completion tokens, model seconds, sandbox execution seconds, and sandbox hold seconds (how long sandboxes were claimed).

## Running the eval-match check on PACE

The check passes when asi's pass@1 on the held-out split falls inside the bootstrap CI of the RL repo's own number for the same model and settings, and the paired CI of the difference contains zero. The model must be Llama 3.2 (3B Instruct for the headline number); no Qwen or DeepSeek models are allowed on PACE.

1. **Get the RL repo's number.** Use an existing `eval_code/base/` folder from a finished M6 run (the base model is evaluated first in every run), or run the RL repo's evaluation for the base model. The files needed are `metrics.json` (`splits.eval_id.pass1_sampled`) and `per_item_eval_id.jsonl`.
2. **Serve the model on an `embers` GPU.** In a GPU job (`--qos=embers`, a GPU partition, one GPU), start vLLM from the RL repo's environment with the RL repo's settings: `vllm serve meta-llama/Llama-3.2-3B-Instruct --served-model-name policy --max-model-len 4096 --dtype bfloat16 --seed 0 --host 0.0.0.0 --port 8000`. Use the same vLLM version as the RL repo's run, so seeded samples match as often as possible. Write the node's hostname to a file on project storage for the CPU job to read.
3. **Start asi in a CPU job.** Use the M2.5 session layout (`scripts/pace/session.sbatch`): Postgres, a scheduler, and on each sandbox node `asi-poolmgr` plus `asi-worker`. Pass `--llm-rps` and `--llm-tps` to the workers if the GPU is shared; otherwise leave them unlimited and let `quotas.max_concurrent` bound the load. Check that the sandbox image's Python minor version matches the RL repo environment's (item 4 above).
4. **Run the eval.** Copy the spec, set `base_url` to `http://<gpu-host>:8000/v1`, point `source` at the RL repo's `data/code/eval_id.jsonl` on project storage (the sha256 stays the same), and run `asi-eval run spec.json`. 200 problems with 8 samples and one greedy episode each are 1,800 tasks.
5. **Compare.** Run `asi-eval compare --run <id> --rl <path>/eval_code/base/per_item_eval_id.jsonl`. It prints both pass@1 values with their CIs, the paired difference over the shared problems, and a verdict, and writes `eval_compare.json`. Record the run folder and the comparison in `benchmarks/FINDINGS.md`.

If the verdict is a mismatch, look at the valid-protocol rate first: a difference there points at parsing or prompt formatting (items 1 and 6), while a difference only in pass-given-valid points at grading (items 4 and 5).
