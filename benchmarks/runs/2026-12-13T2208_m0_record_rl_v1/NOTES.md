# Recording v1: 2,000 RL episodes on an embers H200 (Slurm job 17122271)

`clients/python/asi_sandbox/record_rl.py` drove the RL repo's own multi-turn code episodes (frozen checkout at 969c73c, Llama-3.2-3B-Instruct on vLLM, 250 train problems × 8 samples, temperature 1.0) and wrapped its `LocalSandbox` in a `RecordingSandbox`. Folder times on PACE are US Eastern.

Result: 1,976 episodes with 6,218 sandbox calls in 387 s of wall time; 268 episodes made no sandbox call; 883 passed their hidden tests. Three problems (24 episodes) failed because the vLLM server dropped the connection (`aiohttp ServerDisconnectedError`); this is on the model side and was not investigated further. `gpu_to_cpu_tcp.txt` shows the GPU job reached a separate CPU job over TCP with a 1.87 ms connect.

The traces themselves (2.2 MB, gzip) stay in PACE project storage at `$ASI_PACE_STORAGE/asi_runs/traces_rl_v1/` and in the local, gitignored `traces/rl_v1.jsonl.gz`. `raw/server.log.gz` is the vLLM log.

Counts: valid recording, format v1 (hashes only). Superseded for replay purposes by v2.
