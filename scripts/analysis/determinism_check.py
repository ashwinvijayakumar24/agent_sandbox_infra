"""Rerun chosen trace steps several times and report which are nondeterministic.

A replay mismatch means one of two things: the sandbox behaved differently,
or the step's own output changes from run to run (a timing value printed by a
test, an object address, set ordering under hash randomization). This script
separates the two: it runs each mismatched step N times directly with
subprocess (no sandbox in the way) and counts distinct normalized hashes. A
step with more than one hash is nondeterministic on its own.

    python determinism_check.py TRACES EPISODES_JSONL PYTHON [N] [OUT_DIR]

EPISODES_JSONL is raw/episodes.jsonl from an asi-replay run folder.
"""
import gzip
import json
import os
import subprocess
import sys
import tempfile

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "..", "clients", "python"))
from asi_sandbox.trace import normalize, sha  # noqa: E402


def load(path):
    op = gzip.open if path.endswith(".gz") else open
    with op(path, "rt") as f:
        return {e["id"]: e for e in map(json.loads, f) if True}


def main():
    traces, eps_path, python = sys.argv[1], sys.argv[2], sys.argv[3]
    n = int(sys.argv[4]) if len(sys.argv) > 4 else 5
    out_dir = sys.argv[5] if len(sys.argv) > 5 else None
    recorded = load(traces)
    targets = []
    with open(eps_path) as f:
        for line in f:
            e = json.loads(line)
            for s in e["Steps"] or []:
                if s.get("Compared") and not s.get("Match"):
                    targets.append((e["ID"], s["Step"]))
    report = []
    for eid, k in targets:
        step = recorded[eid]["steps"][k]
        run = step["run"]
        cmd = [python if os.path.basename(run["cmd"][0]).startswith("python") else run["cmd"][0]] + run["cmd"][1:]
        hashes, outs = [], []
        for _ in range(n):
            with tempfile.TemporaryDirectory() as wd:
                for rel, body in (run.get("files") or {}).items():
                    p = os.path.join(wd, rel)
                    os.makedirs(os.path.dirname(p), exist_ok=True)
                    with open(p, "w") as fh:
                        fh.write(body)
                r = subprocess.run(cmd, input=run.get("stdin") or "", capture_output=True, text=True, cwd=wd,
                                   timeout=float((run.get("limits") or {}).get("wall_s") or 60) + 5)
                hashes.append(sha(r.stdout))
                outs.append(normalize(r.stdout))
        distinct = len(set(hashes))
        rec_seen = step["obs"]["stdout_sha"] in hashes
        report.append({"episode": eid, "step": k, "distinct_hashes": distinct, "recorded_hash_reproduced": rec_seen})
        if out_dir and distinct > 1:
            os.makedirs(out_dir, exist_ok=True)
            a, b = outs[0], next(o for o in outs if sha(o) != sha(outs[0]))
            with open(os.path.join(out_dir, f"{eid.replace('/', '_')}_{k}.txt"), "w") as fh:
                fh.write("=== run A ===\n" + a + "\n=== run B ===\n" + b)
    nondet = sum(1 for r in report if r["distinct_hashes"] > 1)
    print(json.dumps({"steps_checked": len(report), "nondeterministic": nondet,
                      "deterministic_but_different": len(report) - nondet, "steps": report}, indent=1))


if __name__ == "__main__":
    main()
