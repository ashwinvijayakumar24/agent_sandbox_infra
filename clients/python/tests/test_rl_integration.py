"""End-to-end trace fidelity on CPU: record scripted RL-repo episodes through
RecordingSandbox, then replay them with the Go asi-replay binary and require
zero mismatches. Skipped unless the RL repo (pts) is importable and
bin/asi-replay exists (``make build``)."""
import asyncio
import json
import subprocess
import sys
from pathlib import Path

import pytest

pts = pytest.importorskip("pts")
from pts.envs.code_env import RUN_TAG, SUBMIT_TAG, CodeProblem, TestCase  # noqa: E402
from pts.rollout.agentic import ChatTurns, run_code_episode  # noqa: E402
from pts.sandbox.local import LocalSandbox  # noqa: E402
from pts.testing.fake_chat import FakeChatTokenizer, ScriptedChatEngine  # noqa: E402

from asi_sandbox import RecordingSandbox  # noqa: E402

ROOT = Path(__file__).resolve().parents[3]
REPLAY = ROOT / "bin" / "asi-replay"

PROBLEM = CodeProblem(
    id="add", statement="Return the sum of two integers.", entry_point="add",
    public_tests=[TestCase("add(1, 2)", "3")],
    hidden_tests=[TestCase("add(2, 3)", "5"), TestCase("add(-4, 10)", "6")],
)
WRONG = "```python\ndef add(a, b):\n    return a - b\n```\n"
RIGHT = "```python\ndef add(a, b):\n    return a + b\n```\n"
LOOP = "```python\ndef add(a, b):\n    while True:\n        pass\n```\n"
EP = dict(max_turns=5, max_tool_calls=3, max_tokens_per_turn=256, per_test_s=1.0)


def script(replies):
    def policy(prefix, seed):
        t = prefix.count("<|start_header_id|>assistant<|end_header_id|>") - 1
        return replies[min(t, len(replies) - 1)]
    return policy


@pytest.mark.skipif(not REPLAY.exists(), reason="run `make build` first")
def test_record_then_go_replay(tmp_path):
    scripts = [[WRONG + RUN_TAG, RIGHT + RUN_TAG, SUBMIT_TAG], [RIGHT + SUBMIT_TAG], [LOOP + RUN_TAG, RIGHT + SUBMIT_TAG]]

    async def go():
        inner, tok = LocalSandbox(), FakeChatTokenizer()
        eps = []
        for i, replies in enumerate(scripts):
            rec = RecordingSandbox(inner)
            t = await run_code_episode(ScriptedChatEngine(tok, script(replies)), PROBLEM, rec, ChatTurns(tok), seed=i, **EP)
            eps.append(rec.episode(f"add#{i}", "add", source="test", reward=t.reward))
        await inner.close()
        return eps

    eps = asyncio.run(go())
    assert all(e["steps"] for e in eps)
    assert any(len({s["group"] for s in e["steps"]}) < len(e["steps"]) for e in eps), "submit grades concurrently"
    trace = tmp_path / "t.jsonl"
    trace.write_text("".join(json.dumps(e) + "\n" for e in eps))
    out = subprocess.run([str(REPLAY), "--traces", str(trace), "--python", sys.executable, "--runs", "",
                          "--concurrency", "2"], capture_output=True, text=True)
    rep = json.loads(out.stdout[: out.stdout.rindex("}") + 1])
    assert rep["errors"] == 0 and rep["compared_steps"] > 0, out.stdout + out.stderr
    assert rep["mismatches"] == 0, out.stdout
