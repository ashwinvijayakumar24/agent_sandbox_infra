# Second replay of the v1 traces (job 17123625), after the first fixes

With `--python` resolved through symlinks and reruns of mismatching steps (4 by default at the time), mismatches fell to 6 (local) and 7 (sandboxd), with 3 nondeterministic steps classified. The remaining mismatches came from a bug in the fix: the new Python-path normalization rule was applied when hashing replay output, but the v1 traces had been hashed without it, so identical output compared unequal. One set-ordering step was not caught because its 4 reruns happened to agree.

Counts: failed check, kept as a record. Led to version-aware hashing and 8 reruns by default.
