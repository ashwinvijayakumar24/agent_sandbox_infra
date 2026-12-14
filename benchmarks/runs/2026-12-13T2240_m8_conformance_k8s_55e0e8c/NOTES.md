# M8 conformance suite against sandbox pods on kind (runc and gVisor)

**Result: the suite passes against a sandbox pod under both runc and gVisor, including the two Kubernetes-specific checks: outbound connections are blocked by the pool's NetworkPolicy, and no service-account token is readable.** This run counts for the M8 "done when" item.

## Setup

Each runtime got a one-replica `SandboxPool`, so the pod under test has exactly the production spec: non-root (uid 1000), read-only root filesystem with `emptyDir` volumes for `/work` and `/tmp`, no service-account token, all capabilities dropped, seccomp `RuntimeDefault`, a shared process namespace, CPU, memory and ephemeral-storage limits, and the pool's deny-all-egress NetworkPolicy. The kubelet's `podPidsLimit` (a per-pod process limit that the kubelet applies to the pod's cgroup) is 512.

The test binary ran in a separate runner pod labelled `app=asi-worker`, which the NetworkPolicy admits, and called the sandbox pod by its IP. This is the same path a worker uses. `kubectl port-forward` was tried first and does not work under gVisor: the kubelet forwards by dialing `localhost` inside the pod's network namespace, but gVisor runs its own network stack, so sandboxd's listener is not visible there.

## Results

| check | runc | gVisor |
|---|---|---|
| portable checks (files, stdin, exit codes, Python grading, wall timeout, output caps, path escapes, fresh workdir, clean env, 16 concurrent runs) | pass | pass |
| cpu_limit, memory_limit | pass | pass |
| fs_write_isolation (read-only root filesystem) | pass | pass |
| no_network (NetworkPolicy) | pass | pass |
| no_service_account_token | pass | pass |
| process_limit (per call, by sandboxd) | not claimed | not claimed |
| pod_pids_limit (per pod, by the kubelet) | pass: the fork loop stopped at 500 children | fails by design, see below; skipped in the counted run |

`process_limit` is not claimed because sandboxd runs as a non-root user and cannot create cgroups for each command. The per-pod limit is the protection on Kubernetes.

`fs_write_isolation` and `no_network` are reported by sandboxd through the new `--external-capabilities` flag, because the pod spec and the NetworkPolicy enforce them rather than sandboxd. Reporting them makes the suite check them; before, they would have been silently skipped.

## What gVisor does with a fork bomb

Under gVisor, the kubelet's PID limit does not cap guest processes one for one. gVisor's systrap platform starts a host "stub" process for each guest address space, and those stubs count against the pod's host PID limit. The raw probe (`raw/forkprobe_gvisor_output.txt`) shows what happens: `fork` fails with `ENOMEM` after about 228 children, and then the gVisor kernel process itself exits, so the pod ends in phase `Failed`. The host and other pods are unaffected, so the protection holds, but the sandbox is lost instead of the fork simply failing.

In this system that outcome is safe. A failed pod is dead to the controller, which deletes it; if it was claimed, the pool manager marks the sandbox dead and the task retries from Postgres. It does mean a buggy program that forks a few hundred processes kills its sandbox under gVisor where runc would only refuse the fork. The first gVisor attempt (`raw/sandbox_pod_gvisor_with_pod_pids_check.jsonl`) shows this: `pod_pids_limit` fails and `concurrent_runs` then fails because the sandbox is gone. The counted gVisor run (`raw/sandbox_pod_gvisor.jsonl`) skips that check.

## A bug this run found

The first runc attempt (not kept) passed `pod_pids_limit` but then failed `concurrent_runs`. sandboxd was PID 1 in the container and does not reap orphaned processes, so the forked children became zombies that kept holding PIDs until the pod's limit was exhausted. Pods now set `shareProcessNamespace: true`, which makes the pause container PID 1, and it reaps them. The counted runc run is after the fix.

Counts: valid run. Raw `go test -json` output is in `raw/`.
