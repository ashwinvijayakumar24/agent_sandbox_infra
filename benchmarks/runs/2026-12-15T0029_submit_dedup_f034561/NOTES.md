# Submit time with task specs stored once (after the fix)

## Setup

Same tool, traces, machine and repetitions as [`…0026_submit_inline_3cd21e7`](../2026-12-15T0026_submit_inline_3cd21e7/). Store code at `f034561`: each distinct spec goes once into `task_specs`, keyed by the SHA-256 of its bytes, and a task row holds only the key.

## Results

| Tasks | Reps | Submit time, mean (min-max) | Tasks per second | `tasks` + `task_specs` | Before |
|---|---|---|---|---|---|
| 10,000 | 3 | 2.14 s (2.12-2.16) | 4,663 | 3 + 42 MB | 7.72 s, 214 MB |
| 50,000 | 2 | 5.07 s (4.83-5.32) | 9,880 | 18 + 42 MB | 40.22 s, 1,070 MB |

## What it means

- **50,000 tasks submit about 8 times faster and take 18 times less disk.** The database now writes 2,000 episodes once, not 25 times.
- **What is left is mostly client work.** Building and hashing 2 GB of task JSON in the driver still happens before the database sees anything; the shared copies are a fixed 42 MB.
- **The fix only helps repeated specs.** A run whose every task is distinct writes the same bytes as before, plus a 64-character key per task.

Files: `raw/submit_after_10000.json`, `raw/submit_after_50000.json`.

Counts: valid (laptop, not PACE).
