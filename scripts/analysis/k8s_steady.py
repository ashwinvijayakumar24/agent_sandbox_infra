#!/usr/bin/env python3
"""Steady-state throughput and slot use of the Kubernetes arms.

Reads raw/tasks.jsonl of asi-bench or asi-k8s-jobs run folders. The steady
window is the middle 60% of the run by completions (20% to 80%), which leaves
out the ramp-up and the tail where only long episodes are left.
"""
import json
import sys
from datetime import datetime


def at(x):
    return datetime.fromisoformat(x.replace("Z", "+00:00")).timestamp()


def load(d):
    rows = []
    for line in open(d + "/raw/tasks.jsonl"):
        t = json.loads(line)
        if "verdict" in t:  # asi-k8s-jobs: the slot is held from create to done
            v = t["verdict"]
            rows.append((t["submitted"], v["start"], v["end"], t["done"]))
        elif "LastStarted" not in t:
            continue  # a job still unfinished when the run hit its time limit
        else:
            s, e = at(t["LastStarted"]), at(t["ResultAt"])
            rows.append((min(at(t["FirstAssigned"]), s), s, e, e))
    return rows


def main():
    print(f"{'run':52} {'steady/s':>8} {'steady/h':>8} {'held':>6} {'running':>7} {'run mean':>8}")
    for d in sys.argv[1:]:
        r = load(d.rstrip("/"))
        done = sorted(x[3] for x in r)
        a, b = done[len(done) // 5], done[len(done) * 4 // 5]
        rate = sum(a <= x < b for x in done) / (b - a)

        def avg(i, j):
            return sum(max(0, min(x[j], b) - max(x[i], a)) for x in r) / (b - a)

        run = sum(x[2] - x[1] for x in r) / len(r)
        name = d.rstrip("/").split("/")[-1]
        print(f"{name:52} {rate:8.2f} {rate*3600:8.0f} {avg(0,3):6.1f} {avg(1,2):7.1f} {run:8.2f}")


if __name__ == "__main__":
    main()
