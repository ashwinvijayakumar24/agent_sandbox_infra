# M1 conformance matrix

The conformance suite (`internal/conformance`) run against three executors on the MacBook (Apple Silicon, Docker Desktop 28.5, cgroup v2). "skip" means the executor does not claim that protection, so it is reported missing rather than assumed.

| check | local (macOS) | sandboxd over TCP (macOS) | sandboxd in Docker (runc, linux/arm64) |
|---|---|---|---|
| portable checks (files, stdin, exit codes, Python grading, wall timeout kills the process group, output caps, path escapes, fresh workdir, clean env, 16 concurrent runs) | pass | pass | pass |
| cpu_limit | pass | pass | pass |
| memory_limit | not claimed | not claimed | pass |
| fs_write_isolation | not claimed | not claimed | pass (commands run as uid 1000) |
| process_limit | not claimed | not claimed | not claimed: Docker mounts `/sys/fs/cgroup` read-only, so per-command cgroups are unavailable; the container-wide `--pids-limit` still protects the host |
| no_network | not claimed | not claimed | not claimed: the dev container has a network so the worker can reach it over TCP |

The VM and pod backends are expected to claim `process_limit` (the guest or pod owns its cgroups) and `no_network` (no network interface, or a deny-all NetworkPolicy). Raw `go test -json` output is in `raw/`.
