// Tests for the gas forecast: clock hours and labels (prices.js), the price card, and the texts and card of
// Instellingen › Gasprijsverwachting (gasforecast.js).
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const store = new Map([["hw.prices", '{"mode":"gas"}']]);
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };
Object.defineProperty(globalThis, "localStorage", { configurable: true, value: { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)), removeItem: (k) => store.delete(k) } });
const { hours, gasForecastLabel, priceCard } = await import("../static/prices.js");
const gf = await import("../static/gasforecast.js");

const wait = (ms = 20) => new Promise((r) => setTimeout(r, ms));
const start = Math.floor(Date.now() / 900e3) * 900e3;
const q = (i, o) => ({ start: new Date(start + i * 900e3).toISOString(), end: new Date(start + (i + 1) * 900e3).toISOString(), contract: "dynamic", ...o });

test("clock hours of gas keep the price, the origin and the band", () => {
  const h0 = Math.floor(Date.now() / 3600e3) * 3600e3;
  const at = (i) => new Date(h0 + i * 900e3).toISOString();
  const g = (i, o) => ({ start: at(i), end: at(i + 1), ...o });
  const est = { all_in_eur_m3: 1.5, forecast: true, estimate: true, band_eur_m3: [1.25, 1.75] };
  const rows = hours([0, 1, 2, 3].map((i) => g(i, est)).concat([4, 5, 6, 7].map((i) => g(i, i === 5 ? {} : { all_in_eur_m3: 1 }))), "all_in_eur_m3", "band_eur_m3");
  assert.equal(rows.length, 2);
  assert.deepEqual([rows[0].all_in_eur_m3, rows[0].forecast, rows[0].estimate, rows[0].band_eur_m3, rows[0].end], [1.5, true, true, [1.25, 1.75], at(4)]);
  assert.equal(rows[1].all_in_eur_m3, undefined, "an hour with a gap is unknown");
});

test("the label tells a market price from an estimate", () => {
  assert.equal(gasForecastLabel({}), "");
  assert.match(gasForecastLabel({ forecast: true }), /EEX/);
  assert.match(gasForecastLabel({ forecast: true, estimate: true, band_eur_m3: [1, 1.2] }), /^Schatting.*1,000.*1,200/);
  assert.match(gasForecastLabel({ forecast: true, estimate: true }), /band onbekend/);
});

test("the price card names the source and the estimate, and keeps known prices on an error", async (t) => {
  const prices = [0, 1, 2, 3].map((i) => q(i, { all_in_ct: 20 }));
  let answer = {
    prices, gas_forecast: { generated_at: new Date().toISOString(), failed: true, stale: false },
    gas: [q(0, { day: "2026-12-24", all_in_eur_m3: 1.25 }), q(1, { day: "2026-12-25", all_in_eur_m3: 1.3, forecast: true }), q(2, { day: "2026-12-26", all_in_eur_m3: 1.3, forecast: true, estimate: true })],
  };
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => answer });
  const card = priceCard();
  card.start();
  t.after(() => card.stop());
  await wait();
  assert.match(card.node.textContent, /1,250/);
  assert.match(card.node.textContent, /Gas per kwartier/);
  const buttons = () => card.node.all().filter((e) => e.tagName === "BUTTON");
  for (const label of ["Vandaag + morgen", "Vandaag", "Morgen", "15 min", "Uur"]) assert.ok(buttons().some((b) => b.textContent === label), label);
  assert.match(card.node.textContent, /Gearceerd: voorlopige TTF-prijs van EEX · Ophalen/, "today and tomorrow have no estimate");
  buttons().find((b) => b.dataset.day === "2026-12-26").listeners.click[0]();
  assert.doesNotMatch(card.node.textContent, /voorlopige TTF/);
  assert.match(card.node.textContent, /1,250/, "the tile keeps the price of now");
  assert.match(card.node.textContent, /schatting op de laatst bekende prijs.*Ophalen bij EEX mislukt/);
  answer = { prices, gas: [q(0, { all_in_eur_m3: 1.25 })], gas_forecast_error: "Instelling onleesbaar" };
  card.update({ type: "prices" });
  await wait(400);
  assert.match(card.node.textContent, /1,250/);
  assert.match(card.node.textContent, /Instelling onleesbaar/);
  assert.doesNotMatch(card.node.textContent, /Gearceerd|Vandaag/);
});

test("the status says off, waiting, or the source with its problems", () => {
  assert.match(gf.statusText({ enabled: false }), /Staat uit/);
  assert.match(gf.statusText({ enabled: true, forecast: { failed: false } }), /Nog geen gegevens/);
  const at = "2026-12-24T06:00:00Z";
  assert.match(gf.statusText({ enabled: true, forecast: { generated_at: at, checked_at: at, failed: true, stale: true } }, "Europe/Amsterdam"), /stand van.*07:00.*mislukt.*verouderd/);
  assert.match(gf.statusText({ enabled: true, forecast: { checked_at: at, failed: true } }), /nog geen gegevens.*mislukt/);
});

test("the switch saves to its own setting", async () => {
  const calls = [];
  const api = async (method, path, body) => { calls.push([method, path, body]); return { enabled: !!body?.enabled, forecast: null }; };
  const body = document.createElement("div");
  const cleanup = gf.renderGasForecastSettings(body, { api });
  await wait(0);
  const toggle = body.children[1].children[0].children[0];
  toggle.checked = true;
  await toggle.listeners.change[0]();
  assert.deepEqual(calls.at(-1), ["PUT", "/api/settings/gas-forecast", { enabled: true }]);
  assert.match(body.textContent, /De gasprijsverwachting staat aan/);
  cleanup();
});
