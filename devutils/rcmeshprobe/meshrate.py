#!/usr/bin/env python3
"""Measure the mesh dial success rate over several rounds.

A single failure and a single success say nothing about whether a client needs
retry logic. This runs the same terminal cycle repeatedly and reports the rate,
releasing the cloud slot before each attempt so one failure does not poison the
next — which is what a real client's Release-on-close does automatically.

Usage: python3 meshrate.py <target> <client> <rounds>
"""

import json
import subprocess
import sys
import urllib.error
import urllib.request

WEB = "https://antigravity.google.com/$rpc/devtools_jetski_boq_api_proto.ApiService/"
TOKEN = open("/tmp/tok3.txt").read().strip()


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


def free(target):
    code, body = post("ListAuthorizedDevices", [target])
    if code != 200:
        return
    devices = json.loads(body)
    for d in devices[0] if devices and devices[0] else []:
        post("RevokeAuthorizedDevice", [target, d[0], 1, "free before round"])


def main():
    target, client = sys.argv[1], sys.argv[2]
    rounds = int(sys.argv[3]) if len(sys.argv) > 3 else 5
    ok, fail = 0, []

    for i in range(1, rounds + 1):
        free(target)
        p = subprocess.run(
            ["/tmp/termcycle", target, client],
            capture_output=True, text=True, timeout=200,
        )
        out = p.stdout + p.stderr
        passed = "RESULT: saw the marker" in out
        if passed:
            ok += 1
            print(f"round {i}: OK")
        else:
            reason = "no output"
            for line in out.splitlines():
                if "dial:" in line or "stream stopped" in line or "RESULT:" in line:
                    reason = line.strip()
            print(f"round {i}: FAIL — {reason}")
            fail.append(reason)
        print(f"         {[l.strip() for l in out.splitlines() if 'AUTHENTICATED' in l or 'saw the marker' in l]}")

    print(f"\nRESULT: {ok}/{rounds} succeeded")
    if fail:
        print("failures:")
        for r in fail:
            print("  -", r)
    return 0 if ok == rounds else 1


if __name__ == "__main__":
    sys.exit(main())