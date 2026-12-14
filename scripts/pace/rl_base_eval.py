"""M5 eval-match, RL side: the frozen RL repo's own held-out eval of the base model.

The RL repo evaluates "base" at the end of `pts.train.grpo_async` with
`code_task.evaluate_checkpoint`. Running the whole trainer just for that failed
on PACE (job 17126677: its vLLM server was shut down during the first training
rollouts, with no cause in either log), and training is not what is being
compared. This driver makes the same calls the trainer makes for "base", with
the same config, and nothing else: the RL repo's config loader, vLLM launcher
(`start_server`), `HTTPEngine`, `LocalSandbox`, `ChatTurns`, episode settings,
and `evaluate_checkpoint`. It changes no RL code; it only imports it.

Only the `eval_id` split is evaluated, the split asi-eval runs.
Output: <out>/eval_code/base/per_item_eval_id.jsonl (and metrics.json).

Usage (on a GPU node, with the RL checkout on sys.path):
  python rl_base_eval.py --rl <frozen RL checkout> --out <dir> [--gpu 0]
"""
import argparse
import asyncio
import json
import sys
import time
from pathlib import Path


def main() -> None:
    p = argparse.ArgumentParser()
    p.add_argument("--rl", required=True)
    p.add_argument("--out", required=True)
    p.add_argument("--config", default="configs/code_multi.yaml")
    p.add_argument("--gpu", type=int, default=0)
    p.add_argument("--sandbox-concurrency", type=int, default=24)
    args = p.parse_args()
    rl = Path(args.rl).resolve()
    sys.path.insert(0, str(rl))
    import os
    os.chdir(rl)

    from transformers import AutoTokenizer
    from pts.config import load_config
    from pts.rollout.agentic import ChatTurns
    from pts.rollout.http_engine import HTTPEngine
    from pts.rollout.server import start_server, stop_server, wait_ready
    from pts.sandbox.local import LocalSandbox
    from pts.train import code_task as ct
    from pts.train.grpo_async import DEFAULTS, free_port
    from pts.train.grpo_sync import resolve_model

    # sandbox.concurrency is a resource setting, not part of the protocol: the
    # config's 48 is sized for 12 sandbox cores; on this job's 8 cores 24 at
    # once matches the asi side (worker capacity 24), so per-test timeouts
    # (4 s) see the same CPU contention on both sides.
    cfg = load_config(DEFAULTS, args.config, ["seed=0", "data.pass_rate_file=null",
                                              f"sandbox.concurrency={args.sandbox_concurrency}"])
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    sets = ct.load_eval_sets(cfg["eval"]["limit"], cfg["eval"]["canaries"])
    sets = {"eval_id": sets["eval_id"]}
    problems = ct.problem_map(sets)
    ep_kw = ct.episode_kwargs(cfg["agentic"], cfg["sandbox"], cfg["server"]["max_model_len"])
    path = resolve_model(cfg["model"])
    tok = AutoTokenizer.from_pretrained(path)
    g = cfg["grpo"]
    meta = {"rl_dir": str(rl), "config": args.config, "model_path": str(path), "episode_kwargs": ep_kw,
            "eval": cfg["eval"], "n_problems": len(sets["eval_id"]), "server": cfg["server"]}
    (out / "driver.json").write_text(json.dumps(meta, indent=1, default=str))
    print("rl_base_eval:", json.dumps(meta, default=str), flush=True)

    port = free_port()
    # gpu is an index into the job's visible GPUs, as in the trainer (it uses 1 + i)
    proc = start_server(str(path), gpu=args.gpu, port=port, log_path=out / "server0.log",
                        gpu_memory_utilization=cfg["server"]["gpu_memory_utilization"],
                        max_model_len=cfg["server"]["max_model_len"], seed=cfg["seed"],
                        extra=list(cfg["server"].get("extra_args") or []))
    try:
        wait_ready(port, proc)
        engine = HTTPEngine(port, tok, max_concurrency=cfg["async"]["max_inflight_per_engine"] * g["num_generations"])
        sandbox = LocalSandbox(max_concurrency=cfg["sandbox"]["concurrency"])
        chat = ChatTurns(tok)
        t0 = time.perf_counter()
        res = asyncio.run(ct.evaluate_checkpoint(engine, "base", out, sets, problems, sandbox, chat, ep_kw,
                                                 cfg["agentic"]["reward_mode"], cfg["eval"], seed=cfg["seed"]))
        print("eval base", round(time.perf_counter() - t0, 1), "s",
              json.dumps({m: res["metrics"]["splits"]["eval_id"][m]
                          for m in ("pass1_greedy", "pass1_sampled", "pass_at_k", "valid_rate")}), flush=True)
    finally:
        stop_server(proc)


if __name__ == "__main__":
    main()
