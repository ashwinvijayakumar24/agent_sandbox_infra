#!/usr/bin/env bash
# Starts a throwaway pod under the gvisor RuntimeClass and prints its kernel
# messages: under gVisor, dmesg shows gVisor's own boot lines instead of the
# host kernel's. Exits non-zero if the pod does not run under gVisor.
set -euo pipefail
CTX=kind-${CLUSTER:-asi}
kubectl --context "$CTX" delete pod gvisor-check --ignore-not-found --wait=true >/dev/null
kubectl --context "$CTX" run gvisor-check --image=asi-sandbox:dev --image-pull-policy=Never --restart=Never \
  --overrides='{"spec":{"runtimeClassName":"gvisor"}}' --command -- sh -c 'dmesg | head -3; uname -a'
if ! kubectl --context "$CTX" wait --for=jsonpath='{.status.phase}'=Succeeded pod/gvisor-check --timeout=90s; then
  kubectl --context "$CTX" describe pod gvisor-check | tail -20
  exit 1
fi
out=$(kubectl --context "$CTX" logs gvisor-check)
echo "$out"
kubectl --context "$CTX" delete pod gvisor-check --wait=false >/dev/null
echo "$out" | grep -qi gvisor
