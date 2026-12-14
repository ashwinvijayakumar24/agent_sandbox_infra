# Laptop, Docker backend, in-run reuse (reuse_max = 20)

Same setup and tasks as the reuse-off baseline, but the run allows one sandbox to serve up to 20 of its tasks, with a `sandboxd` Reset between tasks (kill every other process, empty `/work` and the run directories).

Result: 300/300 succeeded, 0 observation mismatches, about 84,500 trajectories per hour: 8.0 times the baseline. Queue wait p50 fell from 60 s to 5 s. 24 containers served all 300 tasks. Task run time is unchanged (0.12 s), so reset leaves no measurable residue in performance, and 0 mismatches means no task saw another task's leftovers in its output.

A separate check, `TestRemoteResetKillsStrays` against the same image, confirmed that a reset kills a process that escaped its command's process group with `setsid`, and removes leftover files.

What this does not show: isolation between tasks of the same run is weaker with reuse, because anything a task changes outside `/work` and the run directories (for example, files in `/tmp` outside the run base, or installed packages) survives. That is why reuse is limited to one run and one tenant and is off by default.

Counts: valid run. Laptop numbers.
