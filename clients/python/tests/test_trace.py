import asyncio
import json
from dataclasses import dataclass
from pathlib import Path

from asi_sandbox import RecordingSandbox, sha
from asi_sandbox.trace import TRACE_VERSION

VECTORS = Path(__file__).resolve().parents[3] / "testdata" / "hash_vectors.json"


def test_hash_vectors_match_go():
    for v in json.loads(VECTORS.read_text()):
        assert sha(v["text"]) == v["sha"], v["text"]


@dataclass
class Res:
    exit_code: int | None
    timed_out: bool
    stdout: str
    stderr: str
    wall_s: float


@dataclass
class Lim:
    wall_s: float = 1.0


class Inner:
    capabilities = {"wall_timeout"}

    async def run(self, files, cmd, limits, stdin=None):
        await asyncio.sleep(0.01)
        return Res(0, False, "ok " + cmd[-1], "", 0.01)


def test_groups_and_latency():
    t = [0.0]

    def clock():
        return t[0]

    async def go():
        rec = RecordingSandbox(Inner(), clock=clock)
        t[0] = 2.0  # the model "thinks" for 2 s
        await rec.run({}, ["a"], Lim())
        t[0] = 5.0
        await asyncio.gather(rec.run({}, ["b"], Lim()), rec.run({}, ["c"], Lim()))
        return rec

    rec = asyncio.run(go())
    ep = rec.episode("e1", "t1", reward=1.0)
    groups = [s["group"] for s in ep["steps"]]
    assert groups == [0, 1, 1]
    assert ep["steps"][0]["model_latency_s"] == 2.0
    assert ep["steps"][1]["model_latency_s"] == 3.0
    assert ep["steps"][2]["model_latency_s"] == 0.0
    assert ep["steps"][0]["run"]["limits"] == {"wall_s": 1.0}
    assert ep["v"] == TRACE_VERSION and "_start" not in ep["steps"][0]
