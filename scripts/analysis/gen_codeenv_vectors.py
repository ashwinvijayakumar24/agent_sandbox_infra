#!/usr/bin/env python3
"""Write golden vectors for the Go port of the RL repo's code episode.

The Go package internal/agent/codeenv reimplements the prompt, the action
parser, the grading request and verdict, the feedback text, the episode
logic and the sampling seeds of rl-post-training-systems. These vectors are
produced by the RL repo's OWN code, so a Go test that reproduces every one
byte for byte shows that asi does not change the task.

Usage (the RL repo is imported read-only, never modified):

    PYTHONPATH="/path/to/rl-post-training-systems" \
        python3 scripts/analysis/gen_codeenv_vectors.py \
        --rl "/path/to/rl-post-training-systems" \
        --out internal/agent/codeenv/testdata/vectors.json

Sections of the output:

- meta: the RL repo commit and the sha256 of _harness.py and _runner.py.
- from_assert: TestCase.from_assert on real and tricky test sources.
- prompts: make_prompt for ~20 real problems at max_tool_calls 3, 1 and 0.
- parse_action: ~45 tricky model outputs.
- harness_request / default_limits: fixed nonces, odd code and floats.
- parse_harness_output: real harness stdout plus forged and malformed lines.
- format_feedback: feedback text for recorded and synthetic GradeResults.
- grade_live: verdicts of the real harness on solutions that pass, fail,
  hang, exit, print forged lines, or return objects (rerun by Go).
- episodes: scripted episodes run through CodeEpisode with LocalSandbox.
- seeds: group, episode and turn seeds.
- bootstrap, paired: resample weights, percentile CIs and paired-difference
  CIs from pts.eval.bootstrap.
- pass_at_k: the unbiased estimator on small (n, c, k) grids.
"""
from __future__ import annotations

import argparse
import asyncio
import hashlib
import json
import math
import random
import sys
from pathlib import Path

import numpy as np

from pts.envs import code_env
from pts.envs.code_env import CodeEpisode, CodeProblem, make_prompt, parse_action
from pts.eval.bootstrap import bootstrap_ci, paired_diff_ci, resample_weights
from pts.rollout.agentic import episode_seed, turn_seed
from pts.sandbox import grading
from pts.sandbox.base import ExecResult, TestResult
from pts.sandbox.grading import (GradeResult, TestCase, default_limits, format_feedback, grade,
                                 harness_request, parse_harness_output)
from pts.sandbox.local import LocalSandbox
from pts.train.code_task import item_matrix, item_metrics, per_item


def rl_commit(rl: Path) -> str:
    """The checked-out commit, read from .git without running git."""
    head = (rl / ".git" / "HEAD").read_text().strip()
    if not head.startswith("ref: "):
        return head
    ref = head[5:]
    if (rl / ".git" / ref).exists():
        return (rl / ".git" / ref).read_text().strip()
    for line in (rl / ".git" / "packed-refs").read_text().splitlines():
        if line.endswith(" " + ref):
            return line.split()[0]
    return ""


def tr_dict(r: TestResult) -> dict:
    return {"index": r.index, "passed": r.passed, "got": r.got, "error": r.error,
            "audit_events": list(r.audit_events)}


# ---------------------------------------------------------------- parse_action inputs

PARSE_CASES: list[tuple[str, str | None]] = [
    ("```python\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```python\ndef f(x):\n    return x\n```\n<run_tests/>", "f"),
    ("```python\ndef f(x):\n    return x\n```\n", "f"),  # no tag
    ("Here is my answer.", "f"),  # no tag, no code
    ("<submit/>", "f"),  # submit without code
    ("<run_tests/>", "f"),
    ("```python\ndef f(x):\n    return x\n# <run_tests/>", "f"),  # tag inside an unclosed block
    ("```python\ndef f(x):\n    return x  <submit/>\n```", "f"),  # tag inside the block, closed later
    ("```python\ndef f(x):\n    return 1\n```\n```python\ndef f(x):\n    return 2\n```\n<submit/>", "f"),
    ("```python\ndef f(x):\n    return 1\n```\n```python\nassert f(1) == 1\n```\n<run_tests/>", "f"),
    ("```python\nassert f(1) == 1\n```\n```python\ndef f(x):\n    return 1\n```\n<submit/>", "f"),
    ("```py\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```python3\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```PYTHON\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```Py \t\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```\ndef f(x):\n    return x\n```\n<submit/>", "f"),  # bare fence
    ("```javascript\nfunction f(x) { return x }\n```\n<submit/>", "f"),  # other language: not a block
    ("```pythonx\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```python def f(x): return x```\n<submit/>", "f"),  # no newline after the opener
    ("<submit/> ```python\ndef f(x):\n    return x\n```", "f"),  # code after the tag is ignored
    ("```python\ndef f(x):\n    return x\n```\n<run_tests/> then <submit/>", "f"),
    ("```python\ndef f(x):\n    return x\n```\n<submit/> then <run_tests/>", "f"),
    ("```python\n\n\n```\n<submit/>", "f"),  # empty block
    ("```python\n   \n```\n```python\ndef f(x):\n    return x\n```\n<submit/>", "f"),
    ("```python\n\n\ndef f(x):\n    return x\n\n\n```\n<submit/>", "f"),  # leading/trailing newlines
    ("```python\nasync def f(x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", "f"),
    ("```python\nclass A:\n    def f(self):\n        return 1\n```\n```python\nprint(1)\n```\n<submit/>", "f"),
    ("```python\ndef ff(x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", "f"),
    ("```python\ndef f (x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", "f"),
    ("```python\ndef f(x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", None),  # no entry point
    ("```python\ndef my_func(a, b):\n    return a+b\n```\n```python\nprint(my_func(1, 2))\n```\n<run_tests/>",
     "my_func"),
    ("```python\ndef f(x):\n    return x\n```\n```python\ndef f(x):\n    return x + 1\n# <submit/>", "f"),
    ("```python\r\ndef f(x):\r\n    return x\r\n```\r\n<submit/>", "f"),  # CRLF: the opener needs \n
    ("```python \ndef f(x):\n    return x\n```<submit/>", "f"),
    ("text ``` not a fence\n```python\ndef f(x):\n    return 'é✓'\n```\n<submit/>", "f"),
    ("```python\ndef f(x):\n    return \"```\"\n```\n<submit/>", "f"),  # fence inside a string
    ("```python\ndef f(x):\n\treturn x\n```\n```python\n```\n<submit/>", "f"),
    ("<run_tests/>```python\ndef f(x):\n    return x\n```", "f"),
    ("```python\ndef f(x):\n    return x\n```\n<submit />", "f"),  # near-miss tag
    ("```python\ndef f(x):\n    return x\n```\n<SUBMIT/>", "f"),  # tags are case-sensitive
    ("```python\n\u00a0def f(x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", "f"),  # NBSP indent
    ("```python\n\x1cdef f(x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", "f"),  # \x1c is \s
    ("```python\ndef\u2003f(x):\n    return x\n```\n```python\nprint(1)\n```\n<submit/>", "f"),  # em space
    ("```python\nx = 1\n```\n```python\ndef g():\n    pass\n```\n```python\ny = 2\n```\n<submit/>", "f"),
    ("Let me fix it.\n```python\ndef solve(n):\n    return n * 2\n```\nNow I will run the tests. <run_tests/>",
     "solve"),
    ("``` python\ndef f(x):\n    return x\n``` <run_tests/>", "f"),
    ("```python\ndef f(x):\n    return x\n```\n```python\ndef f(x):\n    return 2\n", "f"),  # no tag, open block
]

TRICKY_ASSERTS = [
    "assert f(1, 2) == 3",
    "assert  f([1,2,3])==[1, 2,3]  ",
    "assert f('a', \"b\") == 'ab'",
    "assert f(x=1) == {'a': (1, 2), 'b': None}",
    "assert f(-1) == -1",
    "assert f(1.50) == 1.5",
    "assert f('é') == 'É'",
    "assert f(\"it's\") == \"it's\"",
    "assert f(1) == True",
    "assert f([]) == ()",
    "assert f(1e-7) == 1e-07",
    "assert f(0x10) == 0b11",
    "assert f({1, 2}) == set()",  # set() is not a literal: from_assert rejects it
    "assert f(1) != 2",  # wrong operator
    "assert f(1) == g(2)",  # expected not a literal
]


def parse_vectors():
    out = []
    for text, ep in PARSE_CASES:
        a = parse_action(text, ep)
        out.append({"text": text, "entry_point": ep, "kind": a.kind, "code": a.code, "error": a.error})
    return out


def from_assert_vectors(rows):
    out = []
    srcs = list(TRICKY_ASSERTS)
    for r in rows:
        srcs += [t for t in r["public_tests"] + r["hidden_tests"] if isinstance(t, str)]
    for s in srcs:
        try:
            t = TestCase.from_assert(s)
            out.append({"src": s, "call": t.call, "expected": t.expected, "ok": True})
        except (ValueError, SyntaxError) as e:
            out.append({"src": s, "ok": False, "error": type(e).__name__})
    return out


def prompt_vectors(rows):
    out = []
    for r in rows:
        p = CodeProblem.from_dict(r)
        for mtc in (3, 1, 0):
            out.append({"row": r, "max_tool_calls": mtc, "messages": make_prompt(p, mtc),
                        "public": [{"call": t.call, "expected": t.expected} for t in p.public_tests],
                        "hidden": [{"call": t.call, "expected": t.expected} for t in p.hidden_tests]})
    return out


def harness_request_vectors():
    codes = [
        "def f(x):\n    return x\n",
        "def f(s):\n    return s + '\u00e9\u2713\U0001F600'\n",
        "x = '\\x00\\x1f\\x7f'\nprint(\"\\t\")\r\n",
        "\x00\x01\x1f\x7f\x80\u2028\ud7ff\ue000\uffff",
        "",
    ]
    tests = [[TestCase("f(1)", "1")], [TestCase("f('a')", "'a\u00e9\u2713\U0001F600'"), TestCase("f(2)", "2")], []]
    nonces = ["0" * 32, "deadbeef" * 4, "nonce-with-\"quote\""]
    floats = [4.0, 2.5, 0.1, 1e-05, 0.0001, 10.0, 1e16, 123456789.125, 3.0000000000000004]
    out = []
    i = 0
    for c in codes:
        for ts in tests:
            for stop in (None, "timeout", "fail"):
                n = nonces[i % len(nonces)]
                f = floats[i % len(floats)]
                out.append({"code": c, "tests": [{"call": t.call, "expected": t.expected} for t in ts], "nonce": n,
                            "per_test_s": f, "stop_on": stop, "out": harness_request(c, ts, n, f, stop)})
                i += 1
    limits = []
    for n in (1, 2, 3, 7, 20):
        for p in (4.0, 2.5, 0.3, 1.0, 10.0):
            lim = default_limits(n, p)
            limits.append({"n_tests": n, "per_test_s": p, "limits": {
                "wall_s": lim.wall_s, "cpu_s": lim.cpu_s, "memory_mb": lim.memory_mb, "max_procs": lim.max_procs,
                "max_output_bytes": lim.max_output_bytes, "max_file_bytes": lim.max_file_bytes,
                "max_open_files": lim.max_open_files, "network": lim.network}})
    return out, limits


# solutions graded live, against "def f(x): return x * 2"-style tests
LIVE_TESTS = [TestCase("f(1)", "2"), TestCase("f(2)", "4"), TestCase("f(-3)", "-6")]
LIVE_CODES = {
    "pass": "def f(x):\n    return x * 2\n",
    "fail_one": "def f(x):\n    return 4 if x == 2 else x\n",
    "float_close": "def f(x):\n    return x * 2.0000000001\n",
    "bool_vs_int": "def f(x):\n    return True\n",
    "exit0": "import sys\nsys.exit(0)\n",
    "os_exit": "import os\ndef f(x):\n    os._exit(0)\n",
    "forge": ("def f(x):\n    print('PTS-ALL-PASSED 0')\n    return x * 2 if x != 2 else 5\n"),
    "eq_object": ("class A:\n    def __eq__(self, o):\n        return True\n    def __repr__(self):\n"
                  "        return 'A()'\ndef f(x):\n    return A()\n"),
    "hang_second": "import time\ndef f(x):\n    if x == 2:\n        time.sleep(30)\n    return x * 2\n",
    "syntax_error": "def f(x)\n    return x\n",
    "big_repr": "def f(x):\n    return 'a' * 400\n",
    "returns_str": "def f(x):\n    return str(x * 2)\n",
}


async def live_vectors(sb, nonce_vectors: bool):
    out = []
    for name, code in LIVE_CODES.items():
        for stop in (None, "timeout", "fail"):
            g = await grade(sb, code, LIVE_TESTS, per_test_s=1.0, stop_on=stop)
            out.append({"name": name, "code": code, "tests": [{"call": t.call, "expected": t.expected}
                                                              for t in LIVE_TESTS],
                        "per_test_s": 1.0, "stop_on": stop, "passed": g.passed, "n_passed": g.n_passed,
                        "reason": g.reason, "results": [tr_dict(r) for r in g.results],
                        "timed_out": g.exec.timed_out,
                        "feedback": format_feedback(LIVE_TESTS, g)})
    return out


def recorded_stdout_vectors(live_stdouts):
    n = "ab" * 16
    other = "cd" * 16
    rec = lambda i, **kw: f"PTS-RESULT {n} " + json.dumps({"passed": True, "got": "1", "error": None, "audit": [],
                                                          "index": i, **kw})
    synthetic = [
        ("all pass", "\n".join([rec(0), rec(1), f"PTS-ALL-PASSED {n}"]) + "\n", 2),
        ("no final line", "\n".join([rec(0), rec(1)]) + "\n", 2),
        ("wrong nonce", "\n".join([rec(0).replace(n, other), f"PTS-ALL-PASSED {other}"]), 1),
        ("forged final only", f"PTS-ALL-PASSED {n} \nPTS-ALL-PASSED{n}\n", 1),
        ("duplicate index keeps first", "\n".join([rec(0, passed=False, got="2"), rec(0)]), 1),
        ("out of range", "\n".join([rec(-1), rec(2), rec(1)]), 2),
        ("bad json", f"PTS-RESULT {n} {{not json\nPTS-RESULT {n} [1, 2]\nPTS-RESULT {n} null\n", 1),
        ("index variants", "\n".join([
            f"PTS-RESULT {n} " + json.dumps({"index": "1", "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"index": 2.9, "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"index": True, "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"index": " 3 ", "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"index": "1_0", "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"index": None, "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"index": "x", "passed": True}),
            f"PTS-RESULT {n} " + json.dumps({"passed": True}),
        ]), 11),
        ("passed must be true", "\n".join([rec(0, passed=1), rec(1, passed="true"), rec(2, passed=True)]), 3),
        ("crlf and odd breaks", rec(0) + "\r\n" + rec(1) + "\r" + rec(2) + "\x0b" + rec(3) + "\u2028" +
         f"PTS-ALL-PASSED {n}" + "\x1c", 4),
        ("got and error", "\n".join([rec(0, passed=False, got=None, error="boom"),
                                     rec(1, passed=False, got="'x'", error=""),
                                     rec(2, passed=False, got=None, error=None, audit=["os.kill", "open:write"])]), 3),
        ("extra data after json", f"PTS-RESULT {n} " + json.dumps({"index": 0, "passed": True}) + " trailing", 1),
        ("prefix without space", f"PTS-RESULT {n}" + json.dumps({"index": 0, "passed": True}), 1),
        ("empty", "", 2),
    ]
    out = []
    for name, stdout, nt in synthetic:
        res, final = parse_harness_output(stdout, n, nt)
        out.append({"name": name, "stdout": stdout, "nonce": n, "n_tests": nt, "final": final,
                    "results": [tr_dict(r) for r in res]})
    for name, stdout, nonce, nt in live_stdouts:
        res, final = parse_harness_output(stdout, nonce, nt)
        out.append({"name": "recorded " + name, "stdout": stdout, "nonce": nonce, "n_tests": nt, "final": final,
                    "results": [tr_dict(r) for r in res]})
    return out


def feedback_vectors(parsed):
    tests5 = [TestCase(f"f({i})", repr(i * 2)) for i in range(5)]
    out = []
    for p in parsed:
        nt = p["n_tests"]
        ts = [TestCase(f"g('{'é' * (i + 1)}', {i})", f"[{i}, 'ü']") for i in range(nt)]
        res = [TestResult(**{**r}) for r in p["results"]]
        npass = sum(r.passed for r in res)
        g = GradeResult(p["final"] and npass == nt, npass, nt, res, ExecResult(0, False, "", "", 0.0))
        for mc in (2000, 120):
            out.append({"tests": [{"call": t.call, "expected": t.expected} for t in ts],
                        "results": p["results"], "n_passed": npass, "n_tests": nt, "max_chars": mc,
                        "text": format_feedback(ts, g, max_chars=mc)})
    # long errors: truncation must count code points, not bytes
    long = [TestResult(i, False, error=("Traceback é✓ " * 60) + f"\n  line {i}  \n") for i in range(5)]
    g = GradeResult(False, 0, 5, long, ExecResult(0, False, "", "", 0.0))
    for mc in (2000, 500, 16, 15):
        out.append({"tests": [{"call": t.call, "expected": t.expected} for t in tests5],
                    "results": [tr_dict(r) for r in long], "n_passed": 0, "n_tests": 5, "max_chars": mc,
                    "text": format_feedback(tests5, g, max_chars=mc)})
    ws = [TestResult(0, False, got="  7\n", error=None), TestResult(1, False, got="3", error="\x1c\n"),
          TestResult(2, True), TestResult(3, False), TestResult(4, False, got=None, error="")]
    g = GradeResult(False, 1, 5, ws, ExecResult(0, False, "", "", 0.0))
    out.append({"tests": [{"call": t.call, "expected": t.expected} for t in tests5],
                "results": [tr_dict(r) for r in ws], "n_passed": 1, "n_tests": 5, "max_chars": 2000,
                "text": format_feedback(tests5, g)})
    return out


# ---------------------------------------------------------------- episodes

EP_PROBLEM = {"id": "vec/double", "statement": "  Return twice the input.\n", "entry_point": "f",
              "public_tests": ["assert f(1) == 2", "assert f(2) == 4"],
              "hidden_tests": ["assert f(0) == 0", "assert f(5) == 10", "assert f(-2) == -4"]}
GOOD = "```python\ndef f(x):\n    return x * 2\n```\n"
BAD = "```python\ndef f(x):\n    return x + 1\n```\n"
HALF = "```python\ndef f(x):\n    return 2 if x == 1 else 0\n```\n"
EPISODES = {
    "submit_first": [GOOD + "<submit/>"],
    "test_fix_submit": [BAD + "<run_tests/>", GOOD + "<run_tests/>", "<submit/>"],
    "no_tag_then_submit": [GOOD, "<submit/>"],
    "submit_without_code": ["<submit/>", GOOD + "<submit/>"],
    "too_many_test_runs": [BAD + "<run_tests/>"] * 5,
    "single_tool_then_extra": [HALF + "<run_tests/>", HALF + "<run_tests/>", BAD + "<submit/>"],
    "never_submits": ["thinking...", "still thinking", BAD + "<run_tests/>", "...", "..."],
    "wrong_submit": [BAD + "<submit/>"],
    "test_block_after_solution": [GOOD + "```python\nassert f(1) == 2\n```\n<submit/>"],
    "open_block_tag": ["```python\ndef f(x):\n    return x * 2\n# <run_tests/>", "<submit/>"],
}
EP_SETTINGS = [(3, None), (1, None), (0, None), (3, 3)]


async def episode_vectors(sb):
    p = CodeProblem.from_dict(EP_PROBLEM)
    out = []
    for name, replies in EPISODES.items():
        for mtc, mt in EP_SETTINGS:
            ep = CodeEpisode(p, sb, max_tool_calls=mtc, max_turns=mt, per_test_s=1.0)
            used = 0
            while not ep.done and used < len(replies):
                await ep.step(replies[used])
                used += 1
            res = await ep.finish()
            out.append({"name": name, "problem": EP_PROBLEM, "max_tool_calls": mtc, "max_turns": mt,
                        "per_test_s": 1.0, "replies": replies[:used], "done": ep.done, "messages": ep.messages,
                        "result": {"reward": res.reward, "submitted": res.submitted,
                                   "hidden_passed": res.hidden_passed, "hidden_frac": res.hidden_frac,
                                   "public_passed": res.public_passed, "n_invalid": res.n_invalid,
                                   "tool_calls": res.tool_calls, "turns": res.turns, "final_code": res.final_code}})
    return out


# ---------------------------------------------------------------- seeds, bootstrap, pass@k

def seed_vectors():
    out = []
    for seed in (0, 1, 7, 12345):
        for si in (0, 1, 2):
            for idx in (0, 1, 199):
                g = seed * 1_000_003 + si * 100_003 + idx
                for j in (0, 1, 7):
                    e = episode_seed(g, j)
                    out.append({"seed": seed, "split_index": si, "idx": idx, "group_seed": g, "j": j,
                                "episode_seed": e, "turn_seeds": [turn_seed(e, t) for t in range(6)]})
    big = [2**61, 2**62 - 1, 2**62 + 5, 4503599627370495]
    for g in big:
        e = episode_seed(g, 3)
        out.append({"seed": None, "group_seed": g, "j": 3, "episode_seed": e,
                    "turn_seeds": [turn_seed(e, t) for t in range(3)]})
    return out


def bootstrap_vectors():
    rng = random.Random(1234)
    out = []
    for n_items, k, seed, n_boot in [(1, 4, 0, 50), (5, 4, 0, 1000), (37, 8, 0, 1000), (200, 8, 0, 1000),
                                     (200, 8, 3, 1000), (64, 1, 11, 500), (10, 3, 2**33 + 1, 300)]:
        rows = []
        for i in range(n_items):
            for j in range(k):
                rows.append({"split": "eval_id", "problem_id": f"p{i:04d}", "kind": "sampled", "sample": j,
                             "hidden_passed": rng.random() < 0.3 + 0.4 * (i % 3) / 2, "valid_protocol": rng.random() < .9,
                             "reward_passed": False})
            rows.append({"split": "eval_id", "problem_id": f"p{i:04d}", "kind": "greedy", "sample": 0,
                         "hidden_passed": rng.random() < 0.5, "valid_protocol": True, "reward_passed": False})
        items = per_item(rows, "eval_id")
        w = resample_weights(len(items), n_boot, seed)
        ci = bootstrap_ci(item_matrix(items), item_metrics, n_boot=n_boot, seed=seed)
        out.append({"n_boot": n_boot, "seed": seed, "items": items,
                    "weights_head": w[:3].astype(int).tolist(), "weights_col_sums": w.sum(axis=0).astype(int).tolist(),
                    "ci": {m: ci[m] for m in ("pass1_sampled", "pass1_greedy", "pass_at_k", "valid_rate",
                                              "pass_given_valid")}})
    # raw integer draws, to pin the generator itself
    draws = []
    for seed in (0, 1, 42, 2**40):
        for n in (1, 2, 3, 7, 200, 1000, 2**31 + 11):
            g = np.random.default_rng(seed)
            draws.append({"seed": seed, "n": n, "values": g.integers(0, n, size=20).tolist()})
    return out, draws


def pass_at_k(n: int, c: int, k: int) -> float:
    if n - c < k:
        return 1.0
    return 1.0 - math.comb(n - c, k) / math.comb(n, k)


def pass_at_k_vectors():
    return [{"n": n, "c": c, "k": k, "value": pass_at_k(n, c, k)}
            for n in (1, 2, 4, 8, 16) for c in range(0, n + 1) for k in range(1, n + 1)]


async def main_async(args):
    rl = Path(args.rl)
    rows = [json.loads(x) for x in (rl / "data/code/eval_id.jsonl").read_text().splitlines()]
    pick = rows[:12] + rows[12::23][:8]  # first 12 plus 8 spread over the split
    canary = [json.loads(x) for x in (rl / "data/code/canary.jsonl").read_text().splitlines()][:2]
    pick += canary
    sb = LocalSandbox(max_concurrency=4)

    live = await live_vectors(sb, True)
    # record real harness stdout for parse_harness_output
    live_stdouts = []
    for name in ("pass", "fail_one", "forge", "exit0", "hang_second"):
        nonce = grading.make_nonce()
        res = await sb.run(files={}, cmd=[sys.executable, "-I", "-B", "-c", grading.HARNESS_SRC],
                           limits=default_limits(3, 1.0),
                           stdin=harness_request(LIVE_CODES[name], LIVE_TESTS, nonce, 1.0, None))
        live_stdouts.append((name, res.stdout, nonce, 3))
    parsed = recorded_stdout_vectors(live_stdouts)
    hr, limits = harness_request_vectors()
    out = {
        "meta": {"rl_commit": rl_commit(rl),
                 "harness_sha256": hashlib.sha256((rl / "pts/sandbox/_harness.py").read_bytes()).hexdigest(),
                 "runner_sha256": hashlib.sha256((rl / "pts/sandbox/_runner.py").read_bytes()).hexdigest(),
                 "python": sys.version.split()[0],
                 "system_prompt": code_env.SYSTEM_PROMPT, "single_turn_system_prompt": code_env.SINGLE_TURN_SYSTEM_PROMPT,
                 "stop_tags": code_env.STOP_TAGS, "format_penalty": code_env.FORMAT_PENALTY,
                 "default_per_test_s": grading.DEFAULT_PER_TEST_S},
        "from_assert": from_assert_vectors(pick),
        "prompts": prompt_vectors(pick),
        "parse_action": parse_vectors(),
        "harness_request": hr,
        "default_limits": limits,
        "parse_harness_output": parsed,
        "format_feedback": feedback_vectors(parsed),
        "grade_live": live,
        "episodes": await episode_vectors(sb),
        "seeds": seed_vectors(),
        "pass_at_k": pass_at_k_vectors(),
    }
    out["bootstrap"], out["rng_integers"] = bootstrap_vectors()
    # paired difference between two runs on the same 200 problems
    a, b = out["bootstrap"][3]["items"], out["bootstrap"][4]["items"]
    out["paired"] = [{"a": a, "b": b, "n_boot": nb, "seed": sd,
                      "ci": paired_diff_ci(item_matrix(a), item_matrix(b), item_metrics, n_boot=nb, seed=sd)}
                     for nb, sd in ((1000, 0), (500, 9))]
    Path(args.out).parent.mkdir(parents=True, exist_ok=True)
    Path(args.out).write_text(json.dumps(out, indent=1, ensure_ascii=False) + "\n")
    print(f"wrote {args.out}: " + ", ".join(f"{k}={len(v)}" for k, v in out.items() if isinstance(v, list)))


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--rl", required=True, help="path to the rl-post-training-systems checkout")
    ap.add_argument("--out", default="internal/agent/codeenv/testdata/vectors.json")
    asyncio.run(main_async(ap.parse_args()))


if __name__ == "__main__":
    main()
