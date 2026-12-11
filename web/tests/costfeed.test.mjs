// Small deterministic checks of the dashboard cost feed (web/static/costfeed.js).
// Run: node --test web/tests/
import { test, mock } from "node:test";
import assert from "node:assert/strict";
import { createCostFeed } from "../static/costfeed.js";

const MIN = 60e3;

// a fake api: every call is recorded and answered by the test
function fakeApi() {
  const calls = [];
  const api = (method, path) => new Promise((resolve, reject) => calls.push({ path, resolve, reject }));
  return { api, calls };
}
const flush = () => new Promise((r) => setImmediate(r));

test("cards of one base share one request and one reply", async () => {
  mock.timers.enable({ apis: ["setInterval", "setTimeout", "Date"], now: new Date(2026, 11, 11, 10, 0, 30) });
  try {
    const { api, calls } = fakeApi();
    const feed = createCostFeed({ api, intervalMs: MIN });
    const seen = [];
    feed.subscribe("/api/costs?device=p1", (r) => seen.push(["a", r]));
    feed.subscribe("/api/costs?device=p1", (r) => seen.push(["b", r]));
    assert.equal(calls.length, 1, "one request for two cards of the same base");
    calls[0].resolve({ v: 1 });
    await flush();
    assert.deepEqual(seen, [["a", { v: 1 }], ["b", { v: 1 }]]);
    const floored = new Date(2026, 11, 11, 10, 0, 0).toISOString(); // local 10:00, whatever the zone
    assert.ok(calls[0].path.includes(`from=${floored}`), "floored to the minute");
  } finally {
    mock.timers.reset();
  }
});

test("a slow reply never replaces a newer one", async () => {
  mock.timers.enable({ apis: ["setInterval", "setTimeout", "Date"], now: new Date(2026, 11, 11, 10, 0, 0) });
  try {
    const { api, calls } = fakeApi();
    const feed = createCostFeed({ api, intervalMs: MIN });
    const seen = [];
    feed.subscribe("/api/costs?device=p1", (r) => seen.push(r.v));
    mock.timers.tick(MIN); // second request while the first is in flight
    assert.equal(calls.length, 2);
    calls[1].resolve({ v: "new" });
    await flush();
    calls[0].resolve({ v: "old" }); // the older reply arrives last
    await flush();
    assert.deepEqual(seen, ["new"], "the older reply is dropped");
  } finally {
    mock.timers.reset();
  }
});

test("midnight triggers a request for the new day", async () => {
  mock.timers.enable({ apis: ["setInterval", "setTimeout", "Date"], now: new Date(2026, 11, 11, 23, 59, 50) });
  try {
    const { api, calls } = fakeApi();
    const feed = createCostFeed({ api, intervalMs: 10 * 60e3 }); // the minute timer stays out of it
    feed.subscribe("/api/costs?device=p1", () => {});
    mock.timers.tick(11_000); // 00:00:01, the midnight refresh
    assert.equal(calls.length, 2, "the first request and the midnight refresh");
    assert.match(calls[1].path, new RegExp(`from=${new Date(2026, 11, 12).toISOString().replace(/[.]/g, "\\.")}`));
  } finally {
    mock.timers.reset();
  }
});

test("unsubscribing all stops the timers; subscribing again gets the last reply at once", async () => {
  mock.timers.enable({ apis: ["setInterval", "setTimeout", "Date"], now: new Date(2026, 11, 11, 10, 0, 0) });
  try {
    const { api, calls } = fakeApi();
    const feed = createCostFeed({ api, intervalMs: MIN });
    const off = feed.subscribe("/api/costs?device=p1", () => {});
    calls[0].resolve({ v: 1 });
    await flush();
    off();
    mock.timers.tick(5 * MIN);
    assert.equal(calls.length, 1, "no refresh while nothing is subscribed");
    const seen = [];
    feed.subscribe("/api/costs?device=p1", (r) => seen.push(r.v));
    assert.deepEqual(seen, [], "no reply yet: a new request is in flight");
    assert.equal(calls.length, 2, "a new subscription sends one request");
    calls[1].resolve({ v: 2 });
    await flush();
    feed.subscribe("/api/costs?device=p1", (r) => seen.push(r.v));
    assert.deepEqual(seen, [2, 2], "a later card gets the last reply at once");
  } finally {
    mock.timers.reset();
  }
});

test("one card leaving keeps the feed for the others", async () => {
  mock.timers.enable({ apis: ["setInterval", "setTimeout", "Date"], now: new Date(2026, 11, 11, 10, 0, 0) });
  try {
    const { api, calls } = fakeApi();
    const feed = createCostFeed({ api, intervalMs: MIN });
    const offA = feed.subscribe("/api/costs?device=p1", () => {});
    const seenB = [];
    feed.subscribe("/api/costs?device=p1", (r) => seenB.push(r));
    offA();
    mock.timers.tick(MIN);
    assert.equal(calls.length, 2, "the feed still refreshes for card B");
    calls[1].resolve({ v: 3 });
    await flush();
    assert.deepEqual(seenB, [{ v: 3 }]);
  } finally {
    mock.timers.reset();
  }
});

test("a failed request shows no amount, and the next refresh recovers", async () => {
  mock.timers.enable({ apis: ["setInterval", "setTimeout", "Date"], now: new Date(2026, 11, 11, 10, 0, 0) });
  try {
    const { api, calls } = fakeApi();
    const feed = createCostFeed({ api, intervalMs: MIN });
    const seen = [];
    feed.subscribe("/api/costs?device=p1", (r) => seen.push(r));
    calls[0].reject(new Error("gateway unreachable"));
    await flush();
    assert.deepEqual(seen, [null], "a failed request gives no amount, not an old one");
    mock.timers.tick(MIN); // the next refresh
    assert.equal(calls.length, 2, "the feed keeps refreshing after a failure");
    calls[1].resolve({ v: "back" });
    await flush();
    assert.deepEqual(seen, [null, { v: "back" }], "the next successful reply reaches the card");
  } finally {
    mock.timers.reset();
  }
});
