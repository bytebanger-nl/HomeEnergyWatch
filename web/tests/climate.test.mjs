// Tests for the climate screens of Energieadvies (#181 K9, climate.js): the
// zones with their sensor and sources, the thermal profile (values with
// origin, confidence and spread, pinning and manual values), the model and
// learning quality (R4: "verwacht", never "bespaard"; "gerealiseerd" only
// where the advice was carried out and measured), the comfort checks and the
// Klimaatadvies head. Drawn on the small fake DOM, so a null, undefined or NaN
// in the text fails.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const C = await import("../static/climate.js");
const CA = await import("../static/climateadvice.js");

const tz = "Europe/Amsterdam";
const BAD = /null|undefined|NaN|\[object/;
const text = (nodes) => [].concat(nodes).map((n) => (typeof n === "string" ? n : n.textContent)).join(" ");
const rowText = (row) => row.map((c) => (typeof c === "string" ? c : c.textContent)).join(" | ");

const devices = [
  { id: "ac1", name: "Airco zolder", plugin: "Airco", kind: "airco", room_sensor: false, link_sensor: true, sensor: "t1", sensor_class: "room", has_room: true, meter: "m1" },
  { id: "t1", name: "Zolder (tado)", plugin: "tado", kind: "cv", room_sensor: true, link_sensor: false, sensor_class: "room", has_room: true },
  { id: "rad", name: "Radiator kamer 2", plugin: "Tuya", kind: "radiator", room_sensor: false, link_sensor: true, sensor_class: "in_device", has_room: true },
  { id: "ac2", name: "Airco kamer 3", plugin: "Airco", kind: "airco", room_sensor: false, link_sensor: true, sensor_class: "return_air", has_room: true },
];
const comfort = { schedule: [{ days: [1, 2, 3, 4, 5], at: "07:00", target_c: 19 }, { days: [6, 7], at: "08:30", target_c: 19.5 }],
  band_c: 0.5, night_min_c: 15, cool_max_c: null, away: [], flex: { earlier_min: 120, later_min: 0 }, notify: false };
const zone = (id, name, sensor, sources, o = {}) => ({
  config: { id, name, sensor, sources, comfort, coupled_with: [], manual: {}, pinned: [], learning: "on", location: "knmi:260", ...o.config },
  revision: 3, learn_epoch: 0, learn_from: "2026-10-01T00:00:00Z", sensors: [{ device_id: sensor, from: "2026-10-01T00:00:00Z" }],
  status: "ready", profile_revision: 7, analysed_at: "2026-12-13T13:05:00Z", analysed_to: "2026-12-13T11:00:00Z",
  sensor: { device: sensor, class: devices.find((d) => d.id === sensor).sensor_class, representative: sensor !== "ac2" },
  counts: { passive: 11, heat: 9, cool: 0 }, progress: [], ...o,
});
const zolder = zone("z1", "Zolderkamer", "ac1", [{ kind: "airco", device_id: "ac1" }, { kind: "cv", device_id: "" }]);
const kamer2 = zone("z2", "Kamer 2", "rad", [{ kind: "radiator", device_id: "rad" }], { status: "building", counts: { passive: 2, heat: 3, cool: 0 },
  progress: [{ field: "k", seen: 2, needed: 5 }, { field: "radiator:rad/heat/rise_60", seen: 3, needed: 5 }] });
const zones = [zolder, kamer2];

const fld = (key, value, o = {}) => ({ key, value, unit: "", origin: value == null ? "unknown" : "measured", confidence: value == null ? "none" : "medium",
  sample: 9, period: { from: "2026-11-01T00:00:00Z", to: "2026-12-12T00:00:00Z" }, spread: value == null ? null : { p10: value * 0.75, p90: value * 1.25 },
  updated_at: null, candidate: null, pinned: false, ...o });
const profile = {
  epoch: 1, learn_epoch: 0, config_revision: 3, analysed_at: "2026-12-13T14:05:00+01:00", location: "knmi:260",
  sensor: { device: "ac1", class: "room", representative: true },
  k: fld("k", 0.03, { sample: 11, spread: { p10: 0.02, p90: 0.04 } }),
  cv_unknown: true,
  sources: [
    { source: { kind: "airco", device_id: "ac1" }, key: "airco:ac1", mode: "heat", episodes: 9,
      fields: [fld("airco:ac1/heat/rise_30", 0.7), fld("airco:ac1/heat/rise_60", 1.2, { spread: { p10: 0.9, p90: 1.5 } }), fld("airco:ac1/heat/rise_120", 2.1),
        fld("airco:ac1/heat/afterrun", null, { sample: 2, candidate: { value: 0.2, origin: "measured", confidence: "low" } }),
        fld("airco:ac1/heat/kwh_per_c", 0.5), fld("airco:ac1/heat/kwh_per_h", 0.6)],
      by_outdoor: [], by_gap: [], kwh_shape: null, capability: { response: "medium", energy: "metered", cost: "run", prognosis: true } },
    { source: { kind: "airco", device_id: "ac1" }, key: "airco:ac1", mode: "cool", episodes: 0,
      fields: [fld("airco:ac1/cool/rise_60", null, { sample: 0 })], by_outdoor: [], by_gap: [], kwh_shape: null,
      capability: { response: "none", energy: "metered", cost: "run", prognosis: false } },
    { source: { kind: "cv", device_id: "" }, key: "cv:", mode: "heat", episodes: 0,
      fields: [fld("cv:/heat/rise_60", null, { sample: 0 }), fld("cv:/heat/kwh_per_c", null, { sample: 0 })], by_outdoor: [], by_gap: [], kwh_shape: null,
      capability: { response: "none", energy: "unknown", cost: "none", prognosis: false, note: "CV niet gemeten: alleen achtergrondwarmte" } },
  ],
  counts: { passive: 11, heat: 9, cool: 0 }, period: { from: "2026-11-01T00:00:00Z", to: "2026-12-12T23:00:00Z" },
  backtest: { at: "2026-12-13T13:05:00Z", from: "2026-11-15T13:05:00Z", rise: [{ key: "airco:ac1", mode: "heat", n: 8, mae: 0.3, max: 0.61 }],
    passive: { n: 6, mae: 0.4, max: 0.9 },
    horizons: [
      { hours: 1, n: 210, model: 0.2, persistence: 0.2, yesterday: 0.6, coverage: 0.86, scale: 1, show: true },
      { hours: 3, n: 205, model: 0.5, persistence: 0.6, yesterday: 0.6, coverage: 0.86, scale: 1, show: true },
      { hours: 12, n: 150, model: 1.1, persistence: 1.2, yesterday: 0.7, coverage: 0.9, scale: 1, show: false },
      { hours: 24, n: 10, model: null, persistence: null, yesterday: null, coverage: null, scale: 1, show: false },
    ], horizons_at: "2026-12-13T13:05:00Z", outdoor: {}, plan: "state_at_origin" },
  behaviour: [], seasonal: false, coupling_suggested: ["z2"],
};
const episodes = [
  { kind: "passive", source: "", start: "2026-12-12T00:00:00Z", end: "2026-12-12T05:00:00Z", t_start: 19, t_end: 17.6, t_out: 2, kwh: null, quality: "uncertain", epoch: 0, labels: ["cv_unknown"], k: 0.03, hours: 5 },
  { kind: "heat", source: "airco:ac1", start: "2026-12-12T06:00:00Z", end: "2026-12-12T08:00:00Z", t_start: 17.5, t_end: 19.6, t_out: 3, kwh: 1.3, quality: "complete", epoch: 0, rise: [0.7, 1.2, 2.1] },
];
const pv = { ...zolder, profile, episodes };

test("zones: sensor, sources and coupling in words; a sensor that is no room sensor is flagged", () => {
  assert.deepEqual(C.sensorText(zolder, devices), { text: "kamersensor (extern: Zolder (tado))", warn: null });
  assert.deepEqual(C.sensorText(kamer2, devices), { text: "sensor in Radiator kamer 2", warn: ["in apparaat", "warn"] });
  assert.deepEqual(C.sensorText(zone("z3", "Kamer 3", "ac2", []), devices).warn, ["niet representatief", "warn"]);
  assert.equal(C.sourcesText(zolder.config, devices), "Airco · CV (woning, niet gemeten)");
  assert.equal(C.sourcesText({ sources: [{ kind: "airco", device_id: "ac1" }, { kind: "airco", device_id: "ac2" }] }, devices), "Airco “Airco zolder” · Airco “Airco kamer 3”");
  assert.equal(C.sourcesText({ sources: [] }, devices), "geen bronnen");
  assert.equal(C.coupledText({ coupled_with: ["z2"] }, zones), "Kamer 2");
  assert.equal(C.coupledText({ coupled_with: [] }, zones), "—");
});

test("zone state: chip and the evidence still needed, counted, never a percentage", () => {
  assert.deepEqual(C.zoneChip(zolder), ["Redelijk", "ok"]);
  assert.deepEqual(C.zoneChip(kamer2), ["In opbouw", "learn"]);
  assert.deepEqual(C.zoneChip({ status: "paused" }), ["Gepauzeerd", "muted"]);
  assert.deepEqual(C.zoneChip({ status: "ready", progress: [{ field: "k", seen: 0, needed: 5 }] }), ["Eigen waarden", "muted"], "usable only through own values");
  const high = { ...profile, k: { ...profile.k, confidence: "high" }, sources: [{ ...profile.sources[0], fields: profile.sources[0].fields.map((f) => ({ ...f, confidence: "high" })) }] };
  assert.deepEqual(C.zoneChip(zolder, high), ["Hoog", "ok"]);
  assert.equal(C.progressText(kamer2, devices), "2 van minstens 5 afkoelperioden zonder verwarming · 3 van minstens 5 opwarmmomenten met de radiator gezien");
  assert.equal(C.progressText(zolder, devices), "");
  const notes = C.zoneNotes(pv, profile, zones).join(" ");
  assert.match(notes, /CV-warmte wordt niet gemeten/);
  assert.match(notes, /Voorstel: koppel deze zone met Kamer 2/);
  assert.match(C.zoneNotes(kamer2, null, zones).join(" "), /hoogstens redelijk/);
});

test("profile fields: label, value, origin, confidence and spread per value", () => {
  const rows = C.fieldRows(profile);
  assert.equal(rows.length, 1 + 6 + 1 + 2);
  const k = rows[0].f;
  assert.equal(C.fieldLabel(k.key, zolder.config.sources, devices), "Passief afkoelen (k)");
  assert.equal(C.fieldValueText(k), "0,03 per uur");
  assert.equal(C.originLabel(k), "gemeten");
  assert.deepEqual(C.confidenceChip(k), ["Redelijk", "ok"]);
  assert.equal(C.spreadText(k), "0,02–0,04 (11)");
  const r60 = rows[2];
  assert.equal(C.fieldLabel(r60.f.key, zolder.config.sources, devices), "Opwarmen airco na 1 u");
  assert.equal(C.fieldValueText(r60.f), "+1,2 °C");
  assert.equal(C.spreadText(r60.f, r60.sp), "+0,9–+1,5 (9)");
  const after = rows[4];
  assert.equal(C.fieldLabel(after.f.key, zolder.config.sources, devices), "Naloop na uitzetten (airco)");
  assert.equal(C.fieldValueText(after.f), "onbekend");
  assert.equal(C.originLabel(after.f, after.sp), "in opbouw");
  assert.deepEqual(C.confidenceChip(after.f, after.sp), ["In opbouw", "learn"]);
  assert.equal(C.spreadText(after.f, after.sp), "2 van 5");
  assert.equal(C.candidateText(after.f), "geleerd (in opbouw): +0,2 °C");
  const cool = rows[7];
  assert.equal(C.fieldLabel(cool.f.key, zolder.config.sources, devices), "Koelen airco na 1 u");
  assert.equal(C.originLabel(cool.f, cool.sp), "seizoen nog niet gezien");
  const cv = rows[8];
  assert.equal(C.fieldLabel(cv.f.key, zolder.config.sources, devices), "Opwarmen CV na 1 u");
  assert.equal(C.originLabel(cv.f, cv.sp), "niet meetbaar per zone");
  assert.deepEqual(C.confidenceChip(cv.f, cv.sp), ["Geen bron", "warn"]);
  assert.equal(C.fieldLabel(rows[5].f.key, zolder.config.sources, devices), "Energie per °C (airco)");
  assert.equal(C.fieldLabel("airco:ac1/heat/afterrun_kwh", zolder.config.sources, devices), "Energie naloop (airco)");
  assert.equal(C.fieldValueText({ key: "airco:ac1/heat/afterrun_kwh", value: 0.05 }), "0,05 kWh");
  assert.equal(C.manualProblem("airco:ac1/heat/afterrun_kwh", 6), "Kies een waarde van 0 tot 5.");
  assert.equal(C.fieldValueText(rows[5].f), "0,5 kWh per °C");
  for (const { f, sp } of rows) {
    for (const t of [C.fieldValueText(f), C.originLabel(f, sp), C.spreadText(f, sp), C.candidateText(f), C.confidenceChip(f, sp).join(" ")]) assert.doesNotMatch(t, BAD);
  }
});

test("manual values: pinned wins and reads as such; pinning keeps the value within the gateway's limits", () => {
  const manual = { ...fld("k", 0.025), origin: "manual", confidence: "none", pinned: true, candidate: { value: 0.03, origin: "measured", confidence: "medium" } };
  assert.equal(C.originLabel(manual), "handmatig vastgezet");
  assert.deepEqual(C.confidenceChip(manual), ["Aanname", ""]);
  assert.equal(C.spreadText(manual), "jouw waarde");
  assert.equal(C.candidateText(manual), "geleerd: 0,03 per uur");
  const cfg = { ...zolder.config, manual: {}, pinned: [] };
  const pinned = C.withPin(cfg, rows0(), true);
  assert.deepEqual(pinned.manual, { k: 0.03 });
  assert.deepEqual(pinned.pinned, ["k"]);
  const unpinned = C.withPin(pinned, { ...manual, key: "k" }, false);
  assert.deepEqual(unpinned.pinned, []);
  assert.deepEqual(unpinned.manual, { k: 0.03 }, "the manual value stays as an assumption");
  assert.deepEqual(C.withManual(pinned, "k", null).manual, {});
  assert.deepEqual(C.withManual(pinned, "k", null).pinned, []);
  assert.equal(C.pinValue({ key: "airco:ac1/heat/rise_60", value: 12.34 }), 10, "the gateway's limit");
  assert.equal(C.manualProblem("k", 0.8), "Kies een waarde van 0 tot 0,5.");
  assert.equal(C.manualProblem("airco:ac1/heat/rise_60", 1.5), "");
  assert.equal(C.manualProblem("k", null), "Vul een getal in.");
  function rows0() { return C.fieldRows(profile)[0].f; }
});

test("key figures and model quality against the simple prognoses", () => {
  const kpis = C.profileKpis(pv, devices);
  assert.deepEqual(kpis.map((k) => k.label), ["Afkoelen zonder verwarming", "Opwarmen airco, 1e uur", "Energie per °C (airco)", "Modelkwaliteit 3 u"]);
  assert.equal(kpis[0].value, "0,5 °C/u");
  assert.equal(kpis[0].hint, "bij 16 °C verschil · 11 perioden · ±33 %");
  assert.equal(kpis[1].value, "+1,2 °C");
  assert.equal(kpis[1].hint, "9 momenten · +0,9–+1,5");
  assert.equal(kpis[2].value, "0,5 kWh");
  assert.equal(kpis[3].value, "0,5 °C");
  assert.equal(kpis[3].hint, "eenvoudige voorspelling 0,6 °C");
  const empty = C.profileKpis({ ...kamer2, profile: null, episodes: [] }, devices);
  assert.equal(empty[0].value, "onbekend");
  assert.equal(empty.at(-1).value, "nog onbekend");
  for (const k of [...kpis, ...empty]) assert.doesNotMatch(k.value + k.hint, BAD);
  const h = C.horizonRows(profile.backtest).map((r) => r.join(" | "));
  assert.equal(h[0], "1 u | 0,2 °C | 0,2 °C | 0,6 °C | ja (n 210)");
  assert.equal(h[2], "12 u | 1,1 °C | 1,2 °C | 0,7 °C | nee: zelfde uur gisteren is beter");
  assert.equal(h[3], "24 u | — | — | — | nog niet: 10 van 24 toetsmomenten");
  assert.match(C.learnedText(pv, tz, "2026-12-13"), /^Geleerd uit 1 nov – 13 dec · 11 afkoelperioden, 9 keer opwarmen · laatste analyse 14:05 · leren aan$/);
});

const forecast = (o = {}) => ({ id: 1, issued_at: "2026-12-08T17:00:00Z", kind: "prognosis", strategy: "", weather: { revision: 5, issued_at: "2026-12-08T16:00:00Z", source: "open-meteo" },
  profile_revision: 7, price_revision: "abc", plan: [{ at: "2026-12-08T17:00:00Z", on: [] }, { at: "2026-12-09T04:00:00Z", on: [{ source: "airco:ac1", mode: "heat", setpoint: 20 }] }],
  series: {}, expected_kwh: 2.2, expected_cost: 0.71, gate: "ok", gate_reason: "", horizon_end: "2026-12-09T17:00:00Z", outcome: null, ...o });
const outcome = (o = {}) => ({ evaluated_at: "2026-12-09T18:00:00Z", executed: "reference", temp_err: { "1h": 0.1, "3h": -0.2 }, band_hits: { "1h": true, "3h": true },
  target_hit: true, measured_kwh: 2.4, measured_cost: 0.74, coverage: 1, ...o });

test("learning quality (R4): expected stays expected; realised only when the advice was carried out and measured; never saved", () => {
  const zcfg = zolder.config;
  const pending = rowText(C.forecastRow(forecast(), zcfg, devices, tz, "2026-12-13"));
  assert.match(pending, /prognose bij je eigen schema · airco aan wo 9 dec 05:00/);
  assert.match(pending, /nog niet nagerekend/);
  assert.match(pending, /verwacht 2,2 kWh/);
  assert.match(pending, /verwacht €\s0,71/);
  const own = rowText(C.forecastRow(forecast({ outcome: outcome() }), zcfg, devices, tz, "2026-12-13"));
  assert.match(own, /eigen schema/);
  assert.match(own, /1 u \+0,1 °C · 3 u −0,2 °C/);
  assert.match(own, /2,4 kWh gemeten \(verwacht 2,2\)/);
  assert.match(own, /€\s0,74 gemeten/);
  assert.doesNotMatch(own, /gerealiseerd/, "the reference was carried out, not an advice");
  const advised = rowText(C.forecastRow(forecast({ kind: "strategy", strategy: "eerder starten", outcome: outcome({ executed: "advised", measured_cost: 0.6 }) }), zcfg, devices, tz, "2026-12-13"));
  assert.match(advised, /advies \(eerder starten\)/);
  assert.match(advised, /ja, advies gevolgd/);
  assert.match(advised, /€\s0,60 gerealiseerd \(gemeten\)/);
  const notDone = rowText(C.forecastRow(forecast({ kind: "strategy", outcome: outcome({ executed: "other", measured_kwh: null, measured_cost: null }) }), zcfg, devices, tz, "2026-12-13"));
  assert.match(notDone, /verwacht €\s0,71 · niet gemeten/);
  assert.doesNotMatch(notDone, /gerealiseerd/);
  const unknown = rowText(C.forecastRow(forecast({ outcome: outcome({ executed: "unknown", temp_err: {}, target_hit: null, measured_kwh: null, measured_cost: null }), expected_kwh: null, expected_cost: null }), zcfg, devices, tz, "2026-12-13"));
  assert.match(unknown, /geen doel in de horizon/);
  for (const t of [pending, own, advised, notDone, unknown]) {
    assert.doesNotMatch(t, /bespaard|besparing/i);
    assert.doesNotMatch(t, BAD);
  }
});

test("calibration: no percentages before enough prognoses were checked (R2)", () => {
  const q = { evaluated: 12, horizons: [{ hours: 1, n: 12, mae: 0.3, bias: 0.1, coverage: 0.83 }, { hours: 3, n: 12, mae: 0.4, bias: -0.1, coverage: 0.8 }, { hours: 24, n: 0, mae: null, bias: null, coverage: null }],
    target_n: 12, target_hit: 1, calibrated: false, reason: "Nog te weinig beoordeelde verwachtingen (12 van 30)." };
  assert.deepEqual(C.calibrationChip(q), ["Kalibratie: 12 van 30", "learn"]);
  assert.deepEqual(C.calibrationChip({ evaluated: 40, calibrated: true }), ["Gekalibreerd", "ok"]);
  const fs = [forecast({ outcome: outcome() }), forecast({ kind: "strategy", outcome: outcome({ executed: "advised", measured_kwh: 2.4 }), expected_kwh: 2.2 }),
    forecast({ outcome: outcome({ executed: "other", measured_kwh: 9 }) })];
  const k = C.qualityKpis(q, fs);
  assert.equal(k[0].label, "Prognosefout 1 u");
  assert.equal(k[0].value, "0,3 °C");
  assert.equal(k[1].value, "12 van 12");
  assert.equal(k[2].value, "+9 %", "only plans carried out count");
  assert.equal(k[2].hint, "2 uitgevoerde plannen met meter");
  assert.equal(k[3].value, "nog niet");
  const none = C.qualityKpis(null, []);
  assert.deepEqual(none.map((x) => x.value), ["nog onbekend", "nog onbekend", "onbekend", "nog niet"]);
  assert.deepEqual(C.outcomeRows(q)[1], ["3 u", "12", "0,4 °C", "−0,1 °C", "80 %"]);
  assert.deepEqual(C.outcomeRows(q)[2], ["24 u", "0", "—", "—", "—"]);
  const drawn = text(C.kpiRow(k)) + text(C.table(["Horizon", "n"], C.outcomeRows(q)));
  assert.doesNotMatch(drawn, BAD);
  assert.doesNotMatch(drawn, /\d+ ?% kans/);
});

test("comfort: summary, next target and the checks before a save", () => {
  assert.equal(C.daysText([1, 2, 3, 4, 5]), "ma–vr");
  assert.equal(C.daysText([7, 6]), "za–zo");
  assert.equal(C.daysText([1, 3, 5]), "ma, wo, vr");
  assert.equal(C.comfortSummary(comfort), "ma–vr 07:00 19 °C, za–zo 08:30 19,5 °C · ±0,5 °C · nachtminimum 15 °C · tot 2 uur eerder");
  assert.equal(C.comfortSummary({}), "geen schema · ±0,5 °C");
  // Sunday 13 December 2026, 14:00 local: the weekend target passed, the next one is Monday 07:00
  const now = Date.parse("2026-12-13T14:00:00+01:00");
  assert.deepEqual(C.nextTarget(comfort, now, tz), { day: "2026-12-14", at: "07:00", target_c: 19, days: [1, 2, 3, 4, 5] });
  const sat = Date.parse("2026-12-12T06:00:00+01:00");
  assert.equal(C.nextTarget(comfort, sat, tz).at, "08:30");
  const away = { ...comfort, away: [{ from: "2026-12-12T00:00:00+01:00", to: "2026-12-14T00:00:00+01:00" }] };
  assert.equal(C.nextTarget(away, sat, tz).day, "2026-12-14", "no target while away");
  assert.equal(C.nextTarget({ schedule: [] }, sat, tz), null);
  assert.equal(C.comfortProblem(comfort), "");
  assert.match(C.comfortProblem({ ...comfort, schedule: [{ days: [1], at: "7", target_c: 19 }] }), /UU:MM/);
  assert.match(C.comfortProblem({ ...comfort, schedule: [{ days: [1], at: "07:00", target_c: 40 }] }), /tussen 5 en 30/);
  assert.match(C.comfortProblem({ ...comfort, schedule: [{ days: [], at: "07:00", target_c: 19 }] }), /Kies de dagen/);
  assert.match(C.comfortProblem({ ...comfort, schedule: [{ days: [1, 2], at: "07:00", target_c: 19 }, { days: [2], at: "07:00", target_c: 20 }] }), /Twee tijdvakken beginnen op di om 07:00/);
  assert.match(C.comfortProblem({ ...comfort, night_min_c: 2 }), /nachtminimum/);
  assert.match(C.comfortProblem({ ...comfort, cool_max_c: 40 }), /koelen/);
  assert.match(C.comfortProblem({ ...comfort, flex: { earlier_min: 300, later_min: 0 } }, { max_flex_min: 240 }), /hoogstens 4 uur/);
  assert.match(C.comfortProblem({ ...comfort, away: [{ from: "2026-12-14T00:00:00Z", to: "2026-12-13T00:00:00Z" }] }), /afwezigheid/);
  assert.equal(C.fromLocalInput(C.localInput("2026-12-13T13:30:00Z", tz), tz), "2026-12-13T13:30:00.000Z");
  assert.equal(C.minutesText(90), "1 uur 30 min");
});

test("zone editor: the sources a zone can have, and the checks before a save", () => {
  const choices = C.sourceChoices(devices);
  assert.deepEqual(choices.map((s) => s.kind + ":" + s.device_id), ["airco:ac1", "cv:t1", "radiator:rad", "airco:ac2", "cv:"]);
  assert.equal(C.zoneProblem({ name: "", sensor: "ac1", sources: [] }), "Geef de zone een naam van hoogstens 60 tekens.");
  assert.equal(C.zoneProblem({ name: "Zolder", sensor: "", sources: [] }), "Kies de temperatuursensor van de ruimte.");
  assert.match(C.zoneProblem({ name: "Zolder", sensor: "ac1", sources: [{ kind: "cv", device_id: "t1" }, { kind: "cv", device_id: "" }] }), /één bron voor de hele woning/);
  assert.equal(C.zoneProblem({ name: "Zolder", sensor: "ac1", sources: [{ kind: "airco", device_id: "ac1" }] }, { max_sources: 6 }), "");
  const cfg = C.configOf(zolder, { name: "Zolder" });
  assert.deepEqual(Object.keys(cfg).sort(), ["comfort", "coupled_with", "manual", "name", "pinned", "sensor", "sources"]);
  assert.equal(cfg.name, "Zolder");
});

test("a comfort proposal: off periods read uit, with how often it was so", () => {
  const rows = C.proposalRows({ details: [
    { days: [1, 2, 3, 4, 5], at: "07:30", target_c: 20, off: false, seen: 20, share: 0.9 },
    { days: [1, 2, 3, 4, 5], at: "23:00", target_c: 15, off: true, seen: 20, share: 0.75 },
  ] });
  assert.deepEqual(rows, [["ma–vr", "07:30", "20 °C", "op 18 van 20 dagen"], ["ma–vr", "23:00", "uit", "op 15 van 20 dagen"]]);
  assert.deepEqual(C.proposalRows({ details: [], reason: "Nog te weinig historie" }), []);
});

test("Klimaatadvies: the head of a zone and why there is no advice yet; the hook takes climate[] of the advice", () => {
  const now = Date.parse("2026-12-13T14:12:00+01:00");
  const withIndoor = (indoor) => ({ ...zolder, indoor });
  const ext = withIndoor({ value: 19, at: "2026-12-13T14:09:00+01:00", origin: "external", class: "room", device: "t1", representative: true });
  assert.equal(C.indoorNow(ext, devices).text, "kamersensor (extern: Zolder (tado))");
  assert.equal(C.indoorNow(withIndoor({ value: 23, origin: "own", class: "return_air", device: "ac1" }), devices).text,
    "retourlucht van Airco zolder (eigen sensor)", "return air is never external");
  assert.equal(C.indoorNow(withIndoor({ value: 18, origin: "own", class: "in_device", device: "rad" }), devices).text, "sensor in Radiator kamer 2");
  assert.equal(C.indoorNow(withIndoor(null), devices), null);
  assert.deepEqual(C.indoorNow(withIndoor({ value: 23, origin: "own", class: "return_air", device: "ac1", representative: false }), devices).warn, ["niet representatief", "warn"]);
  assert.equal(C.indoorNow(ext, devices).warn, null);
  assert.equal(C.outdoorNow(null, now, tz).hint, "nog geen weersverwachting", "no summary yet is not off");
  assert.equal(C.outdoorNow({ status: "off" }, now, tz).hint, "weersverwachting staat uit");
  const fresh = { status: "fresh", fetched_at: "2026-12-13T14:00:00+01:00", current: { origin: "model", temp_c: 4.1 } };
  const k = CA.climateKpis(ext, { weather: fresh, devices, now, tz });
  assert.deepEqual(k.map((x) => x.value), ["19,0 °C", "19 °C", "4,1 °C", "Redelijk"]);
  assert.equal(k[0].hint, "kamersensor (extern: Zolder (tado)) · 3 min geleden");
  assert.equal(k[1].hint, "om 07:00 (ma 14 dec) · ma–vr · nachtminimum 15 °C");
  assert.equal(k[2].hint, "modelwaarde · verwachting 12 min oud");
  const stale = { status: "stale", fetched_at: "2026-12-13T09:00:00+01:00", current: { temp_c: 3 } };
  const ks = CA.climateKpis(kamer2, { indoor: null, weather: stale, devices, now, tz });
  assert.equal(ks[2].value, "onbekend", "a stale forecast gives no value for now");
  assert.match(ks[2].hint, /Weersverwachting niet actueel · opgehaald 5 u geleden/);
  assert.equal(ks[0].value, "onbekend");
  for (const x of [...k, ...ks]) assert.doesNotMatch(x.value + x.hint, BAD);
  const learning = CA.pendingAdvice(kamer2, stale, devices, now, tz);
  assert.equal(learning.title, "HEW leert hoe snel deze ruimte opwarmt en afkoelt");
  assert.match(learning.text, /3 van minstens 5 opwarmmomenten met de radiator gezien/);
  assert.match(learning.notes[0], /^Weersverwachting niet actueel/);
  assert.equal(CA.pendingAdvice(zone("z3", "Kamer 3", "ac2", []), fresh, devices, now, tz).title, "Geen klimaatadvies mogelijk");
  assert.equal(CA.pendingAdvice(zolder, fresh, devices, now, tz).title, "Nog geen klimaatadvies");
  assert.deepEqual(CA.climateEntries({ climate: [{ zone_id: "z1" }, { zone_id: "z2" }] }, "z1"), [{ zone_id: "z1" }]);
  assert.deepEqual(CA.climateEntries({}, "z1"), []);
  const cards = text(CA.climateAdviceCards([], kamer2, { weather: stale, devices, now, tz }));
  assert.doesNotMatch(cards, BAD);
  assert.doesNotMatch(cards, /bespaard/i);
});

test("tables and episodes: every cell names its column, nothing null", () => {
  const rows = pv.episodes.map((e) => C.episodeRow(e, zolder.config, devices, tz, "2026-12-13"));
  assert.equal(rowText(rows[0]), "Afkoelen (passief) | alles uit | za 12 dec 01:00 | 5 uur | 19,0 → 17,6 °C | 2,0 °C | k 0,03 per uur · CV mogelijk aan (niet gemeten)");
  assert.equal(rowText(rows[1]), "Opwarmen | Airco | za 12 dec 07:00 | 2 uur | 17,5 → 19,6 °C | 3,0 °C | +1,2 °C na 1 u · 1,3 kWh gemeten");
  const t = C.table(["Soort", "Bron"], rows.map((r) => r.slice(0, 2)));
  const td = t.all().filter((n) => n.tagName === "TD");
  assert.deepEqual(td.map((n) => n.getAttribute("data-label")), ["Soort", "Bron", "Soort", "Bron"]);
  assert.doesNotMatch(t.textContent, BAD);
});

test("the zones card lists zones and the open suggestions from the gateway", async () => {
  const answers = {
    "/api/thermal/zones": { zones, devices, limits: { max_zones: 20 } },
    "/api/thermal/zones/suggest": { suggestions: [{ name: "Airco kamer 3", sensor: "ac2", sensor_class: "return_air", sources: [{ kind: "airco", device_id: "ac2" }], exists: false,
      note: "Alleen de retourluchtsensor van de airco: niet representatief." }, { name: "Zolder", sensor: "ac1", sensor_class: "room", sources: [], exists: true }] },
  };
  const seen = [];
  globalThis.fetch = async (path, opts) => {
    seen.push((opts?.method || "GET") + " " + path);
    return { status: 200, ok: true, json: async () => answers[path] };
  };
  const card = C.zonesCard({});
  await new Promise((r) => setTimeout(r, 10));
  const t = card.node.textContent;
  card.stop();
  assert.match(t, /Zolderkamer/);
  assert.match(t, /Kamer 2/);
  assert.match(t, /Voorstel: Airco kamer 3/);
  assert.doesNotMatch(t, /Voorstel: Zolder/, "a suggestion whose sensor a zone has is not offered again");
  assert.match(t, /niet representatief/);
  assert.doesNotMatch(t, BAD);
  assert.ok(seen.every((s) => s.startsWith("GET ")), "showing the zones changes nothing");
});
