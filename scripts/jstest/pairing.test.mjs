// Run: node --test scripts/jstest/*.test.mjs
// Delayed tado sign-in while the user leaves the view (the flow in pairing.js).
import { test } from "node:test";
import assert from "node:assert/strict";
import { scope } from "../../web/static/scope.js";
import { pairFlow } from "../../web/static/pairing.js";

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const fast = { interval: 5, grace: 0 };

test("code requested, user leaves: no code shown and no poll ever starts", async () => {
  const life = scope();
  let shown = 0, polls = 0;
  const flow = pairFlow({
    life, ...fast,
    start: () => wait(20).then(() => ({ user_code: "X" })),
    show: () => shown++,
    poll: async () => { polls++; return { connected: true }; },
    onConnected: () => shown++,
    onFailed: () => shown++,
    onError: () => shown++,
  });
  life.close(); // the user navigates away while the code is requested
  await flow;
  await wait(60);
  assert.equal(shown, 0);
  assert.equal(polls, 0);
});

test("a poll that returns after leaving does not reload or report", async () => {
  const life = scope();
  let connected = 0;
  await pairFlow({
    life, ...fast,
    start: async () => ({ user_code: "X" }),
    show: () => {},
    poll: () => wait(30).then(() => ({ connected: true })), // slow status request
    onConnected: () => connected++,
    onFailed: () => {},
    onError: () => {},
  });
  await wait(5);   // at least one tick has fired a request
  life.close();    // the user leaves while it is pending
  await wait(60);
  assert.equal(connected, 0, "reload after leaving the view");
});

test("normal flow: the code is shown, the poll ends in connected once", async () => {
  const life = scope();
  let shown = null, connected = 0;
  await pairFlow({
    life, ...fast,
    start: async () => ({ user_code: "ABC" }),
    show: (c) => { shown = c.user_code; },
    poll: async () => ({ connected: true }),
    onConnected: () => connected++,
    onFailed: () => {},
    onError: () => {},
  });
  await wait(40);
  assert.equal(shown, "ABC");
  assert.equal(connected, 1);
  life.close();
});

test("refused sign-in after the grace period reports the failure", async () => {
  const life = scope();
  let failed = null;
  let clock = 0;
  await pairFlow({
    life, interval: 5, grace: 6000, now: () => clock,
    start: async () => ({}),
    show: () => {},
    poll: async () => { clock = 7000; return { connected: false, pending: false, message: "geweigerd" }; },
    onConnected: () => {},
    onFailed: (m) => { failed = m; },
    onError: () => {},
  });
  await wait(30);
  assert.equal(failed, "geweigerd");
  life.close();
});

test("a failed start after leaving is not reported", async () => {
  const life = scope();
  let errors = 0;
  const flow = pairFlow({
    life, ...fast,
    start: () => wait(10).then(() => { throw new Error("netwerk"); }),
    show: () => {}, poll: async () => ({}), onConnected: () => {}, onFailed: () => {},
    onError: () => errors++,
  });
  life.close();
  await flow;
  assert.equal(errors, 0);
});
