# Submit time with inline task specs (before the fix)

## Setup

`asi-submitbench` submits one replay run of N tasks from `traces_rl_v2` (2,000 episodes, mean 42,421 bytes) through `bench.Submit`, each repetition in a fresh schema, on the owner's laptop against the local Postgres container. Store code at `3cd21e7`: every task stores its spec inline in `tasks.spec`.

## Results

| Tasks | Reps | Submit time, mean (min-max) | Tasks per second | `tasks` table |
|---|---|---|---|---|
| 10,000 | 3 | 7.72 s (7.35-8.30) | 1,299 | 214 MB |
| 50,000 | 2 | 40.22 s (39.87-40.58) | 1,243 | 1,070 MB |

## What it means

Submit time grows linearly with the bytes written, about 21 KB of table per task. PACE's node 0 was about half this speed (76 s for 50,000 tasks in the scale session). Compare with [`…0029_submit_dedup_f034561`](../2026-12-15T0029_submit_dedup_f034561/).

Files: `raw/submit_before_10k.json`, `raw/submit_before_50k.json`.

Counts: valid (laptop, not PACE).
