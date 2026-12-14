"""Trace format helpers. These must stay identical to Go's internal/trace:
the shared vectors in testdata/hash_vectors.json are checked by both test suites."""
from __future__ import annotations

import hashlib
import re
from dataclasses import asdict, is_dataclass
from typing import Any

# 1: hashes only. 2: Python install paths normalized, and the normalized stdout
# text (capped) stored next to its hash. 3: memory addresses in reprs
# normalized. Keep in step with Go's trace.Version.
TRACE_VERSION = 3
MAX_STORED_OUTPUT = 64 << 10

# Per-run working directories on Linux and macOS differ between recording and
# replay and must not cause mismatches.
_TMP_PATH = re.compile(r"(?:/private)?(?:/var/folders/[^\s'\"]+?/T|/tmp)/[A-Za-z0-9_.\-]+")
# A Python installation's library directory shows up in tracebacks and differs
# between hosts, containers and symlinked paths to the same environment.
_PY_LIB = re.compile(r"[^\s'\"\\]*/lib/python3\.\d+/")


# A memory address as printed in a repr; 8+ hex digits keeps 0xff intact.
_HEX_ADDR = re.compile(r"\b0x[0-9a-fA-F]{8,}\b")


def normalize(s: str) -> str:
    s = _PY_LIB.sub("<PYLIB>/", s)
    s = _HEX_ADDR.sub("0x<ADDR>", s)
    return _TMP_PATH.sub("<WORKDIR>", s)


def sha(s: str) -> str:
    return hashlib.sha256(normalize(s).encode("utf-8", "surrogatepass")).hexdigest()


def observe(res: Any) -> dict:
    """Reduce an ExecResult-shaped object to a trace observation."""
    out, err = res.stdout or "", res.stderr or ""
    return {
        "exit_code": res.exit_code,
        "timed_out": bool(res.timed_out),
        "stdout_sha": sha(out),
        "stderr_sha": sha(err),
        "stdout_len": len(out.encode("utf-8", "surrogatepass")),
        "stderr_len": len(err.encode("utf-8", "surrogatepass")),
        "wall_s": float(res.wall_s),
        **_stored_text(out),
    }


def _stored_text(out: str) -> dict:
    n = normalize(out)
    b = n.encode("utf-8", "surrogatepass")
    if len(b) <= MAX_STORED_OUTPUT:
        return {"stdout": n}
    # Cut on a byte boundary the same way Go does, then drop a split character.
    return {"stdout": b[:MAX_STORED_OUTPUT].decode("utf-8", "ignore"), "stdout_truncated": True}


def limits_dict(limits: Any) -> dict:
    if is_dataclass(limits):
        return asdict(limits)
    if isinstance(limits, dict):
        return dict(limits)
    return {k: getattr(limits, k) for k in ("wall_s", "cpu_s", "memory_mb", "max_procs", "max_output_bytes",
                                             "max_file_bytes", "max_open_files", "network") if hasattr(limits, k)}
