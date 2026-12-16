#!/usr/bin/env bash
# Builds the linux/amd64 images and tools, copies them to the control node,
# loads the images on every node, and installs the CRD, controller, control
# plane and Agent Sandbox. Run again after adding workers or changing code.
#
#   TRACES=traces.jsonl.gz scripts/aws/push.sh [--no-build | --build-only]
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd); ROOT=$(cd "$HERE/../.." && pwd); . "$HERE/env.sh"; cd "$ROOT"
OUT=$ROOT/bin/aws; mkdir -p "$OUT"
if [ "${1:-}" != --no-build ]; then
  make sandboxd-linux control-linux >/dev/null
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$OUT/" ./cmd/asi-bench ./cmd/asi-k8s-jobs ./cmd/asi-k8s-chaos
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -trimpath -o "$OUT/conformance.test" ./internal/conformance
  rm -rf bin/episodes && go run ./cmd/asi-k8s-jobs split "${TRACES:?}" bin/episodes
  cp "$TRACES" "$OUT/traces.jsonl.gz"
  B="docker build -q --platform linux/amd64"
  $B --build-arg PYTHON=3.12 -t asi-sandbox:amd64 -f images/sandbox/Dockerfile . ; $B -t asi-control:amd64 -f images/control/Dockerfile .
  $B --build-arg BASE=asi-sandbox:amd64 -t asi-job:amd64 -f images/job/Dockerfile .
  docker save asi-sandbox:amd64 asi-control:amd64 asi-job:amd64 | gzip -1 > "$OUT/images.tar.gz"
  git rev-parse HEAD | tr -d '\n' > "$OUT/GIT_SHA"; git diff --quiet HEAD -- . ':!benchmarks' || printf ' dirty' >> "$OUT/GIT_SHA"
fi
[ "${1:-}" != --build-only ] || exit 0
C=$(ips control); W=$(ips worker)
for h in $C $W; do until on "$h" test -f /var/lib/asi-ready; do sleep 5; done; done
rsync -az -e "ssh ${SSH_OPTS[*]}" "$OUT/" deploy/k8s deploy/aws scripts/aws/arm.sh "ubuntu@$C:asi/"
[ -f "$STATE/agent-sandbox.yaml" ] || curl -fsSL -o "$STATE/agent-sandbox.yaml" https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v1.0.14/sandbox-with-extensions.yaml
rsync -az -e "ssh ${SSH_OPTS[*]}" "$STATE/agent-sandbox.yaml" "ubuntu@$C:asi/"
# Nodes fetch the images from the control node over the private network.
cip=$(on "$C" "hostname -I | awk '{print \$1}'")
on "$C" "systemctl is-active -q asi-files || sudo systemd-run -q --unit=asi-files --uid=ubuntu --working-directory=/home/ubuntu/asi python3 -m http.server 8099 --bind $cip"
load="set -eo pipefail; curl -fsS --retry 5 --retry-connrefused http://$cip:8099/images.tar.gz | gunzip > /tmp/i.tar && sudo k3s ctr images import /tmp/i.tar >/dev/null && for i in sandbox control job; do sudo k3s ctr images tag --force docker.io/library/asi-\$i:amd64 docker.io/library/asi-\$i:dev; done; rm /tmp/i.tar"
sleep 1
pids=()
for h in $C $W; do on "$h" "$load" & pids+=($!); done
for p in "${pids[@]}"; do wait "$p"; done
on "$C" 'bash -s' <<'REMOTE'
set -euo pipefail
cd ~/asi; export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
kubectl wait --for=condition=Ready node --all --timeout=120s
kubectl apply -f k8s/crd/ -f k8s/namespace.yaml -f k8s/runtimeclass.yaml
kubectl -n asi create secret generic asi-db --from-file=dsn=<(tr -d '\n' < ~/dsn) --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl apply --server-side -f agent-sandbox.yaml >/dev/null
kubectl -n agent-sandbox-system patch deploy agent-sandbox-controller --type merge -p '{"spec":{"template":{"spec":{"nodeSelector":{"asi/role":"control"},"tolerations":[{"operator":"Exists"}]}}}}'
kubectl apply -k aws
for d in asi-controller asi-scheduler asi-poolmgr asi-worker; do kubectl -n asi rollout restart deploy/$d; done >/dev/null
for d in asi-controller asi-scheduler asi-poolmgr asi-worker; do kubectl -n asi rollout status deploy/$d --timeout=180s; done
kubectl get nodes -o wide
REMOTE
