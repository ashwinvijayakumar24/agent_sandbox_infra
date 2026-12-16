#!/usr/bin/env bash
# Runs one benchmark arm. Runs on the control node (push.sh copies it there).
#
#   arm.sh NAME BACKEND RUNTIME [asi-bench or asi-k8s-jobs flags...]
#     BACKEND  asi | agent-sandbox | jobs
#     RUNTIME  gvisor | runc
# Environment (asi and agent-sandbox):
#   SLOTS    worker slots over all nodes (96); for jobs, unfinished Jobs at once
#   POOL     unclaimed warm pods kept by the pool controller (48)
#   TARGET   claimed idle sandboxes kept by each of the 2 pool managers (24)
#   QPS, BURST  client-side API limit of controller and pool managers (0 = none)
#   TASKS (3000), SCALE model latency multiplier (0.2), NOTE
set -euo pipefail
cd ~/asi; export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
NAME=$1 BACKEND=$2 RT=$3; shift 3
SLOTS=${SLOTS:-96} POOL=${POOL:-48} TARGET=${TARGET:-24} QPS=${QPS:-0} BURST=${BURST:-0} TASKS=${TASKS:-3000} SCALE=${SCALE:-0.2}
k() { kubectl -n asi "$@"; }
nodes=$(kubectl get nodes -l asi/role=worker --no-headers | grep -cw Ready)
rc=$([ "$RT" = runc ] && echo null || echo "\"$RT\"")
note="$nodes worker nodes; backend $BACKEND, runtime $RT; slots $SLOTS, pool $POOL, pool manager target 2x$TARGET, kube qps/burst $QPS/$BURST. ${NOTE:-}"
export ASI_DSN=$(cat ~/dsn)
ours=$POOL theirs=0 managers=2
[ "$BACKEND" = agent-sandbox ] && ours=0 theirs=$POOL
[ "$BACKEND" = jobs ] && ours=0 managers=0

snapshot() { # kubelet pod-start histograms, API server request counts
  for n in $(kubectl get nodes -o name | cut -d/ -f2); do
    kubectl get --raw "/api/v1/nodes/$n/proxy/metrics" 2>/dev/null | grep -E '^kubelet_(pod_start_(sli_)?duration|runtime_operations_duration|pleg_relist_duration|pod_worker_duration)_?seconds_(sum|count)|^kubelet_pod_start_sli_duration_seconds_bucket' > "$1-kubelet-$n.txt" || true
  done
  kubectl get --raw /metrics | grep -E '^apiserver_request_(total|duration_seconds_(sum|count))' | grep -E 'resource="(pods|jobs|sandboxes|sandboxclaims|sandboxpools|leases|events)"' > "$1-apiserver.txt" || true
}

# Empty the previous arm's sandboxes first, so every arm starts the same way.
k scale deploy/asi-poolmgr deploy/asi-worker --replicas 0 >/dev/null
k delete sandboxpool,sandboxwarmpools,sandboxclaims,jobs --all --wait=true >/dev/null 2>&1 || true
for _ in $(seq 90); do [ "$(k get pods --no-headers 2>/dev/null | grep -vcE '^asi-(controller|scheduler)')" = 0 ] && break; sleep 2; done

k patch deploy asi-controller --type json -p "[{\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/command\",\"value\":[\"/usr/local/bin/asi-k8s-controller\",\"--leader-elect\",\"--kube-qps\",\"$QPS\",\"--kube-burst\",\"$BURST\"]}]" >/dev/null
k rollout status deploy/asi-controller --timeout=120s >/dev/null
if [ "$ours" -gt 0 ]; then
  sed -e "s/replicas: 8/replicas: $ours/; s/runtimeClassName: gvisor/runtimeClassName: $rc/" k8s/sandboxpool.yaml | k apply -f - >/dev/null
  until [ "$(k get sandboxpool default -o jsonpath='{.status.ready}')" = "$ours" ]; do sleep 1; done
fi
if [ "$theirs" -gt 0 ]; then
  sed -e "s/replicas: 8/replicas: $theirs/; s/runtimeClassName: gvisor/runtimeClassName: $rc/" k8s/agent-sandbox/pool.yaml | k apply -f - >/dev/null
  until [ "$(k get sandboxwarmpool asi-default -o jsonpath='{.status.readyReplicas}')" = "$theirs" ]; do sleep 1; done
fi
kind=kubernetes kpool=default; [ "$BACKEND" = agent-sandbox ] && kind=agent-sandbox kpool=asi-default
if [ $managers -gt 0 ]; then
  k patch deploy asi-poolmgr --type json -p "[{\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/command\",\"value\":[\"/usr/local/bin/asi-poolmgr\",\"--backend\",\"$kind\",\"--pool\",\"default\",\"--k8s-pool\",\"$kpool\",\"--target\",\"$TARGET\",\"--max-creating\",\"$TARGET\",\"--kube-qps\",\"$QPS\",\"--kube-burst\",\"$BURST\",\"--metrics\",\":9100\"]}]" >/dev/null
  k patch deploy asi-worker --type json -p "[{\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/command\",\"value\":[\"/usr/local/bin/asi-worker\",\"--capacity\",\"$((SLOTS / nodes))\",\"--metrics\",\":9100\"]}]" >/dev/null
  k scale deploy/asi-poolmgr --replicas $managers >/dev/null; k scale deploy/asi-worker --replicas "$nodes" >/dev/null
  k rollout status deploy/asi-poolmgr --timeout=120s >/dev/null; k rollout status deploy/asi-worker --timeout=120s >/dev/null
  for _ in $(seq 120); do
    [ "$(psql "$ASI_DSN" -tAc "SELECT count(*) FROM sandboxes x JOIN agents a ON a.id=x.agent_id WHERE x.state='warm' AND a.heartbeat_at > now() - interval '5 s'")" -ge $((managers * TARGET)) ] && break; sleep 1
  done
  sleep 10 # let the pool refill behind the pool managers' claims
fi

raw=$(mktemp -d); snapshot "$raw/before"; t0=$(date -u +%FT%TZ)
set +e
if [ "$BACKEND" = jobs ]; then
  ./asi-k8s-jobs --name "$NAME" --tasks "$TASKS" --max-active "$SLOTS" --runtime-class "$([ "$RT" = runc ] || echo "$RT")" \
    --latency-scale "$SCALE" --kube-qps "$QPS" --kube-burst "$BURST" --note "$note" --runs ~/runs "$@" > "$raw/bench.out" 2> "$raw/bench.err"
else
  ./asi-bench --name "$NAME" --traces traces.jsonl.gz --tasks "$TASKS" --latency-scale "$SCALE" --heartbeat-s 10 \
    --note "$note" --runs ~/runs "$@" > "$raw/bench.out" 2> "$raw/bench.err"
fi
code=$?
set -e
snapshot "$raw/after"; echo "$t0 $(date -u +%FT%TZ)" > "$raw/window.txt"
kubectl get nodes -o wide > "$raw/nodes.txt"; k get pods -o wide > "$raw/pods_at_end.txt"
for d in controller poolmgr scheduler worker; do
  for p in $(k get pods -l app=asi-$d -o name); do
    k logs "$p" --tail=3000 > "$raw/$(basename "$p").log" 2>/dev/null || true
    ip=$(k get "$p" -o jsonpath='{.status.podIP}'); port=$([ $d = controller ] && echo 8080 || echo 9100)
    curl -fsS -m 5 "http://$ip:$port/metrics" | grep -E '^(asi_|rest_client_requests_total|controller_runtime_reconcile_time_seconds_(sum|count)|workqueue_depth)' > "$raw/$(basename "$p").metrics" || true
  done
done
dir=$(sed -n 's/^run folder: //p' "$raw/bench.out")
[ -n "$dir" ] || { cat "$raw/bench.err" "$raw/bench.out"; exit 1; }
cp -r "$raw"/. "$dir/raw/"; chmod -R a+rX "$dir"
echo "exit=$code $dir"
python3 - "$dir/summary.json" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]))
print({k:(round(v,3) if isinstance(v,float) else v) for k,v in s.items() if k not in('mismatch_episodes','run_id')})
PY
