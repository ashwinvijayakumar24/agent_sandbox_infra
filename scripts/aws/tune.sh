#!/usr/bin/env bash
# Raises the client-side API limits of stock Kubernetes that the first two
# rounds of M9 ran into, on every node of the running cluster:
#   kube-controller-manager  20 -> 500 requests/s, 5 -> 50 parallel Job syncs
#   kubelet                  50 -> 500 requests/s
# Safe to repeat, for example after adding a worker. Run with no arm active.
set -euo pipefail
. "$(cd "$(dirname "$0")" && pwd)/env.sh"
C=$(ips control)
for h in $C $(ips worker); do
  on "$h" 'sudo bash -s' <<'REMOTE'
set -euo pipefail
cat > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/20-asi-qps.conf <<'CONF'
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
kubeAPIQPS: 500
kubeAPIBurst: 1000
CONF
if systemctl cat k3s-agent >/dev/null 2>&1; then systemctl restart k3s-agent; exit; fi
cat > /etc/rancher/k3s/config.yaml <<'CONF'
kube-controller-manager-arg:
  - node-cidr-mask-size=21
  - kube-api-qps=500
  - kube-api-burst=1000
  - concurrent-job-syncs=50
CONF
systemctl restart k3s
REMOTE
done
on "$C" 'bash -s' <<'REMOTE'
set -euo pipefail
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
sleep 5
kubectl wait --for=condition=Ready node --all --timeout=120s
sudo journalctl -u k3s --no-pager | grep 'Running kube-controller-manager' | tail -1 | grep -oE -- '--(kube-api-[a-z]+|concurrent-job-syncs|node-cidr-mask-size)=[0-9]+' | sort | uniq -c
for n in $(kubectl get nodes -o name | cut -d/ -f2); do
  kubectl get --raw "/api/v1/nodes/$n/proxy/configz" | python3 -c 'import json,sys; k=json.load(sys.stdin)["kubeletconfig"]; print(sys.argv[1], {x:k.get(x) for x in ("kubeAPIQPS","kubeAPIBurst","podPidsLimit","maxPods")})' "$n"
done
REMOTE
