"""Record replayable traces from the RL repo's multi-turn code episodes.

Runs the RL repo's own episode code (``pts.rollout.agentic.run_code_episode``)
with a vLLM server on one GPU, wrapping its ``LocalSandbox`` in one
``RecordingSandbox`` per episode. The RL repo is imported, never modified: put a
checkout of it on PYTHONPATH.

    python -m asi_sandbox.record_rl --config $RL/configs/code_multi.yaml \\
        --out $OUT --problems 250 --samples 8

Outputs in ``--out``: ``traces.jsonl.gz`` (one episode per line, appended and
flushed per problem, so a preempted job resumes) and ``summary.json``.
"""
from __future__ import annotations

import argparse
import asyncio
import gzip
import json
import subprocess
import time
import traceback
from pathlib import Path

from .recording import RecordingSandbox


def _git_sha(path: Path) -> str:
    try:
        return subprocess.check_output(["git", "-C", str(path), "rev-parse", "HEAD"], text=True).strip()
    except Exception:
        return "unknown"


def _done_ids(path: Path) -> set[str]:
    done: set[str] = set()
    if not path.exists():
        return done
    try:
        with gzip.open(path, "rt") as f:
            for line in f:
                if line.strip():
                    done.add(json.loads(line)["task_id"])
    except (EOFError, OSError):
        pass  # a truncated tail from a preempted job; the problem is rerun
    return done


async def run(cfg: dict, out: Path, problems: int, samples: int, max_groups: int, split: str) -> dict:
    import pts
    from transformers import AutoTokenizer

    from pts.data import canary_ids, load_split
    from pts.envs.code_env import CodeProblem
    from pts.rollout.agentic import ChatTurns, episode_seed, run_code_episode
    from pts.rollout.http_engine import HTTPEngine
    from pts.rollout.server import start_server, stop_server, wait_ready
    from pts.sandbox.local import LocalSandbox
    from pts.train import code_task as ct
    from pts.train.grpo_async import free_port
    from pts.train.grpo_sync import resolve_model

    out.mkdir(parents=True, exist_ok=True)
    rl_root = Path(pts.__file__).resolve().parents[1]
    rl_sha = _git_sha(rl_root)
    drop = canary_ids()
    rows = [r for r in load_split("code", split) if r["id"] not in drop][:problems]
    trace_path = out / "traces.jsonl.gz"
    done = _done_ids(trace_path)
    todo = [r for r in rows if r["id"] not in done]
    print(f"{len(rows)} problems, {len(done)} done, {len(todo)} to record", flush=True)

    ep_kw = ct.episode_kwargs(cfg["agentic"], cfg["sandbox"], cfg["server"]["max_model_len"])
    model_path = resolve_model(cfg["model"])
    tok = AutoTokenizer.from_pretrained(model_path)
    chat = ChatTurns(tok)
    inner = LocalSandbox(max_concurrency=cfg["sandbox"]["concurrency"])
    temperature = float(cfg["grpo"]["temperature"])
    source = f"rl-post-training-systems@{rl_sha[:12]}:{Path(str(model_path)).name}"
    port = free_port()
    proc = start_server(str(model_path), gpu=0, port=port, log_path=out / "server.log",
                        gpu_memory_utilization=0.85, max_model_len=cfg["server"]["max_model_len"], seed=cfg["seed"])
    engine = None
    failures: list[str] = []
    stats = {"episodes": 0, "steps": 0, "empty_episodes": 0, "hidden_passed": 0, "model_s": 0.0, "sandbox_s": 0.0}
    t0 = time.perf_counter()
    try:
        wait_ready(port, proc)
        engine = HTTPEngine(port, tok, max_concurrency=max_groups * samples)
        sem = asyncio.Semaphore(max_groups)
        f = gzip.open(trace_path, "at")

        async def one(idx: int, row: dict) -> None:
            try:
                await _one(idx, row)
            except Exception:
                failures.append(row["id"])
                print(f"problem {row['id']} failed:\n{traceback.format_exc()}", flush=True)
                if len(failures) >= 5:
                    raise

        async def _one(idx: int, row: dict) -> None:
            problem = CodeProblem.from_dict(row)
            group_seed = cfg["seed"] * 1_000_003 + idx
            async with sem:
                recs = [RecordingSandbox(inner) for _ in range(samples)]
                trajs = await asyncio.gather(*(
                    run_code_episode(engine, problem, recs[j], chat, seed=episode_seed(group_seed, j),
                                     temperature=temperature, group_id=row["id"], **ep_kw)
                    for j in range(samples)))
            lines = []
            for j, (rec, t) in enumerate(zip(recs, trajs)):
                info = t.info
                meta = {k: info.get(k) for k in ("n_turns", "tool_calls", "gen_s", "tool_wait_s", "episode_s",
                                                  "finish_reason", "turn_tokens", "submitted", "hidden_passed")}
                ep = rec.episode(f"{row['id']}#{j}", row["id"], cls="short", source=source, reward=t.reward,
                                 meta=meta)
                lines.append(json.dumps(ep))
                stats["episodes"] += 1
                stats["steps"] += len(ep["steps"])
                stats["empty_episodes"] += int(not ep["steps"])
                stats["hidden_passed"] += int(bool(info.get("hidden_passed")))
                stats["model_s"] += float(info.get("gen_s") or 0.0)
                stats["sandbox_s"] += sum(s["obs"]["wall_s"] for s in ep["steps"])
            f.write("\n".join(lines) + "\n")
            f.flush()
            if stats["episodes"] % (samples * 25) == 0:
                el = time.perf_counter() - t0
                print(f"{stats['episodes']} episodes in {el:.0f}s", flush=True)

        try:
            await asyncio.gather(*(one(i, r) for i, r in enumerate(rows) if r["id"] not in done))
        finally:
            f.close()
    finally:
        if engine is not None:
            await engine.close()
        stop_server(proc)
        await inner.close()
    wall = time.perf_counter() - t0
    summary = {**stats, "failed_problems": failures, "wall_s": wall, "problems": len(rows), "samples": samples, "split": split,
               "source": source, "rl_sha": rl_sha, "model": str(model_path), "episode_kwargs": ep_kw,
               "temperature": temperature, "sandbox_capabilities": sorted(inner.capabilities)}
    (out / "summary.json").write_text(json.dumps(summary, indent=1) + "\n")
    print(json.dumps(summary, indent=1), flush=True)
    return summary


def main(argv=None) -> None:
    from pts.config import load_config
    from pts.train.grpo_async import DEFAULTS

    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--config", required=True, help="the RL repo's code_*.yaml")
    p.add_argument("--out", required=True)
    p.add_argument("--set", action="append", default=[], dest="sets")
    p.add_argument("--problems", type=int, default=250)
    p.add_argument("--samples", type=int, default=8)
    p.add_argument("--max-groups", type=int, default=32)
    p.add_argument("--split", default="train")
    a = p.parse_args(argv)
    import faulthandler
    import sys
    faulthandler.enable()
    faulthandler.dump_traceback_later(900, repeat=True, file=sys.stderr)
    cfg = load_config({**DEFAULTS, "task": "code"}, a.config, a.sets)
    asyncio.run(run(cfg, Path(a.out), a.problems, a.samples, a.max_groups, a.split))


if __name__ == "__main__":
    main()
