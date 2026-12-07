#!/usr/bin/env python3
"""Runs one k6 scenario against the Compose stack, then checks the system.

    docker compose up --build --detach --wait
    python loadtest/run.py load --label redis

What it does:
  1. reads Prometheus counters before the run;
  2. runs loadtest/transfers.js in the k6 container (`--profile load`);
  3. waits for the outbox to drain and for a ledger check that started after
     the run, and reads the counters again;
  4. saves loadtest/results/<scenario>-<label>.json (k6's numbers plus the
     server's) and prints one line of the report table.

Start the stack with DRIFT_CHECK_SECONDS=20 so the ledger check after the run
does not take five minutes. Needs only Python 3 and Docker Compose.
"""

import argparse
import json
import pathlib
import subprocess
import sys
import time
import urllib.parse

HERE = pathlib.Path(__file__).parent
RESULTS = HERE / "results"


def compose(*args, capture=True):
    return subprocess.run(["docker", "compose", *args], capture_output=capture, text=True, cwd=HERE.parent)


def prom(query):
    """Runs an instant query; returns {labels-tuple: value}."""
    result = compose("exec", "-T", "prometheus", "wget", "-qO-",
                     "http://localhost:9090/api/v1/query?query=" + urllib.parse.quote(query))
    if result.returncode != 0:
        raise SystemExit(f"Prometheus did not answer ({result.stderr.strip()}). Is the stack up?")
    series = json.loads(result.stdout)["data"]["result"]
    return {tuple(sorted(s["metric"].items())): float(s["value"][1]) for s in series}


def scalar(query):
    values = prom(query)
    return next(iter(values.values()), 0.0)


def by(query, label):
    return {dict(key).get(label, ""): value for key, value in prom(query).items()}


def counters():
    return {
        "decisions": by("sum by (answer) (fraud_decisions_total)", "answer"),
        "fallbacks": scalar("sum(fraud_fallbacks_total)"),
        "transfers": by('sum by (status) (wallet_transfers_total{kind="transfer"})', "status"),
        "pool_waits": scalar("sum(db_pool_acquires_waited_total)"),
    }


def subtract(after, before):
    if isinstance(after, dict):
        return {k: after[k] - before.get(k, 0.0) for k in after}
    return after - before


def wait_for(description, condition, seconds):
    deadline = time.time() + seconds
    while time.time() < deadline:
        if condition():
            return True
        time.sleep(2)
    print(f"  (gave up waiting for {description})", file=sys.stderr)
    return False


def wallet_setup():
    """What the wallet is actually running with, so a result says what it measured."""
    logs = compose("logs", "wallet").stdout
    line = [l for l in logs.splitlines() if "recent behaviour is read from" in l]
    behaviour = "Redis" if line and "from Redis" in line[-1] else "PostgreSQL" if line else "unknown"
    return {"behaviour_read_from": behaviour, "db_pool_max_connections": scalar("db_pool_connections_max")}


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("scenario", choices=["smoke", "load", "spike"])
    parser.add_argument("--label", default="run", help="names the output file, such as redis or postgres")
    parser.add_argument("--users", default="1000")
    parser.add_argument("--rate", default="50", help="requests per second for the load scenario")
    parser.add_argument("--duration", default="2m", help="length of the load scenario")
    parser.add_argument("--p95-ms", default="300")
    args = parser.parse_args()

    RESULTS.mkdir(exist_ok=True)
    setup = wallet_setup()
    print(f"wallet: recent behaviour from {setup['behaviour_read_from']}, "
          f"{setup['db_pool_max_connections']:.0f} database connections")
    before = counters()

    started = time.time()
    k6 = subprocess.run(
        # --no-deps: otherwise Compose recreates the wallet from compose.yaml alone and undoes an override file such as no-redis.yaml.
        ["docker", "compose", "--profile", "load", "run", "--rm", "--no-deps",
         "-e", f"SCENARIO={args.scenario}", "-e", f"LABEL={args.label}", "-e", f"USERS={args.users}",
         "-e", f"RATE={args.rate}", "-e", f"DURATION={args.duration}", "-e", f"P95_MS={args.p95_ms}",
         "k6", "run", "--quiet", "/scripts/transfers.js"],
        cwd=HERE.parent)
    finished = time.time()

    summary_file = RESULTS / f"{args.scenario}-{args.label}.k6.json"
    if not summary_file.exists() or summary_file.stat().st_mtime < started:
        raise SystemExit("k6 wrote no summary; see its output above.")
    summary = json.loads(summary_file.read_text())

    print("\nChecking the system after the run...")
    drained_at = None
    if wait_for("the outbox to drain", lambda: scalar("outbox_unpublished") == 0, 180):
        drained_at = time.time() - finished
    ledger_ok = wait_for(
        "a ledger check after the run",
        lambda: scalar("ledger_drift_last_run_timestamp_seconds") > finished, 400)
    problems = scalar("sum(ledger_drift_problems)")
    time.sleep(6)  # Prometheus scrapes every 5 seconds

    after = counters()
    window = int(summary["traffic_seconds"] + (time.time() - finished) + 5)
    fraud_ms = {}
    for name, q in (("p50", 0.5), ("p95", 0.95), ("p99", 0.99)):
        value = scalar(f"histogram_quantile({q}, sum by (le) (increase(fraud_check_duration_seconds_bucket[{window}s])))")
        fraud_ms[name] = value * 1000

    decisions = subtract(after["decisions"], before["decisions"])
    total = sum(decisions.values()) or 1
    fallbacks = subtract(after["fallbacks"], before["fallbacks"])
    transfers = subtract(after["transfers"], before["transfers"])
    ended = sum(transfers.values()) or 1

    server = {
        "fraud_checks": total,
        "fraud_decisions": decisions,
        "fallback_count": fallbacks,
        "fallback_rate": fallbacks / total,
        "fraud_check_ms": fraud_ms,
        "transfers_by_status": transfers,
        "posted_share": transfers.get("posted", 0) / ended,
        "held_share": transfers.get("held", 0) / ended,
        "declined_share": transfers.get("declined", 0) / ended,
        "db_pool_waits": subtract(after["pool_waits"], before["pool_waits"]),
        "outbox_drained_after_seconds": drained_at,
        "outbox_unpublished_now": scalar("outbox_unpublished"),
        "ledger_check_ran_after_run": ledger_ok,
        "ledger_problems": problems,
    }
    result = {"wallet": setup, "k6": summary, "server": server, "k6_exit_code": k6.returncode}
    out = RESULTS / f"{args.scenario}-{args.label}.json"
    out.write_text(json.dumps(result, indent=2))

    lat = summary["latency_ms"]
    print(f"\n| {args.scenario} | {args.label} | {summary['requests_per_second']:.1f} | {lat['p50']:.1f} | {lat['p95']:.1f} | "
          f"{lat['p99']:.1f} | {fraud_ms['p95']:.2f} | {server['fallback_rate'] * 100:.2f} % | "
          f"{server['posted_share'] * 100:.1f} / {server['held_share'] * 100:.1f} / {server['declined_share'] * 100:.1f} % |")
    print(f"saved {out}")

    bad = []
    if k6.returncode != 0:
        bad.append("k6 thresholds were crossed or k6 failed")
    if problems != 0:
        bad.append(f"the ledger check found {problems:.0f} problems")
    if server["outbox_unpublished_now"] != 0:
        bad.append(f"{server['outbox_unpublished_now']:.0f} events are still in the outbox")
    for message in bad:
        print("PROBLEM:", message, file=sys.stderr)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
