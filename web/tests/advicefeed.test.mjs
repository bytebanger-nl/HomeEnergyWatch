// Tests for the shared advice feed and the revision-checked settings client.
import { test } from "node:test";
import assert from "node:assert/strict";
import { createAdviceFeed, createAdviceSettings, msToNextQuarter, QUARTER_MS } from "../static/advicefeed.js";

/** A fake scheduler: schedule() records the callback, run() fires the pending one. */
function fakeTimers() {
  const pending = new Map();
  let next = 1;
  return {
    schedule: (fn, ms) => { const id = next++; pending.set(id, { fn, ms }); return id; },
    unschedule: (id) => { pending.delete(id); },
    pending: () => [...pending.values()],
    fire: async () => { const [p] = [...pending.values()]; pending.clear(); if (p) await p.fn(); return p?.ms; },
  };
}

/** Deferred promise so a test controls the order in which replies arrive. */
function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

test("the newest reply wins when an older one arrives last", async () => {
  const first = deferred(), second = deferred();
  const queue = [first, second];
  const api = () => queue.shift().promise;
  const timers = fakeTimers();
  const feed = createAdviceFeed({ api, schedule: timers.schedule, unschedule: timers.unschedule });
  const seen = [];
  feed.subscribe((st) => seen.push(st.result));
  const again = feed.refresh();
  second.resolve({ n: 2 });
  await again;
  first.resolve({ n: 1 });
  await first.promise;
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(seen.at(-1), { n: 2 }, "the late, older reply must not replace the newer one");
});

test("a failed refresh keeps the last advice and reports the error", async () => {
  let calls = 0;
  const api = async () => {
    calls++;
    if (calls === 1) return { now: "a" };
    throw new Error("geen verbinding");
  };
  const timers = fakeTimers();
  const feed = createAdviceFeed({ api, schedule: timers.schedule, unschedule: timers.unschedule });
  let last;
  feed.subscribe((st) => { last = st; });
  await new Promise((r) => setImmediate(r));
  await feed.refresh();
  assert.deepEqual(last.result, { now: "a" }, "old advice stays visible");
  assert.equal(last.error, "geen verbinding");
});

test("the feed re-arms at the next quarter hour and stops with the last card", async () => {
  const api = async () => ({});
  const timers = fakeTimers();
  const feed = createAdviceFeed({ api, now: () => 1000, schedule: timers.schedule, unschedule: timers.unschedule });
  const off = feed.subscribe(() => {});
  await new Promise((r) => setImmediate(r));
  assert.equal(timers.pending().length, 1, "one quarter timer while subscribed");
  off();
  assert.equal(timers.pending().length, 0, "no timer once nobody listens");
});

test("msToNextQuarter is inside one quarter plus the settle time", () => {
  for (const t of [0, 1, QUARTER_MS - 1, QUARTER_MS, 123456789]) {
    const ms = msToNextQuarter(t);
    assert.ok(ms > 0 && ms <= QUARTER_MS + 3000, `${t}: ${ms}`);
  }
});

test("a save sends the revision that was read and keeps the one it answers", async () => {
  const sent = [];
  const api = async (method, path, body) => {
    sent.push({ method, path, body });
    if (method === "GET") return { settings: { profiles: [] }, revision: "r1", limits: {} };
    return { settings: body.settings, revision: "r2" };
  };
  const client = createAdviceSettings({ api });
  await client.load();
  await client.save({ profiles: [{ name: "A" }] });
  assert.equal(sent[1].body.revision, "r1");
  assert.equal(client.get().revision, "r2");
});

test("a conflict is an error the caller sees; nothing is saved again on its own", async () => {
  const sent = [];
  const api = async (method, path) => {
    sent.push(method);
    if (method === "GET") return { settings: { profiles: [] }, revision: "r1" };
    const e = new Error("instellingen zijn intussen gewijzigd; laad opnieuw");
    e.status = 409;
    throw e;
  };
  const client = createAdviceSettings({ api });
  await client.load();
  await assert.rejects(client.save({ profiles: [] }), (e) => e.status === 409);
  assert.deepEqual(sent, ["GET", "PUT"], "one PUT, no automatic retry");
  assert.equal(client.get().revision, "r1", "the stored revision is not changed by a refused save");
});

test("saving before loading is refused without a request", async () => {
  const calls = [];
  const client = createAdviceSettings({ api: async (...a) => { calls.push(a); return {}; } });
  await assert.rejects(client.save({}), /nog niet geladen/);
  assert.equal(calls.length, 0);
});
