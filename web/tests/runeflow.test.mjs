// Tests for RuneFlow (runeflow.js): the texts about the forecast (its source
// and freshness, the quality of earlier forecasts) and the card of Instellingen › RuneFlow, drawn on the small fake DOM.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const rf = await import("../static/runeflow.js");

const tick = () => new Promise((r) => setTimeout(r, 0));

test("quality separates prediction coverage from eligible reference pairs", () => {
  const q = { expected: 23, excluded: 1, missing_forecast: 2, missing_reference: 3, pending: 18, count: 0 };
  const line = rf.qualityText(q, 7);
  for (const part of ["D+7", "21/23", "2 zonder voorspelling", "3 zonder referentie", "18 in afwachting", "1 uitgesloten"]) assert.ok(line.includes(part));
  assert.doesNotMatch(line, /MAE|bias|NaN/);
  assert.match(rf.qualityText({ ...q, count: 1, pending: 17, mae: .02, bias: -.02 }, 1), /MAE.*bias/);
});

const forecast = { generated_at: "2026-12-16T19:10:00Z", fetched_at: "2026-12-16T19:15:00Z", checked_at: "2026-12-17T11:00:00Z",
  expires_at: "2026-12-17T11:10:00Z", until: "2026-12-25T23:00:00Z", model: "test", failed: true };

test("the source line names the generation, its deadline and a failed poll", () => {
  const text = rf.forecastSource(forecast, "Europe/Amsterdam");
  assert.match(text, /gemaakt.*20:10.*ontvangen.*20:15.*bruikbaar tot.*12:10.*bron tot.*laatste controle.*12:00.*mislukt/);
  assert.match(rf.forecastSource({ stale: true }, "Europe/Amsterdam"), /nog geen gegevens.*verouderd, buiten gebruik/);
});

test("the status says off, on without data, or the source", () => {
  assert.match(rf.statusText({ enabled: false, forecast: null }), /Staat uit/);
  assert.match(rf.statusText({ enabled: true, forecast: null }), /Nog geen gegevens/);
  assert.match(rf.statusText({ enabled: true, forecast }, "Europe/Amsterdam"), /^RuneFlow NL · model test/);
});

/** A fake gateway for /api/settings/runeflow, recording the requests. */
function gateway(initial) {
  let st = initial;
  const calls = [];
  const api = async (method, path, body) => {
    calls.push([method, path, body]);
    assert.equal(path, "/api/settings/runeflow");
    if (method === "PUT") st = { enabled: body.enabled, forecast: body.enabled ? st.forecast ?? forecast : null };
    return st;
  };
  return { api, calls, set: (v) => { st = v; } };
}

/** The parts of the card: the switch, the status line, the quality details and the message. */
function parts(node) {
  const [label, , status, quality, message] = node.children;
  return { toggle: label.children[0], status, quality, message };
}

test("the card shows the setting, the source and the quality per day ahead", async () => {
  const gw = gateway({ enabled: true, forecast: { ...forecast, failed: false, quality: [{ expected: 24, missing_forecast: 0, count: 0, pending: 24, missing_reference: 0, excluded: 0 }] } });
  const card = rf.runeflowCard({ api: gw.api, tz: () => "Europe/Amsterdam" });
  const p = parts(card.node);
  assert.equal(p.toggle.getAttribute("role"), "switch");
  assert.ok(p.toggle.hasAttribute("data-autosave"), "saved at once, so no unsaved-changes guard");
  assert.match(card.node.textContent, /Stroomprijsverwachting van RuneFlow \(NL\)/);
  assert.match(card.node.textContent, /Commercieel gebruik vereist een licentie van RuneFlow/);
  await tick();
  assert.equal(p.toggle.checked, true);
  assert.equal(p.toggle.disabled, false);
  assert.match(p.status.textContent, /^RuneFlow NL · model test/);
  assert.equal(p.quality.hidden, false);
  assert.match(p.quality.textContent, /Kwaliteit van de voorspellingen.*D\+1 · 24\/24 uur voorspeld/);
  card.cleanup();
});

test("turning the switch saves at once; a failed save puts it back", async () => {
  const gw = gateway({ enabled: false, forecast: null });
  const card = rf.runeflowCard({ api: gw.api });
  const p = parts(card.node);
  await tick();
  assert.equal(p.toggle.checked, false);
  assert.equal(p.quality.hidden, true);
  assert.match(p.status.textContent, /Staat uit/);
  p.toggle.checked = true;
  await p.toggle.listeners.change[0]();
  assert.deepEqual(gw.calls.at(-1), ["PUT", "/api/settings/runeflow", { enabled: true }]);
  assert.equal(p.toggle.checked, true);
  assert.match(p.message.textContent, /RuneFlow staat aan/);

  const failing = rf.runeflowCard({ api: async (method) => { if (method === "PUT") throw new Error("Opslaan mislukt"); return { enabled: true, forecast: null }; } });
  const f = parts(failing.node);
  await tick();
  f.toggle.checked = false;
  await f.toggle.listeners.change[0]();
  assert.equal(f.toggle.checked, true, "back to the stored value");
  assert.equal(f.toggle.disabled, false);
  assert.equal(f.message.textContent, "Opslaan mislukt");
});

test("the card loads again on the prices event, and no longer after its cleanup", async () => {
  const gw = gateway({ enabled: true, forecast: null });
  let listener = null;
  const subscribe = (fn) => { listener = fn; return () => { listener = null; }; };
  const card = rf.runeflowCard({ api: gw.api, subscribe });
  await tick();
  const p = parts(card.node);
  assert.match(p.status.textContent, /Nog geen gegevens/);
  gw.set({ enabled: true, forecast });
  listener({ type: "advice_prices" }); // the legacy name is not listened to
  listener({ type: "prices" });
  listener({ type: "prices" }); // a burst gives one load
  await new Promise((r) => setTimeout(r, 350));
  assert.equal(gw.calls.filter(([m]) => m === "GET").length, 2);
  assert.match(p.status.textContent, /^RuneFlow NL/);
  card.cleanup();
  assert.equal(listener, null, "unsubscribed");
});

test("an unreadable setting is shown as unknown, not off, and saving it again repairs it", async () => {
  let stored = null; // null: the gateway cannot read the setting
  const calls = [];
  const api = async (method, path, body) => {
    calls.push([method, path, body]);
    if (method === "PUT") { stored = { enabled: body.enabled, forecast: body.enabled ? forecast : null }; return stored; }
    if (!stored) throw new Error("instelling niet beschikbaar");
    return stored;
  };
  const card = rf.runeflowCard({ api, tz: () => "Europe/Amsterdam" });
  const p = parts(card.node);
  await tick();
  assert.equal(p.toggle.disabled, false, "usable, so the setting can be saved again");
  assert.equal(p.toggle.indeterminate, true, "unknown, not off");
  assert.match(p.status.textContent, /niet leesbaar.*onbekend/);
  assert.doesNotMatch(p.status.textContent, /Staat uit/);
  p.toggle.checked = true;
  await p.toggle.listeners.change[0]();
  assert.deepEqual(calls.at(-1), ["PUT", "/api/settings/runeflow", { enabled: true }]);
  assert.equal(p.toggle.indeterminate, false);
  assert.equal(p.toggle.checked, true);
  assert.match(p.status.textContent, /^RuneFlow NL/);
  card.cleanup();
});

test("Instellingen › RuneFlow: a heading and the card, with its cleanup", async () => {
  const body = document.createElement("div");
  const cleanup = rf.renderRuneFlowSettings(body, { api: gateway({ enabled: false, forecast: null }).api });
  assert.equal(body.children[0].textContent, "RuneFlow");
  assert.equal(body.children[0].className, "section-title");
  assert.equal(typeof cleanup, "function");
  await tick();
  cleanup();
});
