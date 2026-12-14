# Recording v2: 2,000 RL episodes on an embers H200 (Slurm job 17123598)

The same recording as v1, re-run after the trace format moved to v2, which stores each call's normalized stdout next to its hash. Same model, problems, samples and settings. Folder times on PACE are US Eastern.

Result: 2,000 episodes with 6,327 sandbox calls in 252 s; 259 episodes made no sandbox call; 913 passed their hidden tests; no problem failed this time. The traces (2.5 MB, gzip) are in PACE project storage at `$ASI_PACE_STORAGE/asi_runs/traces_rl_v2/` and in the local, gitignored `traces/rl_v2.jsonl.gz`.

Counts: valid recording. This is the trace set later benchmarks use.
