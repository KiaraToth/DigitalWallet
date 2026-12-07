// Load test for POST /v1/transfers, run with k6.
// Settings (k6 -e NAME=value): SCENARIO (smoke|load|spike), USERS, RATE, DURATION, P95_MS, LABEL, BASE_URL.

import http from "k6/http";
import exec from "k6/execution";
import { check, fail, sleep } from "k6";
import { Counter, Rate } from "k6/metrics";

const BASE = __ENV.BASE_URL || "http://wallet:8080";
const SCENARIO = __ENV.SCENARIO || "smoke";
const USERS = Number(__ENV.USERS || 1000);
const RATE = Number(__ENV.RATE || 50);
const DURATION = __ENV.DURATION || "2m";
const P95_MS = Number(__ENV.P95_MS || 300);
const LABEL = __ENV.LABEL || "run";
const STARTING_BALANCE = "1000";
const TRANSFERS = "POST /v1/transfers";

const scenarios = {
  smoke: { executor: "constant-vus", vus: 1, duration: "30s" },
  load: {
    executor: "constant-arrival-rate",
    rate: RATE,
    timeUnit: "1s",
    duration: DURATION,
    preAllocatedVUs: 50,
    maxVUs: 400,
  },
  spike: {
    executor: "ramping-arrival-rate",
    startRate: 10,
    timeUnit: "1s",
    preAllocatedVUs: 100,
    maxVUs: 800,
    stages: [
      { target: 10, duration: "20s" },
      { target: 200, duration: "10s" },
      { target: 200, duration: "30s" },
      { target: 10, duration: "10s" },
      { target: 10, duration: "20s" },
    ],
  },
};
if (!scenarios[SCENARIO]) fail(`SCENARIO must be one of ${Object.keys(scenarios).join(", ")}`);

export const options = {
  scenarios: { [SCENARIO]: scenarios[SCENARIO] },
  setupTimeout: "15m",
  summaryTrendStats: ["avg", "min", "med", "p(90)", "p(95)", "p(99)", "max"],
  // Only the transfers count: the setup signs up a thousand people, and hashing their passwords is slow on purpose.
  thresholds: {
    [`http_req_failed{name:${TRANSFERS}}`]: ["rate<0.01"],
    checks: ["rate>0.99"],
    [`http_req_duration{name:${TRANSFERS}}`]: [`p(95)<${P95_MS}`],
    [`http_reqs{name:${TRANSFERS}}`]: ["count>=0"],
  },
};

// How long traffic runs, to turn a count into a rate (setup is not included).
function seconds(text) {
  const unit = { s: 1, m: 60, h: 3600 }[text.slice(-1)];
  return Number(text.slice(0, -1)) * unit;
}
const TRAFFIC_SECONDS = { smoke: 30, load: seconds(DURATION), spike: 90 }[SCENARIO];

const posted = new Counter("transfers_posted");
const held = new Counter("transfers_held");
const declined = new Counter("transfers_declined");
const declinedByRule = new Counter("transfers_declined_by_rule");
const declinedNoFunds = new Counter("transfers_declined_no_funds");
const declinedFallback = new Counter("transfers_declined_by_fallback");
const replayMatches = new Rate("replay_returns_same_transfer");

const json = { "Content-Type": "application/json", "X-Requested-With": "k6" };

// Signs up USERS customers, each with a wallet holding money and an API key, stage by stage and many at a time.
export function setup() {
  const run = `${Date.now()}`;
  const jars = Array.from({ length: USERS }, () => new http.CookieJar());
  const users = Array.from({ length: USERS }, (_, i) => ({ tag: `lt${run}x${i}`.slice(0, 30) }));
  const CHUNK = 50;

  function stage(name, build, onReply) {
    for (let from = 0; from < USERS; from += CHUNK) {
      const to = Math.min(from + CHUNK, USERS);
      const requests = [];
      for (let i = from; i < to; i++) requests.push(build(i));
      const replies = http.batch(requests);
      replies.forEach((reply, k) => {
        if (reply.status !== 201) fail(`setup ${name} for user ${from + k}: ${reply.status} ${reply.body}`);
        onReply(from + k, reply.json());
      });
    }
  }

  stage(
    "sign-up",
    (i) => ({
      method: "POST",
      url: `${BASE}/v1/sign-up`,
      body: JSON.stringify({ email: `${users[i].tag}@example.com`, tag: users[i].tag, name: `Load ${i}`, password: "correct horse battery" }),
      params: { headers: json, jar: jars[i] },
    }),
    () => {},
  );
  stage(
    "open wallet",
    (i) => ({ method: "POST", url: `${BASE}/v1/wallets`, body: JSON.stringify({ currency: "EUR" }), params: { headers: json, jar: jars[i] } }),
    (i, wallet) => (users[i].wallet = wallet.id),
  );
  stage(
    "top-up",
    (i) => ({
      method: "POST",
      url: `${BASE}/v1/wallets/${users[i].wallet}/top-ups`,
      body: JSON.stringify({ amount: STARTING_BALANCE }),
      params: { headers: { ...json, "Idempotency-Key": `top-${run}-${i}` }, jar: jars[i] },
    }),
    () => {},
  );
  stage(
    "API key",
    (i) => ({ method: "POST", url: `${BASE}/v1/me/api-keys`, body: JSON.stringify({ name: "k6", scope: "wallet" }), params: { headers: json, jar: jars[i] } }),
    (i, made) => (users[i].key = made.key),
  );

  return { run, users: users.map((u) => ({ wallet: u.wallet, key: u.key })) };
}

function send(user, to, amount, idempotencyKey) {
  return http.post(`${BASE}/v1/transfers`, JSON.stringify({ from_wallet: user.wallet, to_wallet: to.wallet, amount }), {
    headers: { "Content-Type": "application/json", Authorization: `Bearer ${user.key}`, "Idempotency-Key": idempotencyKey },
    tags: { name: TRANSFERS },
  });
}

export default function (data) {
  const n = exec.scenario.iterationInTest;
  const size = data.users.length;
  const from = n % size;
  // A receiver that is never the sender and varies from one send to the next.
  let to = (n * 7 + 13) % size;
  if (to === from) to = (to + 1) % size;
  const sender = data.users[from];
  const receiver = data.users[to];
  const amount = (1 + Math.floor(Math.random() * 400) / 100).toFixed(2);
  const key = `lt-${data.run}-${n}`;

  const reply = send(sender, receiver, amount, key);
  const body = reply.status === 200 || reply.status === 201 || reply.status === 202 ? reply.json() : {};
  check(reply, {
    "status is 200, 201 or 202": (r) => [200, 201, 202].includes(r.status),
    "has a decision_id": () => body.decision_id !== undefined && body.decision_id !== null,
  });

  if (body.status === "posted") posted.add(1);
  else if (body.status === "held") held.add(1);
  else if (body.status === "declined") declined.add(1);
  if (body.reason === "rule") declinedByRule.add(1);
  else if (body.reason === "insufficient_funds") declinedNoFunds.add(1);
  else if (body.reason === "fallback") declinedFallback.add(1);

  // About 5 % of the time, repeat the request with the same key: the answer must be the same transfer, and nothing may move twice.
  if (Math.random() < 0.05 && body.id) {
    const again = send(sender, receiver, amount, key);
    const sameTransfer = again.status === reply.status && again.json().id === body.id;
    replayMatches.add(sameTransfer);
    check(again, { "a repeated Idempotency-Key returns the same transfer": () => sameTransfer });
  }

  // The smoke test is one user at a gentle pace, not a flood.
  if (SCENARIO === "smoke") sleep(0.25);
}

// Saves the numbers the report needs, next to the script.
export function handleSummary(data) {
  const m = data.metrics;
  const key = (name) => `${name}{name:${TRANSFERS}}`;
  const trend = (name) => {
    const v = m[key(name)]?.values ?? {};
    return { avg: v.avg, p50: v.med, p90: v["p(90)"], p95: v["p(95)"], p99: v["p(99)"], max: v.max };
  };
  const count = (name) => m[name]?.values?.count ?? 0;
  const summary = {
    scenario: SCENARIO,
    label: LABEL,
    users: USERS,
    traffic_seconds: TRAFFIC_SECONDS,
    requests: m[key("http_reqs")]?.values?.count ?? 0,
    requests_per_second: (m[key("http_reqs")]?.values?.count ?? 0) / TRAFFIC_SECONDS,
    request_failed_rate: m[key("http_req_failed")]?.values?.rate,
    checks_pass_rate: m.checks?.values?.rate,
    latency_ms: trend("http_req_duration"),
    dropped_iterations: count("dropped_iterations"),
    posted: count("transfers_posted"),
    held: count("transfers_held"),
    declined: count("transfers_declined"),
    declined_by_rule: count("transfers_declined_by_rule"),
    declined_no_funds: count("transfers_declined_no_funds"),
    declined_by_fallback: count("transfers_declined_by_fallback"),
    replay_same_transfer_rate: m.replay_returns_same_transfer?.values?.rate,
    thresholds_ok: Object.values(m).every((metric) => !metric.thresholds || Object.values(metric.thresholds).every((t) => t.ok)),
  };
  return { [`/scripts/results/${SCENARIO}-${LABEL}.k6.json`]: JSON.stringify(summary, null, 2), stdout: textSummary(summary) };
}

function textSummary(s) {
  const l = s.latency_ms;
  const ms = (x) => (x === undefined ? "-" : x.toFixed(1));
  return [
    "",
    `  ${s.scenario} (${s.label}): ${s.requests} requests in ${s.traffic_seconds} s, ${s.requests_per_second?.toFixed(1)} per second`,
    `  latency ms: p50 ${ms(l.p50)}  p95 ${ms(l.p95)}  p99 ${ms(l.p99)}  max ${ms(l.max)}`,
    `  posted ${s.posted}, held ${s.held}, declined ${s.declined} (rule ${s.declined_by_rule}, no funds ${s.declined_no_funds}, fallback ${s.declined_by_fallback}), dropped iterations ${s.dropped_iterations}`,
    `  failed requests ${(s.request_failed_rate * 100).toFixed(2)} %, checks passed ${(s.checks_pass_rate * 100).toFixed(2)} %, thresholds ${s.thresholds_ok ? "OK" : "CROSSED"}`,
    "",
  ].join("\n");
}
