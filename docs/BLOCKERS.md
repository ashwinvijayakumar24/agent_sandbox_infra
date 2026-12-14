# Blockers

Things that need the repository owner. Each entry says what is needed, why, and what work continues meanwhile.

## Open

### B1. PACE acceptable-use answer for Firecracker (needed before M3's PACE runs)

- **What is needed:** send the email in `docs/pace_support_email.md` from your account and paste the reply into `docs/DECISIONS.md`.
- **Why:** the plan's first gate is not to run microVMs on PACE until PACE says that is acceptable use.
- **What continues meanwhile:** everything else. M1 and M2 run on Docker; the Kubernetes backend (M8) on kind can move ahead of M3; eval mode (M5) can be built and tested on Docker. If the answer is no, the fallback is rootless Podman on PACE (`PLAN.md` section 7).

### B2. Approval for the one RL-repo commit (M6)

- **What is needed:** a yes or no on the change described in `docs/rl_repo_change.md`: a `sandbox.backend: remote` option in `rl-post-training-systems` (about 25 lines in `pts/train/grpo_async.py` and `pts/train/code_task.py`; the default stays `local`).
- **Why:** the RL repo is the user's active project and is read-only here until they approve this one commit.
- **What continues meanwhile:** everything that does not need the trainer to use the remote sandbox. The RL repo's own sandbox tests and sandbox benchmark already run against `RemoteSandbox` without any RL change. The short GRPO run through the remote sandbox waits for this.

### B3. AWS credentials for the M9 cloud run

- **What is needed:** an AWS account or credentials the project may use, and a spending limit.
- **Why:** M9 runs the Kubernetes backend on EKS. Creating cloud resources spends money and needs the owner's account.
- **What continues meanwhile:** the Kubernetes backend is built and tested on kind (M8, done).

## Resolved

(none yet)
