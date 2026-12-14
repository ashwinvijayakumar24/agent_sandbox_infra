"""M6 GRPO check: the RL repo's trainer, unchanged, with this system's sandbox
plugged in from outside.

`pts.train.grpo_async` builds its sandbox with `from pts.sandbox.local import
LocalSandbox` inside `run()`. This driver replaces that module attribute with a
class that builds a `RemoteSandbox` before the trainer starts, then runs the
trainer's own `main()` with the given arguments. No RL file is changed; with
ASI_GRPO_SANDBOX=local the driver changes nothing at all, which gives the
comparison arm.

  ASI_GRPO_SANDBOX=remote ASI_API_URL=http://host:18080 \\
    python rl_grpo_remote.py --rl <frozen RL checkout> -- <grpo_async arguments>
"""
import os
import runpy
import sys
from pathlib import Path


def main() -> None:
    argv = sys.argv[1:]
    if "--rl" not in argv or "--" not in argv:
        sys.exit(__doc__)
    rl = Path(argv[argv.index("--rl") + 1]).resolve()
    rest = argv[argv.index("--") + 1:]
    sys.path.insert(0, str(rl))
    os.chdir(rl)
    backend = os.environ.get("ASI_GRPO_SANDBOX", "local")
    if backend == "remote":
        import pts.sandbox.local as local
        from asi_sandbox.remote import RemoteSandbox

        url = os.environ["ASI_API_URL"]
        key = os.environ.get("ASI_REUSE_KEY", f"grpo-{os.environ.get('SLURM_JOB_ID', 'x')}")
        reuse_max = int(os.environ.get("ASI_REUSE_MAX", "20"))

        class PluggedRemoteSandbox(RemoteSandbox):
            """Takes LocalSandbox's constructor arguments; builds a RemoteSandbox."""

            def __init__(self, max_concurrency: int = 4, **_ignored):
                super().__init__(url, tenant="rl", reuse_key=key or None, reuse_max=reuse_max,
                                 max_connections=max_concurrency)

        local.LocalSandbox = PluggedRemoteSandbox
        print(f"rl_grpo_remote: LocalSandbox -> RemoteSandbox({url}, reuse_key={key}, reuse_max={reuse_max})", flush=True)
    elif backend != "local":
        sys.exit(f"ASI_GRPO_SANDBOX must be local or remote, not {backend!r}")
    sys.argv = ["pts.train.grpo_async", *rest]
    runpy.run_module("pts.train.grpo_async", run_name="__main__", alter_sys=True)


if __name__ == "__main__":
    main()
