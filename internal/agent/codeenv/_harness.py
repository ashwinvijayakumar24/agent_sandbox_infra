"""Trusted grading harness. Its SOURCE TEXT is sent to the sandbox; it is not imported.

The grader runs ``python -I -B -c <this file's text>`` inside the sandbox and sends a
JSON request on stdin: the solution code, the tests (call expression + expected
literal), a random nonce, the runner source, and a per-test timeout. Nothing secret is
ever written to disk or put on a command line, so the solution cannot read it from the
working directory, from ``ps``, or from ``/proc/<pid>/cmdline``.

For each test the harness starts a fresh runner process (see ``_runner.py``) that
loads the solution and evaluates ONE call expression. The runner gets the call but
never the expected value, and sends back ``repr(value)`` on a private pipe. The harness
parses that repr with ``ast.literal_eval`` (plain literals only, so an object whose
``__eq__`` always returns True cannot exist here) and compares it with the expected
value itself. The harness never imports or executes the solution.

Output, on the harness's own stdout (which no runner can write to):

    PTS-RESULT <nonce> {"index": i, "passed": ..., "got": ..., "error": ..., "audit": [...]}
    ...
    PTS-ALL-PASSED <nonce>            <- only if every test passed

The grader counts a test as passed only if its nonce-stamped record says so, and the
whole run only if the final nonce line is present. ``sys.exit(0)``, ``os._exit(0)``,
fake "OK" lines, or killing the harness all lead to missing records, which mean fail.
"""
import ast
import json
import math
import os
import select
import subprocess
import sys
import time

MAX_RESULT_BYTES = 1_000_000
MAX_GOT_CHARS = 300
MAX_ERR_CHARS = 1500


def values_equal(a, b):
    """Python equality on plain literals, with a float tolerance."""
    if isinstance(a, bool) or isinstance(b, bool):
        return type(a) is type(b) and a == b
    if isinstance(a, (int, float)) and isinstance(b, (int, float)):
        if isinstance(a, float) or isinstance(b, float):
            if math.isnan(a) or math.isnan(b):
                return math.isnan(a) and math.isnan(b)
            return math.isclose(a, b, rel_tol=1e-6, abs_tol=1e-9)
        return a == b
    if type(a) is not type(b):
        return False
    if isinstance(a, (list, tuple)):
        return len(a) == len(b) and all(values_equal(x, y) for x, y in zip(a, b))
    if isinstance(a, dict):
        return a.keys() == b.keys() and all(values_equal(a[k], b[k]) for k in a)
    return a == b


def run_one(code, call, timeout, runner_src):
    """Run one test in a fresh process. Returns (payload dict or None, error string)."""
    r, w = os.pipe()
    try:
        proc = subprocess.Popen(
            [sys.executable, "-I", "-B", "-c", runner_src, str(w)],
            stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            pass_fds=(w,), close_fds=True,
        )
    except OSError as e:
        os.close(r)
        os.close(w)
        return None, f"could not start the test process: {e}"
    os.close(w)
    try:
        proc.stdin.write(json.dumps({"code": code, "call": call}).encode())
        proc.stdin.close()
    except (BrokenPipeError, OSError):
        pass

    data = bytearray()
    deadline = time.monotonic() + timeout
    timed_out = False
    os.set_blocking(r, False)
    while True:
        left = deadline - time.monotonic()
        if left <= 0:
            timed_out = True
            break
        ready, _, _ = select.select([r], [], [], min(left, 0.05))
        if ready:
            try:
                chunk = os.read(r, 65536)
            except BlockingIOError:
                chunk = None
            if chunk == b"":
                break  # EOF: the runner and anything it forked closed the pipe
            if chunk:
                data += chunk
                if len(data) > MAX_RESULT_BYTES:
                    break
        elif proc.poll() is not None:
            break  # runner exited but a forked child may still hold the pipe open
    if proc.poll() is None:
        proc.kill()  # orphans it forked are killed by the sandbox's process-group kill
    proc.wait()
    os.close(r)

    if timed_out:
        return None, f"timed out after {timeout:.1f}s"
    if not data:
        return None, f"no result: the test process exited with code {proc.returncode} before reporting"
    try:
        payload = json.loads(data.decode())
        if not isinstance(payload, dict):
            raise ValueError("not an object")
    except (ValueError, UnicodeDecodeError):
        return None, "malformed result from the test process"
    return payload, ""


def judge(payload, err, expected_src):
    rec = {"passed": False, "got": None, "error": None, "audit": []}
    if payload is None:
        rec["error"] = err
        return rec
    audit = payload.get("audit")
    if isinstance(audit, list):
        rec["audit"] = [str(a)[:60] for a in audit[:50]]
    if "error" in payload:
        rec["error"] = str(payload["error"])[-MAX_ERR_CHARS:]
        return rec
    got_src = payload.get("repr")
    if not isinstance(got_src, str) or payload.get("truncated"):
        rec["error"] = "result too large or missing"
        return rec
    rec["got"] = got_src[:MAX_GOT_CHARS]
    try:
        got = ast.literal_eval(got_src)
    except (ValueError, SyntaxError, TypeError, MemoryError, RecursionError):
        rec["error"] = "returned value is not a plain literal (int, str, list, dict, ...)"
        return rec
    try:
        expected = ast.literal_eval(expected_src)
        rec["passed"] = bool(values_equal(got, expected))
    except (ValueError, SyntaxError, TypeError, MemoryError, RecursionError) as e:
        rec["error"] = f"harness could not compare: {type(e).__name__}"
    return rec


def main():
    req = json.loads(sys.stdin.read())
    nonce = req["nonce"]
    tests = req["tests"]
    # stop_on: None runs every test; "timeout" stops after the first test that times out;
    # "fail" stops after the first failure of any kind. The remaining tests are reported
    # as failed ("skipped"), so a stopped run can never pass. A hanging program otherwise
    # holds its sandbox slot for (tests x per-test timeout), which cut throughput 6x in
    # the M5 benchmark with 5% hanging programs.
    stop_on = req.get("stop_on")
    all_passed = bool(tests)
    stopped_at = None
    for i, t in enumerate(tests):
        if stopped_at is not None:
            rec = {"passed": False, "got": None, "audit": [], "index": i,
                   "error": f"skipped: grading stopped after test {stopped_at}"}
        else:
            payload, err = run_one(req["code"], t["call"], float(req["timeout_per_test"]), req["runner_src"])
            rec = judge(payload, err, t["expected"])
            rec["index"] = i
            if not rec["passed"] and (stop_on == "fail" or
                                      (stop_on == "timeout" and str(err).startswith("timed out"))):
                stopped_at = i
        all_passed = all_passed and rec["passed"]
        sys.stdout.write(f"PTS-RESULT {nonce} {json.dumps(rec)}\n")
        sys.stdout.flush()
    if all_passed:
        sys.stdout.write(f"PTS-ALL-PASSED {nonce}\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
