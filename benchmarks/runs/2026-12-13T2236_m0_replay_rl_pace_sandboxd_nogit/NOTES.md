# First replay of the v1 RL traces on PACE (job 17123230)

All 1,976 recorded episodes replayed on one embers CPU node with the recording's Python, in process (`local`) and through `sandboxd` over a Unix socket. Both gave the same 14 mismatches out of 6,218 steps (0.23%), all with matching exit codes. The folder name says `nogit` because the synced copy had no `.git`; it was commit e4c53a6.

The 14 were diagnosed with `scripts/analysis/determinism_check.py`: 5 steps print Python sets, whose order changes per process (hash randomization cannot be pinned because the harness runs Python with `-I`); 9 are stable but print a different path for the Python standard library, because the RL repo's sandbox runs `realpath(sys.executable)` and the storage path on PACE is a symlink. `raw/determinism.json` and `raw/nondet_diffs/` (local folder only) hold the evidence.

Counts: failed check, kept as the record of the problem. It led to trace format v2 and the rerun classification.
