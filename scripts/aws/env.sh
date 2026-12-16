# Shared settings of the M9 AWS session. Sourced, not run.
export AWS_PROFILE=${AWS_PROFILE:-asi} AWS_REGION=${AWS_REGION:-us-east-1} AWS_PAGER=""
TAG=asi-m9                      # Project tag on everything this session creates
AZ=${ASI_AWS_AZ:-us-east-1a}
CONTROL_TYPE=${ASI_CONTROL_TYPE:-c7a.2xlarge}
WORKER_TYPE=${ASI_WORKER_TYPE:-c7a.4xlarge}
K3S_VERSION=${K3S_VERSION:-v1.37.3+k3s1}
GVISOR_RELEASE=${GVISOR_RELEASE:-20261207.4}
MAX_MINUTES=240                 # every instance terminates itself after this
STATE=${ASI_AWS_STATE:-$HOME/.cache/asi-aws}   # key, join token, addresses: never in the repo
KEY=$STATE/key.pem
mkdir -p "$STATE"; chmod 700 "$STATE"
tagged=(--filters "Name=tag:Project,Values=$TAG")
ips() { # role -> public IPs of running instances
  aws ec2 describe-instances "${tagged[@]}" "Name=tag:Role,Values=$1" Name=instance-state-name,Values=running \
    --query 'Reservations[].Instances[].PublicIpAddress' --output text | tr '\t' '\n'
}
SSH_OPTS=(-i "$KEY" -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$STATE/known_hosts" -o ConnectTimeout=10 -o LogLevel=ERROR)
on() { local h=$1; shift; ssh "${SSH_OPTS[@]}" "ubuntu@$h" "$@"; }
