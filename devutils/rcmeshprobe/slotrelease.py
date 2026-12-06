#!/usr/bin/env python3
"""Prove that closing a session frees the target's mesh slot.

The cloud grants one mesh session per (client, target). If Close released the
slot, then a second dial immediately after a successful one must succeed without
any external RevokeAuthorizedDevice. That is the whole test:

  1. free any pre-existing slot
  2. dial (succeeds, then Close()s on exit)
  3. dial again immediately, with no revoke in between
"""

import subprocess
import sys

sys.path.insert(0, "/Users/gear/GitHub/openagy/devutils/rcmeshprobe")
from dialloop import free_slots  # noqa: E402

TARGET = "819bd567-916b-424a-b23e-e21dcf2dd7bc-v2"
CLIENT = "0698e8f6-2cee-42c0-a454-02c764f6b9b6-v2"


def dial(label):
    print(f"=== {label}")
    p = subprocess.run(
        ["/tmp/rcdial", "-target", TARGET, "-client", CLIENT, "-timeout", "50s"],
        capture_output=True,
        text=True,
        timeout=90,
    )
    for line in (p.stdout + p.stderr).splitlines():
        if any(k in line for k in ("REPLY", "releasing", "AUTHENTICATED", "dial:", "rcdial:")):
            print(" ", line)
    return "REPLY" in (p.stdout + p.stderr)


def main():
    print("--- freeing pre-existing slots")
    free_slots(TARGET)
    first = dial("dial 1 (should succeed and self-release on close)")
    second = dial("dial 2 (immediate, NO external revoke)")
    print(f"\nresult: dial1={first} dial2={second}")
    if first and second:
        print("PASS: closing a session freed the slot")
        return 0
    print("FAIL: the slot was not freed")
    return 1


if __name__ == "__main__":
    sys.exit(main())
