# Digital Wallet

People hold EUR, USD and HUF wallets, top up, withdraw and send money to each other by usertag. Every send passes a fraud check. Money lives in a double-entry ledger in PostgreSQL.

## What it does

- **Customers:** sign up, open wallets, top up, withdraw, send (also between currencies), see their history, make API keys for programs.
- **Admins:** edit fraud rules as versioned data, test a draft against past decisions, replay any past decision, review held transfers (declined after 24 hours if nobody acts), watch a Health page with Grafana graphs.
- **Events:** every posted transfer goes to Kafka through a transactional outbox, at least once, in order per wallet.
- **Fraud check:** rules in memory plus recent behaviour from Redis. It must answer within 100 ms or the send is held.

Built with Go 1.26 (chi, pgx), PostgreSQL 17, Redis 7, Kafka 3.9, React with Vite, Prometheus, Grafana and Docker Compose.

## Architecture

```mermaid
flowchart LR
    B[Browser or program] -- HTTP :8080 --> W
    subgraph Compose network
        W[wallet: API, page, fraud check, outbox relay]
        PG[(PostgreSQL)]
        R[(Redis)]
        K[[Kafka]]
        C[consumer]
        P[Prometheus]
        G[Grafana]
    end
    W --> PG
    W --> R
    W -- outbox relay --> K
    K --> C
    P -- scrapes :9090 --> W
    G --> P
    W -- /grafana/ admin only --> G
```

PostgreSQL is the record. Redis, Kafka and Grafana can be lost and rebuilt. Only the wallet publishes a port, on `127.0.0.1:8080`. `/metrics` is on a second port that is never published.

## Run it

You need Docker with Compose v2 and Python 3, about 4 GB of free memory.

```powershell
python scripts/init-env.py                    # writes .env with random passwords
docker compose up --build --detach --wait     # starts seven services
```

Open http://127.0.0.1:8080, sign up, then make yourself an admin:

```powershell
docker compose exec wallet /wallet grant-admin <usertag>
```

| Command | Does |
|---|---|
| `docker compose ps` | Shows each service and its health |
| `docker compose logs -f wallet` | Follows the program log |
| `docker compose logs -f consumer` | Shows the events the example consumer reads |
| `docker compose down` / `down -v` | Stops everything / also deletes the data |
| `docker compose exec -T postgres pg_dump -U postgres wallet > wallet.sql` | Backs up the database |

To update, `git pull` and run the `up` command again. Tables that exist are never altered, so a schema change needs `down -v`.

### Without Docker

Needs Go 1.26, Node 22.22 or newer and PostgreSQL 15 or newer. Leave `REDIS_URL` and `KAFKA_BROKERS` empty and the program reads recent behaviour from PostgreSQL and keeps events in the outbox table.

```sql
CREATE ROLE wallet_owner LOGIN PASSWORD '<WALLET_OWNER_PASSWORD>';
CREATE ROLE wallet_app LOGIN PASSWORD '<WALLET_APP_PASSWORD>';
CREATE DATABASE wallet OWNER wallet_owner;
CREATE DATABASE wallet_test OWNER wallet_owner;
```

`wallet_owner` builds the tables and runs `grant-admin`. The running server uses only `wallet_app`, which cannot update or delete the ledger, decisions or rules. Then run `python scripts/init-env.py`, `go run ./cmd/wallet`, and for the page `cd frontend; npm install; npm run dev` (http://localhost:5173) or `npm run build` so the program serves it itself.

| Command | Does |
|---|---|
| `go run ./cmd/wallet` | Creates missing tables and starts the server |
| `go run ./cmd/wallet reset` | Rebuilds the database, deleting all data |
| `go run ./cmd/wallet grant-admin ana` / `revoke-admin ana` | Gives or removes admin rights |

## Configuration

Settings are environment variables, read from `.env`. Only the two database URLs are required. `.env.example` lists every setting and a test fails if one is missing there. Keep secrets in `.env` only. Docker Compose also needs `POSTGRES_PASSWORD`, `WALLET_OWNER_PASSWORD` and `WALLET_APP_PASSWORD` (letters and digits only).

| Setting | Meaning | Default |
|---|---|---|
| `DATABASE_URL` | connects as `wallet_app` | required |
| `OWNER_DATABASE_URL` | connects as `wallet_owner` | required |
| `ADDRESS` | API address | `127.0.0.1:8080` |
| `SECURE_COOKIE` | session cookie over HTTPS only | `false` |
| `FRAUD_TIME_LIMIT_MS` | longest a fraud check may take | `100` |
| `FRAUD_FALLBACK_ACTION` | answer when the check is too slow: `hold` or `decline` | `hold` |
| `HOLD_EXPIRY_HOURS` | when an unreviewed hold is declined | `24` |
| `HOLD_EXPIRY_CHECK_SECONDS` | how often to look for expired holds | `60` |
| `DRIFT_CHECK_SECONDS` | how often the ledger is checked | `300` |
| `RULES_RELOAD_SECONDS` | backup reload of the rules in memory | `30` |
| `REDIS_URL` | Redis for recent behaviour, empty uses PostgreSQL | empty |
| `KAFKA_BROKERS` | comma-separated brokers, empty keeps events in the outbox | empty |
| `KAFKA_TOPIC` | topic for the events | `wallet.transfers` |
| `OUTBOX_POLL_MS` | how often the outbox is read | `500` |
| `OUTBOX_BATCH` | most events sent at once | `100` |
| `METRICS_ADDRESS` | where `/metrics` is served, `off` disables it | `127.0.0.1:9090` |
| `GRAFANA_URL` | where the program finds Grafana, empty means none | empty |

## API

JSON over HTTP. Browsers use the session cookie and send `X-Requested-With`. Programs use an API key made on the Profile page (shown once, only its hash is stored). Money requests need an `Idempotency-Key` header so a retry never pays twice.

```powershell
curl.exe -H "Authorization: Bearer dw_..." http://127.0.0.1:8080/v1/wallets
curl.exe -X POST http://127.0.0.1:8080/v1/transfers -H "Authorization: Bearer dw_..." -H "Idempotency-Key: pay-001" `
  -H "Content-Type: application/json" --data-binary '{\"from_wallet\":\"<id>\",\"to_user\":\"bob\",\"amount\":\"12.50\"}'
```

A send answers `201` posted, `202` held or `200` declined, always with a `decision_id`. Errors look like `{"error":{"code":"…","message":"…"}}`.

| Endpoint | Who | Does |
|---|---|---|
| `GET /v1/health`, `GET /v1/currencies` | anyone | liveness, currencies and rates |
| `POST /v1/sign-up`, `/v1/sign-in` | anyone | create a user, start a session |
| `/v1/me…`, `POST /v1/sign-out` | signed in (keys: `GET /v1/me` only) | profile, password, devices, API keys |
| `/v1/wallets…`, `/v1/overview`, `/v1/transfers` | wallet key or session | wallets, top-ups, withdrawals, sends, history |
| `/v1/rules…`, `/v1/decisions…`, `/v1/holds…`, `PUT /v1/currencies/{code}`, `GET /v1/admin/health` | admin | rules, replay, held transfers, rates, health |
| `/grafana/` | admin | Grafana, through the wallet's admin check |

### Events

Each posted transfer (send, top-up, withdrawal, approved hold) writes one `outbox` row in the same transaction as the money. A relay publishes the rows to the topic `wallet.transfers`, oldest first, and marks them sent. Delivery is at least once, so every event carries its `transfer_id` for consumers to drop repeats. If Kafka is down the wallet keeps posting and the events wait in the table. The message key is the customer's wallet, so one wallet's events stay in order. `cmd/consumer` is a read-only example in group `audit`.

### Health and metrics

`GET /v1/health` is public and says only `ok`. The **Health** page and `GET /v1/admin/health` (admins) show each part as `ok`, `warn`, `fail` or `off`. Prometheus scrapes `/metrics` every 5 seconds, holds alert rules, and feeds the provisioned **Wallet** Grafana dashboard.

## Testing

```powershell
go vet ./...
go test ./...            # needs the wallet_test database
cd frontend; npm test; npm run build
```

`REDIS_TEST_URL` and `KAFKA_TEST_BROKERS` switch on the tests against a real Redis and Kafka. CI sets both. Security tests cover every route and caller (`routes_test.go`), hostile input (`hostile_test.go`), database permissions (`grants_test.go`) and the read-only consumer.

System test on a stack you can throw away, because it creates users:

```powershell
python scripts/smoke.py
```

Load test (k6 runs inside Compose):

```powershell
$env:DRIFT_CHECK_SECONDS = "20"
docker compose up --build --detach --wait
python loadtest/run.py load --label demo --rate 200 --duration 1m --users 4000
```

Up to about 200 requests a second the 95th percentile stays under 25 ms with no failures. The limit on a 4-CPU laptop is about 300 requests a second with the default 4-connection pool (490 with 16).

GitHub Actions (`.github/workflows/ci.yml`) runs vet and `go test -race` with PostgreSQL, Redis and Kafka, the front-end tests and build, and a Compose check on every push. On `main` it also runs the smoke test and a k6 smoke run.

## Limitations

- A coursework system, not a production bank. It holds only email, name and usertag, and has not been audited.
- No login throttling, multi-factor sign-in, email verification or password reset.
- No Content-Security-Policy. The other browser safety headers are set.
- Local only. There is no HTTPS or server deployment.
- No migrations. The schema is created on start and never altered.
- One PostgreSQL, one Redis, one Kafka broker.
- Fixed currencies and rates (admins can change the rates), no external FX feed.
- Performance was measured on one Windows laptop and only for same-currency sends.

## Layout

```
cmd/wallet/      the program: server, background jobs, admin commands
cmd/consumer/    example Kafka reader
internal/        api, ledger, fraud, users, apikeys, outbox, metrics, health, database, config, money, audit
web/             the built page, embedded in the binary (web/dist)
frontend/        the React app
deploy/          postgres init script, prometheus, grafana
loadtest/        k6 script, runner, results
scripts/         init-env.py, smoke.py
Dockerfile, compose.yaml, .env.example
```
