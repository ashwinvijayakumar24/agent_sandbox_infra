#!/usr/bin/env bash
# Starts the M9 cluster, or adds workers to it: one on-demand control node
# and N spot workers in one availability zone. Spends money: see down.sh.
#
#   scripts/aws/up.sh 1      # control node if missing, then one more worker
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd); . "$HERE/env.sh"
N=${1:?number of workers to add}
[ "$N" -le 4 ] || { echo "refusing more than 4 workers" >&2; exit 1; }

myip=$(curl -fsS https://checkip.amazonaws.com)
vpc=$(aws ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)
subnet=$(aws ec2 describe-subnets --filters "Name=vpc-id,Values=$vpc" "Name=availability-zone,Values=$AZ" --query 'Subnets[0].SubnetId' --output text)
ami=$(aws ec2 describe-images --owners 099720109477 --filters 'Name=name,Values=ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*' Name=state,Values=available \
  --query 'sort_by(Images,&CreationDate)[-1].ImageId' --output text)
if ! aws ec2 describe-key-pairs --key-names $TAG >/dev/null 2>&1; then
  rm -f "$KEY"
  aws ec2 create-key-pair --key-name $TAG --key-type ed25519 --query KeyMaterial --output text \
    --tag-specifications "ResourceType=key-pair,Tags=[{Key=Project,Value=$TAG}]" > "$KEY"
  chmod 600 "$KEY"
fi
sg=$(aws ec2 describe-security-groups --filters "Name=group-name,Values=$TAG" --query 'SecurityGroups[0].GroupId' --output text)
if [ "$sg" = None ]; then
  sg=$(aws ec2 create-security-group --group-name $TAG --vpc-id "$vpc" --description "asi M9 benchmark: SSH from one address, all traffic inside" \
    --tag-specifications "ResourceType=security-group,Tags=[{Key=Project,Value=$TAG}]" --query GroupId --output text)
  aws ec2 authorize-security-group-ingress --group-id "$sg" --protocol tcp --port 22 --cidr "$myip/32" >/dev/null
  aws ec2 authorize-security-group-ingress --group-id "$sg" --protocol=-1 --source-group "$sg" >/dev/null
fi
[ -f "$STATE/token" ] || openssl rand -hex 24 > "$STATE/token"

launch() { # role type control_ip extra...
  local role=$1 type=$2 cip=$3; shift 3
  sed -e "s/@ROLE@/$role/; s/@TOKEN@/$(cat "$STATE/token")/; s/@CONTROL_IP@/$cip/; s/@MAX_MINUTES@/$MAX_MINUTES/" \
    -e "s/@K3S_VERSION@/$K3S_VERSION/g; s/@GVISOR_RELEASE@/$GVISOR_RELEASE/" "$HERE/node.sh" > "$STATE/user-data-$role"
  aws ec2 run-instances --image-id "$ami" --instance-type "$type" --key-name $TAG --user-data "file://$STATE/user-data-$role" \
    --network-interfaces "DeviceIndex=0,SubnetId=$subnet,Groups=$sg,AssociatePublicIpAddress=true" \
    --instance-initiated-shutdown-behavior terminate \
    --metadata-options HttpTokens=required,HttpPutResponseHopLimit=1 \
    --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=40,VolumeType=gp3,DeleteOnTermination=true}' \
    --tag-specifications "ResourceType=instance,Tags=[{Key=Project,Value=$TAG},{Key=Role,Value=$role},{Key=Name,Value=$TAG-$role}]" \
      "ResourceType=volume,Tags=[{Key=Project,Value=$TAG}]" \
    --query 'Instances[].InstanceId' --output text "$@"
}
control() { aws ec2 describe-instances "${tagged[@]}" Name=tag:Role,Values=control Name=instance-state-name,Values=pending,running --query 'Reservations[].Instances[].[InstanceId,PrivateIpAddress]' --output text; }
if [ -z "$(control)" ]; then launch control "$CONTROL_TYPE" none; fi
cip=$(control | awk 'NR==1{print $2}')
if [ "$N" -gt 0 ]; then
  launch worker "$WORKER_TYPE" "$cip" --count "$N" \
    --instance-market-options 'MarketType=spot,SpotOptions={SpotInstanceType=one-time,InstanceInterruptionBehavior=terminate}'
fi
"$HERE/status.sh"
