#!/usr/bin/env bash
# Runs the conformance suite against one sandbox pod, from inside the
# cluster. It creates a one-replica SandboxPool (so the pod gets the same
# spec and NetworkPolicy as production pools) and a runner pod labelled
# app=asi-worker (which the policy admits), copies in the cross-compiled
# test binary, and runs TestRemote against the sandbox pod's IP.
#
# kubectl port-forward does not work here: under gVisor the sandbox has its
# own network stack, so the kubelet cannot reach sandboxd through the pod's
# network namespace.
#
#   scripts/kind/conformance.sh gvisor out.jsonl     # or: runc out.jsonl
set -euo pipefail
#
# Another cluster: set KUBECONFIG, CTX (its context) and NODE_ARCH (amd64).
CTX=${CTX:-kind-${CLUSTER:-asi}}
RC=${1:-gvisor}
OUT=${2:-/dev/stdout}
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
NAME=conformance-$RC
K="kubectl --context $CTX -n asi"
cd "$ROOT"

[ -n "${NODE_ARCH:-}" ] && arch=$NODE_ARCH || arch=$(docker exec "$(kind get nodes --name "${CLUSTER:-asi}" | head -1)" uname -m)
[ "$arch" = aarch64 ] && goarch=arm64 || goarch=amd64
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go test -c -o bin/linux_$goarch/conformance.test ./internal/conformance

$K delete pod conformance-runner --ignore-not-found --wait=true >/dev/null
rcline="  runtimeClassName: $RC"
[ "$RC" = runc ] && rcline=""
$K apply -f - >/dev/null <<YAML
apiVersion: sandbox.asi.dev/v1alpha1
kind: SandboxPool
metadata: {name: $NAME, namespace: asi}
spec:
  replicas: 1
  image: asi-sandbox:dev
  imagePullPolicy: Never
$rcline
  resources:
    limits: {cpu: "2", memory: 1Gi, ephemeral-storage: 1Gi}
---
apiVersion: v1
kind: Pod
metadata: {name: conformance-runner, namespace: asi, labels: {app: asi-worker}}
spec:
  automountServiceAccountToken: false
  containers:
    - {name: runner, image: asi-sandbox:dev, imagePullPolicy: Never, command: [sleep, infinity]}
YAML
trap '$K delete sandboxpool "$NAME" --wait=false >/dev/null; $K delete pod conformance-runner --wait=true >/dev/null' EXIT
pod=""
for _ in $(seq 90); do
  pod=$($K get pods -l sandbox.asi.dev/pool="$NAME" \
    -o jsonpath='{range .items[?(@.status.podIP)]}{.metadata.name}{"\n"}{end}' | head -1)
  [ -n "$pod" ] && break
  sleep 1
done
$K wait --for=condition=Ready pod/"$pod" pod/conformance-runner --timeout=90s >/dev/null
ip=$($K get pod "$pod" -o jsonpath='{.status.podIP}')
echo "sandbox pod $pod runtimeClass=$($K get pod "$pod" -o jsonpath='{.spec.runtimeClassName}') ip=$ip" >&2
$K cp bin/linux_$goarch/conformance.test conformance-runner:/tmp/conformance.test
set +e
$K exec conformance-runner -- env ASI_CONFORMANCE_ADDR="tcp://$ip:7000" ASI_CONFORMANCE_POD_PIDS_LIMIT="${PIDS_LIMIT:-512}" \
  /tmp/conformance.test -test.run TestRemote -test.v=test2json -test.count=1 | go tool test2json -t -p internal/conformance > "$OUT"
rc=${PIPESTATUS[0]}
grep -o '"Action":"\(pass\|fail\|skip\)","Package":"[^"]*","Test":"[^"]*"' "$OUT" | sed 's/.*Action":"\([a-z]*\)".*Test":"\([^"]*\)"/\1 \2/' >&2
exit "$rc"
