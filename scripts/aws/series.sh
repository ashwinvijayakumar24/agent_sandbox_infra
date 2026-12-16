#!/usr/bin/env bash
# The main comparison (docs/PLAN.md arms 7 to 10) in a rotated order, so slow drift
# does not favor one arm. Runs on the control node.
#   series.sh [rounds | tuned]
# Jobs run at the asi arms' 96 slots and also at 192, because a Job holds its
# slot during pod start and cleanup while an asi worker slot does not.
set -uo pipefail
cd "$(dirname "$0")"
arm() { SLOTS=${SL:-96} POOL=96 TARGET=24 TASKS=${TASKS:-3000} NOTE="round $R" bash arm.sh "$@" --timeout 12m 2>&1 | cut -c1-600; }
a1() { arm "${PRE:-m9}_jobs96_gvisor" jobs gvisor; }
a2() { arm "${PRE:-m9}_asi_gvisor" asi gvisor; }
a3() { arm "${PRE:-m9}_asi_runc" asi runc; }
a4() { arm "${PRE:-m9}_agentsandbox_gvisor" agent-sandbox gvisor; }
a5() { SL=192 arm "${PRE:-m9}_jobs192_gvisor" jobs gvisor; }
rounds() { # default: stock Kubernetes limits; tuned: after tune.sh
  R=1; a1; a2; a3; a4; a5
  R=2; a4; a5; a1; a2; a3
}
tuned() { PRE=m9t; R=tuned-1; a3; a1; a4; a2; a5; R=tuned-2; a2; a4; a1; a3; }
"${1:-rounds}"
echo SERIES DONE
