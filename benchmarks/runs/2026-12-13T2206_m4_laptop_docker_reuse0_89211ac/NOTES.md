# Laptop, Docker backend, fresh sandbox per task (reuse off)

The baseline for the in-run reuse arm. One scheduler, one Docker pool manager (12 warm containers, at most 6 created at once), one worker with 12 slots; 300 replay tasks from synthetic episodes with model latency at zero. Every task gets a new container, which is then destroyed.

Result: 300/300 succeeded, 0 observation mismatches, about 10,600 trajectories per hour. Task run time p50 is 0.13 s, but queue wait p50 is 60 s: almost all latency is waiting for a fresh container, since creation takes about 1.5 s on Docker Desktop and only 6 run at once.

Counts: valid run. Laptop numbers; compare only with the reuse arm next to it.
