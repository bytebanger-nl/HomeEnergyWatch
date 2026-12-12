// Tests for the text the user reads on the energy advice: days, windows,
// provisional and conditional wording, staleness, price source, measured
// energy with its coverage, the uncertainty of #174 (R5), and the dashboard
// tile in each of its states (A1–A5), drawn on a small fake DOM so the null
// bug of #174 (a bare null passed to replaceChildren) cannot come back.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install, Element } from "./fakedom.mjs";

// The views import the unsaved-changes guard, which registers a window
// listener at load; the tile builds elements.
install();
const adv = await import("../static/advice.js");
const { clockText, dayLine, energyText, priceText, heatingText, dayKey, span, isCurrent, freshnessText, assumptionText,
  tileModel, tileContent, savingText, uncertaintyText, costText, confidenceChip, adviceDays, draftRule, usualLine } = adv;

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

test("the costs name the reference: the usual start or starting directly", () => {
  assert.match(costText({ ...final, reference_kind: "usual" }), /i\.p\.v\. .* \(referentie: gebruikelijke start\)$/);
  assert.match(costText({ ...final, reference_kind: "earliest" }), /\(referentie: direct starten\)$/);
  assert.match(dayLine({ ...final, reference_kind: "usual" }, tz, today, ctx).text, /minder dan je gebruikelijke start/);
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
  assert.match(usualLine({ usual: null }, final, tz, today), /^geen patroon bekend — referentie: direct starten om 10:30$/);
});

test("tomorrow can be chosen only once its prices are known all day (prices_known_to)", () => {
  const res = (knownTo) => ({ timezone: tz, prices_known_to: knownTo,
    profiles: [{ days: [{ day: today, best: null, reason: "no_feasible" }, { day: "2026-06-11", best: null, reason: "not_decided" }] }] });
  assert.deepEqual(adviceDays(res(iso("2026-06-11T00:00:00+02:00")), today), [today], "only today's prices");
  assert.deepEqual(adviceDays(res(iso("2026-06-11T13:00:00+02:00")), today), [today], "part of tomorrow is not a day");
  assert.deepEqual(adviceDays(res(iso("2026-06-12T00:00:00+02:00")), today), [today, "2026-06-11"]);
  assert.deepEqual(adviceDays(res(undefined), today), [today, "2026-06-11"], "none: every price up to the horizon is known");
  assert.deepEqual(adviceDays({ timezone: tz, profiles: [{ days: [{ day: today }] }] }, today), [today], "the horizon does not reach tomorrow");
});

test("no advice: the reasons once each, with the appliances they hold for, without variable use", () => {
  const pa = (id, name, reason) => ({ profile: { id, name }, appliance: { id }, status: "no_advice", reason });
  const text = adv.noAdviceText([pa("w", "Wasmachine", "Nog geen prijzen."), pa("d", "Droger", "Nog geen prijzen."), pa("v", "Vaatwasser", "Geen venster"), pa("h", "Airco", "Niet verschuifbaar.")],
    [{ id: "w", usage: "cycle" }, { id: "d", usage: "cycle" }, { id: "v", usage: "cycle" }, { id: "h", usage: "variable" }]);
  assert.equal(text, "Wasmachine, Droger: Nog geen prijzen. Vaatwasser: Geen venster.");
  assert.equal(adv.noAdviceText([pa("h", "Airco", "Niet verschuifbaar.")], [{ id: "h", usage: "variable" }]), "");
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

// ---------- the tile (A1–A5) ----------

const appliance = (over = {}) => ({ id: "w1", name: "Wasmachine", type: "washer", usage: "cycle", status: "auto", learning: "on",
  confidence: "high", source: { device_id: "skt1", device_name: "Wasmachine", shared: false }, summary: {}, progress: null, ...over });
const answer = (profiles, over = {}) => ({ timezone: tz, now: iso("2026-06-10T10:00:00+02:00"), valid_until: iso("2026-06-10T10:15:00+02:00"), profiles, ...over });
const okProfile = (days, over = {}) => ({ profile: { id: "w1", name: "Wasmachine", duration_min: 105 }, status: "ok", energy: { kind: "measured", kwh_per_run: 0.55 }, days, ...over });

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
  A2: { result: answer([{ profile: { id: "w1", name: "Wasdroger" }, status: "insufficient_data", reason: "in opbouw", days: [] }]),
    appliances: { appliances: [appliance({ name: "Wasdroger", status: "learning", progress: { usable: 3, needed: 5, unit: "cycli" } }),
      appliance({ id: "a1", name: "Airco", usage: "variable", status: "learning", progress: { usable: 9, needed: 14, unit: "dagen" } })] }, error: null },
  A3: { result: answer([okProfile([{ ...final, day: "2026-06-11", reference_kind: "usual", saving_range: { min: 0.16, max: 0.27 } }], { usual: { start: "09:00", end: "10:45", weekday: 5 } }),
    okProfile([{ ...final }], { profile: { id: "d1", name: "Vaatwasser" }, energy: { kind: "manual", kwh_per_run: 1.1 } })]),
    appliances: { appliances: [appliance(), appliance({ id: "d1", name: "Vaatwasser", source: null, status: "manual" })] }, error: null },
  A4: { result: answer([okProfile([{ ...final, shift_advised: false, saving_eur: 0.01 }, { ...final, day: "2026-06-11", shift_advised: false, saving_eur: 0 }])]),
    appliances: { appliances: [appliance()] }, error: null },
  A5: { result: answer([okProfile([{ ...final, shift_advised: false }, { day: "2026-06-11", reason: "not_decided", best: null }])]),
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
    const m = tileModel(st, now, () => null);
    const { text, node } = drawTile(m);
    assert.doesNotMatch(text, /null|undefined|NaN/);
    const links = node.all().filter((e) => e.tagName === "A" && e.textContent === "Details en instellingen");
    assert.equal(links.length, 1, "one link");
    assert.equal(links[0].getAttribute("href"), "#/advies");
    assert.equal(links[0].parentNode.className, "advice-tile-acts", "the link has its own line, not glued to a text");
  });
}

test("tile A1: empty, with the primary action to add an appliance", () => {
  const m = tileModel(STATES.A1, now);
  assert.equal(m.state, "A1");
  const { node } = drawTile(m);
  assert.ok(node.all().some((e) => e.tagName === "A" && e.textContent === "Apparaat toevoegen"));
});

test("tile A2: learning counts usable observations, never a percentage", () => {
  const m = tileModel(STATES.A2, now);
  assert.equal(m.state, "A2");
  assert.match(m.sub, /2 profielen in opbouw · Wasdroger: 3 van minstens 5 bruikbare cycli · Airco: 9 van minstens 14 dagen gemeten/);
  assert.doesNotMatch(m.sub, /%/);
});

test("tile A3: one line per firm advice with day, window, saving and why", () => {
  const m = tileModel(STATES.A3, now);
  assert.equal(m.state, "A3");
  assert.equal(m.lines.length, 2);
  assert.equal(m.lines[0].when, "morgen");
  assert.match(m.lines[0].saving, /ca\. €\s0,18 \(€\s0,16–0,27\) goedkoper/);
  assert.match(m.lines[0].hint, /Je start meestal za 09:00/);
  assert.equal(m.lines[1].when, "vandaag");
  assert.match(m.lines[1].hint, /Handmatig profiel \(aanname 1,1 kWh\)/);
  assert.equal(m.add, false, "the add action only in the empty state");
});

test("tile A4 and A5: no shift needed, or no prices for tomorrow yet", () => {
  assert.equal(tileModel(STATES.A4, now).state, "A4");
  assert.match(tileModel(STATES.A4, now).sub, /1 apparaat gevolgd/);
  const m = tileModel(STATES.A5, now);
  assert.equal(m.state, "A5");
  assert.match(m.sub, /prijzen voor morgen zijn nog niet bekend/);
});

test("tile: a stale advice offers no window, and an offline meter is said", () => {
  const m = tileModel(STATES.stale, now, (id) => (id === "skt1" ? { status: "offline", last_seen: iso("2026-06-10T08:00:00+02:00") } : null));
  assert.equal(m.state, "stale");
  assert.equal(m.lines.length, 0);
  assert.match(m.notes[0], /^Wasmachine: geen metingen sinds 08:00 — de meter is offline\.$/);
  const socket = tileModel(STATES.stale, now, (id) => (id === "skt1" ? { kind: "socket", status: "offline" } : null));
  assert.equal(socket.notes[0], "Wasmachine: de stekker is offline.");
});

test("tile: a best run that is only a scenario or provisional is not 'geen verschuiving nodig'", () => {
  const st = (over) => ({ ...STATES.A4, result: answer([okProfile([{ ...final, shift_advised: false, ...over }])]) });
  const scenario = tileModel(st({ conditional: true }), now);
  assert.equal(scenario.title, "Nog geen zeker advies");
  assert.match(scenario.sub, /scenario/);
  const provisional = tileModel(st({ provisional: true }), now);
  assert.equal(provisional.title, "Nog geen zeker advies");
  assert.match(provisional.sub, /voorlopig/);
  assert.equal(tileModel(STATES.A4, now).title, "Geen verschuiving nodig");
});

test("a day without a reference still reads, and an absent reference_kind is direct starten", () => {
  const line = dayLine({ ...final, reference: null, reference_kind: null }, tz, today, ctx);
  assert.equal(line.tone, "good");
  assert.doesNotMatch(line.text, /null|undefined|NaN/);
  assert.equal(costText({ ...final, reference: null }), "");
  assert.match(costText({ ...final, reference_kind: undefined }), /referentie: direct starten/);
});

test("R3: the advised run shows the whole planned window, never a shortened duration", () => {
  const best = (min) => ({ start: iso("2026-06-10T13:00:00+02:00"), end: new Date(Date.parse("2026-06-10T13:00:00+02:00") + min * 60000).toISOString() });
  assert.equal(adv.runLengthText(130, best(135)), "duurt tot ca. 2u 15m (ruim genomen)", "130 minutes planned as 9 quarters");
  assert.equal(adv.runLengthText(120, best(120)), "2u 00m", "a whole number of quarters needs no note");
  assert.equal(adv.runLengthText(null, best(135)), "duurt tot ca. 2u 15m (ruim genomen)");
  assert.equal(adv.runLengthText(130, null), "2u 10m");
});

test("R4: a profile analysed again counts as learning on the tile and says so", () => {
  const appliances = { appliances: [appliance({ name: "Wasmachine", status: "relearning", progress: null })] };
  const result = answer([{ profile: { id: "w1", name: "Wasmachine" }, status: "insufficient_data", reason: "het profiel wordt opnieuw geanalyseerd na een wijziging", days: [] }]);
  const m = tileModel({ result, appliances, error: null }, Date.parse("2026-06-10T10:00:00+02:00"), () => null);
  assert.equal(m.state, "A2");
  assert.match(m.sub, /Wasmachine: wordt opnieuw geanalyseerd/);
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
