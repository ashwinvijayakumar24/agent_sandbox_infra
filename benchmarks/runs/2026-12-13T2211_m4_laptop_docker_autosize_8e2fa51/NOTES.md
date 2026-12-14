# Laptop, Docker backend, adaptive pool sizing

One Docker pool manager with `--auto --target 4 --min 2 --max 40` (at most 6 creations at once), one worker with 40 slots, and 300 replay tasks at realistic model latency (1×), so tasks hold their sandbox for a few seconds as real agents do.

The resize log (`raw/poolmgr.log.gz`) shows the intended behavior. With an empty queue the target fell to the minimum of 2. When 294 tasks arrived it grew by half per 2-second update (3, 5, 8, 12, 18, 27, 40) while tasks were pending, then decayed by a quarter per update (30, 22, 16, 12) once the queue emptied.

Result: 300/300 succeeded, 0 observation mismatches, about 17,000 trajectories per hour; queue wait p50 22.6 s and p99 54.9 s; run time p50 4.2 s.

What limits it here is creation throughput, not the target: Docker Desktop creates about 4 containers per second at 6 at a time, so even a target of 40 fills slowly. The formula's job is to keep the pool large enough at steady state; a burst of 300 tasks at once is the worst case for any pool that starts small.

Counts: valid run. Laptop numbers.
