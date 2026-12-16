# Data sources and licenses

The [MIT license](../LICENSE) covers this repository's code. Some test data and raw results contain text that comes from public datasets or was written by a language model. **That text keeps the terms of its source.**

| Source | License | Where it appears here |
|---|---|---|
| [KodCode-Light-RL-10K](https://huggingface.co/datasets/KodCode/KodCode-Light-RL-10K): programming problems and their tests | [CC BY-NC 4.0](https://creativecommons.org/licenses/by-nc/4.0/): credit required, **non-commercial use only** | The files listed below |
| [MBPP](https://huggingface.co/datasets/google-research-datasets/mbpp), sanitized test split | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/): credit required | The two GRPO evaluation folders below |
| Programs and replies written by [Llama 3.2 3B](https://huggingface.co/meta-llama/Llama-3.2-3B-Instruct) | Meta's [Llama 3.2 Community License](https://www.llama.com/llama3_2/license/) covers the model | The same files |

**Files with problem or program text:**

- `internal/agent/codeenv/testdata/vectors.json`: 20 KodCode problems, used to check the Go port of the grader against the original.
- `benchmarks/runs/2026-12-14T0110_m5_eval_match_ba730ba/raw/rl/`: `episodes.jsonl.gz` and `audit.md`.
- `benchmarks/runs/2026-12-14T0947_m6_grpo_remote_20steps_c1a90b2/raw/{local_17142731,remote_17142732}/eval_code/base/`: `episodes.jsonl`, `audit.md` and `hacking_report.json`.

Elsewhere the repository stores only problem ids, such as `kodcode/Taco_69682_I`. The 2,000 recorded episodes that the benchmarks replay contain the same kind of text. They are not in the repository.

**What was changed.** My [RL project](https://github.com/ashwinvijayakumar24/rl-post-training-systems) prepared both datasets: it kept problems with simple assert tests, split the tests into public and hidden, and altered the hidden tests of 50 KodCode problems on purpose (`canary` items, used to detect cheating). Its [data page](https://github.com/ashwinvijayakumar24/rl-post-training-systems/blob/main/data/README.md) has the details and pinned versions.

**Copied code.** `internal/agent/codeenv/_harness.py` and `_runner.py` are copies from that same project, which I also wrote under the MIT license.

**Credits**

- KodCode: Xu et al., 2025, [arXiv:2503.02951](https://arxiv.org/abs/2503.02951)
- MBPP: Austin et al., 2021, [arXiv:2108.07732](https://arxiv.org/abs/2108.07732)
