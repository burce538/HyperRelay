import json
import socket
import sys
import time
import urllib.error
import urllib.request

cfg = json.load(sys.stdin)
BASE = "http://192.168.0.194:18888/api/v1"
checks = []
rule_id = cfg.get("rule_id")

def call(method, route, body=None):
    req = urllib.request.Request(BASE + route, method=method, headers={"Authorization": "Bearer " + cfg["token"], "Content-Type": "application/json"}, data=None if body is None else json.dumps(body).encode())
    with urllib.request.urlopen(req, timeout=10) as response:
        result = json.load(response)
    if result.get("code") != 0:
        raise RuntimeError(route + ": " + str(result.get("msg")))
    return result.get("data")

def check(name, passed, **details):
    checks.append(dict(name=name, passed=passed, **details))
    if not passed:
        raise AssertionError(name)

def status(expected):
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        data = call("GET", "/admin/devicegroup/10/rule_status")
        if data["reported_version"] == data["desired_version"]:
            result = next((r for r in data.get("results") or [] if r["rule_id"] == rule_id), None)
            if expected == "deleted" and result is None:
                return data, None
            if result and result["state"] == expected:
                return data, result
        time.sleep(.1)
    raise AssertionError("runtime acknowledgement did not reach " + expected)

def connect(port):
    return socket.create_connection(("192.168.0.235", port), timeout=3)

def echo(conn):
    conn.sendall(b"echo")
    received = bytearray()
    while len(received) < 4:
        part = conn.recv(4 - len(received))
        if not part:
            break
        received.extend(part)
    return received == b"echo"

try:
    if cfg["phase"] == "initial":
        rule = call("POST", "/user/forward", {"name": "review_L05", "device_group_in": 10, "device_group_out": 20, "listen_port": 19181, "target_host": "192.168.0.107", "target_port": 53533, "protocol": "all", "tunnel_type": "tls_simple"})
        rule_id = rule["id"]
        data, result = status("running")
        check("creation_ack_matches_actual_port", result.get("active_port") == 19181 and data["applied_version"] == data["desired_version"])
        with connect(19181) as conn:
            check("initial_echo", echo(conn))
            call("POST", "/user/forward/" + str(rule_id), {"name": "review_L05_renamed"})
            status("running")
            check("unchanged_transport_preserves_connection", echo(conn))
            call("POST", "/user/forward/" + str(rule_id), {"paused": True})
            _, result = status("paused")
            check("pause_ack_has_no_active_port", result.get("active_port", 0) == 0)
            try:
                survived = echo(conn)
            except OSError:
                survived = False
            check("pause_terminates_existing_connection", not survived)
        call("POST", "/user/forward/" + str(rule_id), {"paused": False})
        status("running")
        with connect(19181) as conn:
            check("resume_accepts_new_traffic", echo(conn))
        call("POST", "/user/forward/" + str(rule_id), {"listen_port": 19182})
        data, result = status("failed")
        check("failed_update_ack_preserves_old_runtime", result.get("rolled_back") and result.get("active_port") == 19181 and data["applied_version"] != data["desired_version"])
        with connect(19181) as conn:
            check("failed_update_restores_old_listener", echo(conn))
    else:
        call("POST", "/user/forward/" + str(rule_id), {"listen_port": 19182})
        _, result = status("running")
        check("same_failed_configuration_retries", result.get("active_port") == 19182)
        with connect(19182) as conn:
            check("retried_rule_forwards_traffic", echo(conn))
        call("DELETE", "/user/forward/" + str(rule_id))
        status("deleted")
        try:
            conn = connect(19182)
            conn.close()
            bound = True
        except OSError:
            bound = False
        check("deleted_rule_releases_listener", not bound)
except Exception as error:
    checks.append({"name": "exception", "passed": False, "error": str(error)})

report = {"task": "L05", "phase": cfg["phase"], "rule_id": rule_id, "checks": checks, "passed": all(c["passed"] for c in checks)}
print(json.dumps(report))
raise SystemExit(0 if report["passed"] else 1)
