# Third replay of the v1 traces (job 17124033), with version-aware hashing

3 mismatches remain on both executors (4 and 5 steps classified as nondeterministic). All 3 print memory addresses of Python objects (for example `<generator object ... at 0x155554e71120>`), which are stable on one machine but differ between the GPU node that recorded and the CPU node that replayed. A v1 trace stores only hashes, so these cannot be fixed after the fact; trace format v3 normalizes addresses for new recordings.

Counts: valid run for the v1 trace set, with its 3 known, explained mismatches.
