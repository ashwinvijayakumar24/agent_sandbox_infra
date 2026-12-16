#!/usr/bin/env bash
# Terminates every instance tagged Project=asi-m9, deletes the session's
# security group and key pair, and then checks that nothing tagged is left.
set -euo pipefail
. "$(cd "$(dirname "$0")" && pwd)/env.sh"
ids=$(aws ec2 describe-instances "${tagged[@]}" Name=instance-state-name,Values=pending,running,stopping,stopped --query 'Reservations[].Instances[].InstanceId' --output text)
if [ -n "$ids" ]; then
  aws ec2 terminate-instances --instance-ids $ids --query 'TerminatingInstances[].[InstanceId,CurrentState.Name]' --output text
  aws ec2 wait instance-terminated --instance-ids $ids
fi
# A one-time spot request can stay "active" for a while after its instance ends.
for i in $ids; do
  sir=$(aws ec2 describe-spot-instance-requests --filters "Name=instance-id,Values=$i" Name=state,Values=open,active --query 'SpotInstanceRequests[].SpotInstanceRequestId' --output text)
  [ -z "$sir" ] || aws ec2 cancel-spot-instance-requests --spot-instance-request-ids "$sir" >/dev/null
done
sg=$(aws ec2 describe-security-groups --filters "Name=group-name,Values=$TAG" --query 'SecurityGroups[0].GroupId' --output text)
[ "$sg" = None ] || aws ec2 delete-security-group --group-id "$sg" >/dev/null
aws ec2 delete-key-pair --key-name $TAG >/dev/null
rm -f "$KEY" "$STATE"/token "$STATE"/user-data-* "$STATE"/known_hosts
echo "left over (each line should be empty):"
echo "  instances: $(aws ec2 describe-instances --filters Name=instance-state-name,Values=pending,running,stopping,stopped,shutting-down --query 'Reservations[].Instances[].InstanceId' --output text)"
echo "  volumes: $(aws ec2 describe-volumes "${tagged[@]}" --query 'Volumes[].VolumeId' --output text)"
echo "  spot requests: $(aws ec2 describe-spot-instance-requests --filters Name=state,Values=open,active --query 'SpotInstanceRequests[].SpotInstanceRequestId' --output text)"
echo "  security groups: $(aws ec2 describe-security-groups "${tagged[@]}" --query 'SecurityGroups[].GroupId' --output text)"
