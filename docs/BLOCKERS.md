# Blockers

Things that need the repository owner. Each entry says what is needed, why, and what work continues meanwhile.

## Open

### B1. PACE acceptable-use answer for Firecracker (needed before M3's PACE runs)

- **What is needed:** send the email in `docs/pace_support_email.md` from your account and paste the reply into `docs/DECISIONS.md`.
- **Why:** the plan's first gate is not to run microVMs on PACE until PACE says that is acceptable use.
- **What continues meanwhile:** everything else. M1 and M2 run on Docker; the Kubernetes backend (M8) on kind can move ahead of M3; eval mode (M5) can be built and tested on Docker. If the answer is no, the fallback is rootless Podman on PACE (`PLAN.md` section 7).

## Resolved

(none yet)
