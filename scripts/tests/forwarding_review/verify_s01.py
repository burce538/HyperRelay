"""Run on the EXISTING master host, with its existing DB and HTTP service.

Temporary review accounts/sessions are deleted in finally. No shell WebSocket
upgrade is requested, so this probe is also safe against the old implementation.
"""
import json
import secrets
import sqlite3
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:18888/api/v1"
DB = "/opt/nyanpass/data/data.db"


def request(method, route, token=None, body=None):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + route, data=None if body is None else json.dumps(body).encode(), headers=headers, method=method)
    try:
        response = urllib.request.urlopen(req, timeout=8)
    except urllib.error.HTTPError as error:
        response = error
    raw = response.read().decode()
    try:
        payload = json.loads(raw)
    except ValueError:
        payload = {}
    return response.status, payload


def main():
    conn = sqlite3.connect(DB, timeout=10)
    ids = []
    checks = []

    def check(name, passed, **details):
        checks.append(dict(name=name, passed=passed, **details))

    try:
        tokens = {}
        suffix = secrets.token_hex(6)
        for role, admin, banned, expire in [("admin", 1, 0, 600), ("user", 0, 0, 600), ("expired", 1, 0, -60), ("banned", 1, 1, 600)]:
            cursor = conn.execute("INSERT INTO users(username,password,admin,banned) VALUES(?,?,?,?)", ("review_s01_" + suffix + "_" + role, "!review-disabled-login", admin, banned))
            ids.append(cursor.lastrowid)
            token = secrets.token_hex(24)
            tokens[role] = token
            conn.execute("INSERT INTO user_sessions(uid,token,token_expire) VALUES(?,?,?)", (cursor.lastrowid, token, int(time.time()) + expire))
        conn.commit()

        code, payload = request("GET", "/system/node/status")
        serialized = json.dumps(payload)
        node_tokens = [row[0] for row in conn.execute("SELECT token FROM device_groups WHERE token != ''")]
        check("public_status_available", code == 200 and payload.get("code") == 0)
        check("public_status_redacts_node_credentials", all(token not in serialized for token in node_tokens))

        # A nonexistent handle ensures that an old unprotected implementation
        # cannot disconnect a real node or change a real node's weight.
        for role, expected in [("missing", 401), ("invalid", 401), ("expired", 401), ("user", 403), ("banned", 401)]:
            token = tokens.get(role, "invalid-review-token" if role == "invalid" else None)
            _, result = request("PUT", "/system/node/weight/0/review-nonexistent", token, {"value": 1})
            check("management_denies_" + role, result.get("code") == expected, code=result.get("code"))
            _, result = request("GET", "/system/node/terminal_ws/forged-review-session", token)
            check("terminal_denies_" + role, result.get("code") == expected, code=result.get("code"))

        for method, route in [("POST", "/system/node/terminal"), ("POST", "/system/node/terminal/review-nonexistent"), ("GET", "/system/node/terminal_ws/forged-review-session")]:
            status, result = request(method, route, tokens["admin"], {} if method == "POST" else None)
            check("remote_terminal_explicitly_disabled_" + route, status == 501 and result.get("code") == 501, http_status=status, code=result.get("code"))

        # The node and all live traffic remain untouched; restore its weight.
        if payload.get("data"):
            group = payload["data"][0]
            server = group["servers"][0]
            status, result = request("PUT", "/system/node/weight/" + str(group["gid"]) + "/" + server["handle"], tokens["admin"], {"value": server["weight"]})
            check("administrator_can_manage_public_node_handle", status == 200 and result.get("code") == 0)
    finally:
        for uid in ids:
            conn.execute("DELETE FROM user_sessions WHERE uid = ?", (uid,))
            conn.execute("DELETE FROM users WHERE id = ?", (uid,))
        conn.commit()
        conn.close()
    result = {"task": "S01", "checks": checks, "passed": all(item["passed"] for item in checks), "temporary_accounts_cleaned": True}
    print(json.dumps(result))
    return 0 if result["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
