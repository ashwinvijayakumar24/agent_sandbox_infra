# M6: the RL repo's sandbox test suite against RemoteSandbox on PACE (Slurm job 17126703)

**Result: 30 passed, 4 skipped** (`raw/pytest_remote.txt`). The suite is the RL repo's own `tests/test_sandbox.py` (frozen checkout, commit 969c73c), run unchanged through `clients/python/tests/test_rl_sandbox_suite.py`, against rootless-Podman sandboxes with no network on PACE.

The four skips:

- two tests that only make sense for LocalSandbox (they set the caller's own environment, or read the host's repo checkout);
- `process_limit` and `fs_write_isolation`, which the suite skips because sandboxd does not claim them: on PACE, rootless Podman maps only one user id, so code runs as the container's root user, and there are no cgroups to bound processes.

Unlike on Docker Desktop for Mac, the network tests (`test_proxy_aware_http_fails`, `test_raw_socket_network_blocked`) run and pass here, because the containers have no network.

`pytest-asyncio` (needed by the suite's async tests) was installed into a separate overlay directory, not into the shared grpo env.

Counts: valid (test-suite run; no benchmark).
