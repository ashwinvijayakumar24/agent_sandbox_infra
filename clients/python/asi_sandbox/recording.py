"""RecordingSandbox: records every sandbox call of one episode as trace steps.

Use one instance per episode, all wrapping the same inner sandbox. Calls that
start while another call of the same episode is still running (the RL repo
grades hidden and public tests concurrently) share a group and are replayed
concurrently. A group's model latency is the time since the episode's previous
sandbox call ended (or since the episode started), which is the time the agent
spent generating.
"""
from __future__ import annotations

import time
from typing import Any, Callable

from .trace import TRACE_VERSION, limits_dict, observe


class RecordingSandbox:
    def __init__(self, inner: Any, clock: Callable[[], float] = time.perf_counter):
        self.inner = inner
        self._clock = clock
        self._last_end = clock()
        self._group = -1
        self._inflight = 0
        self.steps: list[dict] = []

    @property
    def capabilities(self) -> set[str]:
        return set(self.inner.capabilities)

    async def run(self, files: dict[str, str], cmd: list[str], limits: Any, stdin: str | None = None):
        t0 = self._clock()
        if self._inflight > 0:
            group, latency = self._group, 0.0
        else:
            self._group += 1
            group, latency = self._group, max(0.0, t0 - self._last_end)
        self._inflight += 1
        try:
            res = await self.inner.run(files, cmd, limits, stdin)
        finally:
            self._inflight -= 1
            self._last_end = max(self._last_end, self._clock())
        self.steps.append({
            "group": group,
            "model_latency_s": latency,
            "run": {"files": dict(files), "cmd": list(cmd), "stdin": stdin, "limits": limits_dict(limits)},
            "obs": observe(res),
            "_start": t0,
        })
        return res

    async def close(self) -> None:
        """The inner sandbox is shared between episodes; its owner closes it."""

    def episode(self, episode_id: str, task_id: str, *, cls: str = "short", source: str = "",
                reward: float | None = None, meta: dict | None = None) -> dict:
        """The recorded episode as a trace JSON object (steps in start order)."""
        steps = sorted(self.steps, key=lambda s: (s["group"], s["_start"]))
        clean = [{k: v for k, v in s.items() if k != "_start"} for s in steps]
        ep = {"v": TRACE_VERSION, "id": episode_id, "task_id": task_id, "class": cls, "source": source,
              "steps": clean}
        if reward is not None:
            ep["reward"] = float(reward)
        if meta:
            ep["meta"] = meta
        return ep
