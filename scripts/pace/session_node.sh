#!/bin/bash
# One node's part of scripts/pace/session.sbatch (run by srun on every node).
set -u
STORE=$ASI_STORE
ASI=$STORE/asi
BIN=$ASI/bin/linux_amd64
J=$ASI_JOBDIR
NODE=$SLURM_NODEID
IP=$(hostname -I | awk '{print $1}')
LOG=$J/node$NODE
mkdir -p "$LOG"
cd "$ASI"
export ASI_GIT_SHA=$(awk '{print $1}' GIT_SHA 2>/dev/null)
pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null; done; wait; }
trap cleanup EXIT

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
  umask 077; echo "$DSN" > "$J/dsn.tmp" && mv "$J/dsn.tmp" "$J/dsn"
  export ASI_DSN=$DSN
  "$BIN/asi-api" --listen "$IP:18080" --metrics "$IP:19090" > "$LOG/api.log" 2>&1 & pids+=($!)
  sleep 2  # the API applies migrations
  for i in 0 1; do "$BIN/asi-scheduler" --metrics "$IP:1910$i" > "$LOG/sched$i.log" 2>&1 & pids+=($!); done
  # Wait for every sandbox node to report ready, then for warm pools.
  want=$((SLURM_JOB_NUM_NODES - 1))
  for _ in $(seq 600); do [ "$(ls "$J"/ready_* 2>/dev/null | wc -l)" -ge "$want" ] && break; sleep 1; done
  target=$((want * ${ASI_TARGET:-32} * 8 / 10))
  for _ in $(seq 300); do
    n=$("$PG/psql" -h /tmp -p 15432 -U asi -d asi -tAc "select count(*) from sandboxes where state='warm'")
    [ "${n:-0}" -ge "$target" ] && break; sleep 1
  done
  echo "warm sandboxes at start: $n (target $target)" | tee "$LOG/warm.txt"
  "$BIN/asi-bench" --traces "$ASI_TRACES" --tasks "${ASI_TASKS:-4000}" --name "${ASI_NAME:-m25_podman_session}" \
    --latency-scale "${ASI_LATENCY_SCALE:-0}" --python python3 --heartbeat-s 10 \
    --note "PACE session $SLURM_JOB_ID, $want sandbox nodes, podman" \
    --runs "$STORE/asi_runs/bench_runs" --timeout 70m > "$LOG/bench.out" 2> "$LOG/bench.err"
  echo "bench_exit=$?" | tee -a "$LOG/bench.out"
  for p in 19100 19101 19090; do curl -s "http://$IP:$p/metrics" > "$LOG/metrics_$p.txt"; done
  "$PG/psql" -h /tmp -p 15432 -U asi -d asi -c "select state, coalesce(failure,'') failure, count(*) from attempts group by 1,2 order by 3 desc" > "$LOG/attempts.txt"
  "$PG/pg_dump" -h /tmp -p 15432 -U asi -d asi | gzip > "$LOG/db.sql.gz"
  touch "$J/done"
  # Sandbox nodes need the database while they shut down (to mark their
  # sandboxes dead), so wait for their "stopped" markers first.
  for _ in $(seq 120); do [ "$(ls "$J"/stopped_* 2>/dev/null | wc -l)" -ge "$want" ] && break; sleep 1; done
  cleanup; trap - EXIT
  "$PG/pg_ctl" -D "$D" -m fast stop
  rm -rf "$D" /tmp/asi-pgpw-$SLURM_JOB_ID
else
  . "$ASI/scripts/pace/podman_env.sh"
  podman load -q -i "$STORE/asi_images/asi-sandbox-pace.tar" > "$LOG/load.log" 2>&1
  for _ in $(seq 300); do [ -s "$J/dsn" ] && break; sleep 1; done
  export ASI_DSN=$(cat "$J/dsn")
  AG=ag-$SLURM_JOB_ID-$NODE
  "$BIN/asi-poolmgr" --backend podman --image localhost/asi-sandbox:pace --advertise "$IP" \
    --target "${ASI_TARGET:-32}" --max-creating 8 --memory-mb 0 --pids-limit 0 --id "$AG" \
    --metrics "$IP:19200" > "$LOG/poolmgr.log" 2>&1 & pids+=($!)
  "$BIN/asi-worker" --capacity "${ASI_CAPACITY:-32}" --id "w-$SLURM_JOB_ID-$NODE" --metrics "$IP:19300" > "$LOG/worker.log" 2>&1 & pids+=($!)
  touch "$J/ready_$NODE"
  while [ ! -e "$J/done" ]; do sleep 2; done
  curl -s "http://$IP:19200/metrics" > "$LOG/metrics_poolmgr.txt"
  curl -s "http://$IP:19300/metrics" > "$LOG/metrics_worker.txt"
  cleanup; trap - EXIT
  podman ps -a --format '{{.Names}} {{.Status}}' > "$LOG/containers_left.txt"
  podman rm -af > /dev/null 2>&1
  touch "$J/stopped_$NODE"
fi
