// Run: node --test web/tests/
// What "Verbruik en Kosten" offers (usageview.js): routes and old links, the
// devices and destinations per home, the tabs of Kosten, contract periods.
import { test } from "node:test";
import assert from "node:assert/strict";
import { KINDS, routeOf, routeChoice, devicesFor, destinations, costTabs, contractPeriods, NET_SLUG } from "../static/usageview.js";

test("every destination has a route that leads back to it", () => {
  for (const view of ["verbruik", "kosten"]) {
    for (const kind of Object.keys(KINDS)) {
      const [, name, sub] = routeOf(view, kind).match(/^#\/(\w+)\/(\w+)$/);
      assert.deepEqual(routeChoice(name, sub), { view, kind });
    }
  }
  assert.equal(routeOf("net", "energy"), `#/verbruik/${NET_SLUG}`);
  assert.deepEqual(routeChoice("verbruik", NET_SLUG), { view: "net" });
});

test("old links keep their meaning", () => {
  assert.deepEqual(routeChoice("kosten", ""), { view: "kosten", kind: "energy" });
  assert.deepEqual(routeChoice("kosten", "water"), { view: "kosten", kind: "water" });
  assert.deepEqual(routeChoice("kosten", "verwarming"), { view: "kosten", kind: "heating" });
  assert.deepEqual(routeChoice("kosten", "onbekend"), { view: "kosten", kind: "energy" });
  assert.deepEqual(routeChoice("historie", ""), { view: "verbruik" });
  // #/verbruik alone: the saved choice (or the query of an old link) decides
  assert.deepEqual(routeChoice("verbruik", ""), {});
});

const gasMeter = (d) => d.kind === "p1" && !!d.gas;
const HOME = [
  { id: "p1", kind: "p1", name: "P1", gas: true },
  { id: "w", kind: "water", name: "Water" },
  { id: "s2", kind: "socket", name: "Wasmachine" },
  { id: "s1", kind: "socket", name: "Droger" },
  { id: "k", kind: "kwh", name: "Airco" },
  { id: "b", kind: "battery", name: "Batterij" },
];
const ids = (l) => l.map((d) => d.id);

test("devices per destination: the whole connection first, then by name; Kosten and Netkwaliteit only where they apply", () => {
  assert.deepEqual(ids(devicesFor(HOME, "verbruik", "energy", gasMeter)), ["p1", "k", "b", "s1", "s2"]);
  assert.deepEqual(ids(devicesFor(HOME, "verbruik", "electricity", gasMeter)), ["p1", "k", "b", "s1", "s2"]);
  assert.deepEqual(ids(devicesFor(HOME, "kosten", "energy", gasMeter)), ["p1", "k", "s1", "s2"]);
  assert.deepEqual(ids(devicesFor(HOME, "net", "energy", gasMeter)), ["p1", "k"]);
  assert.deepEqual(ids(devicesFor(HOME, "verbruik", "gas", gasMeter)), ["p1"]);
  assert.deepEqual(ids(devicesFor(HOME, "kosten", "water", gasMeter)), ["w"]);
});

test("the menu shows what the home has", () => {
  const all = destinations(HOME, { gasMeter, ista: true, current: "energy" });
  assert.deepEqual(all.verbruik, { energy: true, electricity: true, gas: true, water: true, heating: true });
  assert.deepEqual(all.kosten, all.verbruik);
  assert.equal(all.net, true);
  // a home with only a socket: no gas, water, heating, grid quality
  const small = destinations([{ id: "s", kind: "socket", name: "S" }], { gasMeter, ista: false, current: "energy" });
  assert.deepEqual(small.verbruik, { energy: true, electricity: true, gas: false, water: false, heating: false });
  assert.deepEqual(small.kosten, { energy: true, electricity: true, gas: false, water: false, heating: false });
  assert.equal(small.net, false);
  // only a battery: usage, but no costs
  const bat = destinations([{ id: "b", kind: "battery", name: "B" }], { gasMeter, ista: false, current: "energy" });
  assert.equal(bat.verbruik.energy, true);
  assert.equal(bat.kosten.energy, false);
  // Gas stays while it is on screen (as the old kind choice did)
  assert.equal(destinations([], { gasMeter, ista: false, current: "gas" }).verbruik.gas, true);
  // nothing loaded yet: Energie and Stroom under Verbruik
  const none = destinations([], { gasMeter, ista: false, current: "energy" });
  assert.equal(none.verbruik.energy, true);
  assert.equal(none.kosten.energy, false);
});

test("the tabs of Kosten", () => {
  assert.deepEqual(costTabs({ base: "energy", whole: true, advance: true }), ["overzicht", "voorschot", "contracten", "scenarios"]);
  assert.deepEqual(costTabs({ base: "energy", whole: true, advance: false }), ["overzicht", "contracten", "scenarios"]);
  assert.deepEqual(costTabs({ base: "energy", whole: false, advance: true }), ["overzicht"]);
  assert.deepEqual(costTabs({ base: "water", whole: true, advance: true }), ["overzicht", "voorschot", "contracten"]);
  assert.deepEqual(costTabs({ base: "water", whole: true, advance: false }), ["overzicht", "contracten"]);
  assert.deepEqual(costTabs({ base: "heating", whole: true }), ["overzicht", "voorschot", "contracten"]);
});

test("contract periods join continued contracts, newest first", () => {
  const cs = [
    { name: "A", start: "2024-01-01", end: "" },
    { name: "B", start: "2025-01-01", end: "", continues: true },
    { name: "C", start: "2026-03-01", end: "2026-12-31" },
  ];
  const ps = contractPeriods(cs);
  assert.equal(ps.length, 2);
  assert.deepEqual(ps[0], { start: "2026-03-01", end: "2026-12-31", parts: [cs[2]] });
  assert.equal(ps[1].start, "2024-01-01");
  assert.equal(ps[1].end, "2026-02-28");
  assert.deepEqual(ps[1].parts.map((c) => c.name), ["A", "B"]);
});
