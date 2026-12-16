#!/usr/bin/env bash
# The injected fault of M9: runs one arm and terminates a spot worker through
# the EC2 API after a delay. Runs on the laptop, which holds the AWS login.
#
#   scripts/aws/fault.sh NAME BACKEND RUNTIME [seconds before the kill (45)]
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd); . "$HERE/env.sh"
NAME=$1 BACKEND=$2 RT=$3 DELAY=${4:-45}
C=$(ips control)
# </dev/null and setsid: the arm outlives this ssh session.
on "$C" "cd asi; SLOTS=96 POOL=96 TARGET=24 TASKS=${TASKS:-3000} NOTE='one worker terminated with ec2 terminate-instances during the run' setsid nohup bash arm.sh $NAME $BACKEND $RT --timeout 20m </dev/null >~/fault.log 2>&1 &"
proc=$([ "$BACKEND" = jobs ] && echo asi-k8s-jobs || echo asi-bench)
until on "$C" "pgrep -x $proc >/dev/null"; do sleep 2; done
sleep "$DELAY"
ip=$(on "$C" "KUBECONFIG=/etc/rancher/k3s/k3s.yaml kubectl get nodes -l asi/role=worker -o jsonpath='{.items[0].status.addresses[0].address}'")
id=$(aws ec2 describe-instances "${tagged[@]}" Name=tag:Role,Values=worker Name=instance-state-name,Values=running "Name=private-ip-address,Values=$ip" --query 'Reservations[0].Instances[0].InstanceId' --output text)
t=$(date -u +%FT%TZ)
aws ec2 terminate-instances --instance-ids "$id" --query 'TerminatingInstances[0].CurrentState.Name' --output text
while on "$C" "pgrep -f 'bash arm.s[h]' >/dev/null"; do sleep 10; done
on "$C" "cat ~/fault.log; d=\$(sed -n 's/^exit=[0-9]* //p' ~/fault.log); echo '{\"action\": \"ec2 terminate-instances\", \"target\": \"1 of the spot workers\", \"at\": \"$t\", \"seconds_after_start\": $DELAY}' > \$d/raw/fault.json; KUBECONFIG=/etc/rancher/k3s/k3s.yaml kubectl get nodes > \$d/raw/nodes_after_fault.txt"
