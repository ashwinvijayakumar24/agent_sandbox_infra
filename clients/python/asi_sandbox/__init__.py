"""Python client for agent_sandbox_infra.

- ``trace``: the recorded-episode format, with the same hashing rules as the Go
  package ``internal/trace``.
- ``RecordingSandbox``: wraps any object with the RL repo's ``Sandbox`` shape and
  records every call as a replayable trace step.
"""
from .recording import RecordingSandbox
from .trace import TRACE_VERSION, normalize, sha, observe

__all__ = ["RecordingSandbox", "TRACE_VERSION", "normalize", "sha", "observe"]
