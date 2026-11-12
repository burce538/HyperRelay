import json
import os
import re
import subprocess
import sys

action, mode = sys.argv[1:]
task = os.environ.get("NYANPASS_REVIEW_TASK", "L07")
assert re.fullmatch(r"[A-Z][0-9]{2}", task)
assert action in ("add", "remove", "check") and mode in ("inbound", "outbound", "both")
for selected in (["inbound", "outbound", "both"] if action == "remove" and mode == "both" else [mode]):
    table = "nyanpass_review_" + task + "_" + selected
    existing = subprocess.run(["/usr/sbin/nft", "-j", "list", "table", "inet", table], capture_output=True, text=True)
    if existing.returncode == 0:
        objects = json.loads(existing.stdout)["nftables"]
        owner = next((item["table"].get("comment") for item in objects if "table" in item), None)
        text = subprocess.run(["/usr/sbin/nft", "list", "table", "inet", table], capture_output=True, text=True, check=True).stdout
        if owner != "nyanpass-review-" + task and ('comment "nyanpass-review-' + task + '"') not in text:
            raise RuntimeError("Refusing to touch a table without this test's ownership marker")
        if action == "remove":
            subprocess.run(["/usr/sbin/nft", "delete", "table", "inet", table], check=True)
        continue
    if action == "remove":
        continue
    chains = []
    for direction in ("inbound", "outbound"):
        if selected not in (direction, "both"):
            continue
        incoming = direction == "inbound"
        hook = "input" if incoming else "output"
        match = "saddr 192.168.0.194 tcp sport 18888" if incoming else "daddr 192.168.0.194 tcp dport 18888"
        chains.append('chain ' + hook + ' { type filter hook ' + hook + ' priority -10; policy accept; ip ' + match + ' drop; }')
    script = 'table inet ' + table + ' {\n comment "nyanpass-review-' + task + '";\n ' + '\n '.join(chains) + '\n}\n'
    subprocess.run(["/usr/sbin/nft"] + (["-c"] if action == "check" else []) + ["-f", "-"], input=script, text=True, check=True)
