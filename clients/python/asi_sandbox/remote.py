"""RemoteSandbox: the RL repo's ``Sandbox`` protocol, served by asi.

Each ``run()`` is one ``SandboxService.RunOnce`` call: asi claims a warm
sandbox, writes the files into a fresh directory, runs the command, and
releases the sandbox. The trainer keeps its agent loop; only execution moves.

The protocol is structural (``typing.Protocol``), so this class satisfies it
without importing the RL repo. It talks Connect's HTTP/JSON protocol with
httpx, so it needs no generated code.

Two details matter for callers:

- Commands run inside the sandbox, which has its own Python. A ``cmd[0]``
  naming the caller's interpreter (``sys.executable`` or what it resolves to)
  is rewritten to ``sandbox_python`` (default ``python3``), because the
  caller's path does not exist in the sandbox.
- ``reuse_key`` lets this caller's runs share sandboxes that asi resets
  between runs (at most ``reuse_max`` runs each). Without it every run gets a
  fresh sandbox, and throughput is bounded by how fast the backend creates
  them.
"""
from __future__ import annotations

import asyncio
import base64
import json
import os
import sys
import urllib.request
import uuid
from dataclasses import dataclass
from typing import Any

import httpx

SERVICE = "asi.sandbox.v1.SandboxService"


@dataclass
class _Limits:
    """Field-for-field mirror of the RL repo's ExecLimits (duck-typed)."""

    wall_s: float = 10.0
    cpu_s: float = 10.0
    memory_mb: int = 1024
    max_procs: int = 32
    max_output_bytes: int = 64_000
    max_file_bytes: int = 16_000_000
    max_open_files: int = 256
    network: bool = False


def _result_type():
    """The RL repo's ExecResult when importable, else a local stand-in."""
    try:
        from pts.sandbox.base import ExecResult  # type: ignore

        return ExecResult
    except ImportError:  # pragma: no cover - used without the RL repo
        @dataclass
        class ExecResult:  # noqa: D401
            exit_code: int | None
            timed_out: bool
            stdout: str
            stderr: str
            wall_s: float
            stdout_truncated: bool = False
            stderr_truncated: bool = False
            test_results: Any = None

        return ExecResult


class RemoteSandboxError(RuntimeError):
    """asi could not run the command (no warm sandbox, or the service failed)."""


class RemoteSandbox:
    def __init__(
        self,
        endpoint: str,
        *,
        tenant: str = "default",
        pool: str = "",
        reuse_key: str | None = None,
        reuse_max: int = 20,
        claim_timeout_s: float = 120.0,
        sandbox_python: str = "python3",
        max_connections: int = 256,
    ) -> None:
        self.endpoint = endpoint.rstrip("/")
        self.tenant = tenant
        self.pool = pool
        self.reuse_key = reuse_key
        self.reuse_max = reuse_max
        self.claim_timeout_s = claim_timeout_s
        self.sandbox_python = sandbox_python
        self._pythons = {sys.executable, os.path.realpath(sys.executable)}
        self._max_conn = max_connections
        # One httpx client per event loop: a client's connections belong to
        # the loop that opened them, and a caller (or a test suite) may use
        # one RemoteSandbox from several loops in turn.
        self._client: httpx.AsyncClient | None = None
        self._client_loop: Any = None
        self._caps: set[str] | None = None
        self._ExecResult = _result_type()
        # Counters for benchmarks: claim waits reported by the server.
        self.claim_wait_s: list[float] = []

    @classmethod
    def with_run_key(cls, endpoint: str, **kw: Any) -> "RemoteSandbox":
        """A sandbox whose runs share reset sandboxes under a fresh key."""
        return cls(endpoint, reuse_key=f"py-{uuid.uuid4().hex[:12]}", **kw)

    def _cmd(self, cmd: list[str]) -> list[str]:
        if cmd and cmd[0] in self._pythons:
            return [self.sandbox_python, *cmd[1:]]
        return list(cmd)

    async def run(self, files: dict[str, str], cmd: list[str], limits: Any, stdin: str | None = None):
        lim = {
            "wallS": limits.wall_s,
            "cpuS": limits.cpu_s,
            "memoryMb": limits.memory_mb,
            "maxProcs": limits.max_procs,
            "maxOutputBytes": limits.max_output_bytes,
            "maxFileBytes": str(limits.max_file_bytes),
            "maxOpenFiles": limits.max_open_files,
            "network": limits.network,
        }
        run: dict[str, Any] = {"files": files, "cmd": self._cmd(cmd), "limits": lim}
        if stdin is not None:
            run["stdin"] = stdin
        body: dict[str, Any] = {"tenant": self.tenant, "run": run, "claimTimeoutS": self.claim_timeout_s}
        if self.pool:
            body["pool"] = self.pool
        if self.reuse_key:
            body["reuseKey"] = self.reuse_key
            body["reuseMax"] = self.reuse_max
        resp = await self._http().post(
            f"{self.endpoint}/{SERVICE}/RunOnce",
            content=json.dumps(body),
            headers={"Content-Type": "application/json"},
        )
        if resp.status_code == 400:
            # The request itself is bad (for example a file path outside the
            # working directory). LocalSandbox raises ValueError for these.
            raise ValueError(resp.json().get("message", resp.text[:500]))
        if resp.status_code != 200:
            raise RemoteSandboxError(f"RunOnce: HTTP {resp.status_code}: {resp.text[:500]}")
        out = resp.json()
        self.claim_wait_s.append(float(out.get("claimWaitS", 0.0)))
        r = out.get("result", {})
        dec = lambda k: base64.b64decode(r.get(k, "")).decode("utf-8", errors="replace")  # noqa: E731
        return self._ExecResult(
            exit_code=r.get("exitCode"),
            timed_out=bool(r.get("timedOut", False)),
            stdout=dec("stdout"),
            stderr=dec("stderr"),
            wall_s=float(r.get("wallS", 0.0)),
            stdout_truncated=bool(r.get("stdoutTruncated", False)),
            stderr_truncated=bool(r.get("stderrTruncated", False)),
        )

    def _http(self) -> httpx.AsyncClient:
        loop = asyncio.get_running_loop()
        if self._client is None or self._client_loop is not loop:
            self._client = httpx.AsyncClient(
                timeout=httpx.Timeout(None, connect=10.0),
                limits=httpx.Limits(max_connections=self._max_conn, max_keepalive_connections=self._max_conn),
            )
            self._client_loop = loop
        return self._client

    async def close(self) -> None:
        if self._client is not None and self._client_loop is asyncio.get_running_loop():
            await self._client.aclose()
        self._client = None

    @property
    def capabilities(self) -> set[str]:
        """What the pool's sandboxes enforce, as their sandboxd reports it.

        Fetched once with a blocking call, because the protocol makes this a
        plain property.
        """
        if self._caps is None:
            req = urllib.request.Request(
                f"{self.endpoint}/{SERVICE}/Capabilities",
                data=json.dumps({"pool": self.pool} if self.pool else {}).encode(),
                headers={"Content-Type": "application/json"},
            )
            with urllib.request.urlopen(req, timeout=30) as f:
                self._caps = set(json.load(f).get("capabilities", []))
        return self._caps
