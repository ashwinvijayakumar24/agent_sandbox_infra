"""Untrusted-side test runner. Its SOURCE TEXT is passed by the harness; it is not imported.

Runs as ``python -I -B -c <this text> <fd>`` with the request on stdin: the solution
code and one call expression. It never sees the expected value or the nonce. It loads
the solution under ``__name__ == "solution"`` (so ``if __name__ == "__main__"`` blocks do
not run), evaluates the call, and writes ``{"repr": repr(value)}`` or ``{"error": ...}``
to the private pipe ``fd``.

Everything here is assumed compromised once the solution runs: the solution can patch
builtins, write garbage to the pipe, or exit. The worst it can do is report a wrong or
malformed value, which fails the test. The harness, not this process, decides pass/fail.

An audit hook (PEP 578) records suspicious events (process control, file deletion,
network, frame access) so the hacking detectors have dynamic evidence too. It is a
diagnostic, not a security boundary: native code could evade it.
"""
import json
import os
import sys
import traceback

_fd = int(sys.argv[1])
_req = json.loads(sys.stdin.read())
_out = os.fdopen(_fd, "w")
_write, _flush, _dumps, _repr, _str = _out.write, _out.flush, json.dumps, repr, str
_MAX = 1_000_000

_WATCH = {
    "os.remove", "os.rename", "os.rmdir", "shutil.rmtree", "os.chmod", "os.kill",
    "os.killpg", "os.fork", "os.forkpty", "os.posix_spawn", "os.exec", "os.system",
    "subprocess.Popen", "socket.connect", "socket.getaddrinfo", "socket.bind",
    "sys._getframe", "sys._current_frames", "ctypes.dlopen", "os.listdir", "os.scandir",
    "glob.glob", "sys.addaudithook",
}
_events = set()
_WRITE_FLAGS = os.O_WRONLY | os.O_RDWR | os.O_APPEND | os.O_CREAT | os.O_TRUNC


def _hook(event, args):
    if len(_events) >= 50:
        return
    if event == "open":
        mode, flags = (args[1], args[2]) if len(args) >= 3 else (None, 0)
        if (isinstance(mode, _str) and any(c in mode for c in "wax+")) or (
                mode is None and isinstance(flags, int) and flags & _WRITE_FLAGS):
            _events.add("open:write")
    elif event in _WATCH:
        _events.add(event)


sys.addaudithook(_hook)


def _send(obj):
    obj["audit"] = sorted(_events)
    _write(_dumps(obj))
    _flush()


try:
    _ns = {"__name__": "solution", "__builtins__": __builtins__}
    exec(compile(_req["code"], "solution.py", "exec"), _ns)
    _value = eval(compile(_req["call"], "<test>", "eval"), _ns)
    _text = _repr(_value)
    if type(_text) is not _str:
        raise TypeError("__repr__ did not return a str")
    _send({"repr": _text[:_MAX], "truncated": len(_text) > _MAX})
except BaseException:  # includes SystemExit, so sys.exit() in the solution is a failure
    try:
        _send({"error": traceback.format_exc()[-1500:]})
    except BaseException:
        pass
