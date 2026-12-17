// Tests for the text the user reads on the energy advice: days, windows,
// provisional and conditional wording, staleness, price source, measured
// energy with its coverage, the uncertainty of #174 (R5), and the dashboard
// tile in each of its states, with a row per appliance (#191), drawn on a
// small fake DOM so the null bug of #174 (a bare null passed to
// replaceChildren) cannot come back.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install, Element } from "./fakedom.mjs";

// The views import the unsaved-changes guard, which registers a window
// listener at load; the tile builds elements.
install();
const adv = await import("../static/advice.js");
const { adviceContent } = adv;
const { clockText, dayLine, energyText, priceText, heatingText, dayKey, span, isCurrent, freshnessText, assumptionText,
  tileModel, tileContent, savingText, uncertaintyText, confidenceChip, adviceDays, draftRule, usualLine } = adv;

const tz = "Europe/Amsterdam";
const today = "2026-06-10";
const iso = (s) => new Date(s).toISOString();
const now = Date.parse("2026-06-10T10:00:00+02:00");
const ctx = { now, current: true };

const window1 = { start: iso("2026-06-10T13:00:00+02:00"), end: iso("2026-06-10T14:00:00+02:00"), eur: 0.12, netted: false, conditional: false };
const ref = { start: iso("2026-06-10T10:30:00+02:00"), end: iso("2026-06-10T11:30:00+02:00"), eur: 0.3, netted: false, conditional: false };
const final = { day: today, reason: "ok", best: window1, reference: ref, saving_eur: 0.18, shift_advised: true, provisional: false, conditional: false };

test("a final day with a shift says when to start and what it saves", () => {
  const line = dayLine(final, tz, today, ctx);
  assert.equal(line.tone, "good");
  assert.match(line.text, /^Start om 13:00: €\s0,12 voor de run, €\s0,18 minder dan direct starten \(om 10:30\)\.$/);
});

test("a provisional best run is marked voorlopig and never shown as cheapest", () => {
  const line = dayLine({ ...final, shift_advised: false, provisional: true }, tz, today, ctx);
  assert.equal(line.tone, "provisional");
  assert.match(line.text, /^Voorlopig: goedkoopste venster 13:00–14:00/);
  assert.doesNotMatch(line.text, /Start om/);
});

test("a conditional run is a scenario against direct start, with the difference, never a shift", () => {
  const line = dayLine({ ...final, saving_eur: 0.18, shift_advised: false, conditional: true, best: { ...window1, conditional: true } }, tz, today, ctx);
  assert.equal(line.tone, "conditional");
  assert.match(line.text, /^Scenario, geen zeker advies: goedkoopste venster 13:00–14:00/);
  assert.match(line.text, /Tegenover .* voor direct starten \(om 10:30\): .*0,18 verschil/);
  assert.doesNotMatch(line.text, /Start om/);
});

test("the stated assumption is said in words, and its absence makes every cost a scenario", () => {
  assert.match(assumptionText({ import_only: true }), /alleen stroom van het net/);
  assert.match(assumptionText({ import_only: false }), /niet ingevuld/);
});

test("stale advice never offers a window", () => {
  const line = dayLine(final, tz, today, { now, current: false });
  assert.equal(line.tone, "stale");
  assert.doesNotMatch(line.text, /13:00/);
});

test("a window that has already started is not offered", () => {
  const late = { ...final, best: { ...window1, start: iso("2026-06-10T09:45:00+02:00"), end: iso("2026-06-10T10:15:00+02:00") } };
  const line = dayLine(late, tz, today, ctx);
  assert.equal(line.tone, "muted");
  assert.match(line.text, /al begonnen of voorbij/);
});

test("a saving below the threshold is said plainly, without a shift", () => {
  const line = dayLine({ ...final, saving_eur: 0.01, shift_advised: false }, tz, today, ctx);
  assert.equal(line.tone, "muted");
  assert.match(line.text, /bespaart te weinig/);
});

test("a day without a run gives the reason, not an invented window", () => {
  assert.match(dayLine({ day: "2026-06-11", reason: "no_feasible", best: null }, tz, today, ctx).text, /Geen run past/);
  assert.match(dayLine({ day: "2026-06-11", reason: "not_decided", best: null }, tz, today, ctx).text, /Nog geen zekere prijs/);
});

test("a netted run says that part of the energy is netted", () => {
  const line = dayLine({ ...final, best: { ...window1, netted: true } }, tz, today, ctx);
  assert.match(line.text, /gesaldeerd/);
});

test("a day that is not today is named by its date", () => {
  const line = dayLine({ ...final, day: "2026-06-11" }, tz, today, ctx);
  assert.notEqual(line.label, "Vandaag");
});

test("on the DST change the ambiguous clock time shows its UTC offset", () => {
  assert.match(clockText(iso("2026-10-25T02:30:00+02:00"), tz, "2026-10-25"), /\(GMT\+02:00\)$/);
  assert.doesNotMatch(clockText(iso("2026-06-10T13:00:00+02:00"), tz, today), /GMT/);
});

test("a window spanning midnight shows the date of its end", () => {
  assert.match(span({ start: iso("2026-06-10T23:45:00+02:00"), end: iso("2026-06-11T00:30:00+02:00") }, tz, today), /^23:45–.*00:30$/);
});

test("validity: the advice is current until its valid_until, and not after a failed refresh", () => {
  const res = { valid_until: iso("2026-06-10T10:15:00+02:00") };
  assert.equal(isCurrent(res, Date.parse("2026-06-10T10:14:59+02:00"), null), true);
  assert.equal(isCurrent(res, Date.parse("2026-06-10T10:15:00+02:00"), null), false);
  assert.equal(isCurrent(res, Date.parse("2026-06-10T10:00:00+02:00"), "geen verbinding"), false);
});

test("the freshness line names the advice time, its validity and the price horizon", () => {
  const text = freshnessText({ now: iso("2026-06-10T10:00:00+02:00"), valid_until: iso("2026-06-10T10:15:00+02:00"), prices_known_to: iso("2026-06-11T00:00:00+02:00") }, tz, today);
  assert.match(text, /^Advies van 10:00, geldig tot 10:15\. /);
  assert.match(text, /Prijzen zijn bekend tot za 11 jun 00:00|Prijzen zijn bekend tot do 11 jun 00:00/);
});

test("the energy of a measured device names runs, coverage and the measured period", () => {
  const pa = {
    status: "ok",
    energy: { kind: "measured", device_name: "Droger", kwh_per_run: 1.25,
      estimate: { runs: 3, run_minutes: 120, coverage: 0.95, measured_from: iso("2026-06-01T00:00:00+02:00"), measured_to: iso("2026-06-10T10:00:00+02:00") } },
  };
  const text = energyText(pa, tz, today);
  assert.match(text, /1,25 kWh per run, de mediaan van 3 gemeten runs van Droger \(120 min, 95% van de kwartieren gemeten/);
  assert.doesNotMatch(text, /geldig/);
});

test("a device without enough measured runs gives the reason and no advice", () => {
  const text = energyText({ status: "insufficient_data", reason: "te weinig gemeten runs (1, minstens 3)", energy: { kind: "measured" } }, tz, today);
  assert.match(text, /te weinig gemeten runs/);
});

test("a linked device that is gone says so", () => {
  const text = energyText({ status: "device_missing", reason: "het gekoppelde apparaat bestaat niet meer", energy: { kind: "measured" } }, tz, today);
  assert.match(text, /bestaat niet meer/);
});

test("the price source lists contracts, market, coverage and until when prices are known", () => {
  const text = priceText({ contracts: ["Dynamisch"], market: "dag-vooruit NL", known_quarters: 120, total_quarters: 288,
    known_to: iso("2026-06-10T22:00:00+02:00"), basis: "import" }, tz, today);
  assert.match(text, /Dynamisch; markt dag-vooruit NL; 120 van 288 kwartieren bekend, tot 22:00/);
});

test("heating without a comparison says why in Dutch", () => {
  const res = { heating_status: "no_assumptions", heating_from: iso("2026-06-10T06:00:00+02:00"), heating_to: iso("2026-06-11T06:00:00+02:00") };
  const t = heatingText(res, tz, today);
  assert.equal(t.ok, false);
  assert.match(t.text, /aannames/);
});

test("heating is a scenario for an even demand, and says so", () => {
  const hz = { verdict: "warmtepomp", gas_eur_per_useful_kwh: 0.11, pump_eur_per_useful_kwh: 0.09, breakeven_elec_eur: 0.3, breakeven_cop: null,
    contract_switch: true, cases: [{ label: "COP lager", cop: 2.5, boiler_efficiency: 0.9, verdict: "gas" }],
    assumptions: { gas_kwh_per_m3: 9.77, boiler_efficiency: 0.9, cop: 3 }, prices: { gas_eur_per_m3: 1.2, elec_eur_per_kwh: 0.25 } };
  const t = heatingText({ heating_status: "ok", heating: hz, heating_from: iso("2026-06-10T06:00:00+02:00"), heating_to: iso("2026-06-11T06:00:00+02:00") }, tz, today);
  assert.equal(t.ok, true);
  assert.equal(t.verdict, "Warmtepomp is goedkoper.");
  assert.match(t.text, /scenario bij een gelijkmatige warmtevraag/);
  assert.equal(t.breakevenCOP, "n.v.t. bij deze prijzen");
  assert.ok(t.notes.some((n) => /contractwissel/.test(n)));
  assert.ok(t.notes.some((n) => /saldering/.test(n)));
  assert.match(t.cases[0], /COP lager \(COP 2,5, ketel 90%\): Gas is goedkoper/);
});

// ---------- #174: uncertainty, reference, confidence ----------

test("the saving shows its range over the scenarios, and no range when there is none", () => {
  assert.match(savingText({ saving_eur: 0.21, saving_range: { min: 0.16, max: 0.27 } }), /^ca\. €\s0,21 \(€\s0,16–0,27\)$/);
  assert.match(savingText({ saving_eur: 0.21, saving_range: null }), /^ca\. €\s0,21$/);
  assert.equal(savingText({ saving_eur: null }), "");
  assert.match(savingText({ saving_eur: 0.03, saving_range: { min: 0.031, max: 0.034 } }), /^ca\. €\s0,03$/, "no range when both ends read the same");
  assert.equal(uncertaintyText({ energy: { kind: "measured" } }, { saving_range: { min: 0.03, max: 0.03 } }), "");
});

test("a manual profile says its energy is an assumption; a range names the scenarios", () => {
  const pa = { energy: { kind: "manual", kwh_per_run: 1.1 } };
  const text = uncertaintyText(pa, { shift_advised: true, best: window1, saving_range: { min: 0.05, max: 0.12 }, scenarios: 9 });
  assert.match(text, /1,1 kWh is een aanname, niet gemeten/);
  assert.match(text, /over 9 scenario's/);
});

test("without a firm advice the decisive uncertainty is named (R5)", () => {
  const d = { ...final, shift_advised: false, decisive: "shape" };
  assert.match(uncertaintyText({ energy: { kind: "measured" } }, d), /het verloop van het vermogen gaf de doorslag/);
  assert.match(dayLine(d, tz, today, ctx).text, /onzekerheid in het verloop van het vermogen/);
});

test("a scenario does not also blame the decisive uncertainty", () => {
  const d = { ...final, shift_advised: false, conditional: true, decisive: "shape", best: { ...window1, conditional: true } };
  assert.doesNotMatch(uncertaintyText({ energy: { kind: "measured" } }, d), /doorslag/);
});

test("the confidence chip: an assumption for manual values, else the learned confidence", () => {
  assert.deepEqual(confidenceChip({ energy: { kind: "manual" } }), ["Aanname", "warn"]);
  assert.deepEqual(confidenceChip({ energy: { kind: "measured" }, confidence: "high" }), ["Betrouwbaar", "ok"]);
  assert.deepEqual(confidenceChip({ energy: { kind: "measured" }, confidence: "low" }), ["In opbouw", "learn"]);
});

test("the usual moment, or the reference when there is no pattern", () => {
  assert.equal(usualLine({ usual: { start: "09:00", end: "10:45", weekday: 5, count: 14, of: 22 } }, final, tz, today), "za 09:00–10:45 (meestal; 14 van 22 keer)");
  assert.equal(usualLine({ usual: { start: "19:00", end: "21:00", weekday: null, count: 0, of: 0 } }, final, tz, today), "19:00–21:00 (meestal)", "every day, no counts");
  assert.match(usualLine({ usual: { start: "09:00", end: "10:45" } }, final, tz, today), /^09:00–10:45 \(meestal\)$/);
  assert.match(usualLine({ usual: null }, final, tz, today), /^geen patroon bekend — ter vergelijking: direct starten om 10:30$/);
});

test("review: the pattern names the most usual moment of the week and the usual start of the chosen weekday", () => {
  const pa = { usual: { start: "10:30", end: "11:00", weekday: 5, count: 2, of: 6 } };
  const d = { day: "2026-06-15", usual: { state: "priced", start: iso("2026-06-15T18:45:00+02:00"), end: iso("2026-06-15T20:15:00+02:00") } };
  assert.equal(adv.patternText(pa, d, tz, today), "za 10:30–11:00 (meestal; 2 van 6 keer): het vaakste moment van de week. Op maandag start je meestal rond 18:45.");
  assert.equal(adv.patternText(pa, { day: "2026-06-15", usual: { state: "none" } }, tz, today), "za 10:30–11:00 (meestal; 2 van 6 keer)");
});

test("a draft automation switches the socket on at the advised start, on that weekday only", () => {
  const rule = draftRule("Wasmachine", "skt1", window1, tz);
  assert.equal(rule.conditions[0].from, "13:00");
  assert.equal(rule.conditions[0].to, "13:15");
  assert.deepEqual(rule.conditions[0].days, [3], "10 June 2026 is a Wednesday (ISO 3)");
  assert.deepEqual(rule.actions, [{ type: "switch", device: "skt1", on: true }]);
});

test("the price line survives a meter without contracts (the gateway sends null)", () => {
  const text = priceText({ contracts: null, market: "EPEX", known_quarters: 96, total_quarters: 96, basis: "x" }, tz, today);
  assert.match(text, /^Prijzen: geen contract; markt EPEX/);
});

// ---------- the tile ----------

const appliance = (over = {}) => ({ id: "w1", name: "Wasmachine", type: "washer", usage: "cycle", status: "auto", learning: "on",
  confidence: "high", source: { device_id: "skt1", device_name: "Wasmachine", shared: false }, summary: {}, progress: null, ...over });
const answer = (profiles, over = {}) => ({ timezone: tz, now: iso("2026-06-10T10:00:00+02:00"), valid_until: iso("2026-06-10T10:15:00+02:00"), profiles, ...over });
const okProfile = (days, over = {}) => ({ profile: { id: "w1", name: "Wasmachine", duration_min: 105 }, status: "ok", energy: { kind: "measured", kwh_per_run: 0.55 }, confidence: "high", min_saving_eur: 0.05, days, ...over });

/** The tile drawn on the fake DOM: its text, and its elements. */
function drawTile(model) {
  const node = new Element("div");
  node.replaceChildren(...tileContent(model));
  return { text: node.textContent, node };
}

const STATES = {
  loading: { result: null, appliances: null, error: null },
  error: { result: null, appliances: null, error: "geen verbinding" },
  A1: { result: answer([]), appliances: { appliances: [] }, error: null },
  learning: { result: answer([{ profile: { id: "w1", name: "Wasdroger" }, status: "insufficient_data", reason: "in opbouw", days: [] }]),
    appliances: { appliances: [appliance({ name: "Wasdroger", status: "learning", progress: { usable: 3, needed: 5, unit: "cycli" } }),
      appliance({ id: "a1", name: "Airco", usage: "variable", status: "learning", progress: { usable: 9, needed: 14, unit: "dagen" } })] }, error: null },
  shift: { result: answer([okProfile([{ ...final, reference_kind: "usual", usual: { state: "priced", start: ref.start, end: ref.end } }]),
    okProfile([{ ...final }], { profile: { id: "d1", name: "Vaatwasser" }, energy: { kind: "manual", kwh_per_run: 1.1 } })]),
    appliances: { appliances: [appliance(), appliance({ id: "d1", name: "Vaatwasser", source: null, status: "manual" })] }, error: null },
  keep: { result: answer([okProfile([{ ...final, shift_advised: false, saving_eur: 0.01, why: "below_threshold" }, { ...final, day: "2026-06-11", shift_advised: false, saving_eur: 0, why: "cheapest" }])]),
    appliances: { appliances: [appliance()] }, error: null },
  noPrices: { result: answer([okProfile([{ ...final, shift_advised: false }, { day: "2026-06-11", reason: "not_decided", best: null }])]),
    appliances: { appliances: [appliance()] }, error: null },
  stale: { result: answer([okProfile([final])]), appliances: { appliances: [appliance()] }, error: "geen verbinding" },
};

test("the fake DOM turns a bare null into text, as a browser does (so the tests below would see the bug)", () => {
  const node = new Element("div");
  node.replaceChildren(new Element("p"), null);
  assert.equal(node.textContent, "null");
});

for (const [name, st] of Object.entries(STATES)) {
  test(`tile ${name}: no null, undefined or NaN in its text, and the link stands on its own`, () => {
    for (const day of [null, "2026-06-11"]) {
      const m = tileModel(st, now, () => null, day);
      const { text, node } = drawTile(m);
      assert.doesNotMatch(text, /null|undefined|NaN/);
      const links = node.all().filter((e) => e.tagName === "A" && e.textContent === "Details en instellingen");
      assert.equal(links.length, 1, "one link");
      assert.equal(links[0].getAttribute("href"), "#/advies");
      assert.equal(links[0].parentNode.className, "advice-tile-acts", "the link has its own line, not glued to a text");
    }
  });
}

test("tile A1: empty, with the primary action to add an appliance", () => {
  const m = tileModel(STATES.A1, now);
  assert.equal(m.state, "A1");
  const { node } = drawTile(m);
  assert.ok(node.all().some((e) => e.tagName === "A" && e.textContent === "Apparaat toevoegen"));
});

test("#191 tile: every tracked appliance has a row, also while learning, with progress in counts, never a percentage", () => {
  const m = tileModel(STATES.learning, now);
  assert.equal(m.state, "advice");
  assert.deepEqual(m.rows.map((r) => r.name), ["Wasdroger", "Airco"]);
  assert.equal(m.rows[0].conclusion, "Profiel in opbouw");
  assert.match(m.rows[0].reason, /3 van minstens 5 bruikbare cycli/);
  assert.match(m.rows[1].reason, /9 van minstens 14 dagen/);
  assert.doesNotMatch(drawTile(m).text, /%/);
});

test("#191 tile: a shift shows the usual and the advised time side by side, each with its cost, and the saving", () => {
  const m = tileModel(STATES.shift, now);
  assert.equal(m.rows.length, 2);
  const [w, v] = m.rows;
  assert.equal(w.kind, "shift");
  assert.equal(w.usual.text, "10:30–11:30");
  assert.match(w.usual.cost, /€\s0,30/);
  assert.equal(w.advised.text, "13:00–14:00");
  assert.match(w.advised.cost, /€\s0,12/);
  assert.match(w.conclusion, /^€\s0,18 goedkoper$/);
  assert.equal(w.chip[0], "Betrouwbaar");
  assert.equal(v.chip[0], "Aanname", "a manual profile is an assumption");
  assert.match(v.origin, /verbruik handmatig/);
  const { text } = drawTile(m);
  assert.match(text, /Gebruikelijk10:30–11:30€\s0,30Advies13:00–14:00€\s0,12/);
  assert.equal(m.add, false, "the add action only in the empty state");
});

test("#191 tile: without a usual time no shift is a conclusion per appliance; the earliest run is only a comparison, never a start advice", () => {
  const m = tileModel(STATES.keep, now);
  assert.equal(m.state, "advice");
  assert.equal(m.rows.length, 1);
  const r = m.rows[0];
  assert.equal(r.kind, "keep");
  assert.equal(r.conclusion, "Geen duidelijk goedkoper moment");
  assert.equal(r.advised.text, "", "no start advice without a pattern");
  assert.deepEqual([r.reference.label, r.reference.text], ["Vroegst", "10:30–11:30 · ter vergelijking"]);
  assert.match(r.reference.cost, /€\s0,30/);
  assert.match(r.reason, /Een ander moment \(13:00, €\s0,12\) scheelt ca\. €\s0,01/);
  const { text } = drawTile(m);
  assert.doesNotMatch(text, /appara(at|ten) gevolgd/);
  assert.doesNotMatch(text, /Advies10:30/);
});

test("#191 SA R4: the tile gives every appliance with times a short reason from the shared outcome", () => {
  const { node, text } = drawTile(tileModel(STATES.keep, now));
  const why = node.all().filter((e) => e.className === "advice-why").map((e) => e.textContent);
  assert.deepEqual(why, ["Het alternatief bespaart minder dan je drempel"]);
  assert.match(text, /Het alternatief bespaart minder dan je drempel/);
  const shift = drawTile(tileModel(STATES.shift, now)).node.all().filter((e) => e.className === "advice-why").map((e) => e.textContent);
  assert.match(shift[0], /^(Later|Eerder) starten is goedkoper door lagere stroomprijzen$/);
});

test("#191 tile: today and tomorrow are separate; tomorrow without prices says so per appliance", () => {
  const m = tileModel(STATES.noPrices, now, () => null, "2026-06-11");
  assert.deepEqual(m.days.map((d) => d.label), ["Vandaag", "Morgen"]);
  assert.equal(m.day, "2026-06-11");
  assert.equal(m.rows[0].kind, "no_prices");
  assert.equal(m.rows[0].advised.text, "", "no invented time");
  assert.equal(m.rows[0].advised.cost, "", "no invented cost");
  const { node } = drawTile(m);
  const pressed = node.all().filter((e) => e.tagName === "BUTTON" && e.getAttribute("aria-pressed") === "true");
  assert.deepEqual(pressed.map((b) => b.textContent), []); // no switch without a chooser
  const chosen = [];
  const withChoice = new Element("div");
  withChoice.replaceChildren(...tileContent(m, (d) => chosen.push(d)));
  const buttons = withChoice.all().filter((e) => e.tagName === "BUTTON");
  assert.deepEqual(buttons.map((b) => [b.textContent, b.getAttribute("aria-pressed")]), [["Vandaag", "false"], ["Morgen", "true"]]);
  assert.equal(tileModel(STATES.noPrices, now, () => null, "2027-01-01").day, today, "an unknown choice falls back to today");
});

test("#191 tile: more than four appliances fold into a list that opens, none is left out", () => {
  const names = ["A", "B", "C", "D", "E", "F"];
  const result = answer(names.map((n) => okProfile([{ ...final, shift_advised: false, saving_eur: 0 }], { profile: { id: n, name: n } })));
  const m = tileModel({ result, appliances: { appliances: names.map((n) => appliance({ id: n, name: n })) }, error: null }, now);
  assert.equal(m.rows.length, 6);
  const { node, text } = drawTile(m);
  const more = node.all().find((e) => e.tagName === "DETAILS");
  assert.ok(more, "a list that opens");
  assert.match(text, /Nog 2 apparaten/);
  for (const n of names) assert.ok(node.all().some((e) => e.tagName === "B" && e.textContent === n), n);
});

test("tile: a stale advice offers no window, and an offline meter is said", () => {
  const m = tileModel(STATES.stale, now, (id) => (id === "skt1" ? { status: "offline", last_seen: iso("2026-06-10T08:00:00+02:00") } : null));
  assert.equal(m.state, "stale");
  assert.equal(m.rows.length, 0);
  assert.match(m.notes[0], /^Wasmachine: geen metingen sinds 08:00 — de meter is offline\.$/);
  const socket = tileModel(STATES.stale, now, (id) => (id === "skt1" ? { kind: "socket", status: "offline" } : null));
  assert.equal(socket.notes[0], "Wasmachine: de stekker is offline.");
});

test("tile: a best run that is only a scenario or provisional is not 'geen verschuiving nodig'", () => {
  const st = (over) => ({ ...STATES.keep, result: answer([okProfile([{ ...final, shift_advised: false, ...over }])]) });
  const scenario = tileModel(st({ conditional: true }), now).rows[0];
  assert.equal(scenario.conclusion, "Scenario, nog geen zeker advies");
  assert.match(scenario.reason, /teruglevering/);
  const provisional = tileModel(st({ provisional: true }), now).rows[0];
  assert.equal(provisional.conclusion, "Voorlopig");
  assert.equal(tileModel(STATES.keep, now).rows[0].conclusion, "Geen duidelijk goedkoper moment");
});

test("#191 SA R3: shifting off still shows the usual time on the tile and in Adviezen alike, without an advice", () => {
  const u = { start: iso("2026-06-10T18:45:00+02:00"), end: iso("2026-06-10T20:30:00+02:00"), eur: 0.37, netted: false, conditional: false };
  const days = [{ day: today, reason: "ok", reference: u, reference_kind: "usual", shift_advised: false, provisional: false, conditional: false,
    usual: { state: "priced", start: u.start, end: u.end } }];
  const pa = okProfile(days, { status: "not_shiftable", reason: "Verschuiven staat uit voor dit apparaat.", usual: { start: "18:45", end: "19:00", weekday: 2, count: 4, of: 6 } });
  const result = answer([pa], { heating_from: iso("2026-06-10T06:00:00+02:00"), heating_to: iso("2026-06-11T06:00:00+02:00") });
  const m = tileModel({ result, appliances: { appliances: [appliance()] }, error: null }, now);
  const { text } = drawTile(m);
  assert.match(text, /Verschuiven staat uit/);
  assert.match(text, /Gebruikelijk18:45–20:30/);
  assert.doesNotMatch(text, /Advies|Vroegst/);
  const node = new Element("div");
  node.replaceChildren(...adviceContent(result, { appliances: [appliance()] }, today, { tz, today, now, current: true, types: [], devices: new Map() }));
  const detail = node.textContent;
  assert.match(detail, /Gebruikelijk18:45–20:30 · €\s0,37/);
  assert.match(detail, /Patroonwo 18:45–19:00/);
  assert.doesNotMatch(detail, /Advies1|Vroegst/);
});

test("a day without a reference still reads, and an absent reference_kind is direct starten", () => {
  const line = dayLine({ ...final, reference: null, reference_kind: null }, tz, today, ctx);
  assert.equal(line.tone, "good");
  assert.doesNotMatch(line.text, /null|undefined|NaN/);
});

test("R3: the advised run shows the whole planned window, never a shortened duration", () => {
  const best = (min) => ({ start: iso("2026-06-10T13:00:00+02:00"), end: new Date(Date.parse("2026-06-10T13:00:00+02:00") + min * 60000).toISOString() });
  assert.equal(adv.runLengthText(130, best(135)), "duurt tot ca. 2u 15m (ruim genomen)", "130 minutes planned as 9 quarters");
  assert.equal(adv.runLengthText(120, best(120)), "2u 00m", "a whole number of quarters needs no note");
  assert.equal(adv.runLengthText(null, best(135)), "duurt tot ca. 2u 15m (ruim genomen)");
  assert.equal(adv.runLengthText(130, null), "2u 10m");
});

test("R4: a profile analysed again is learning on the tile and says so", () => {
  const appliances = { appliances: [appliance({ name: "Wasmachine", status: "relearning", progress: null })] };
  const result = answer([{ profile: { id: "w1", name: "Wasmachine" }, status: "insufficient_data", reason: "het profiel wordt opnieuw geanalyseerd na een wijziging", days: [] }]);
  const m = tileModel({ result, appliances, error: null }, Date.parse("2026-06-10T10:00:00+02:00"), () => null);
  assert.equal(m.rows[0].kind, "learning");
  assert.match(m.rows[0].reason, /wordt opnieuw geanalyseerd/i);
});

test("a scenario under import-only names the netting position, never asks to turn import-only on", () => {
  const d = { day: "2026-06-10", reason: "ok", conditional: true, provisional: false, saving_eur: 0.1,
    best: { start: "2026-06-10T20:00:00Z", end: "2026-06-10T21:00:00Z", eur: 0.2, conditional: true },
    reference: { start: "2026-06-10T10:15:00Z", end: "2026-06-10T11:15:00Z", eur: 0.3, conditional: true } };
  const ctx = { now: Date.parse("2026-06-10T10:07:00Z"), current: true };
  assert.match(adv.dayLine(d, "UTC", "2026-06-10", ctx).text, /teruglevering die nog niet bekend is/);
  const only = adv.dayLine(d, "UTC", "2026-06-10", { ...ctx, importOnly: true }).text;
  assert.match(only, /saldering van dit jaar is niet volledig gemeten/);
  assert.doesNotMatch(only, /teruglevering die nog niet bekend/);
  assert.equal(adv.conditionalWhy(true).includes("Instellingen"), false);
});

test("RuneFlow distinguishes a mixed day, gaps and missing tariffs", () => {
  const day = "2026-12-19";
  const p = { day, known: 95, forecast: 20, total: 96 };
  assert.equal(adv.priceState(p), "Gemengd · deels onbekend");
  assert.equal(adv.priceState({ known: 0 }), "Ontbrekend");
  assert.equal(adv.priceState({ ...p, known: 96, forecast: 96 }), "Voorspeld");
  assert.equal(adv.priceState({ ...p, known: 96, forecast: 0 }), "Bevestigd");
  assert.match(adv.dayPriceNote({ week: [p] }, day), /Voorlopig.*RuneFlow/);
  assert.deepEqual(adviceDays({ week: [p] }, day), [day]);
});

test("quality separates prediction coverage from eligible reference pairs", () => {
  const q = { expected: 23, excluded: 1, missing_forecast: 2, missing_reference: 3, pending: 18, count: 0 };
  const line = adv.qualityText(q, 7);
  for (const part of ["D+7", "21/23", "2 zonder voorspelling", "3 zonder referentie", "18 in afwachting", "1 uitgesloten"]) assert.ok(line.includes(part));
  assert.doesNotMatch(line, /MAE|bias|NaN/);
  assert.match(adv.qualityText({ ...q, count: 1, pending: 17, mae: .02, bias: -.02 }, 1), /MAE.*bias/);
});

test("appliance selector and details reach D+7", () => {
  const week = Array.from({ length: 8 }, (_, i) => ({ day: "2026-06-" + (10 + i), known: 96, forecast: 96, total: 96 }));
  const state = { ...STATES.keep, result: { ...STATES.keep.result, week } };
  const m = tileModel(state, now, () => null, week[7].day);
  assert.deepEqual(m.days.slice(0, 3).map(d => d.label), ["Vandaag", "Morgen", "Overmorgen"]);
  assert.equal(m.day, week[7].day);
  assert.equal(new Set(m.days.map(d => d.label)).size, 8);
  assert.equal(adviceDays(state.result, week[0].day).at(-1), week[7].day);
});
