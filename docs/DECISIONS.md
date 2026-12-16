# Decisions

Each entry records a non-obvious choice, the alternatives, and the evidence behind it.

## D1. Two sandbox backends: Firecracker on PACE, gVisor on Kubernetes (2026-12-13)

PACE compute nodes expose `/dev/kvm` read-write but do not let jobs manage cgroups, so Kubernetes cannot run there while Firecracker microVMs can. The scale benchmark runs on PACE for free; a short AWS run (about $10) covers the Kubernetes behavior. See `PLAN.md` sections 0 and 2.9.

## D2. Postgres holds work, backends only provide capacity (2026-12-13)

Tasks, attempts and results live in Postgres with `SELECT ... FOR UPDATE SKIP LOCKED` claiming. This keeps thousands of fast-changing objects out of etcd and makes the scheduler identical across backends. See `PLAN.md` section 2.4.

## D3. The RL repo is read-only until the end of M6 (2026-12-13)

The Python client (`RecordingSandbox`, `RemoteSandbox`) lives in this repo under `clients/python/asi_sandbox/`. The RL repo is still under active development, so it is run from a frozen checkout, and only one small, approved commit is made to it at the end of M6.

## D4. Rootless Podman is the first PACE backend; Firecracker follows the acceptable-use answer (2026-12-13)

The M0 probe showed rootless Podman works in `embers` jobs once `XDG_RUNTIME_DIR` is set. Firecracker is gated on PACE support's answer (`docs/BLOCKERS.md` B1), which needs the owner to send an email. Building a Podman backend first lets the control plane run real multi-node sessions on PACE immediately, and it is needed anyway for arm 4 (Firecracker versus runc) and as the fallback if PACE says no. Isolation tier is weaker (namespaces, not a VM), and every result produced with it says so.

## D5. Recorded traces come from the RL repo's own episode code, injected from outside (2026-12-13)

The RL repo passes sandbox objects directly into `run_code_episode` and `evaluate_checkpoint`, and its training CLI imports `LocalSandbox` inside `run()`. So the recorder calls those library functions with a `RecordingSandbox` that wraps `LocalSandbox`, and the GRPO test later swaps the class at import time. No change to the RL repo is needed. The RL harness sends `cmd[0] = sys.executable`, so replay rewrites recorded Python paths to the target's interpreter.

## D6. On Kubernetes, the pool manager claims pods from a SandboxPool instead of creating pods (2026-12-13)

The Kubernetes backend's `Create` does not start a pod. It takes a ready pod that the `SandboxPool` controller already started, and claims it by adding the sandbox id as a label. The label patch carries a resourceVersion precondition (optimistic locking: the write fails if anyone changed the pod since it was read), so two pool managers can never claim the same pod, and the controller cannot delete a pod for a resize at the moment it is claimed. A claimed pod stops counting toward the pool's `replicas`, so the controller starts a replacement.

**The alternative** was the Container backend's pattern: `Create` makes a pod and waits for it. It is simpler, with no controller at all. It was rejected for three reasons:

1. *Latency.* A pod has to be scheduled, get an IP and start sandboxd under gVisor before it is useful, which takes seconds. Claiming is one API write. The pool manager's own warm buffer in Postgres would hide part of the start time, but a controller-side buffer hides all of it and absorbs bursts.
2. *Cleanup when a node agent dies.* Pods created directly by a pool manager that is killed are never deleted, because the replacement manager has a new agent id and does not list them. With a controller, every sandbox pod has an owner that outlives the agents. The controller deletes dead pods, pods whose pool is gone, and claimed pods whose claiming agent's pod no longer exists.
3. *It is the milestone's point.* Writing a reconcile loop is one of the skills this project exists to practice (`PLAN.md` section 2.7), and the controller is the piece a design review would ask about.

**What stays in Postgres.** The claim is not a Kubernetes object. Upstream Agent Sandbox records each claim as a `SandboxClaim` in etcd; here the sandbox row, its state, and the attempt using it live in Postgres (D2), and Kubernetes only sees the label. The pool manager and the scheduler are therefore identical on every backend.

**The cost** is two buffers instead of one: the pool manager's `--target` (sandboxes already claimed and published to Postgres as warm) and the pool's `replicas` (unclaimed pods). Total pods are about `target × managers + replicas + in-use`. On a small cluster, keep `replicas` near the expected claim burst, not larger.

## D7. Firecracker on PACE before PACE answered the acceptable-use question (2026-12-14)

D4 held Firecracker back until PACE support said microVMs inside `embers` jobs are acceptable use. On 2026-12-14 the owner chose to go ahead without waiting; the email in `docs/pace_support_email.md` was not sent at that point.

**What this means in practice.** The facts that made it seem low-risk: `/dev/kvm` is readable and writable by every user on the CPU nodes, Firecracker runs as the user with no root, setuid binary or node change, and each VM stays inside the job's CPUs and memory (the pool manager refuses VMs past the job's memory minus 4 GiB). What was not known: whether PACE intends `/dev/kvm` to be used this way. So the footprint stays small (a few nodes, sessions of under an hour), every VM has no network device, and everything lives under `/tmp` of the job and is removed when it ends.

**If PACE later says no,** stop the Firecracker sessions; rootless Podman (D4) remains the PACE backend, and every Firecracker result stays recorded with this decision next to it.

## D8. The cloud benchmark runs k3s on EC2, not EKS (2026-12-15)

The plan and blocker B3 spoke of EKS, Amazon's managed Kubernetes. The benchmark used k3s (a small, complete Kubernetes distribution) on plain EC2 instances: one on-demand control node and three spot workers. Three reasons:

1. *Permissions.* EKS needs rights to create IAM roles. k3s needs only EC2, so the credentials could be much narrower.
2. *Time and cost.* An EKS control plane takes about 10 to 15 minutes to create and is billed by the hour. A k3s node joins about a minute after boot.
3. *Control over settings.* Two findings depended on changing kube-controller-manager and node settings (the Job controller's request limit and the size of each node's address range). EKS does not expose the first.

**The cost** is that nothing here measures EKS itself. Its control plane is tuned differently and its network plugin gives pods addresses from the VPC, so the stale-neighbour finding may not apply there.

## D9. Report Kubernetes at stock limits and at raised limits (2026-12-16)

After two rounds plain Jobs ran at 3.3 tasks per second against 18.9 for this system, a factor of 5.7. The flat rate looked like a limit, not a cost, and it was: kube-controller-manager sends at most 20 requests per second by default. Reporting 5.7 times as the value of a warm pool would have been wrong, because one flag removes most of it. The third round was replaced by two rounds with the limits raised for every arm. Both sets are published; claims rest on the raised limits.
