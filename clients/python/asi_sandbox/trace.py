"""Trace format helpers. These must stay identical to Go's internal/trace:
the shared vectors in testdata/hash_vectors.json are checked by both test suites."""
from __future__ import annotations

import hashlib
import re
from dataclasses import asdict, is_dataclass
from typing import Any

TRACE_VERSION = 1

# Per-run working directories on Linux and macOS differ between recording and
# replay and must not cause mismatches.
_TMP_PATH = re.compile(r"(?:/private)?(?:/var/folders/[^\s'\"]+?/T|/tmp)/[A-Za-z0-9_.\-]+")


def normalize(s: str) -> str:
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
    }


def limits_dict(limits: Any) -> dict:
    if is_dataclass(limits):
        return asdict(limits)
    if isinstance(limits, dict):
        return dict(limits)
    return {k: getattr(limits, k) for k in ("wall_s", "cpu_s", "memory_mb", "max_procs", "max_output_bytes",
                                             "max_file_bytes", "max_open_files", "network") if hasattr(limits, k)}
