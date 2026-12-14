"""Run the RL repo's M5 sandbox benchmark against RemoteSandbox.

The benchmark (``pts.bench.m5_sandbox``) is used unchanged: this module
replaces the ``LocalSandbox`` name it constructs with a RemoteSandbox
factory, then calls its ``main()``. Same workload, same grading harness, same
JSON output, so the numbers sit directly next to the LocalSandbox ones.

    ASI_API_URL=http://host:18080 python -m asi_sandbox.bench_m5 \\
        --levels 16 64 128 256 --timeout-frac 0.0 --out results/remote

``--slots`` keeps its meaning as the client-side bound (the benchmark reports
it); the real concurrency limit is the pool's warm sandboxes. Set
ASI_REUSE_MAX=0 to give every execution a fresh sandbox.
"""
from __future__ import annotations

import os
import sys
import uuid

import pts.bench.m5_sandbox as m5

from asi_sandbox.remote import RemoteSandbox


class _Remote(RemoteSandbox):
    def __init__(self, max_concurrency: int | None = None) -> None:
        reuse_max = int(os.environ.get("ASI_REUSE_MAX", "20"))
        super().__init__(
            os.environ["ASI_API_URL"],
            tenant=os.environ.get("ASI_TENANT", "m5bench"),
            reuse_key=f"m5-{uuid.uuid4().hex[:10]}" if reuse_max > 0 else None,
            reuse_max=reuse_max,
        )
        self.max_concurrency = max_concurrency or os.cpu_count() or 1


def main() -> None:
    m5.LocalSandbox = _Remote  # the benchmark builds its sandbox by this name
    m5.main()


if __name__ == "__main__":
    sys.exit(main())
