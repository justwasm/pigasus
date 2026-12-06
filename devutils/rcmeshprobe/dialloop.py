#!/usr/bin/env python3
"""Drive /tmp/rcdial against a real host until one run gets a clean channel.

The cloud allows one mesh session per (client, target) pair, and a session that
is minted but never negotiated keeps that slot occupied — the next
InitiateMeshSession then fails with FAILED_PRECONDITION ("Precondition check
failed"). A retry loop therefore has to revoke the stale AuthorizedDevice pair
before each attempt.

Usage: python3 dialloop.py <target> <client> [attempts] [rpc]
Env:   AG_RCDIAL (default /tmp/rcdial)
"""

import json
import os
import subprocess
import sys
import urllib.error
import urllib.request

WEB = "https://antigravity.google.com/$rpc/devtools_jetski_boq_api_proto.ApiService/"
TOKEN = subprocess.run(
    ["/tmp/rcmesh-probe", "-token"], capture_output=True, text=True
).stdout.strip().splitlines()[-1]


def post(method, body):
    req = urllib.request.Request(
        WEB + method,
        data=json.dumps(body).encode(),
        headers={
            "authorization": "Bearer " + TOKEN,
            "content-type": "application/json+protobuf",
            "x-goog-authuser": "0",
        },
    )
    try:
        return 200, urllib.request.urlopen(req, timeout=25).read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()


def free_slots(target):
    code, body = post("ListAuthorizedDevices", [target])
    if code != 200:
        print("list devices:", code, body[:160])
        return
    devices = json.loads(body)
    if not devices or not devices[0]:
        return
    for d in devices[0]:
        rc, rb = post("RevokeAuthorizedDevice", [target, d[0], 1, "free stuck slot"])
        print(f"  revoke {d[0][:24]} -> {rc} {rb[:40]}")


def main():
    target = sys.argv[1]
    client = sys.argv[2]
    attempts = int(sys.argv[3]) if len(sys.argv) > 3 else 6
    rpc = sys.argv[4] if len(sys.argv) > 4 else ""
    rcdial = os.environ.get("AG_RCDIAL", "/tmp/rcdial")

    for i in range(1, attempts + 1):
        print(f"=== attempt {i}")
        free_slots(target)
        cmd = [rcdial, "-target", target, "-client", client, "-timeout", "120s"]
        if rpc:
            cmd += ["-rpc", rpc]
        p = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=180,
        )
        out = (p.stdout + p.stderr).strip()
        print(out)
        if "REPLY" in out:
            print("SUCCESS")
            return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
