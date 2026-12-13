// Tests for Klimaatadvies (#181 K9, climateadvice.js): the climate[] entries of
// GET /api/advice in words, a table and the tile lines. R4: amounts of a
// strategy are "verwacht", never "bespaard"; the conservative scenario is a
// scenario, never a chance (no percentages); a stale forecast gives no advice.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const CA = await import("../static/climateadvice.js");

const tz = "Europe/Amsterdam";
const BAD = /null|undefined|NaN|\[object/;
const now = Date.parse("2026-12-13T18:00:00+01:00");
// Intl writes "€ 0,15" with a no-break space
const plain = (v) => JSON.parse(JSON.stringify(v ?? null).replace(/ /g, " "));
const eq = (a, b, m) => assert.equal(plain(a), b, m);
const deq = (a, b, m) => assert.deepEqual(plain(a), b, m);
const text = (nodes) => [].concat(nodes).map((n) => (typeof n === "string" ? n : n.textContent)).join(" ").replace(/ /g, " ");

// a path of 4 quarter hours from 06:00 to 07:00 tomorrow
const ends = ["06:15", "06:30", "06:45", "07:00"].map((t) => "2026-12-14T" + t + ":00+01:00");
const path = (m, c, f) => ({ ends, median: m, conservative: c, favourable: f, kwh: [0.2, 0.2, 0.1, 0] });
const sc = (m, c, f = m) => ({ median: m, conservative: c, favourable: f });
const reference = { name: "reference", label: "Referentie: op tijd voor 07:00", source: "airco:ac1", mode: "heat",
  start: "2026-12-14T04:15:00+01:00", act_at: "2026-12-14T04:15:00+01:00", compared: true, gate: "none", intervals: [],
  at_target_c: sc(19, 18.4), end_c: sc(19, 18.6), min_c: sc(16, 15.5), reaches_median: true, reaches_conservative: false,
  settled_kwh: sc(0, 0), expected_kwh: sc(2.19, 2.4), expected_cost: sc(0.73, 0.8), expected_advantage: sc(null, null, null),
  conditional: false, netted: false, kwh_start: ends[0], kwh: [], path: path([17, 17.8, 18.5, 19], [16.8, 17.4, 18, 18.4], [17.2, 18.1, 18.8, 19.3]) };
const advice = { ...reference, name: "earlier", label: "Eerder starten", start: "2026-12-14T02:45:00+01:00", act_at: "2026-12-14T02:45:00+01:00", gate: "firm",
  at_target_c: sc(19, 19), reaches_conservative: true, expected_kwh: sc(2.38, 2.5), expected_cost: sc(0.58, 0.69), expected_advantage: sc(0.15, 0.11, 0.18),
  path: path([18.6, 18.8, 19, 19.1], [18.2, 18.5, 18.8, 19], [18.9, 19.1, 19.2, 19.3]) };
const cv = { name: "cv", label: "CV in plaats van airco", source: "cv:", mode: "heat", compared: false, gate: "none",
  reason: "CV niet gemeten: alleen achtergrondwarmte; geen vergelijking met de CV.", intervals: [], kwh: [],
  at_target_c: sc(null, null), end_c: sc(null, null), min_c: sc(null, null), settled_kwh: sc(null, null), expected_kwh: sc(null, null), expected_cost: sc(null, null), expected_advantage: sc(null, null) };
const prices = ["06:00", "06:15", "06:30", "06:45"].map((t, i) => ({ start: "2026-12-14T" + t + ":00+01:00", eur_per_kwh: [0.4, 0.48, null, 0.5][i] }));
const base = {
  zone_id: "z1", zone: "Zolderkamer", reason_code: "", reason: "", valid_until: "2026-12-13T23:00:00+01:00", notify: false,
  forecast_id: 3, advice_forecast_id: 4, weather: { revision: 7, issued_at: "2026-12-13T17:48:00+01:00", source: "open-meteo" }, weather_fresh: true,
  outdoor_source: "forecast", profile_revision: 7, price_revision: "abc", target: { at: "2026-12-14T07:00:00+01:00", until: "2026-12-14T22:30:00+01:00", target_c: 19 },
  band_c: 0.5, window_from: "2026-12-13T18:00:00+01:00", window_to: "2026-12-14T22:30:00+01:00",
  prognosis: { available: true, path: reference.path, show: [true, true, false, true],
    at_target: { at: "2026-12-14T07:00:00+01:00", median: 19, conservative: 18.4, favourable: 19.3 },
    warm_up: { minutes: 165, from_c: 16.2, to_c: 19, source: "airco:ac1", episodes: 9 }, expected_kwh: 2.19, expected_cost: 0.73, conditional: false },
  reference, advice: null, alternatives: [], prices, explanation: ["Opwarmen met de airco: +1,2 °C per uur (9 keer gemeten).", "Gas: niet in dit advies."],
  learning: { status: "ready", progress: [], counts: { passive: 11, heat: 9, cool: 0 } },
};
const firm = { ...base, gate: "firm", advice, alternatives: [advice, cv] };
const prognosisOnly = { ...base, gate: "none", reason_code: "no_advantage", reason: "Geen besparingsadvies: eerder of later verwarmen levert in het conservatieve scenario minder op dan € 0,10. Je eigen schema is al (bijna) het goedkoopst.", alternatives: [cv] };
const stale = { ...base, gate: "none", reason_code: "forecast_stale", reason: "Weersverwachting niet actueel: zonder actuele verwachting geen klimaatadvies.", weather_fresh: false,
  weather: { revision: 6, issued_at: "2026-12-13T13:00:00+01:00", source: "open-meteo" } };
const learning = { ...base, zone_id: "z2", zone: "Kamer 2", gate: "none", reason_code: "no_prognosis", reason: "Nog te weinig afkoelperioden geleerd voor een verwachting.",
  prognosis: { available: false, reason: "x", path: null, show: [], at_target: null, warm_up: null, expected_kwh: null, expected_cost: null, conditional: false },
  reference: null, prices: [], explanation: [], learning: { status: "building", progress: [{ field: "k", seen: 2, needed: 5 }, { field: "radiator:r1/heat/rise_60", seen: 3, needed: 5 }], counts: { passive: 2, heat: 3, cool: 0 } } };

test("states: an advice, a prognosis without saving advice, a stale forecast, learning", () => {
  eq(CA.entryState(firm), "advice");
  eq(CA.entryState({ ...firm, gate: "indicative" }), "advice");
  eq(CA.entryState(prognosisOnly), "prognosis");
  eq(CA.entryState(stale), "stale");
  eq(CA.entryState(learning), "learning");
  eq(CA.entryState({ ...learning, learning: { ...learning.learning, status: "ready" } }), "none");
  eq(CA.entryState(null), "none");
});

test("an advice: what to do, the expected advantage as a scenario, validity and risk", () => {
  const head = CA.adviceHead(firm, tz, now);
  eq(head.kicker, "Advies voor morgen · geldig tot vandaag 23:00 (of tot een nieuwe verwachting of prijs)");
  eq(head.title, "Airco morgen 02:45 aanzetten in plaats van 04:15");
  eq(head.sub, "Doel 19 °C om 07:00 · het advies haalt het doel ook in het conservatieve scenario (trage opwarming, kouder weer)");
  eq(head.amount, "€ 0,15 verwacht voordeel · conservatief scenario (trage opwarming, kouder weer) € 0,11");
  deq(head.chip, ["Advies", "ok"]);
  eq(CA.riskText(firm), "Risico: laag · ook in het conservatieve scenario (trage opwarming, kouder weer) op tijd warm");
  assert.match(CA.riskText({ ...firm, advice: { ...advice, reaches_conservative: false } }), /^Risico: middel/);
  eq(CA.forecastAgeText(firm, tz, now), "Verwachting 12 min oud");
  const ind = CA.adviceHead({ ...firm, gate: "indicative", reason: "Indicatief: de zone is gekoppeld aan een andere zone, daarom geen stellig advies." }, tz, now);
  deq(ind.chip, ["Indicatief", "learn"]);
  assert.match(ind.sub, /gekoppeld/);
});

test("strategies: reference, advice and alternatives as rows; one not compared says why", () => {
  const many = { ...firm, alternatives: [...firm.alternatives,
    { ...firm.alternatives.find((a) => a.name !== firm.advice.name), start: "2026-12-14T05:30:00+01:00", expected_advantage: { median: -0.5, conservative: -0.6 } }] };
  assert.equal(CA.strategies(many).length, CA.strategies(firm).length, "one row per kind of strategy: its best start");
  assert.equal(CA.strategies(many, { all: true }).length, CA.strategies(firm).length + 1);
  const rows = CA.strategies(firm).map((st) => CA.strategyRow(firm, st, tz, now));
  eq(rows.length, 3, "the advice is not listed twice");
  deq(rows[0], ["Referentie: op tijd voor 07:00", "04:15", "2,19 kWh", "verwacht € 0,73 (conservatief € 0,80)", "19,0 °C (conservatief 18,4)"]);
  deq(rows[1], ["Advies: eerder starten", "02:45", "2,38 kWh", "verwacht € 0,58 (conservatief € 0,69)", "19,0 °C (conservatief 19,0)"]);
  deq(rows[2], ["CV in plaats van airco", "—", "niet vergeleken", "CV niet gemeten: alleen achtergrondwarmte; geen vergelijking met de CV.", "—"]);
});

test("no saving advice, but a prognosis: the key figures, unknowns with their reason", () => {
  const head = CA.adviceHead(prognosisOnly, tz, now);
  eq(head.title, "Geen besparingsadvies, wel prognose");
  eq(head.amount, "19,0 °C verwacht om 07:00 · conservatief 18,4 °C");
  const k = CA.prognosisKpis(prognosisOnly, tz, now);
  deq(k.map((x) => x.value), ["19,0 °C", "±2 u 45 min", "2,19 kWh", "€ 0,73"]);
  eq(k[1].hint, "van 16,2 naar 19,0 °C · 9 opwarmmomenten");
  const unknown = CA.prognosisKpis({ ...prognosisOnly, prognosis: { ...prognosisOnly.prognosis, at_target: null, at_target_reason: "Onbekend: het model is hier niet beter dan een eenvoudige voorspelling (gelijk blijven).",
    expected_kwh: null, energy_reason: "Onbekend: de energie van de bron wordt niet gemeten of is nog niet geleerd.", expected_cost: null, cost_reason: "Onbekend zonder energie." } }, tz, now);
  deq(unknown.map((x) => x.value), ["onbekend", "±2 u 45 min", "onbekend", "onbekend"]);
  assert.match(unknown[0].hint, /niet beter dan een eenvoudige voorspelling/);
  for (const x of [...k, ...unknown]) assert.doesNotMatch(x.value + x.hint, BAD);
});

test("the chart's series hides the model where it may not be shown; the hour table and prices", () => {
  const s = CA.chartSeries(firm);
  eq(s.length, 4);
  eq(s[2].ref, null, "show[2] is false");
  eq(s[3].adv, 19.1);
  deq(CA.hourPrices(firm).map((p) => p.v), [(0.4 + 0.48 + 0.5) / 3], "an unknown quarter is left out of the mean, never 0");
  deq(CA.hourRows(firm, tz), [["06:00", "€ 0,46/kWh", "17,0 °C", "18,6 °C"]]);
  deq(CA.chartSeries(learning), []);
});

test("cards: drawn without null, never saved, never a percentage", () => {
  for (const e of [firm, { ...firm, gate: "indicative" }, prognosisOnly, stale, learning]) {
    const t = text(CA.adviceCard(e, { now, tz }));
    assert.doesNotMatch(t, BAD, e.reason_code);
    assert.doesNotMatch(t, /bespaard|besparing gerealiseerd/i);
    assert.doesNotMatch(t, /\d\s?%/);
  }
  const t = text(CA.adviceCard(stale, { now, tz }));
  assert.match(t, /Weersverwachting niet actueel · opgehaald 5 u geleden/);
  assert.doesNotMatch(t, /verwacht voordeel/);
  const l = text(CA.adviceCard(learning, { now, tz }));
  assert.match(l, /2 van minstens 5 afkoelperioden zonder verwarming · 3 van minstens 5 opwarmmomenten met de radiator gezien/);
});

test("tile lines: an advice and a prognosis per zone; learning and a stale forecast as one note", () => {
  const r = CA.tileLines({ timezone: tz, climate: [firm, { ...prognosisOnly, zone_id: "z3", zone: "Kamer 2" }] }, now);
  deq(r.lines[0], { name: "Zolderkamer", text: "airco morgen 02:45 aanzetten · 19 °C om 07:00 verwacht · ca. € 0,15 verwacht voordeel", hint: "Conservatief scenario € 0,11 · betrouwbaarheid redelijk" });
  deq(r.lines[1], { name: "Kamer 2", text: "geen besparingsadvies · 19 °C om 07:00 verwacht 19,0 °C · opwarmen ±2 u 45 min", hint: "Prognose · verwacht 2,19 kWh, ca. € 0,73 · betrouwbaarheid redelijk" });
  const reach = CA.tileLines({ timezone: tz, climate: [{ ...prognosisOnly, prognosis: { ...prognosisOnly.prognosis, at_target: { ...prognosisOnly.prognosis.at_target, conservative: 18.8 } } }] }, now);
  assert.match(reach.lines[0].text, /19 °C om 07:00 haalbaar met je eigen schema/);
  const n = CA.tileLines({ timezone: tz, climate: [stale, learning] }, now);
  deq(n.lines, []);
  eq(n.notes[0], "Weersverwachting niet actueel · opgehaald 5 u geleden. Zonder actuele verwachting geven we geen klimaatadvies; de andere adviezen blijven geldig.");
  assert.match(n.notes[1], /^HEW leert hoe snel je woning opwarmt en afkoelt\. Kamer 2: 2 van minstens 5/);
  deq(CA.tileLines({}, now), { lines: [], notes: [] });
  for (const x of [...r.lines, ...n.notes.map((t) => ({ text: t }))]) assert.doesNotMatch(JSON.stringify(x), /null|undefined|NaN|bespaard/);
});

test("where the core hides the temperature: no inside line, the reason in the inside panel, outside and price stay", () => {
  const hidden = { ...prognosisOnly, prognosis: { ...prognosisOnly.prognosis, at_target: null, at_target_reason: "Onbekend: het model is hier niet beter dan een eenvoudige voorspelling (gelijk blijven).",
    show: (prognosisOnly.prognosis.show || prognosisOnly.reference.path.ends.map(() => true)).map(() => false) },
    reference: { ...prognosisOnly.reference, at_target_c: { median: null, conservative: null, favourable: null } } };
  const weatherHours = [{ valid_at: prognosisOnly.reference.path.ends[0], temp_c: 3.2 }];
  const d = CA.chartPanels(hidden, { weatherHours, now });
  assert.equal(d.shown, false);
  assert.match(d.reason, /niet beter dan een eenvoudige voorspelling/);
  assert.equal(d.outdoor.length, 1, "the outside panel stays");
  assert.ok(d.price.other.length + d.price.reference.length > 0, "the price panel stays");
  assert.equal(CA.strategyRow(hidden, hidden.reference, tz, now)[4], "onbekend", "the core's null is shown as onbekend");
  assert.equal(CA.chartPanels(prognosisOnly, { now }).shown, true);
});

test("signed prices by who heats; the gas price or why it is not there; comfort band, night minimum and measured", () => {
  const e = { ...firm, prices: [{ start: firm.reference.kwh_start, eur_per_kwh: -0.05 }, { start: new Date(Date.parse(firm.reference.kwh_start) + 900e3).toISOString(), eur_per_kwh: null }] };
  const view = { config: { sources: [{ kind: "airco", device_id: "ac1" }, { kind: "cv", device_id: "" }], comfort: { night_min_c: 15, band_c: 0.5 } },
    indoor: { value: 18.2, at: new Date(now).toISOString(), origin: "external", class: "room", device: "t1", representative: true } };
  const d = CA.chartPanels(e, { view, now });
  const all = [...d.price.other, ...d.price.reference, ...d.price.advice];
  assert.ok(all.some((p) => p.v === -0.05), "a negative price is kept, signed");
  assert.ok(all.some((p) => p.v === null), "an unknown price stays unknown (never 0)");
  assert.match(d.gasNote, /^Gasprijs: niet in deze grafiek/);
  assert.equal(d.night[0].v, 15);
  assert.equal(d.comfort[0].lo, e.target.target_c - e.band_c);
  assert.equal(d.measured[1].v, 18.2);
  assert.equal(CA.chartPanels(e, { view: { config: { sources: [{ kind: "airco", device_id: "ac1" }] } }, now }).gasNote, "", "no CV: no gas line to explain");
});

test("the gateway's new fields: a failed climate advice, a conditional cost, energy on your own value, return air", () => {
  const failed = CA.tileLines({ timezone: tz, climate: [], climate_status: "error", climate_reason: "Het klimaatadvies kon niet worden berekend." }, now);
  assert.deepEqual(failed.notes, ["Het klimaatadvies kon niet worden berekend."]);
  const cond = { ...firm, gate: "firm", reason_code: "conditional", advice: { ...firm.advice, conditional: true } };
  const head = CA.adviceHead(cond, tz, now);
  assert.deepEqual(head.chip, CA.GATE.indicative, "a conditional cost is never shown as firm");
  assert.match(plain(head.sub), /Scenario, geen zeker advies: de kosten hangen af van teruglevering/);
  const own = { ...prognosisOnly, prognosis: { ...prognosisOnly.prognosis, energy_origin: "manual" }, reference: { ...prognosisOnly.reference, energy_origin: "pinned" } };
  const k = CA.prognosisKpis(own, tz, now);
  assert.match(k[2].hint, /op basis van jouw aanname/);
  assert.match(k[3].hint, /op basis van jouw aanname/);
  assert.match(CA.strategyRow(own, own.reference, tz, now)[2], /op basis van jouw aanname/);
  assert.doesNotMatch(CA.strategyRow(firm, firm.reference, tz, now)[2], /aanname/, "learned energy is not marked");
  const returnAir = { config: { id: "z1", name: "Woonkamer", sources: [] }, sensor: { class: "return_air" } };
  assert.equal(CA.entryState(prognosisOnly, returnAir), "unrepresentative");
  const rh = CA.adviceHead(prognosisOnly, tz, now, [], [], returnAir);
  assert.equal(rh.title, "Geen klimaatadvies mogelijk");
  assert.deepEqual(rh.chip, ["Sensor niet representatief", "warn"]);
});

test("the reliability of the profile, as on the profile page", () => {
  assert.equal(CA.reliabilityText({ status: "ready", progress: [] }), "Betrouwbaarheid redelijk");
  assert.equal(CA.reliabilityText({ status: "ready", progress: [{ field: "k", seen: 0, needed: 5 }] }), "Betrouwbaarheid: jouw aannames");
  assert.equal(CA.reliabilityText({ status: "building", progress: [] }), "");
});

test("review 2: the gateway's sensor judgement for section and tile, reliability tone, unknown cost of a strategy", () => {
  const sensorEntry = { zone_id: "z9", zone: "Woonkamer", gate: "none", reason_code: "sensor", reason: "De sensor van deze zone is niet representatief.",
    sensor: { class: "return_air", representative: false }, learning: { status: "building", progress: [] } };
  assert.equal(CA.entryState(sensorEntry), "unrepresentative", "never learning");
  assert.equal(CA.entryState({ ...sensorEntry, reason_code: "no_prognosis" }), "unrepresentative", "the sensor field alone is enough");
  assert.notEqual(CA.entryState({ ...prognosisOnly, sensor: { class: "", representative: false } }), "unrepresentative", "not judged yet is not unrepresentative");
  const head = CA.adviceHead(sensorEntry, tz, now);
  assert.equal(head.title, "Geen klimaatadvies mogelijk");
  assert.deepEqual(head.chip, ["Sensor niet representatief", "warn"]);
  const tl = CA.tileLines({ timezone: tz, climate: [sensorEntry] }, now);
  assert.deepEqual(tl.lines, [{ name: "Woonkamer", text: "Geen klimaatadvies mogelijk · Sensor niet representatief", hint: "" }]);
  assert.equal(tl.notes.some((n) => /leert/.test(n)), false);
  assert.equal(CA.reliabilityTone("Betrouwbaarheid: jouw aannames"), "muted");
  assert.equal(CA.reliabilityTone("Betrouwbaarheid redelijk"), "ok");
  const st = { ...prognosisOnly.reference, compared: true, expected_kwh: { median: null }, expected_cost: { median: null } };
  const row = CA.strategyRow(prognosisOnly, st, tz, now);
  assert.equal(row[2], "onbekend");
  assert.equal(row[3], "onbekend");
});

test("review 2: energy and cost from the core beside a hidden curve, with its reasons as given", () => {
  const e = { ...prognosisOnly, prognosis: { ...prognosisOnly.prognosis, show: (prognosisOnly.prognosis.show || []).map(() => false), at_target: null,
    at_target_reason: "Onbekend: het model is hier niet beter dan een eenvoudige voorspelling.", expected_kwh: null, energy_reason: "Onbekend: de naloop van de airco is nog niet bekend.",
    expected_cost: null, cost_reason: "Onbekend zonder energie." } };
  const k = CA.prognosisKpis(e, tz, now);
  assert.equal(k[2].hint, "Onbekend: de naloop van de airco is nog niet bekend.");
  assert.equal(k[3].hint, "Onbekend zonder energie.");
  const shown = { ...e, prognosis: { ...e.prognosis, expected_kwh: 1.2, expected_cost: 0.4 } };
  const k2 = CA.prognosisKpis(shown, tz, now);
  assert.equal(k2[2].value, "1,2 kWh", "energy stays known where the curve is hidden");
  assert.match(k2[3].value, /0,40/);
});
