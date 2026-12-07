#!/usr/bin/env python3
"""Checks the whole system, once `docker compose up --wait` has started it:
sign up, move money, and see the events, metrics and health report agree.

CI runs it on main. You can run it too, on a stack you can throw away,
because it creates users:

    docker compose up --build --detach --wait
    python scripts/smoke.py

It needs only Python 3 and Docker Compose (no packages). BASE overrides the
address of the wallet.
"""

import http.cookiejar
import json
import os
import random
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("BASE", "http://127.0.0.1:8080")
RUN = f"{int(time.time())}{random.randint(0, 9999)}"
failures = 0


def ok(message):
    print(f"ok:   {message}")


def fail(message):
    global failures
    failures += 1
    print(f"FAIL: {message}", file=sys.stderr)


def check(condition, message, detail=""):
    if condition:
        ok(message)
    else:
        fail(f"{message} {detail}".strip())
    return condition


class Client:
    """One signed-in browser: it keeps its session cookie."""

    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def call(self, method, path, body=None, key=None, headers=None):
        """Returns (status, parsed JSON or text)."""
        request = urllib.request.Request(BASE + path, method=method)
        request.add_header("X-Requested-With", "smoke")
        for name, value in (headers or {}).items():
            request.add_header(name, value)
        if key:
            request.add_header("Idempotency-Key", key)
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            request.add_header("Content-Type", "application/json")
        try:
            with self.opener.open(request, data, timeout=15) as response:
                status, raw = response.status, response.read()
        except urllib.error.HTTPError as error:
            status, raw = error.code, error.read()
        try:
            return status, json.loads(raw)
        except ValueError:
            return status, raw.decode(errors="replace")


def compose(*args):
    result = subprocess.run(["docker", "compose", *args], capture_output=True, text=True)
    return result.returncode, result.stdout + result.stderr


def prometheus(query):
    code, output = compose("exec", "-T", "prometheus", "wget", "-qO-",
                           "http://localhost:9090/api/v1/query?query=" + urllib.parse.quote(query))
    if code != 0:
        return None
    result = json.loads(output)["data"]["result"]
    return float(result[0]["value"][1]) if result else 0.0


def part(report, name):
    return next((c for c in report.get("components", []) if c["name"] == name), {"status": "missing", "detail": ""})


def settled(report):
    return (
        part(report, "Outbox")["detail"].startswith("empty")
        and all(part(report, name)["status"] == "ok" for name in ("Ledger check", "PostgreSQL", "Redis", "Kafka"))
        and report.get("status") != "fail"
    )


def main():
    anonymous = Client()

    # 1.
    status, body = anonymous.call("GET", "/v1/health")
    check(status == 200 and body == {"status": "ok"}, "/v1/health answers ok", f"({status} {body})")

    # 2.
    tags = {role: f"smoke{role}{RUN}" for role in ("a", "b", "r")}
    clients = {}
    for role, tag in tags.items():
        clients[role] = Client()
        status, body = clients[role].call("POST", "/v1/sign-up", {
            "email": f"{tag}@example.com", "tag": tag, "name": f"Smoke {role}", "password": "correct horse battery"})
        check(status == 201, f"sign-up {tag}", f"({status} {body})")
    alice, bob, root = clients["a"], clients["b"], clients["r"]
    code, output = compose("exec", "-T", "wallet", "/wallet", "grant-admin", tags["r"])
    check(code == 0, f"granted admin rights to {tags['r']}", output)

    # 3.
    _, wa = alice.call("POST", "/v1/wallets", {"currency": "EUR"})
    _, wb = bob.call("POST", "/v1/wallets", {"currency": "EUR"})
    aw, bw = wa.get("id") if isinstance(wa, dict) else None, wb.get("id") if isinstance(wb, dict) else None
    if not check(bool(aw and bw), "opened two wallets", f"({wa} {wb})"):
        return finish()

    status, body = alice.call("POST", f"/v1/wallets/{aw}/top-ups", {"amount": "100"}, key=f"top-{RUN}")
    check(status == 201, "top-up", f"({status} {body})")

    send = {"from_wallet": aw, "to_wallet": bw, "amount": "12.50"}
    status, sent = alice.call("POST", "/v1/transfers", send, key=f"send-{RUN}")
    check(status == 201, "send", f"({status} {sent})")
    sent_id = sent.get("id") if isinstance(sent, dict) else None
    check(isinstance(sent, dict) and sent.get("decision_id") is not None, "the send has a fraud decision")

    _, again = alice.call("POST", "/v1/transfers", send, key=f"send-{RUN}")
    check(isinstance(again, dict) and again.get("id") == sent_id, "the same Idempotency-Key gives the same transfer")

    status, body = bob.call("POST", f"/v1/wallets/{bw}/withdrawals", {"amount": "2"}, key=f"out-{RUN}")
    check(status == 201, "withdrawal", f"({status} {body})")

    # A key made in the profile works without any cookie.
    _, made = alice.call("POST", "/v1/me/api-keys", {"name": "smoke", "scope": "wallet"})
    bearer = {"Authorization": f"Bearer {made.get('key')}"}
    status, _ = anonymous.call("GET", "/v1/wallets", headers=bearer)
    check(status == 200, "an API key reads the wallets", f"({status})")
    status, _ = anonymous.call("GET", "/v1/admin/health", headers=bearer)
    check(status == 403, "a wallet key cannot read the admin health", f"({status})")

    # 4.
    report = {}
    for _ in range(30):
        _, report = root.call("GET", "/v1/admin/health")
        if isinstance(report, dict) and settled(report):
            break
        time.sleep(2)
    if not check(isinstance(report, dict) and settled(report),
                 "the outbox is empty and the ledger check finds no problems"):
        for component in report.get("components", []) if isinstance(report, dict) else []:
            print("      ", component, file=sys.stderr)

    # The example consumer read the send from Kafka.
    seen = False
    for _ in range(20):
        _, logs = compose("logs", "consumer")
        if f"transfer={sent_id}" in logs:
            seen = True
            break
        time.sleep(2)
    check(seen, "the consumer read the send from Kafka", f"(transfer {sent_id} never appeared)")

    # 5.
    up, posted = None, None
    for _ in range(15):
        up = prometheus('up{job="wallet"}')
        posted = prometheus('sum(wallet_transfers_total{status="posted"})')
        if up == 1 and posted is not None and posted >= 3:
            break
        time.sleep(2)
    check(up == 1, "Prometheus scrapes the wallet", f"(up={up})")
    check(posted is not None and posted >= 3, f"Prometheus counted {posted} posted transfers")
    _, page = anonymous.call("GET", "/metrics")
    check("# HELP" not in str(page), "/metrics is not on the public port")

    # 6a.
    code, output = compose("ps", "--format", "json")
    published = {}
    for line in output.splitlines():
        if line.startswith("{"):
            service = json.loads(line)
            ports = [(p["URL"], p["PublishedPort"]) for p in service.get("Publishers") or [] if p.get("PublishedPort")]
            if ports:
                published[service["Service"]] = ports
    check(set(published) == {"wallet"} and all(url == "127.0.0.1" for url, _ in published["wallet"]),
          "only the wallet publishes a port, on 127.0.0.1", f"({published})")

    # 6b.
    status, _ = alice.call("GET", "/grafana/api/health")
    check(status == 403, "Grafana for a customer is refused", f"({status})")
    status, _ = root.call("GET", "/grafana/api/health")
    check(status == 200, "Grafana for an admin answers", f"({status})")
    status, _ = root.call("POST", "/grafana/api/dashboards/db", {"dashboard": {"title": "x"}, "overwrite": True})
    check(status == 403, "Grafana lets even an admin only view, not change dashboards", f"({status})")

    return finish()


def finish():
    print()
    if failures:
        print(f"{failures} check(s) failed.")
        return 1
    print("All checks passed.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
