import assert from "node:assert/strict";
import { test } from "node:test";

import {
  describeCondition,
  describeDevice,
  describeInput,
  describeMovement,
  describeResult,
  formatUnits,
  initials,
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