# Load test results

Measured on 2026-12-06 on one Windows laptop, with the whole system (the wallet, PostgreSQL, Redis, Kafka, Prometheus, Grafana, the consumer and k6) in Docker Desktop's VM, which has **4 CPUs and 6 GB of memory**. Everything shares those four CPUs, so the numbers say how the design behaves, not how fast a server would be. Compare rows with each other, not with other machines.

## What was tested

`loadtest/transfers.js` sends `POST /v1/transfers` (EUR to EUR, 1.00 to 5.00) from many users, each with a wallet API key and a new `Idempotency-Key` per request, to a different receiver each time. About 5 % of requests are repeated with the same key, and must return the same transfer. The runner (`loadtest/run.py`) then checks the system. Latency is that of the transfer requests only (the sign-ups in setup are left out: they hash passwords on purpose and are slow).

| Scenario | Traffic |
|---|---|
| smoke | one user for 30 s, about 4 requests a second |
| 50/s | 50 requests a second for 2 minutes |
| spike | 10 a second for 20 s, 200 a second for 40 s (with the ramps), back to 10 for 30 s |
| 200/s, 500/s | that many requests a second for 1 minute |

The **users** column of the table is how many senders were spread across. It matters: the `velocity-1m` rule declines a sender's sixth send within a minute, so a run only measures posting money if no sender goes above five a minute. 1,000 senders stay under that up to about 80 requests a second; 4,000 up to about 330; 10,000 up to about 830. The spike goes above it on purpose.

## Results

Latency is in milliseconds. "Fraud check p95" is the server's own timing of the check (from Prometheus), against its 100 ms limit. "Posted / held / declined" is how the transfers ended. "Dropped" is requests k6 could not send because the system was behind.

| Scenario | Recent behaviour from | DB connections | Users | Requests/s | p50 | p95 | p99 | Fraud check p95 | Fallbacks | Posted / held / declined % | Dropped |
|---|---|---|---|---|---|---|---|---|---|---|---|
| smoke | Redis | 4 | 1000 | 4 | 8.0 | 10.0 | 14.8 | 0.48 | 0.0 % | 100 / 0 / 0 | 0 |
| smoke | PostgreSQL | 4 | 1000 | 4 | 11.0 | 13.7 | 14.5 | 1.12 | 0.0 % | 100 / 0 / 0 | 0 |
| 50/s | Redis | 4 | 1000 | 53 | 7.3 | 9.9 | 11.9 | 0.48 | 0.0 % | 100 / 0 / 0 | 0 |
| 50/s | PostgreSQL | 4 | 1000 | 52 | 10.5 | 12.6 | 15.4 | 0.98 | 0.0 % | 100 / 0 / 0 | 0 |
| spike | Redis | 4 | 1000 | 99 | 10.2 | 14.2 | 19.6 | 0.49 | 0.0 % | 60 / 0 / 40 | 0 |
| spike | PostgreSQL | 4 | 1000 | 99 | 10.7 | 17.3 | 30.8 | 0.99 | 0.0 % | 60 / 0 / 40 | 0 |
| 200/s | Redis | 4 | 4000 | 211 | 10.6 | 16.6 | 23.7 | 0.49 | 0.0 % | 100 / 0 / 0 | 0 |
| 200/s | PostgreSQL | 4 | 4000 | 210 | 11.2 | 22.3 | 57.5 | 1.56 | 0.0 % | 100 / 0 / 0 | 0 |
| 500/s | Redis | 4 | 10000 | **309** | 1251 | 1517 | 1648 | 0.64 | 0.0 % | 100 / 0 / 0 | 12385 |
| 500/s | Redis | **16** | 10000 | **490** | 42.9 | 960 | 1120 | 1.45 | 0.0 % | 100 / 0 / 0 | 2002 |

Every run: no failed request, every check passed (status 200, 201 or 202, a `decision_id` present, and a repeated key returning the same transfer), no fallback to the safe answer, no ledger problem, and the outbox empty within about 5 seconds of the traffic ending.

The Redis rows up to 500/s with 4 connections were run before the runner recorded what the wallet was reading from; the wallet was on its normal Compose settings for all of them. The rows from the PostgreSQL runs onward record it in `results/*.json`.

## What the numbers show

1. **Up to about 200 requests a second the system is not stressed.** p95 stays under 25 ms and nothing is dropped or fails. The 300 ms limit set on p95 (the starting value in the plan) is far from being reached; the limit that was crossed was at 500 a second.
2. **Redis helps most where it should: the fraud check and the tail.** The check takes under 0.5 ms with Redis (that is the smallest bucket of the histogram, so the real figure is lower) against 1.0 to 1.6 ms from PostgreSQL, and the PostgreSQL version gets slower as the rate rises. The effect on whole requests is small at low load (p50 7 to 8 ms against 10 to 11 ms), but at 200 a second the 99th percentile is 23.7 ms with Redis and 57.5 ms without: the PostgreSQL version reads the sender's recent sends from the same database that is posting the transfers, so the two compete. The fraud check stayed far inside its 100 ms limit in every run, so no check fell back.
3. **The spike is absorbed.** Going from 10 to 200 requests a second in 10 seconds raised p99 only to 19.6 ms (Redis) or 30.8 ms (PostgreSQL). The 40 % declined are all `velocity-1m` doing its job: 1,000 senders at 200 a second send about 12 a minute each, and the rule stops each at five.
4. **The limit on this machine, and what sets it.** Asked for 500 requests a second, the wallet with its default 4 database connections handled 309 a second, latency rose past a second and k6 had to drop 12,385 requests, though none failed. The wallet's default pool is 4 connections (the larger of 4 and the CPU count), and each transfer needs several round trips inside a transaction that holds connections. With 16 connections the same test reached 490 a second with a median of 43 ms; the 95th percentile of 960 ms shows it was then at the edge, and by then the four shared CPUs are also close to full (the wallet, PostgreSQL and Kafka all run on them). So the first bottleneck is the connection pool, the second is CPU, and neither has anything to do with the design of the ledger. A setting for the pool size (`pool_max_conns` in `DATABASE_URL`, shown in `loadtest/pool-16.yaml`) is there for this.
5. **Safety held under overload.** In the runs that were pushed past the limit, nothing was lost or duplicated: no failed requests, every repeated key returned the same transfer, the ledger check found nothing, and the outbox drained to zero.

## Grafana during the runs

The dashboard over the whole session (every run above shows as a hill): requests and their time, transfers by status, fraud check time against its limit, fallbacks, decisions, the outbox backlog and its age, ledger problems, held transfers and database connections.

- `results/grafana-1-requests-and-fraud.jpg`: requests per second by status, request time p95 and p50, transfers by status and the fraud check against its 100 ms limit. The two tall spikes in request time are the 500/s runs.
- `results/grafana-2-fallbacks-and-decisions.jpg`: the fallback rate (flat at 0 %), and decisions by answer, with the declines of the spike and 200/s runs.
- `results/grafana-3-outbox-ledger-pool.jpg`: the outbox backlog (up to about 260 events in the 500/s run) and its age (under 650 ms), ledger problems at 0, held transfers at 0, and the database connections going from 4 to 16.

## Reproducing

```powershell
$env:DRIFT_CHECK_SECONDS = "20"
docker compose up --build --detach --wait
python loadtest/run.py smoke --label redis
python loadtest/run.py load --label redis --rate 200 --duration 1m --users 4000

# Recent behaviour from PostgreSQL instead of Redis
docker compose -f compose.yaml -f loadtest/no-redis.yaml up -d --force-recreate --wait wallet
python loadtest/run.py load --label postgres --rate 200 --duration 1m --users 4000

# A bigger database pool
docker compose -f compose.yaml -f loadtest/pool-16.yaml up -d --force-recreate --wait wallet
python loadtest/run.py load --label pool16 --rate 500 --duration 1m --users 10000
```

Setting up 10,000 users takes about ten minutes, nearly all of it password hashing.

## Limits of this test

- One machine, one run of each row. A repeat will differ by a few percent, more for the 99th percentile.
- k6 runs on the same CPUs as the system, which takes some of them.
- Only sends in one currency were tested. A send between two currencies posts four ledger entries instead of two.
- The fraud check histogram's smallest bucket is 0.5 ms, so Redis's figures are an upper bound.
