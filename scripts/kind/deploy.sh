#!/usr/bin/env bash
# Deploys the SandboxPool and the asi control plane into the kind cluster,
# pointed at a Postgres database on the host. Pods reach the host through
# Docker Desktop's host.docker.internal.
#
#   ASI_K8S_DB=asi_k8s scripts/kind/deploy.sh
#
# Environment:
#   ASI_K8S_DB        database name in the host Postgres (created if missing)
#   ASI_PG_CONTAINER  Docker container running that Postgres (default asi-pg)
#   ASI_PG_PORT       its port on the host (default 15432)
#   ASI_POOL_REPLICAS, ASI_POOLMGR_TARGET, ASI_WORKERS: sizes
#   ASI_RUNTIME_CLASS gvisor (default) or "" for runc
set -euo pipefail
CTX=kind-${CLUSTER:-asi}
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
DB=${ASI_K8S_DB:-asi_k8s}
PGC=${ASI_PG_CONTAINER:-asi-pg}
PORT=${ASI_PG_PORT:-15432}
cd "$ROOT"

if ! docker exec "$PGC" psql -U asi -tAc "SELECT 1 FROM pg_database WHERE datname='$DB'" | grep -q 1; then
  docker exec "$PGC" psql -U asi -c "CREATE DATABASE $DB" >/dev/null
fi
# The local test database's DSN (user/password asi). It is created as a
# Secret at deploy time so no credentials live in the manifests.
kubectl --context "$CTX" -n asi create secret generic asi-db \
  --from-literal=dsn="postgres://asi:asi@host.docker.internal:$PORT/$DB?sslmode=disable" \
  --dry-run=client -o yaml | kubectl --context "$CTX" apply -f - >/dev/null

rc=${ASI_RUNTIME_CLASS-gvisor}
sed -e "s/replicas: 8/replicas: ${ASI_POOL_REPLICAS:-8}/" deploy/k8s/sandboxpool.yaml |
  if [ -z "$rc" ]; then grep -v runtimeClassName; else sed "s/runtimeClassName: gvisor/runtimeClassName: $rc/"; fi |
  kubectl --context "$CTX" apply -f -
sed -e "s/--target, \"6\"/--target, \"${ASI_POOLMGR_TARGET:-6}\"/" deploy/k8s/controlplane.yaml |
  kubectl --context "$CTX" apply -f -
kubectl --context "$CTX" -n asi scale deployment/asi-worker --replicas "${ASI_WORKERS:-2}"
kubectl --context "$CTX" -n asi rollout restart deployment/asi-scheduler deployment/asi-poolmgr deployment/asi-worker >/dev/null
for d in asi-scheduler asi-poolmgr asi-worker; do
  kubectl --context "$CTX" -n asi rollout status deployment/$d --timeout=180s
done
echo "control plane up; submit with: ASI_DSN='postgres://asi:asi@127.0.0.1:$PORT/$DB?sslmode=disable' bin/asi-bench ..."
