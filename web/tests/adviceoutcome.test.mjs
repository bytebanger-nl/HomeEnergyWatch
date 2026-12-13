// Tests for the outcome per appliance and day (#191): the one model the
// tile and Adviezen draw. Each case of the issue: no shift, shift, the usual
// time passed, normally not used, no prices, too little history, the
// threshold and the uncertainty as reason, and never an invented time or
// cost.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const { dayOutcome, dayOutcomes, dayPriceNote, usualOfDay, originText } = await import("../static/adviceoutcome.js");

const tz = "Europe/Amsterdam";
const iso = (s) => new Date(s).toISOString();
const now = Date.parse("2026-06-10T10:00:00+02:00"); // a Wednesday
const ctx = { tz, now, current: true, importOnly: true };
const w = (from, to, eur, over = {}) => ({ start: iso(`2026-06-10T${from}:00+02:00`), end: iso(`2026-06-10T${to}:00+02:00`), eur, netted: false, conditional: false, ...over });
const usual = (state, from = "20:00", to = "22:00") => ({ state, start: iso(`2026-06-10T${from}:00+02:00`), end: iso(`2026-06-10T${to}:00+02:00`) });
const pa = (days, over = {}) => ({ profile: { id: "v", name: "Vaatwasser", duration_min: 120 }, appliance: { id: "v", type: "dishwasher" }, status: "ok",
  energy: { kind: "measured", kwh_per_run: 1.2 }, confidence: "high", min_saving_eur: 0.1, days, ...over });
const day = (over) => ({ day: "2026-06-10", reason: "ok", provisional: false, conditional: false, shift_advised: false, saving_eur: 0, ...over });
// every text is a string
const clean = (o) => assert.doesNotMatch(JSON.stringify(o), /null|undefined|NaN/);

test("no shift: the usual time is the advice, with its cost and the conclusion", () => {
  const d = day({ best: w("20:00", "22:00", 0.24), reference: w("20:00", "22:00", 0.24), reference_kind: "usual", usual: usual("priced") });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "keep");
  assert.equal(o.conclusion, "Geen verschuiving nodig");
  assert.equal(o.usual.text, "20:00–22:00");
  assert.equal(o.advised.text, "20:00–22:00");
  assert.match(o.advised.cost, /€\s0,24/);
  assert.equal(o.duration, "2u 00m");
  assert.equal(o.saving, "");
  assert.match(o.reason, /gebruikelijke tijd is al het goedkoopst/);
  assert.equal(o.origin, "verbruik geleerd · tijd geleerd");
});

test("a cheaper moment under the threshold: not shifting is the advice, the cheaper moment only the reason", () => {
  const d = day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.24), reference_kind: "usual", saving_eur: 0.04, why: "below_threshold", usual: usual("priced") });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "keep");
  assert.equal(o.advised.text, "20:00–22:00");
  assert.match(o.reason, /Een ander moment \(13:00, €\s0,20\) scheelt ca\. €\s0,04, minder dan je drempel van €\s0,10: niet verschuiven\./);
  const unsure = dayOutcome(pa([d]), { ...d, saving_eur: 0.15, why: "uncertain", decisive: "shape" }, null, ctx);
  assert.match(unsure.reason, /onzekerheid in het verloop van het vermogen/);
});

test("a shift: usual and advised side by side with both costs, the duration and the saving", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("20:00", "22:00", 0.42), reference_kind: "usual", saving_eur: 0.17,
    shift_advised: true, saving_range: { min: 0.15, max: 0.19 }, usual: usual("priced") });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "shift");
  assert.equal(o.tone, "good");
  assert.deepEqual([o.usual.text, o.advised.text], ["20:00–22:00", "13:00–15:00"]);
  assert.match(o.usual.cost, /€\s0,42/);
  assert.match(o.advised.cost, /€\s0,25/);
  assert.match(o.conclusion, /^€\s0,17 goedkoper$/);
  assert.match(o.reason, /ca\. €\s0,17 \(€\s0,15–0,19\) minder dan je gebruikelijke start/);
  clean(o);
});

test("without a usual time a shift names the earliest run it is compared with; a cheaper run not firm yet is only a hint", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("10:15", "12:15", 0.42), reference_kind: "earliest", saving_eur: 0.17, shift_advised: true, usual: { state: "unknown" } });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.deepEqual([o.reference.label, o.reference.text], ["Vroegst", "10:15–12:15 · ter vergelijking"]);
  assert.match(o.reference.cost, /€\s0,42/);
  assert.match(o.reason, /minder dan direct starten om 10:15 \(€\s0,42\)\./);
  const p = dayOutcome(pa([d]), { ...d, shift_advised: false, provisional: true, saving_eur: 0.04, why: "below_threshold" }, null, ctx);
  assert.equal(p.kind, "provisional", "no provisional shift from the gateway: no advised shift");
  assert.equal(p.advised.text, "", "the earliest run is no start advice");
  assert.equal(p.reference.text, "10:15–12:15 · ter vergelijking");
  assert.match(p.hint, /^Mogelijk goedkoper om 13:00 \(€\s0,25\), nog niet zeker\.$/);
});

test("SA R2: a provisional shift the gateway decided (every scenario, known prices): the best known time is the advice, marked voorlopig", () => {
  const d = day({ best: w("13:15", "14:45", 0.19), reference: w("18:45", "20:15", 0.37), reference_kind: "usual", saving_eur: 0.18,
    saving_range: { min: 0.12, max: 0.2 }, provisional: true, provisional_shift: true, usual: usual("priced", "18:45", "20:15") });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "provisional_shift");
  assert.equal(o.tone, "warn");
  assert.deepEqual([o.usual.text, o.advised.text], ["18:45–20:15", "13:15–14:45"]);
  assert.match(o.usual.cost, /€\s0,37/);
  assert.match(o.advised.cost, /€\s0,19/);
  assert.match(o.conclusion, /^Voorlopig €\s0,18 goedkoper$/);
  assert.match(o.reason, /kan nog goedkoper worden zodra alle prijzen/);
  assert.match(o.reason, /geen melding/);
  clean(o);
});

test("SA R2: a central saving above the threshold without the gateway's provisional shift (a scenario below it) is only a candidate", () => {
  const d = day({ best: w("13:15", "14:45", 0.19), reference: w("18:45", "20:15", 0.37), reference_kind: "usual", saving_eur: 0.18,
    saving_range: { min: -0.03, max: 0.2 }, provisional: true, provisional_shift: false, why: "uncertain", usual: usual("priced", "18:45", "20:15") });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "provisional");
  assert.equal(o.advised.text, "18:45–20:15", "the usual time stays the advice");
  assert.equal(o.saving, "");
  assert.match(o.hint, /^Mogelijk goedkoper om 13:15/);
  assert.doesNotMatch(o.conclusion, /goedkoper/);
});

test("SA R3: shifting off still shows the usual time with its cost, no advice; without a pattern no time at all", () => {
  const d = day({ reference: w("18:45", "20:15", 0.37), reference_kind: "usual", usual: usual("priced", "18:45", "20:15") });
  const o = dayOutcome(pa([d], { status: "not_shiftable", reason: "Verschuiven staat uit voor dit apparaat." }), d, null, ctx);
  assert.equal(o.kind, "not_shiftable");
  assert.equal(o.conclusion, "Verschuiven staat uit");
  assert.equal(o.usual.text, "18:45–20:15");
  assert.match(o.usual.cost, /€\s0,37/);
  assert.equal(o.advised.text, "");
  assert.equal(o.reference.text, "");
  assert.match(o.reason, /alleen ter informatie/);
  const start = dayOutcome(pa([], { status: "not_shiftable" }), day({ usual: { state: "unpriced", start: iso("2026-06-10T18:45:00+02:00") } }), null, ctx);
  assert.equal(start.usual.text, "18:45 · prijs nog onbekend");
  const none = dayOutcome(pa([], { status: "not_shiftable" }), day({ usual: { state: "unknown" } }), null, ctx);
  assert.equal(none.usual.text, "nog geen patroon");
  assert.equal(none.advised.text + none.reference.text, "");
  clean(o);
});

test("SA R3: a shift whose comparison time has begun claims no saving and offers nothing", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("09:45", "11:45", 0.42), reference_kind: "earliest", saving_eur: 0.17, shift_advised: true, usual: { state: "unknown" } });
  for (const x of [d, { ...d, shift_advised: false, provisional: true, provisional_shift: true }]) {
    const o = dayOutcome(pa([x]), x, null, ctx);
    assert.equal(o.kind, "stale");
    assert.equal(o.saving, "");
    assert.equal(o.advised.text, "");
    assert.doesNotMatch(o.conclusion, /goedkoper/);
  }
});

test("SA R4: every outcome with times has a short reason", () => {
  const cases = [
    [day({ best: w("20:00", "22:00", 0.24), reference: w("20:00", "22:00", 0.24), reference_kind: "usual", usual: usual("priced") }), "Je gebruikelijke tijd is al het goedkoopst"],
    [day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.24), reference_kind: "usual", saving_eur: 0.04, why: "below_threshold", usual: usual("priced") }), "Het alternatief bespaart minder dan je drempel"],
    [day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.4), reference_kind: "usual", saving_eur: 0.2, why: "uncertain", decisive: "energy", usual: usual("priced") }), "Besparing te onzeker door de energie per cyclus"],
    [day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.4), reference_kind: "usual", saving_eur: 0.2, why: "incomplete", usual: usual("priced") }), "Besparing niet in elk scenario bekend"],
    // the gateway's verdict counts, not the amounts: € 0,0996 against a € 0,10 threshold, and a cheaper run within a cent
    [day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.3), reference_kind: "usual", saving_eur: 0.0996, why: "below_threshold", usual: usual("priced") }), "Het alternatief bespaart minder dan je drempel"],
    [day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.204), reference_kind: "usual", saving_eur: 0.004, why: "cheapest", usual: usual("priced") }), "Je gebruikelijke tijd is al het goedkoopst"],
    [day({ best: w("13:00", "15:00", 0.2), reference: w("20:00", "22:00", 0.4), reference_kind: "usual", saving_eur: 0.2, shift_advised: true, usual: usual("priced") }), "Eerder starten is goedkoper door lagere stroomprijzen"],
    [day({ best: w("20:00", "22:00", 0.24), reference: w("20:00", "22:00", 0.24), reference_kind: "usual", provisional: true, usual: usual("priced") }), "Nog onvoldoende prijzen bekend"],
    [day({ best: null, reason: "not_decided", usual: usual("priced") }), "Nog onvoldoende prijzen bekend"],
  ];
  for (const [d, want] of cases) assert.equal(dayOutcome(pa([d]), d, null, ctx).short, want);
});

test("review: a usual start outside the conditions or without prices is said, never 'Geen verschuiving nodig' for another time", () => {
  const base = { best: w("07:00", "09:00", 0.3), reference: w("07:00", "09:00", 0.3), reference_kind: "earliest" };
  const outside = dayOutcome(pa([]), day({ ...base, usual: usual("outside", "21:30", "23:30") }), null, { ...ctx, now: Date.parse("2026-06-10T06:00:00+02:00") });
  assert.equal(outside.kind, "usual_outside");
  assert.equal(outside.conclusion, "Gebruikelijke tijd valt buiten je voorwaarden");
  assert.equal(outside.usual.text, "21:30–23:30 · buiten je voorwaarden");
  assert.match(outside.reason, /Je gebruikelijke start \(21:30\) past niet .* Vroegst mogelijk is 07:00/);
  const unpriced = dayOutcome(pa([]), day({ ...base, usual: usual("unpriced", "21:30", "23:30") }), null, { ...ctx, now: Date.parse("2026-06-10T06:00:00+02:00") });
  assert.equal(unpriced.kind, "usual_unpriced");
  assert.equal(unpriced.conclusion, "Prijs gebruikelijke tijd nog onbekend");
  for (const o of [outside, unpriced]) {
    assert.notEqual(o.conclusion, "Geen verschuiving nodig");
    clean(o);
  }
});

test("review: an advised reference that has begun is not offered", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("09:45", "11:45", 0.26), reference_kind: "earliest", saving_eur: 0.01, usual: { state: "unknown" } });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "stale");
  assert.equal(o.reference.text, "");
  assert.equal(o.advised.text, "");
  assert.equal(o.conclusion, "Venster al begonnen");
});

test("review: fixed contracts as Plan prices them: a flat rate keeps the usual time, a day/night rate shifts to the low rate", () => {
  // flat: every run costs the same, Plan's cheapest is an equal earlier run (saving 0)
  const flat = day({ best: w("20:00", "21:00", 0.4), reference: w("21:00", "22:00", 0.4), reference_kind: "usual", saving_eur: 0, usual: usual("priced", "21:00", "22:00") });
  const f = dayOutcome(pa([flat]), flat, null, { ...ctx, now: Date.parse("2026-06-10T19:50:00+02:00") });
  assert.equal(f.kind, "keep");
  assert.equal(f.advised.text, "21:00–22:00");
  assert.match(f.reason, /gebruikelijke tijd is al het goedkoopst/);
  const dual = day({ best: w("23:00", "23:59", 0.3), reference: w("21:00", "22:00", 0.4), reference_kind: "usual", saving_eur: 0.1, shift_advised: true, usual: usual("priced", "21:00", "22:00") });
  const n = dayOutcome(pa([dual]), dual, null, { ...ctx, now: Date.parse("2026-06-10T19:50:00+02:00") });
  assert.equal(n.kind, "shift");
  assert.equal(n.advised.text, "23:00–23:59");
  assert.match(n.conclusion, /€\s0,10 goedkoper/);
});

test("today's usual time has passed: never shown as an actionable usual time", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("10:15", "12:15", 0.3), reference_kind: "earliest", saving_eur: 0.05,
    usual: usual("passed", "08:00", "10:00") });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "passed");
  assert.equal(o.usual.text, "08:00 · vandaag voorbij");
  assert.equal(o.usual.cost, "");
  assert.equal(o.advised.text, "", "an option for today, not a start advice");
  assert.deepEqual([o.reference.label, o.reference.text], ["Nog mogelijk", "10:15–12:15"]);
  assert.match(o.reason, /vandaag voorbij/);
  const none = dayOutcome(pa([]), day({ best: null, reason: "no_feasible", usual: usual("passed", "08:00", "10:00") }), null, ctx);
  assert.equal(none.conclusion, "Vandaag niet meer");
  assert.equal(none.advised.text, "");
});

test("normally not used that day: said explicitly, no advice to run it", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("10:15", "12:15", 0.3), reference_kind: "earliest", run_anyway: true, usual: { state: "not_used" } });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "not_used");
  assert.equal(dayOutcome(pa([d]), { ...d, run_anyway: false }, null, ctx).extra, "", "only when the gateway says the run may be named");
  assert.equal(o.conclusion, "Normaal niet op woensdag");
  assert.equal(o.usual.text, "niet op woensdag");
  assert.equal(o.advised.text, "");
  assert.match(o.reason, /niet aan het aan te zetten/);
  assert.match(o.extra, /Gebruik je het toch, dan is 13:00–15:00 het goedkoopst/);
});

test("no prices: no time and no cost, and the usual time says its price is unknown", () => {
  const d = day({ day: "2026-06-11", best: null, reason: "not_decided", usual: { state: "unpriced", start: iso("2026-06-11T20:00:00+02:00"), end: iso("2026-06-11T22:00:00+02:00") } });
  const o = dayOutcome(pa([d]), d, null, ctx);
  assert.equal(o.kind, "no_prices");
  assert.equal(o.usual.text, "20:00–22:00 · prijs nog onbekend");
  assert.deepEqual([o.advised.text, o.advised.cost, o.usual.cost, o.saving], ["", "", "", ""]);
});

test("the usual moment in each state", () => {
  const d = (u) => ({ day: "2026-06-10", usual: u });
  assert.equal(usualOfDay(d(usual("outside")), tz).text, "20:00–22:00 · buiten je voorwaarden");
  assert.equal(usualOfDay(d({ state: "none" }), tz).text, "geen vaste tijd op woensdag");
  assert.equal(usualOfDay(d({ state: "unknown" }), tz).text, "nog geen patroon");
  assert.equal(usualOfDay({ day: "2026-06-10" }, tz).text, "onbekend", "an older gateway sends no usual per day");
});

test("too little history, a variable appliance, a missing meter: their own state, never a time", () => {
  const learning = dayOutcome({ profile: { id: "d", name: "Droger" }, status: "insufficient_data", reason: "profiel in opbouw: 2 van minstens 5 bruikbare cycli", days: [] },
    null, { id: "d", name: "Droger", status: "learning", progress: { usable: 2, needed: 5, unit: "cycli" } }, ctx);
  assert.equal(learning.kind, "learning");
  assert.match(learning.reason, /2 van minstens 5 bruikbare cycli/);
  assert.equal(learning.advised.text, "");
  const airco = dayOutcome({ profile: { id: "a", name: "Airco" }, status: "no_shift", reason: "Voor continu verbruik geven we geen verschuifadvies.", days: [] }, null, null, ctx);
  assert.equal(airco.conclusion, "Geen verschuifadvies");
  const gone = dayOutcome({ profile: { id: "g", name: "Boiler" }, status: "device_missing", reason: "de gekoppelde meter bestaat niet meer", days: [] }, null, null, ctx);
  assert.equal(gone.conclusion, "Meter ontbreekt");
  for (const o of [learning, airco, gone]) clean(o);
});

test("a stale answer or a window that has begun is not offered", () => {
  const d = day({ best: w("13:00", "15:00", 0.25), reference: w("20:00", "22:00", 0.42), reference_kind: "usual", saving_eur: 0.17, shift_advised: true, usual: usual("priced") });
  const stale = dayOutcome(pa([d]), d, null, { ...ctx, current: false });
  assert.equal(stale.kind, "stale");
  assert.deepEqual([stale.advised.text, stale.usual.cost], ["", ""]);
  const begun = dayOutcome(pa([d]), d, null, { ...ctx, now: Date.parse("2026-06-10T13:05:00+02:00") });
  assert.equal(begun.kind, "stale");
  assert.equal(begun.advised.text, "");
});

test("several appliances on one day, each with its own state, and an appliance not in the advice yet", () => {
  const res = { profiles: [
    pa([day({ best: w("20:00", "22:00", 0.24), reference: w("20:00", "22:00", 0.24), reference_kind: "usual", usual: usual("priced") })]),
    pa([day({ best: w("13:00", "15:00", 0.25), reference: w("20:00", "22:00", 0.42), reference_kind: "usual", saving_eur: 0.17, shift_advised: true, usual: usual("priced") })],
      { profile: { id: "w", name: "Wasmachine", duration_min: 90 }, appliance: { id: "w" } }),
  ] };
  const out = dayOutcomes(res, { appliances: [{ id: "v", name: "Vaatwasser" }, { id: "w", name: "Wasmachine" }, { id: "n", name: "Droger", status: "manual" }] }, "2026-06-10", ctx);
  assert.deepEqual(out.map((o) => [o.name, o.kind]), [["Vaatwasser", "keep"], ["Wasmachine", "shift"], ["Droger", "none"]]);
  for (const o of out) clean(o);
});

test("the price note of a day: missing, partly known, or nothing to say", () => {
  const res = (known) => ({ timezone: tz, now: iso("2026-06-10T10:00:00+02:00"), prices_known_to: known });
  assert.match(dayPriceNote(res(iso("2026-06-11T00:00:00+02:00")), "2026-06-11"), /^De prijzen voor morgen zijn nog niet bekend \(meestal na 13:00\)/);
  assert.match(dayPriceNote(res(iso("2026-06-11T13:00:00+02:00")), "2026-06-11"), /^De prijzen voor morgen zijn bekend tot 13:00;/);
  assert.equal(dayPriceNote(res(iso("2026-06-12T00:00:00+02:00")), "2026-06-11"), "");
  assert.equal(dayPriceNote(res(iso("2026-06-11T00:00:00+02:00")), "2026-06-10"), "", "today is known to its end");
  assert.equal(dayPriceNote(res(undefined), "2026-06-11"), "", "every price up to the horizon is known");
});

test("the origin names a manual assumption and an estimate, never a measurement", () => {
  assert.equal(originText({ status: "ok", energy: { kind: "manual" } }, { usual: { state: "unknown" } }), "verbruik handmatig · geen vaste tijd");
  assert.equal(originText({ status: "ok", energy: { kind: "default" } }, null), "verbruik geschat · geen vaste tijd");
});
