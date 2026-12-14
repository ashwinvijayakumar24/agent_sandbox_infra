#!/usr/bin/env bash
# Creates the kind cluster "asi" with gVisor, loads the images and installs
# the CRD, the RuntimeClass and the controller. Does not change kubectl's
# current context: every command here passes --context kind-asi.
#
#   scripts/kind/up.sh            # cluster + controller
#   scripts/kind/deploy.sh        # control plane (needs Postgres)
set -euo pipefail
CLUSTER=${CLUSTER:-asi}
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
CTX="kind-$CLUSTER"
cd "$ROOT"

prev=$(kubectl config current-context 2>/dev/null || true)
if ! kind get clusters | grep -qx "$CLUSTER"; then
  kind create cluster --config "$HERE/cluster.yaml" --name "$CLUSTER"
fi
# kind switches the current context; put back whatever the user had.
if [ -n "$prev" ] && [ "$prev" != "$CTX" ]; then kubectl config use-context "$prev" >/dev/null; fi

"$HERE/install-gvisor.sh"
make image control-image
kind load docker-image asi-sandbox:dev asi-control:dev --name "$CLUSTER"

kubectl --context "$CTX" apply -f deploy/k8s/crd/ -f deploy/k8s/namespace.yaml -f deploy/k8s/runtimeclass.yaml
kubectl --context "$CTX" apply -f deploy/k8s/controller.yaml
kubectl --context "$CTX" -n asi rollout restart deployment/asi-controller >/dev/null
kubectl --context "$CTX" -n asi rollout status deployment/asi-controller --timeout=120s
