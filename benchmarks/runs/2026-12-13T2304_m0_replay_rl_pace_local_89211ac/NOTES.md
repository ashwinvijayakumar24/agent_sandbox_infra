# Replay of the v2 RL traces (job 17124157): the M0 validation run

All 2,000 episodes (6,327 steps) of the v2 recording replayed on one embers CPU node, in process and through `sandboxd` over a Unix socket, with 8 reruns for any mismatching step.

Results: through `sandboxd`, 0 mismatches and 2 steps classified as nondeterministic. In process, 1 mismatch and 2 nondeterministic. The one mismatch (`kodcode/Taco_69682_I#3`, step 1) is a program that asserts on the result of `random.randint`: the recording drew a passing value, and all 8 local reruns drew a failing one, so the rerun check cannot tell it from a real difference. No mismatch is caused by the sandbox.

Counts: valid run. This is the M0 "replay real traces with 0 mismatches" evidence, with the one random program explained.
