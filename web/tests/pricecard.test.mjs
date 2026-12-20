// The dashboard's price card with an unreadable RuneFlow setting (#203 R1):
// the known tariffs stay, the forecast error is shown apart; after the repair
// the card shows the forecast again. Drawn on the small fake DOM.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const store = new Map();
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };
globalThis.localStorage ??= { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)), removeItem: (k) => store.delete(k) };
const { priceCard } = await import("../static/prices.js");

const wait = (ms = 20) => new Promise((r) => setTimeout(r, ms));

/** Today and tomorrow in quarters from the current quarter, with known tariffs. */
function tariffs() {
  const start = Math.floor(Date.now() / 900e3) * 900e3;
  const q = (i) => ({ start: new Date(start + i * 900e3).toISOString(), end: new Date(start + (i + 1) * 900e3).toISOString(), contract: "dynamic" });
  return {
    prices: Array.from({ length: 8 }, (_, i) => ({ ...q(i), all_in_ct: 20 + i })),
    gas: Array.from({ length: 8 }, (_, i) => ({ ...q(i), contract: "fixed", all_in_eur_m3: 1.25 })),
  };
}

test("an unreadable RuneFlow setting keeps the known tariffs and shows the forecast error apart", { timeout: 10000 }, async (t) => {
  const known = tariffs();
  let answer = { ...known, forecast_error: "RuneFlow-instelling onleesbaar; prijsverwachting niet beschikbaar." };
  const asked = [];
  globalThis.fetch = async (path) => {
    asked.push(path);
    return { ok: true, status: 200, json: async () => answer };
  };
  const card = priceCard();
  card.start();
  t.after(() => card.stop());
  await wait();
  const text = card.node.textContent;
  assert.equal(card.node.hidden, false, "the card stays");
  assert.match(text, /Stroom nu/);
  assert.match(text, /Gas nu/);
  assert.doesNotMatch(text, /Ophalen mislukt|Tarieven niet actueel/);
  assert.match(text, /20,0/, "the known electricity tariff of now");
  assert.match(text, /RuneFlow-instelling onleesbaar/, "the forecast error, apart from the tariffs");

  // repaired: the forecast comes back and the error goes
  answer = { ...known, forecast: { generated_at: new Date().toISOString(), fetched_at: new Date().toISOString(), until: known.prices.at(-1).end, model: "test", stale: false } };
  card.update({ type: "prices" });
  await wait(400);
  assert.doesNotMatch(card.node.textContent, /onleesbaar/);
  assert.match(card.node.textContent, /20,0/);
  assert.ok(asked.every((p) => p === "/api/prices?tariffs=1&forecast=1"));
});
