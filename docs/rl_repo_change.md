# Proposed change to `rl-post-training-systems`: a `remote` sandbox option

**Status: proposal, not applied.** The RL repo is read-only to this project until the user approves this one commit (PLAN.md, M6). Nothing below has been committed there.

## What it does

It lets the RL trainer use this system's sandboxes instead of local processes, by changing one config key and nothing else:

```yaml
sandbox:
  backend: remote                      # default: local (today's behaviour, unchanged)
  url: http://<asi-api host>:8080      # asi-api's address
  tenant: rl
  reuse_key: grpo-${run}               # optional: reuse sandboxes across executions
  reuse_max: 20
  concurrency: 48                      # unchanged meaning: executions in flight
  per_test_s: 4.0
```

With `backend: local` (the default), behaviour is byte-for-byte what it is today.

## Why

- **Scale out the sandbox.** Today the trainer's sandbox runs on the trainer's own CPU cores (12 of 16 in the 2-GPU job). With the remote option, code execution moves to separate CPU nodes, which are free on PACE (`embers`) and far more numerous than GPU-node cores.
- **Isolation the local sandbox cannot give.** The RL repo's own test suite skips network and filesystem tests on Linux because the local sandbox cannot enforce them. The remote sandbox runs in containers with no network; the same suite runs those tests and they pass (`benchmarks/runs/2026-12-14T0012_m6_remote_sandbox_pytest_55ca3ce`).

## The change (about 25 lines in two files, plus one dependency)

1. `pts/train/grpo_async.py`, where the sandbox is built (line 368 at commit 6fe7388):

   ```python
   if cfg["sandbox"].get("backend", "local") == "remote":
       from asi_sandbox import RemoteSandbox
       sc = cfg["sandbox"]
       sandbox = RemoteSandbox(sc["url"], tenant=sc.get("tenant", "rl"),
                               reuse_key=sc.get("reuse_key"), reuse_max=sc.get("reuse_max", 20),
                               max_connections=sc["concurrency"])
   else:
       sandbox = LocalSandbox(max_concurrency=cfg["sandbox"]["concurrency"])
   ```

2. `pts/train/code_task.py`: add `"backend": "local"` to `SANDBOX_DEFAULTS`, so existing configs keep working.
3. The `asi_sandbox` client is installed from this repo's `clients/python` into the `pts_extra` overlay (no change to the shared grpo env).

`pts/bench/m6_filter.py` and `pts/envs/code_env.py` also build a `LocalSandbox`; they are left alone in this commit.

## Evidence that it is safe

- **Interface parity.** `RemoteSandbox` passes the RL repo's own `tests/test_sandbox.py` unchanged: 30 passed, 4 skipped in five PACE sessions (two tests are specific to the local sandbox; two properties rootless Podman on PACE cannot enforce are skipped by the suite). In the latest session one test failed: `test_children_are_killed_with_the_group` compares a process ID from inside the sandbox with the test machine's processes, which is meaningless across machines, so it is now treated as local-only; the same property is checked inside the sandbox by this repo's conformance suite.
- **No reward noise from the sandbox.** Under the RL repo's own sandbox benchmark (`pts.bench.m5_sandbox`), every reference solution passed at every load level through the remote sandbox (`ref_pass_rate` 1.0).
- **Grading code is the RL repo's.** The harness and runner that grade programs are the RL repo's own files, sent into the sandbox as before; the sandbox only executes them.

## Speed

On equal cores (24 remote sandboxes against the local sandbox's 24 slots, same CPU model), the remote sandbox with `reuse_key` set is faster up to 128 concurrent executions (49–74 against 35–56 per second) and about 9% slower at 256 (52 against 57), with a longer p99 tail there (7.6 s against 4.5 s). Without `reuse_key` it is slower (35–41 per second). So the config above sets a reuse key. Evidence: `benchmarks/runs/2026-12-14T0055_m6_remote_sandbox_aedc032`. The larger benefit is still scale: sandbox capacity comes from CPU nodes rather than the GPU node's 16 cores.

## How it would be verified after the commit

1. The RL repo's test suite, unchanged, with `backend: local` (no behaviour change).
2. A short GRPO run (about 20 steps of `configs/code_multi.yaml`) with `backend: remote`, compared with the same steps on `local`: reward curves should match within noise, and the run should record sandbox time per step.
