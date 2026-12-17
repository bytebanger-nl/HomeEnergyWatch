import { test } from "node:test";
import assert from "node:assert/strict";
import { cheapestHour, hours, forecastLabel, pricedRows } from "../static/prices.js";

const start = Date.parse("2026-12-17T23:00:00Z");
const periods = (n) => Array.from({ length: n }, (_, i) => ({
  start: new Date(start + i * 900000).toISOString(),
  end: new Date(start + (i + 1) * 900000).toISOString(),
}));

test("confirmed prices fill the chart without an empty tomorrow, retaining internal gaps and zero", () => {
  const q = periods(192);
  for (const p of q.slice(0, 96)) p.all_in_ct = 0;
  delete q[12].all_in_ct;
  assert.equal(pricedRows(q).length, 96);
  assert.equal(pricedRows(hours(q)).length, 24);
  assert.equal(hours(q)[3].all_in_ct, undefined);
  assert.deepEqual(pricedRows(periods(96)), []);
  for (const p of q.slice(96)) p.all_in_ct = -5;
  assert.equal(pricedRows(hours(q)).length, 48);
});

test("forecast bands, mixed and confirmed hours and the cheapest window follow the latest quarters", () => {
  const q = periods(4).map(p => ({ ...p, forecast: true, all_in_ct: 30, band_ct: [25, 35] }));
  assert.match(forecastLabel(hours(q)[0]), /Voorspeld.*25,0–35,0/);
  q[0] = { ...periods(1)[0], all_in_ct: 10 };
  assert.equal(hours(q)[0].all_in_ct, 25);
  assert.match(forecastLabel(hours(q)[0]), /band onbekend/);
  assert.equal(cheapestHour(q, start).forecast, true);
  for (const p of q) { p.forecast = false; p.all_in_ct = 20; }
  assert.equal(forecastLabel(hours(q)[0]), "");
  assert.equal(cheapestHour(q, start).forecast, false);
  assert.equal(hours(q)[0].all_in_ct, 20);
});