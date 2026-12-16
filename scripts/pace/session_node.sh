#!/bin/bash
# One node's part of scripts/pace/session.sbatch (run by srun on every node).
#
# With ASI_FAULTS=1, node 0 injects the PACE faults of docs/PLAN.md section 3.1
# while the benchmark runs, by writing command files that sandbox nodes act
# on (no SSH between nodes needed):
#   every 60 s  kill -9 the worker on a random sandbox node (restarted 1 s later)
#   every 20 s  kill -9 a random sandbox container on a random node
#   at 45 s     kill -9 the scheduler leader (the standby takes over; restarted)
#   at 75 s     kill -9 and restart asi-api while asi-bench streams results through it
#   at 100 s    lose the last sandbox node entirely (pool manager, worker, containers)
set -u
STORE=$ASI_STORE
ASI=$STORE/asi
# Run node-local copies of the binaries. Project storage is a network file
# system: replacing a binary there (scripts/pace/sync.sh) while a job on
# another node runs it makes that process die with SIGBUS, which killed four
# Checkpoint A sessions on 2026-12-14.
BIN=/tmp/asi-bin-$SLURM_JOB_ID-${SLURM_NODEID:-0}
mkdir -p "$BIN" && cp -p $ASI/bin/linux_amd64/* "$BIN/"
J=$ASI_JOBDIR
NODE=$SLURM_NODEID
IP=$(hostname -I | awk '{print $1}')
LOG=$J/node$NODE
mkdir -p "$LOG"
cd "$ASI"
export ASI_GIT_SHA=$(awk '{print $1}' GIT_SHA 2>/dev/null)
# Reuse needs sandboxd's Reset, which images built before commit 89211ac
# lack; their resets all fail and every task silently gets a fresh sandbox
# (this voided the first reuse arm on 2026-12-14). Images built since record
# their commit, so refuse a reuse run on an image without one.
# (The Firecracker root filesystem is always built from the current sandboxd.)
if [ "${ASI_BACKEND:-podman}" = podman ] && { [ "${ASI_REUSE_MAX:-0}" != 0 ] || [ "${ASI_MODE:-bench}" = m6 ]; } && [ ! -s "$STORE/asi_images/asi-sandbox-pace.commit" ]; then
  echo "sandbox image predates sandboxd Reset; rebuild it with scripts/pace/build_image.sbatch" | tee "$LOG/IMAGE_TOO_OLD" >&2
  exit 1
fi
pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null; done; wait; }
trap cleanup EXIT
fault() { echo "$(date +%s.%N) $*" | tee -a "$LOG/faults.txt"; }

if [ "$NODE" = 0 ]; then
  PG=$STORE/envs/asi_pg/bin
  D=/tmp/asi-pg-$SLURM_JOB_ID
  PW=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
  echo "$PW" > /tmp/asi-pgpw-$SLURM_JOB_ID
  "$PG/initdb" -D "$D" -U asi --auth-local=trust --auth-host=scram-sha-256 --pwfile=/tmp/asi-pgpw-$SLURM_JOB_ID > "$LOG/initdb.log"
  echo "host all all 0.0.0.0/0 scram-sha-256" >> "$D/pg_hba.conf"
  "$PG/pg_ctl" -D "$D" -l "$LOG/postgres.log" -w start -o \
    "-p 15432 -k /tmp -c listen_addresses=$IP -c max_connections=400 -c shared_buffers=2GB -c synchronous_commit=off"
  "$PG/createdb" -h /tmp -p 15432 -U asi asi
  DSN="postgres://asi:$PW@$IP:15432/asi?sslmode=disable"
  umask 077; echo "$DSN" > "$J/dsn.tmp" && mv "$J/dsn.tmp" "$J/dsn"; umask 022
  export ASI_DSN=$DSN
  start_api() { "$BIN/asi-api" --listen "$IP:18080" --metrics "$IP:19090" >> "$LOG/api.log" 2>&1 & API=$!; }
  start_sched() { "$BIN/asi-scheduler" --metrics "$IP:1910$1" ${ASI_SCHED_FLAGS:-} >> "$LOG/sched$1.log" 2>&1 & eval "SCHED$1=$!"; }
  start_api; sleep 2  # the API applies migrations
  start_sched 0; start_sched 1
  # Wait for every sandbox node to report ready, then for warm pools.
  want=$((SLURM_JOB_NUM_NODES - 1))
  for _ in $(seq 600); do [ "$(ls "$J"/ready_* 2>/dev/null | wc -l)" -ge "$want" ] && break; sleep 1; done
  target=$((want * ${ASI_TARGET:-32} * 8 / 10))
  [ "${ASI_COLD:-0}" = 1 ] && target=0  # cold arm: pools start empty by design
  for _ in $(seq 300); do
    n=$("$PG/psql" -h /tmp -p 15432 -U asi -d asi -tAc "select count(*) from sandboxes where state='warm'")
    [ "${n:-0}" -ge "$target" ] && break; sleep 1
  done
  echo "warm sandboxes at start: $n (target $target)" | tee "$LOG/warm.txt"
  if [ "${ASI_MODE:-bench}" = m6 ]; then
    # M6: the RL repo's sandbox tests and M5 benchmark through RemoteSandbox.
    PY=$STORE/envs/grpo/bin/python
    RL=$STORE/asi_rl_frozen
    OUT=$STORE/asi_runs/bench_runs/$(date +%Y-%m-%dT%H%M)_m6_remote_sandbox${ASI_M6_PYTEST_ONLY:+_pytest}_$(echo "$ASI_GIT_SHA" | cut -c1-7)
    mkdir -p "$OUT/raw"
    { echo "{\"job\": \"$SLURM_JOB_ID\", \"sandbox_nodes\": $want, \"cores_per_node\": $SLURM_CPUS_ON_NODE,"
      echo " \"rl_commit\": \"$(git -C "$RL" rev-parse HEAD)\", \"asi_commit\": \"$ASI_GIT_SHA\", \"target_per_node\": ${ASI_TARGET:-32},"
      echo " \"cpu\": \"$(lscpu | sed -n 's/^Model name: *//p')\"}"; } > "$OUT/config.json"
    # pytest-asyncio lives in an overlay, not in the shared grpo env (the RL
    # repo's suite needs it for its async tests).
    export ASI_API_URL="http://$IP:18080" PYTHONPATH="$RL:$ASI/clients/python:$STORE/envs/asi_pytest_overlay"
    ( cd "$RL" && "$PY" -m pytest -q -rs "$ASI/clients/python/tests/test_rl_sandbox_suite.py" ) > "$OUT/raw/pytest_remote.txt" 2>&1
    for rm in $([ "${ASI_M6_PYTEST_ONLY:-0}" = 1 ] || echo 0 20); do
      ( cd "$RL" && ASI_REUSE_MAX=$rm "$PY" -m asi_sandbox.bench_m5 --levels 16 64 128 256 --timeout-frac 0.0 \
          --out "$OUT/raw/reuse$rm" ) > "$OUT/raw/bench_reuse$rm.log" 2>&1
    done
    [ "${ASI_M6_PYTEST_ONLY:-0}" = 1 ] || ( cd "$RL" && ASI_REUSE_MAX=20 "$PY" -m asi_sandbox.bench_m5 --levels 64 256 --timeout-frac 0.05 --stop-on fail \
        --out "$OUT/raw/reuse20_tf0.05_stopfail" ) > "$OUT/raw/bench_reuse20_tf005.log" 2>&1
    echo "m6 run folder: $OUT" > "$LOG/bench.out"
    sleep 1 & BENCH=$!
  elif [ "${ASI_MODE:-bench}" = serve ]; then
    # Keep the control plane and sandboxes up for another job (the M6 GRPO
    # check on a GPU node): publish the API address, then wait until that
    # job touches $J/stop, or ASI_SERVE_MIN minutes pass.
    # With ASI_SERVE_FOR=<GPU job id> the address goes where that job looks
    # for it (it submits this session with --dependency=after:<itself>).
    SD=$J; [ -n "${ASI_SERVE_FOR:-}" ] && SD=$STORE/asi_runs/serve_for_$ASI_SERVE_FOR
    mkdir -p "$SD"; rm -f "$SD/stop"
    echo "http://$IP:18080" > "$SD/api_url"
    echo "serving at http://$IP:18080 until $SD/stop" > "$LOG/bench.out"
    ( end=$(( $(date +%s) + ${ASI_SERVE_MIN:-120} * 60 ))
      while [ ! -e "$SD/stop" ] && [ "$(date +%s)" -lt "$end" ]; do sleep 5; done
      rm -f "$SD/api_url" ) &
    BENCH=$!
  elif [ "${ASI_MODE:-bench}" = fair ]; then
    # M7: four tenants (weights 2:1, a capped tenant, RL-priority bursts)
    # saturating every sandbox node for ASI_FAIR_MIN minutes.
    "$BIN/asi-fair" --traces "$ASI_TRACES" --name "${ASI_NAME:-m7_fairness_pace}" --duration "${ASI_FAIR_MIN:-10}m" \
      --latency-scale "${ASI_LATENCY_SCALE:-0.3}" --python python3 \
      --note "PACE session $SLURM_JOB_ID, $want sandbox nodes x ${ASI_TARGET:-32} sandboxes / ${ASI_CAPACITY:-32} slots, ${ASI_BACKEND:-podman}, sched_flags=${ASI_SCHED_FLAGS:-}" \
      --scrape "http://$IP:19100/metrics,http://$IP:19101/metrics" \
      --runs "$STORE/asi_runs/bench_runs" > "$LOG/bench.out" 2> "$LOG/bench.err" &
    BENCH=$!
  else
  "$BIN/asi-bench" --traces "$ASI_TRACES" --tasks "${ASI_TASKS:-4000}" --name "${ASI_NAME:-m25_podman_session}" \
    --latency-scale "${ASI_LATENCY_SCALE:-0}" --python python3 --heartbeat-s 10 --reuse-max "${ASI_REUSE_MAX:-0}" --rate "${ASI_RATE:-0}" \
    --stream-api "http://$IP:18080" \
    --note "PACE session $SLURM_JOB_ID, $want sandbox nodes, ${ASI_BACKEND:-podman}, fc_snapshot=${ASI_FC_SNAPSHOT:-0}, faults=${ASI_FAULTS:-0}, reuse_max=${ASI_REUSE_MAX:-0}, rate=${ASI_RATE:-0}/s, cold=${ASI_COLD:-0}, target=${ASI_TARGET:-32}, capacity=${ASI_CAPACITY:-32}, pool_flags=${ASI_POOL_FLAGS:-}" \
    --runs "$STORE/asi_runs/bench_runs" --timeout 70m > "$LOG/bench.out" 2> "$LOG/bench.err" &
  BENCH=$!
  fi
  if [ "${ASI_FAULTS:-0}" = 1 ]; then
    t0=$(date +%s); lost=""; leader_done=0; api_done=0; node_done=0
    while kill -0 $BENCH 2>/dev/null; do
      sleep 1; t=$(( $(date +%s) - t0 ))
      live=(); for k in $(seq 1 "$want"); do [ "$k" != "$lost" ] && live+=("$k"); done
      if [ $((t % 60)) = 59 ]; then k=${live[$RANDOM % ${#live[@]}]}; fault "kill_worker node$k"; touch "$J/fault_${k}_worker_$t"; fi
      if [ $((t % 20)) = 19 ]; then k=${live[$RANDOM % ${#live[@]}]}; fault "kill_sandbox node$k"; touch "$J/fault_${k}_sandbox_$t"; fi
      if [ $t -ge 45 ] && [ $leader_done = 0 ]; then
        leader_done=1
        for i in 0 1; do
          if curl -s "http://$IP:1910$i/metrics" | grep -q '^asi_sched_is_leader 1'; then
            p=$(eval echo \$SCHED$i); fault "kill_leader sched$i pid $p"; kill -9 "$p"; sleep 2; start_sched "$i"; break
          fi
        done
      fi
      if [ $t -ge 75 ] && [ $api_done = 0 ]; then
        api_done=1; fault "kill_api pid $API"; kill -9 "$API"; sleep 2; start_api
      fi
      if [ $t -ge 100 ] && [ $node_done = 0 ] && [ "$want" -ge 2 ]; then
        node_done=1; lost=$want; fault "lose_node node$lost"; touch "$J/fault_${lost}_node_$t"
      fi
    done
  fi
  wait $BENCH; echo "bench_exit=$?" | tee -a "$LOG/bench.out"
  for p in 19100 19101 19090; do curl -s "http://$IP:$p/metrics" > "$LOG/metrics_$p.txt"; done
  "$PG/psql" -h /tmp -p 15432 -U asi -d asi -c "select state, coalesce(failure,'') failure, count(*) from attempts group by 1,2 order by 3 desc" > "$LOG/attempts.txt"
  "$PG/pg_dump" -h /tmp -p 15432 -U asi -d asi | gzip > "$LOG/db.sql.gz"
  touch "$J/done"
  # Sandbox nodes need the database while they shut down (to mark their
  # sandboxes dead), so wait for their "stopped" markers first.
  for _ in $(seq 120); do [ "$(ls "$J"/stopped_* 2>/dev/null | wc -l)" -ge "$want" ] && break; sleep 1; done
  kill "$API" "$SCHED0" "$SCHED1" 2>/dev/null; cleanup; trap - EXIT
  "$PG/pg_ctl" -D "$D" -m fast stop
  rm -rf "$D" /tmp/asi-pgpw-$SLURM_JOB_ID
else
  if [ "${ASI_BACKEND:-podman}" = firecracker ]; then
    # Node-local copies: VMs read their kernel and root disk from local disk,
    # not the network file system. Sum of VM memory stays below the job's
    # memory minus 4 GiB for the pool manager, worker and page cache.
    FCL=/tmp/asi-fc-$SLURM_JOB_ID
    mkdir -p "$FCL"
    cp "$STORE/asi_fc/release-v1.18.0-x86_64/firecracker-v1.18.0-x86_64" "$FCL/firecracker"
    cp "$(ls "$STORE"/asi_fc/dl/vmlinux-* | grep -v config | tail -1)" "$FCL/vmlinux"
    cp "$STORE/asi_fc/rootfs.ext4" "$FCL/rootfs.ext4"
    cp "$STORE/asi_fc/rootfs.ext4.commit" "$LOG/image_commit.txt"
    budget=$(( ${SLURM_MEM_PER_NODE:-24576} - 4096 ))
    POOL_BACKEND="--backend firecracker --fc-bin $FCL/firecracker --fc-kernel $FCL/vmlinux --fc-rootfs $FCL/rootfs.ext4
      --fc-vcpus ${ASI_FC_VCPUS:-1} --fc-mem-mb ${ASI_FC_MEM_MB:-512} --fc-mem-budget-mb $budget --dir $FCL/vms"
    [ "${ASI_FC_SNAPSHOT:-0}" = 1 ] && POOL_BACKEND="$POOL_BACKEND --fc-snapshot"
    kill_one_sandbox() {
      p=$(pgrep -f "^$FCL/firecracker" | shuf -n 1)
      [ -n "$p" ] && kill -9 "$p" && echo "firecracker pid $p"
    }
    kill_all_sandboxes() { pkill -9 -f "$FCL/firecracker"; }
  else
    . "$ASI/scripts/pace/podman_env.sh"
    podman load -q -i "$STORE/asi_images/asi-sandbox-pace.tar" > "$LOG/load.log" 2>&1
    podman image inspect localhost/asi-sandbox:pace --format '{{index .Labels "asi.commit"}}' > "$LOG/image_commit.txt" 2>&1 || true
    POOL_BACKEND="--backend podman --image localhost/asi-sandbox:pace --memory-mb 0 --pids-limit 0"
    kill_one_sandbox() {
      c=$(podman ps --filter "label=asi.agent=$AG" --format '{{.Names}}' | shuf -n 1)
      [ -n "$c" ] && podman kill --signal KILL "$c" > /dev/null 2>&1 && echo "$c"
    }
    kill_all_sandboxes() { podman kill --all --signal KILL > /dev/null 2>&1; }
  fi
  for _ in $(seq 300); do [ -s "$J/dsn" ] && break; sleep 1; done
  export ASI_DSN=$(cat "$J/dsn")
  AG=ag-$SLURM_JOB_ID-$NODE
  # M6 callers reach sandboxes through RunOnce, with no scheduler bounding
  # how many they hold, so cap the node's live sandboxes at its budget
  # (otherwise the pool grows with client concurrency).
  MAXTOTAL=${ASI_MAX_TOTAL:-0}
  case "${ASI_MODE:-bench}" in m6|serve) MAXTOTAL=${ASI_MAX_TOTAL:-${ASI_TARGET:-32}} ;; esac
  # shellcheck disable=SC2086  # POOL_BACKEND is a word list
  "$BIN/asi-poolmgr" $POOL_BACKEND --advertise "$IP" \
    --target "${ASI_TARGET:-32}" --max-creating 8 --max-total "$MAXTOTAL" --id "$AG" ${ASI_POOL_FLAGS:-} \
    --metrics "$IP:19200" > "$LOG/poolmgr.log" 2>&1 &
  PM=$!
  nw=0
  start_worker() { "$BIN/asi-worker" --capacity "${ASI_CAPACITY:-32}" --id "w-$SLURM_JOB_ID-$NODE-$nw" --metrics "$IP:19300" >> "$LOG/worker.log" 2>&1 & WK=$!; nw=$((nw + 1)); }
  start_worker
  touch "$J/ready_$NODE"
  lostnode=0
  while [ ! -e "$J/done" ]; do
    sleep 1
    for f in "$J"/fault_${NODE}_*; do
      # Handled faults are renamed to *.done; never act on one twice.
      case "$f" in *.done) continue ;; esac
      [ -e "$f" ] || continue
      case "$f" in
        *_worker_*) kill -9 "$WK"; fault "killed worker pid $WK"; sleep 1; start_worker ;;
        *_sandbox_*) c=$(kill_one_sandbox); fault "killed sandbox ${c:-(${ASI_BACKEND:-podman})}" ;;
        *_node_*) fault "losing node: kill -9 pool manager $PM, worker $WK and all sandboxes"
                  kill -9 "$PM" "$WK"; kill_all_sandboxes; lostnode=1 ;;
      esac
      mv "$f" "$f.done"
    done
  done
  if [ $lostnode = 0 ]; then
    curl -s "http://$IP:19200/metrics" > "$LOG/metrics_poolmgr.txt"
    curl -s "http://$IP:19300/metrics" > "$LOG/metrics_worker.txt"
    kill "$PM" "$WK" 2>/dev/null; wait "$PM" 2>/dev/null
  fi
  if [ "${ASI_BACKEND:-podman}" = firecracker ]; then
    pgrep -af "$FCL/firecracker" > "$LOG/vms_left.txt"
    kill_all_sandboxes; rm -rf "$FCL"
  else
    podman ps -a --format '{{.Names}} {{.Status}}' > "$LOG/containers_left.txt"
    podman rm -af > /dev/null 2>&1
  fi
  touch "$J/stopped_$NODE"
fi
rm -rf "$BIN"
