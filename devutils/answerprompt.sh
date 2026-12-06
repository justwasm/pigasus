#!/bin/zsh
# answerprompt.sh — answer the newest waiting permission card on a host.
#
#   answerprompt.sh <addr> <secret> <cascadeId> allow|deny
#
# It reads the trajectory, finds the step carrying `requestedInteraction`, and
# answers it by (trajectoryId, stepIndex) — the key the host's decoder resolves
# against. Then it prints the steps, so the outcome is visible.
set -e
addr=$1; secret=$2; cascade=$3; verdict=$4
base="http://$addr/exa.language_server_pb.LanguageServerService"

traj=$(curl -s -X POST "$base/GetCascadeTrajectory" \
  -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' \
  -d "{\"cascadeId\":\"$cascade\"}")

read -r trajID idx <<< "$(printf '%s' "$traj" | python3 -c '
import json,sys
d=json.load(sys.stdin)
tid=d["trajectory"]["trajectoryId"]
for i,s in enumerate(d["trajectory"]["steps"]):
    if "requestedInteraction" in s:
        print(tid, i)
        break
else:
    print(tid, -1)
')"

echo "trajectory=$trajID waiting_step=$idx"
if [[ "$idx" == "-1" ]]; then
  echo "no waiting prompt"
  exit 1
fi

allow=false; [[ "$verdict" == "allow" ]] && allow=true
body=$(python3 -c "
import json,sys
print(json.dumps({'trajectoryId':sys.argv[1],'stepIndex':int(sys.argv[2]),
                  'permission':{'allow':sys.argv[3]=='true'}}))" "$trajID" "$idx" "$allow")

echo "answering allow=$allow"
curl -s -X POST "$base/HandleCascadeUserInteraction" \
  -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' \
  -d "{\"cascadeId\":\"$cascade\",\"interaction\":$body}"
echo
sleep 12
curl -s -X POST "$base/GetCascadeTrajectory" \
  -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' \
  -d "{\"cascadeId\":\"$cascade\"}" | python3 -c '
import json,sys
d=json.load(sys.stdin)
for i,s in enumerate(d["trajectory"]["steps"]):
    keys=[k for k in s if k!="metadata"]
    print(i,"type=",s.get("type"),"status=",s.get("status"),"keys=",keys)
    g=s.get("generic") or {}
    r=g.get("result") or {}
    if r.get("result"): print("   out=", r["result"][:200].replace("\n"," | "))
    p=s.get("plannerResponse") or {}
    if p.get("response"): print("   text=", p["response"][:200].replace("\n"," | "))
print("run:", d.get("status"))
'
