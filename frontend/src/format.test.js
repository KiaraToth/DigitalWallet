import assert from "node:assert/strict";
import { test } from "node:test";

import {
  describeCondition,
  describeDevice,
  describeInput,
  describeMovement,
  describeResult,
  formatUnits,
  grafanaPanelUrl,
  initials,
  overallLine,
  words,
} from "./format.js";

const transfer = (fields) => ({
  kind: "transfer", status: "posted", amount: "10.00", currency: "EUR", to_amount: "10.00", to_currency: "EUR", ...fields,
});

test("initials", () => {
  assert.equal(initials("Ana Kovacs"), "AK");
  assert.equal(initials("  ana  "), "A");
  assert.equal(initials("Ana Maria Kovacs"), "AM");
});

test("words", () => {
  assert.equal(words("insufficient_funds"), "insufficient funds");
  assert.equal(words(null), "");
});

test("describeDevice", () => {
  const edge = "Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/131.0 Safari/537.36 Edg/131.0";
  assert.equal(describeDevice(edge), "Edge on Windows");
  assert.equal(describeDevice("Go-http-client/1.1"), "A browser");
});

test("describeMovement shows direction and sign from my point of view", () => {
  assert.deepEqual(describeMovement(transfer({ kind: "top_up" }), "ana"), { route: "Top-up", amount: "+10.00 EUR" });
  assert.deepEqual(describeMovement(transfer({ kind: "withdrawal" }), "ana"), { route: "Withdrawal", amount: "−10.00 EUR" });
  assert.deepEqual(describeMovement(transfer({ from_tag: "ana", to_tag: "bob" }), "ana"), { route: "To @bob", amount: "−10.00 EUR" });
  assert.deepEqual(
    describeMovement(transfer({ from_tag: "ana", to_tag: "bob", to_amount: "10.80", to_currency: "USD" }), "bob"),
    { route: "From @ana", amount: "+10.80 USD" },
  );
});

test("describeResult", () => {
  assert.equal(describeResult(transfer({})).text, "Done: 10.00 EUR.");
  assert.equal(describeResult(transfer({ to_amount: "10.80", to_currency: "USD" })).text, "Done: 10.00 EUR, received as 10.80 USD.");
  assert.equal(describeResult(transfer({ status: "held" })).tone, "done");
  assert.deepEqual(describeResult(transfer({ status: "declined", reason: "insufficient_funds" })), {
    tone: "error",
    text: "Declined: insufficient funds. Nothing moved.",
  });
});

test("describeResult names the fraud decision when there is one", () => {
  assert.equal(describeResult(transfer({ decision_id: 7 })).text, "Done: 10.00 EUR. Decision #7.");
  assert.equal(describeResult(transfer({ status: "held", decision_id: 8 })).text, "Held for review: 10.00 EUR is set aside. Decision #8.");
  assert.equal(
    describeResult(transfer({ status: "declined", reason: "rule", decision_id: 9 })).text,
    "Declined: rule. Nothing moved. Decision #9.",
  );
  assert.equal(describeResult(transfer({ kind: "top_up" })).text, "Done: 10.00 EUR.");
});

test("formatUnits writes whole smallest units as a decimal", () => {
  assert.equal(formatUnits(2550, 2), "25.50");
  assert.equal(formatUnits(5, 2), "0.05");
  assert.equal(formatUnits(0, 2), "0.00");
  assert.equal(formatUnits(-120, 2), "-1.20");
  assert.equal(formatUnits(1500, 0), "1500");
});

test("describeInput shows money in the base currency and counts as they are", () => {
  const eur = { code: "EUR", decimals: 2 };
  assert.equal(describeInput("amount", 2500, eur), "amount: 25.00 EUR");
  assert.equal(describeInput("transfer_sum_3600s", 18000, eur), "transfer sum 3600s: 180.00 EUR");
  assert.equal(describeInput("transfer_count_60s", 3, eur), "transfer count 60s: 3");
});

test("describeCondition", () => {
  assert.equal(describeCondition({ metric: "amount", op: ">", value: 10000 }), "amount > 10000");
  assert.equal(
    describeCondition({ metric: "transfer_count", window_seconds: 60, op: ">=", value: 5 }),
    "transfer count in 60 s >= 5",
  );
});
test("grafanaPanelUrl asks for one panel of the wallet dashboard", () => {
  const url = grafanaPanelUrl(4);
  assert.ok(url.startsWith("/grafana/d-solo/wallet/wallet?"));
  assert.ok(url.includes("panelId=4"));
  assert.ok(url.includes("refresh=10s"));
});

test("overallLine names the worst status", () => {
  const part = (status) => ({ name: "x", status, detail: "" });
  assert.equal(overallLine(undefined), "Everything is working");
  assert.equal(overallLine({ components: [part("ok"), part("off")] }), "Everything is working");
  assert.equal(overallLine({ components: [part("ok"), part("warn")] }), "1 of 2 parts need a look");
  assert.equal(overallLine({ components: [part("fail"), part("warn"), part("ok")] }), "1 of 3 parts are failing");
});
