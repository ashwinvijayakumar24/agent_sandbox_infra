"""Generate deploy/grafana/asi-dashboard.json (one dashboard for the docs/PLAN.md
section 3.2 metrics that exist so far). Run: python3 scripts/dashboards/gen_dashboard.py"""
import json
import os

PANELS = [
    # (title, unit, [(expr, legend)], kind)
    ("Trajectories per hour (committed)", "short",
     [('sum(rate(asi_worker_attempts_total{outcome=~"SUCCEEDED|FAILED"}[1m])) * 3600', "trajectories/h")], "timeseries"),
    ("Tasks by state", "short", [("sum by (state) (asi_tasks)", "{{state}}")], "timeseries"),
    ("Warm sandboxes and pool target", "short",
     [("sum by (pool) (asi_warm_sandboxes)", "warm {{pool}}"), ("sum(asi_pool_target)", "target (sum of agents)")], "timeseries"),
    ("Sandbox create time p50 / p90 / p99", "s",
     [(f'histogram_quantile({q}, sum by (le, backend) (rate(asi_sandbox_create_seconds_bucket[2m])))', f"p{int(q*100)} {{{{backend}}}}")
      for q in (0.5, 0.9, 0.99)], "timeseries"),
    ("Warm claim (Assign transaction) p50 / p99", "s",
     [(f"histogram_quantile({q}, sum by (le) (rate(asi_sched_claim_seconds_bucket[2m])))", f"p{int(q*100)}") for q in (0.5, 0.99)], "timeseries"),
    ("Assign to start p50 / p99", "s",
     [(f"histogram_quantile({q}, sum by (le) (rate(asi_assign_to_start_seconds_bucket[2m])))", f"p{int(q*100)}") for q in (0.5, 0.99)], "timeseries"),
    ("Sandbox call latency p50 / p99", "s",
     [(f"histogram_quantile({q}, sum by (le) (rate(asi_sandbox_call_seconds_bucket[2m])))", f"p{int(q*100)}") for q in (0.5, 0.99)], "timeseries"),
    ("Failures and recovery", "short",
     [("sum(rate(asi_lease_expiries_total[1m])) * 60", "lease expiries/min"),
      ("sum(rate(asi_tasks_requeued_total[1m])) * 60", "requeued/min"),
      ("sum(rate(asi_tasks_errored_total[1m])) * 60", "errored/min"),
      ("sum(rate(asi_sandboxes_vanished_total[1m])) * 60", "sandboxes vanished/min")], "timeseries"),
    ("Duplicate protection: rejected late commits (total)", "short", [("sum(asi_rejected_commits_total)", "rejected")], "stat"),
    ("Scheduler: decisions per second", "short",
     [("sum(rate(asi_sched_assignments_total[1m]))", "assigned/s"), ("sum(rate(asi_sched_no_warm_sandbox_total[1m]))", "no warm sandbox/s")], "timeseries"),
    ("Scheduler tick p99", "s", [("histogram_quantile(0.99, sum by (le) (rate(asi_sched_tick_seconds_bucket[2m])))", "p99")], "timeseries"),
    ("Leader", "short", [("max(asi_sched_is_leader)", "has leader"), ("sum(asi_sched_leadership_acquired_total)", "leadership changes")], "stat"),
    ("Worker attempts by outcome", "short", [("sum by (outcome) (rate(asi_worker_attempts_total[1m])) * 60", "{{outcome}}/min")], "timeseries"),
    ("In-run reuse resets", "short", [("sum by (outcome) (rate(asi_sandbox_resets_total[1m])) * 60", "{{outcome}}/min")], "timeseries"),
]


def main():
    panels = []
    for i, (title, unit, targets, kind) in enumerate(PANELS):
        panels.append({
            "id": i + 1, "type": kind, "title": title,
            "datasource": {"type": "prometheus", "uid": "${datasource}"},
            "gridPos": {"x": (i % 2) * 12, "y": (i // 2) * 8, "w": 12, "h": 8},
            "fieldConfig": {"defaults": {"unit": unit}, "overrides": []},
            "targets": [{"refId": chr(65 + j), "expr": e, "legendFormat": lg} for j, (e, lg) in enumerate(targets)],
        })
    dash = {
        "title": "asi: agent sandbox infrastructure", "uid": "asi-main", "schemaVersion": 39, "version": 1,
        "time": {"from": "now-1h", "to": "now"}, "refresh": "10s", "tags": ["asi"],
        "templating": {"list": [{"name": "datasource", "type": "datasource", "query": "prometheus", "label": "Prometheus"}]},
        "panels": panels,
    }
    root = os.path.join(os.path.dirname(__file__), "..", "..")
    with open(os.path.join(root, "deploy", "grafana", "asi-dashboard.json"), "w") as f:
        json.dump(dash, f, indent=1)
        f.write("\n")


if __name__ == "__main__":
    main()
