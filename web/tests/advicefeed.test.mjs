// Tests for the shared advice feed (advice and appliances in one refresh, the
// debounced reload on the gateway's "appliances" event) and the
// revision-checked settings client.
import { test } from "node:test";
import assert from "node:assert/strict";
import { forecastSource, createAdviceFeed, createAdviceSettings, msToNextQuarter, QUARTER_MS, CHANGE_DEBOUNCE_MS, profilesMoved } from "../static/advicefeed.js";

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
  // the advice replies come from the queue; the appliance list answers at once
  const api = (method, path) => (path === "/api/advice" ? queue.shift().promise : Promise.resolve({ appliances: [] }));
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
  const api = async (method, path) => {
    if (path === "/api/appliances") return { appliances: [] };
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
  await client.save({ meter: "p1", import_only: true });
  assert.equal(sent[1].body.revision, "r1");
  assert.deepEqual(sent[1].body.settings, { meter: "p1", import_only: true });
  assert.equal(client.get().revision, "r2");
});

test("the profiles are never sent: they are listed read-only and edited as appliances (R6)", async () => {
  const sent = [];
  const api = async (method, path, body) => {
    sent.push(body);
    if (method === "GET") return { settings: { profiles: [{ id: "a" }], profiles_deprecated: true, meter: "" }, revision: "r1" };
    return { settings: body.settings, revision: "r2" };
  };
  const client = createAdviceSettings({ api });
  await client.load();
  await client.save({ ...client.get().settings, import_only: true });
  assert.equal("profiles" in sent[1].settings, false);
  assert.equal("profiles_deprecated" in sent[1].settings, false);
  assert.equal(sent[1].settings.import_only, true);
});

test("a refusal because the profiles moved reloads the app; another conflict does not", async () => {
  let reloads = 0;
  const refuse = (message) => async (method) => {
    if (method === "GET") return { settings: {}, revision: "r1" };
    const e = new Error(message);
    e.status = 409;
    throw e;
  };
  const moved = createAdviceSettings({ api: refuse("Profielen worden nu beheerd onder Apparaten en profielen; herlaad de app."), reload: () => reloads++ });
  await moved.load();
  await assert.rejects(moved.save({}), (e) => profilesMoved(e));
  assert.equal(reloads, 1);
  const stale = createAdviceSettings({ api: refuse("instellingen zijn intussen gewijzigd"), reload: () => reloads++ });
  await stale.load();
  await assert.rejects(stale.save({}), (e) => e.status === 409 && !profilesMoved(e));
  assert.equal(reloads, 1, "a stale revision is the caller's to handle");
});

test("one refresh fetches the advice and the appliances together, for tile and screen", async () => {
  const paths = [];
  const api = async (method, path) => { paths.push(path); return path === "/api/advice" ? { now: "a" } : { appliances: [{ id: "x" }] }; };
  const timers = fakeTimers();
  const feed = createAdviceFeed({ api, schedule: timers.schedule, unschedule: timers.unschedule });
  const seen = [];
  feed.subscribe((st) => seen.push(st));
  feed.subscribe((st) => seen.push(st)); // a second card shares the request
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(paths.sort(), ["/api/advice", "/api/appliances"]);
  assert.deepEqual(seen.at(-1).appliances, { appliances: [{ id: "x" }] });
  assert.deepEqual(seen.at(-1).result, { now: "a" });
});

test("a burst of appliance events gives one refresh, after the debounce", async () => {
  let gets = 0;
  const api = async (method, path) => { if (path === "/api/advice") gets++; return {}; };
  const timers = fakeTimers();
  const feed = createAdviceFeed({ api, schedule: timers.schedule, unschedule: timers.unschedule });
  feed.subscribe(() => {});
  await new Promise((r) => setImmediate(r));
  assert.equal(gets, 1);
  feed.changed();
  feed.changed();
  feed.changed();
  const debounce = timers.pending().filter((p) => p.ms === CHANGE_DEBOUNCE_MS);
  assert.equal(debounce.length, 1, "one pending refresh for three events");
  await debounce[0].fn();
  assert.equal(gets, 2);
});

test("an appliance event while nobody listens fetches nothing", async () => {
  let calls = 0;
  const timers = fakeTimers();
  const feed = createAdviceFeed({ api: async () => { calls++; return {}; }, schedule: timers.schedule, unschedule: timers.unschedule });
  feed.changed();
  assert.equal(timers.pending().length, 0);
  assert.equal(calls, 0);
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

test("a failed poll preserves the generation deadline and refreshes before the quarter", async () => {
  const timers = fakeTimers();
  const forecast = { generated_at: "2026-12-16T19:10:00Z", fetched_at: "2026-12-16T19:15:00Z", checked_at: "2026-12-17T11:00:00Z",
    expires_at: "2026-12-17T11:10:00Z", until: "2026-12-25T23:00:00Z", model: "test", failed: true };
  const text = forecastSource(forecast, "Europe/Amsterdam");
  assert.match(text, /gemaakt.*20:10.*ontvangen.*20:15.*bruikbaar tot.*12:10.*bron tot.*laatste controle.*12:00.*mislukt/);
  const feed = createAdviceFeed({ api: async () => ({ forecast }), now: () => Date.parse(forecast.checked_at), ...timers });
  const unsubscribe = feed.subscribe(() => {});
  await feed.refresh();
  assert.equal(timers.pending()[0].ms, 600250);
  unsubscribe();
});
