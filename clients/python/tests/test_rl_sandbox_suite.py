"""The RL repo's sandbox test suite, run against RemoteSandbox.

Needs a running asi stack (ASI_API_URL) and the RL repo on PYTHONPATH. The
suite's own ``needs(...)`` skips cases whose protection the remote sandbox
does not report as a capability, exactly as it does for LocalSandbox on
macOS. Tests that only make sense for LocalSandbox (it inspects the host's
repo checkout or environment) are listed in LOCAL_ONLY with the reason.
"""
import os

import pytest

api = os.environ.get("ASI_API_URL")
pts = pytest.importorskip("pts.sandbox.base")
if not api:
    pytest.skip("ASI_API_URL not set", allow_module_level=True)

import importlib.util  # noqa: E402
import pathlib  # noqa: E402

_suite = pathlib.Path(pts.__file__).resolve().parents[2] / "tests" / "test_sandbox.py"
_spec = importlib.util.spec_from_file_location("rl_test_sandbox", _suite)
_mod = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(_mod)
globals().update({k: v for k, v in vars(_mod).items() if not k.startswith("__")})

from asi_sandbox.remote import RemoteSandbox  # noqa: E402

LOCAL_ONLY = {
    # Reads a path in the RL checkout on the host; the remote sandbox has no
    # such checkout, so the read fails for a different reason than isolation.
    "test_reads_of_repo_blocked": "inspects the host's repo checkout",
    # Sets a variable in the test process's environment; a remote sandbox
    # never sees the caller's environment at all.
    "test_clean_env_hides_secrets": "sets the caller's own environment",
    # Checks a process ID printed inside the sandbox against the test
    # machine's processes. A remote sandbox's processes live on another node
    # in their own PID namespace, so the number names an unrelated host
    # process (one run failed with EPERM; earlier runs passed by luck). The
    # same property is checked from inside the sandbox by the Go conformance
    # suite (wall_timeout_kills_group).
    "test_children_are_killed_with_the_group": "checks a sandbox PID on the test machine",
}


@pytest.fixture(scope="module")
def sb():  # noqa: F811  (overrides the RL suite's LocalSandbox fixture)
    return RemoteSandbox(api, reuse_key=os.environ.get("ASI_REUSE_KEY") or None)


@pytest.fixture(autouse=True)
def _skip_local_only(request):
    name = request.node.originalname or request.node.name
    if name in LOCAL_ONLY:
        pytest.skip(f"LocalSandbox-specific: {LOCAL_ONLY[name]}")
