// Tests for the text the user reads on the energy advice: days, windows,
// provisional and conditional wording, staleness, price source, measured
// energy with its coverage, and the form payload.
import { test } from "node:test";
import assert from "node:assert/strict";

// The advice view imports the unsaved-changes guard, which registers a window
// listener at load; the pure functions do not use the window.
globalThis.window ??= { addEventListener() {}, removeEventListener() {} };
const adv = await import("../static/advice.js");
const { clockText, dayLine, energyText, priceText, heatingText, tileLines, dayKey, span, isCurrent, profilePayload, freshnessText, assumptionText } = adv;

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

test("the dashboard tile shows one line per profile, the first day with a run", () => {
  const res = {
    timezone: tz, now: iso("2026-06-10T10:00:00+02:00"),
    profiles: [{ profile: { name: "Wasmachine" }, days: [
      { day: "2026-06-10", reason: "not_decided", best: null },
      { ...final, day: "2026-06-11" },
    ] }],
  };
  const lines = tileLines(res, tz, dayKey(res.now, tz), ctx);
  assert.equal(lines[0].name, "Wasmachine");
  assert.equal(lines[0].tone, "good");
});

test("the form payload keeps the profile id, trims the name and drops empty optional fields", () => {
  const p = profilePayload({ id: "ab12", name: "  Wasmachine ", device_id: "", duration_min: "90", power_kw: "1.2", energy_kwh: "",
    from: "07:00", until: "23:00", quiet_from: "", quiet_until: "", deadline: "18:00", min_saving_eur: "", notify: true });
  assert.deepEqual(p, { id: "ab12", name: "Wasmachine", device_id: "", duration_min: 90, notify: true, power_kw: 1.2, from: "07:00", until: "23:00", deadline: "18:00" });
});

test("a linked profile sends no manual energy", () => {
  const p = profilePayload({ id: "", name: "Droger", device_id: "skt1", duration_min: "120", power_kw: "2", energy_kwh: "1" });
  assert.equal(p.device_id, "skt1");
  assert.equal("power_kw" in p, false);
  assert.equal("energy_kwh" in p, false);
});
