"""Print one trace step's command input and its current output (for debugging replay mismatches).

    python show_step.py TRACES EPISODE_ID STEP PYTHON
"""
import gzip
import json
import os
import subprocess
import sys
import tempfile

traces, eid, k, python = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
op = gzip.open if traces.endswith(".gz") else open
with op(traces, "rt") as f:
    ep = next(e for e in map(json.loads, f) if e["id"] == eid)
st = ep["steps"][k]
run = st["run"]
print("RECORDED OBS", json.dumps(st["obs"]))
print("CMD", run["cmd"][:3], "files", list((run.get("files") or {}).keys()), "limits", run.get("limits"))
stdin = run.get("stdin") or ""
try:
    print("STDIN code head:\n" + json.loads(stdin).get("code", "")[:1500])
except Exception:
    print("STDIN head:", stdin[:500])
cmd = [python] + run["cmd"][1:]
with tempfile.TemporaryDirectory() as wd:
    r = subprocess.run(cmd, input=stdin, capture_output=True, text=True, cwd=wd)
print("EXIT", r.returncode, "STDOUT len", len(r.stdout))
print(r.stdout[:3000])
print("STDERR", r.stderr[:500])
