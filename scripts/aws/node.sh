#!/bin/bash
# First-boot script of both roles (EC2 user data). up.sh fills in the @...@
# values. The shutdown comes first, so a node that fails later still ends;
# instances are launched with shutdown behavior "terminate".
shutdown -h +@MAX_MINUTES@
set -euo pipefail # no -x: the trace would log the join token and password
ROLE=@ROLE@ TOKEN=@TOKEN@ CONTROL_IP=@CONTROL_IP@
export DEBIAN_FRONTEND=noninteractive
sysctl -w fs.inotify.max_user_instances=8192 fs.inotify.max_user_watches=524288
# Pods come and go several times a second, so a node's addresses are reused
# quickly, and a peer that still has the dead pod's MAC address cached loses
# 6 to 13 seconds on its first connection. Two parts to the fix: unused
# neighbour entries expire (they never do below gc_thresh1, 128 by default),
# and nodes get 2046 addresses instead of 254 (the server flag below), so an
# address comes back later than the 60 s expiry.
sysctl -w net.ipv4.neigh.default.gc_thresh1=0
apt-get update -q && apt-get install -yq sysstat bzip2 jq $([ $ROLE = control ] && echo postgresql)
# Load of the whole node every 5 s, for the bottleneck analysis.
systemd-run --unit=asi-vmstat --collect bash -c 'exec vmstat -n -t -w 5 > /var/log/asi-vmstat.log'

mkdir -p /etc/rancher/k3s /var/lib/rancher/k3s/agent/etc/containerd
# The pid limit exists only in the kubelet's config file, not as a flag.
mkdir -p /var/lib/rancher/k3s/agent/etc/kubelet.conf.d
cat > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-asi.conf <<'CONF'
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
podPidsLimit: 512
CONF
KUBELET=(--kubelet-arg=max-pods=250)
if [ $ROLE = control ]; then
  ip=$(hostname -I | awk '{print $1}')
  curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=@K3S_VERSION@ K3S_TOKEN=$TOKEN sh -s - server \
    --disable traefik --disable servicelb --disable metrics-server --disable local-storage \
    --node-taint node-role.kubernetes.io/control-plane=true:NoSchedule --node-label asi/role=control \
    --write-kubeconfig-mode 644 "${KUBELET[@]}" \
    --kube-controller-manager-arg=node-cidr-mask-size=21
  v=$(ls /etc/postgresql)
  cat > /etc/postgresql/$v/main/conf.d/asi.conf <<CONF
listen_addresses = '*'
max_connections = 300
shared_buffers = 2GB
CONF
  echo "host all asi 10.42.0.0/16 scram-sha-256
host all asi 172.16.0.0/12 scram-sha-256" >> /etc/postgresql/$v/main/pg_hba.conf
  systemctl restart postgresql
  pw=$(openssl rand -hex 16)
  sudo -u postgres psql -qc "CREATE ROLE asi LOGIN PASSWORD '$pw'" -c "CREATE DATABASE asi OWNER asi"
  install -m 600 -o ubuntu /dev/null /home/ubuntu/dsn
  echo "postgres://asi:$pw@$ip:5432/asi?sslmode=disable" > /home/ubuntu/dsn
else
  # Desktop and update daemons rescan the mount table or the network links on
  # every pod start and stop; a sandbox node needs none of them.
  for u in udisks2 fwupd packagekit multipathd.socket multipathd snapd.socket snapd unattended-upgrades; do
    systemctl disable --now $u 2>/dev/null || true
    systemctl mask $u 2>/dev/null || true
  done
  # gVisor: the release tarball, checked against its published SHA-512.
  cd /tmp
  u=https://storage.googleapis.com/gvisor/releases/release/@GVISOR_RELEASE@/x86_64
  curl -fsSLO $u/gvisor.tar.bz2 && curl -fsSLO $u/gvisor.tar.bz2.sha512
  [ "$(awk '{print $1}' gvisor.tar.bz2.sha512)" = "$(sha512sum gvisor.tar.bz2 | awk '{print $1}')" ]
  mkdir x && tar -xjf gvisor.tar.bz2 -C x
  d=$(dirname "$(find x -type f -name runsc | head -1)")
  install -m 755 "$d/runsc" "$(find x -type f -name containerd-shim-runsc-v1 | head -1)" /usr/local/bin/
  [ -d "$d/gvisor-bin" ] && cp -r "$d/gvisor-bin" /usr/local/bin/
  mkdir -p /etc/containerd
  printf '[runsc_config]\n  systemd-cgroup = "true"\n' > /etc/containerd/runsc.toml
  cat > /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.tmpl <<'CONF'
{{ template "base" . }}

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc.options]
  TypeUrl = "io.containerd.runsc.v1.options"
  ConfigPath = "/etc/containerd/runsc.toml"
CONF
  curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=@K3S_VERSION@ K3S_TOKEN=$TOKEN K3S_URL=https://$CONTROL_IP:6443 \
    sh -s - agent --node-label asi/role=worker "${KUBELET[@]}"
fi
touch /var/lib/asi-ready
