"""
Draw the README charts from the committed run data. Standard library only.

    python3 scripts/make_figures.py

Every bar is computed from files under benchmarks/runs/; nothing is typed in by
hand. Writes light and dark SVGs to docs/figures/ and prints the values.
"""

from __future__ import annotations

import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RUNS = ROOT / "benchmarks" / "runs"
OUT = ROOT / "docs" / "figures"
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT / "scripts" / "analysis"))
import k8s_steady  # noqa: E402

# Blue and orange stay distinct with common colour blindness, and every bar also
# has a text label and value.
THEMES = {
    "light": {"bg": "#ffffff", "ink": "#191919", "muted": "#666666", "axis": "#d9d9d9",
              "a": "#257de0", "b": "#f47230"},
    "dark": {"bg": "#191919", "ink": "#efefef", "muted": "#9c9c9c", "axis": "#444444",
             "a": "#338ced", "b": "#e76624"},
}
FONT = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Helvetica, Arial, sans-serif"
W, LEFT, RIGHT, BAR = 760, 250, 120, 18


def run(pattern: str) -> Path:
    """The one run folder matching `pattern`; more or fewer is an error."""
    hits = sorted(RUNS.glob(pattern))
    if len(hits) != 1:
        raise SystemExit(f"{pattern}: expected 1 run folder, found {len(hits)}")
    return hits[0]


def summary(pattern: str) -> dict:
    return json.loads((run(pattern) / "summary.json").read_text())


def steady(*patterns: str) -> float:
    """Mean steady rate of these runs: tasks per second over the middle 60%."""
    rates = []
    for p in patterns:
        done = sorted(row[3] for row in k8s_steady.load(str(run(p))))
        a, b = done[len(done) // 5], done[len(done) * 4 // 5]
        rates.append(sum(a <= x < b for x in done) / (b - a))
    return sum(rates) / len(rates)


def first_start(pattern: str) -> float:
    """Seconds from submitting a run to the first task being assigned."""
    created, assigned = [], []
    with open(run(pattern) / "raw" / "tasks.jsonl") as f:
        for line in f:
            t = json.loads(line)
            created.append(k8s_steady.at(t["Created"]))
            assigned.append(k8s_steady.at(t["FirstAssigned"]))
    return min(assigned) - min(created)


def bar_chart(title, subtitle, rows, xmax, legend, theme) -> str:
    """rows: (label, value, text, series 'a'|'b', starts_group)."""
    t = THEMES[theme]
    parts, y = [], 84 + (24 if legend else 0)
    for label, value, text, series, group in rows:
        y += 14 if group else 0
        w = max(value / xmax * (W - LEFT - RIGHT), 1)
        r = min(4, w / 2)
        mid = y + BAR / 2 + 4.5
        parts.append(
            f'<text x="{LEFT - 12}" y="{mid}" text-anchor="end" fill="{t["ink"]}">{label}</text>'
            f'<path d="M{LEFT} {y}h{w - r:.1f}q{r} 0 {r} {r}v{BAR - 2 * r}q0 {r} -{r} {r}'
            f'H{LEFT}z" fill="{t[series]}"/>'
            f'<text x="{LEFT + w + 8:.1f}" y="{mid}" fill="{t["ink"]}" '
            f'font-weight="600">{text}</text>')
        y += BAR + 10
    top = 78 + (24 if legend else 0)
    key, x = "", 24
    for series, name in legend:
        key += (f'<rect x="{x}" y="76" width="12" height="12" rx="3" fill="{t[series]}"/>'
                f'<text x="{x + 18}" y="86.5" fill="{t["muted"]}">{name}</text>')
        x += 40 + 7 * len(name)
    h = y + 12
    alt = "; ".join(f"{label}: {text}" for label, _, text, _, _ in rows)
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {h}" width="{W}" '
            f'height="{h}" font-family="{FONT}" font-size="13" role="img">'
            f"<title>{title}. {alt}</title>"
            f'<rect width="{W}" height="{h}" rx="8" fill="{t["bg"]}"/>'
            f'<text x="24" y="34" font-size="17" font-weight="600" fill="{t["ink"]}">{title}</text>'
            f'<text x="24" y="56" fill="{t["muted"]}">{subtitle}</text>{key}'
            f'<line x1="{LEFT}" y1="{top}" x2="{LEFT}" y2="{y - 4}" stroke="{t["axis"]}"/>'
            + "".join(parts) + "</svg>\n")


def kubernetes():
    names = [
        ("This system, sandbox reuse", "a", ["*_m9t_asi_gvisor_reuse20_*"]),
        ("This system, fresh sandboxes", "a", ["*T0439_m9t_asi_gvisor_*", "*T0447_m9t_asi_gvisor_*"]),
        ("Agent Sandbox warm pool", "b",
         ["*T0436_m9t_agentsandbox_*", "*T0450_m9t_agentsandbox_*"]),
        ("Plain Jobs, 192 at once", "b", ["*_m9t_jobs192_*"]),
        ("Plain Jobs, 96 at once", "b", ["*T0432_m9t_jobs96_*", "*T0454_m9t_jobs96_*"]),
    ]
    rows = []
    for label, series, patterns in names:
        v = steady(*patterns)
        n = "1 run" if len(patterns) == 1 else f"{len(patterns)} runs"
        rows.append((label, v, f"{v:.1f} ({n})", series, label.startswith("Agent")))
    return ("Tasks finished per second on Kubernetes",
            "Three 16-vCPU EC2 nodes, gVisor, Kubernetes limits raised for every setup",
            rows, 36, [("a", "This system"), ("b", "Alternatives")])


def overcommit():
    rows = []
    for label, pattern in (("1 sandbox per core", "*_ckA_arm5_oc1x_c9b29a4"),
                           ("2 sandboxes per core", "*_ckA_arm5_oc2x_7ff4045"),
                           ("4 sandboxes per core", "*_ckA_arm5_oc4x_7ff4045")):
        v = summary(pattern)["trajectories_per_hour"]
        rows.append((label, v, f"{v:,.0f}", "a", False))
    return ("Agent runs finished per hour on the same 16 cores",
            "3,000 replayed runs with one fifth of the recorded model wait; one run per bar",
            rows, 72000, [])


def submit():
    rows = []
    for label, pattern, series in (
            ("Before the fix", "*_scale_podman_11n_oc2x_e7540d3", "b"),
            ("After, run 1", "*_scale_podman_11n_oc2x_dedup_*", "a"),
            ("After, run 2", "*_scale_podman_11n_oc2x_hb_*", "a")):
        v = first_start(pattern)
        rows.append((label, v, f"{v:.0f} s", series, False))
    return ("Wait before the first of 50,000 tasks could start",
            "11 nodes, 264 sandboxes; the fix stores each distinct task description once",
            rows, 85, [("b", "Before"), ("a", "After")])


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    for name, fn in (("kubernetes_throughput", kubernetes), ("cpu_overcommit", overcommit),
                     ("submit_stall", submit)):
        spec = fn()
        for theme in THEMES:
            (OUT / f"{name}_{theme}.svg").write_text(bar_chart(*spec, theme))
        print(name, [(r[0], r[2]) for r in spec[2]])


if __name__ == "__main__":
    main()
