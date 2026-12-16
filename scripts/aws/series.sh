#!/usr/bin/env bash
# The main comparison (PLAN.md arms 7 to 10): three rounds over the arms, in
# a rotated order so slow drift does not favor one. Runs on the control node.
# Jobs run at the asi arms' 96 slots and also at 192, because a Job holds its
# slot during pod start and cleanup while an asi worker slot does not.
set -uo pipefail
cd "$(dirname "$0")"
arm() { SLOTS=${SL:-96} POOL=96 TARGET=24 TASKS=${TASKS:-3000} NOTE="round $R" bash arm.sh "$@" --timeout 12m 2>&1 | cut -c1-600; }
a1() { arm "m9_jobs96_gvisor" jobs gvisor; }
a2() { arm "m9_asi_gvisor" asi gvisor; }
a3() { arm "m9_asi_runc" asi runc; }
a4() { arm "m9_agentsandbox_gvisor" agent-sandbox gvisor; }
a5() { SL=192 arm "m9_jobs192_gvisor" jobs gvisor; }
R=1; a1; a2; a3; a4; a5
R=2; a4; a5; a1; a2; a3
R=3; a3; a1; a5; a4; a2
echo SERIES DONE
