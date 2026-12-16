#!/usr/bin/env bash
# Lists every instance of this session, dead or alive, and estimates the
# compute cost so far from launch times (spot price now, on-demand list price
# for the control node). EBS and IPv4 add about $0.03 an hour per node.
set -euo pipefail
. "$(cd "$(dirname "$0")" && pwd)/env.sh"
aws ec2 describe-instances "${tagged[@]}" --output json > "$STATE/instances.json"
aws ec2 describe-spot-price-history --instance-types "$WORKER_TYPE" --availability-zone "$AZ" --product-descriptions Linux/UNIX \
  --start-time "$(date -u +%Y-%m-%dT%H:%M:%S)" --query 'SpotPriceHistory[0].SpotPrice' --output text > "$STATE/spot"
python3 - "$STATE" <<'PY'
import json,sys,re,datetime as d
S=sys.argv[1]; spot=float(open(S+'/spot').read()); od={'c7a.xlarge':.2053,'c7a.2xlarge':.4106}
now=d.datetime.now(d.timezone.utc); tot=0
for r in json.load(open(S+'/instances.json'))['Reservations']:
  for i in r['Instances']:
    t={x['Key']:x['Value'] for x in i.get('Tags',[])}; a=d.datetime.fromisoformat(i['LaunchTime'].replace('Z','+00:00'))
    m=re.search(r'\((\S+ \S+) GMT\)',i.get('StateTransitionReason',''))
    b=d.datetime.fromisoformat(m.group(1)+'+00:00') if m else now
    if i['State']['Name'] in('shutting-down','terminated') and not m: b=now
    h=max(0,(b-a).total_seconds()/3600); p=spot if i.get('InstanceLifecycle')=='spot' else od.get(i['InstanceType'],1)
    tot+=h*(p+.03); print(i['InstanceId'],t.get('Role'),i['InstanceType'],i['State']['Name'],i.get('PublicIpAddress','-'),f'{h:.2f} h')
print(f'estimated cost so far: ${tot:.2f} (spot ${spot}/h)')
PY
