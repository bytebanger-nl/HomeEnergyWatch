// Klimaatadvies (#181 K9): what GET /api/advice says per thermal zone
// (climate[], internal/advice/climate.go) in words, a table and a chart: the
// prognosis with the user's own schedule, the advised strategy against the
// reference, the alternatives, validity and risk, and the lines of the
// Energieadvies tile. Presentation only: the gateway decides the gate, the
// amounts and the reasons; this module never computes a cost or a saving.
// Every amount of a strategy is "verwacht" (R4): an expected advantage is
// not a saving, and the conservative scenario is named as a scenario, never
// as a chance (no percentages before calibration, R2).
import { h, api, clockOf, clockText, dayKey, sentences, keepUi } from "./util.js";
import { chip } from "./appliances.js";
import { ageText } from "./weather.js";
import { timeChart } from "./charts.js";
import { forecastSource, sharedAdviceFeed, isCurrent, refreshNotice, conditionalWhy } from "./advicefeed.js";
import {
  DEFAULT_TZ, ZONES, COMFORT, NEW, SOURCE_KIND, sourceName, progressText, kpiRow, table, tempText, minutesText, daysText,
  thermalApi, tzOf, onThermal, failText, indoorNow, outdoorNow, nextTarget, zoneChip, sensorText,
} from "./climate.js";

const nf1 = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 1, maximumFractionDigits: 1 });
const nf2 = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 0, maximumFractionDigits: 2 });
const eur = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const INDOOR_REFRESH_MS = 60_000; // how often the zones (with the room value now) are read again while the section is open
const isNum = (v) => typeof v === "number" && Number.isFinite(v);
const MS_PER_DAY = 864e5;
const HOUR_MS = 36e5;
const QUARTER_MS = 15 * 60000;
// a strategy reaches the comfort target at most this far below it (advice GoalTolC)
const GOAL_TOL_C = 0.3;
const nextFrame = globalThis.requestAnimationFrame?.bind(globalThis) || ((fn) => setTimeout(fn, 0));
// the scenarios as words: a scenario, never a chance
export const CONSERVATIVE = "conservatief scenario (trage opwarming, kouder weer)";
const IN_CONSERVATIVE = "in het conservatieve scenario (trage opwarming, kouder weer)";
export const GATE = { firm: ["Advies", "ok"], indicative: ["Indicatief", "learn"], none: ["Geen besparingsadvies", "muted"] };
// what the gateway's reason codes mean for the state shown
const NO_PROGNOSIS = "no_prognosis";
const STALE = "forecast_stale";
const SENSOR = "sensor";
const UNREPRESENTATIVE = ["Geen klimaatadvies mogelijk", "Sensor niet representatief"];

const tempC = (v) => (isNum(v) ? nf1.format(v) + " °C" : "onbekend");
const kwhText = (v) => (isNum(v) ? nf2.format(v) + " kWh" : "onbekend");
const euroText = (v) => (isNum(v) ? eur.format(v) : "onbekend");
// energy (and so the cost) that rests on the user's own value, not on what was learned
const ASSUMED = "op basis van jouw aanname";
export const assumed = (origin) => origin === "manual" || origin === "pinned";
const CONDITIONAL = "conditional";
/** Whether an entry's cost is a scenario (feed-in not known yet): never shown as firm. */
export const isConditional = (entry) => entry?.reason_code === CONDITIONAL || !!entry?.conditional || !!entry?.advice?.conditional;

/** "vandaag 07:00", "morgen 07:00", else the date and time. */
export function whenText(iso, tz = DEFAULT_TZ, now = Date.now()) {
  if (!iso) return "";
  const today = dayKey(now, tz);
  const day = dayKey(iso, tz);
  if (day === today) return "vandaag " + clockOf(iso, tz);
  if (day === dayKey(Date.parse(today + "T12:00:00Z") + MS_PER_DAY, tz)) return "morgen " + clockOf(iso, tz);
  return clockText(iso, tz, today);
}

/** The source of a strategy ("airco:<device>") as a word: "airco", "radiator", "CV"; with devices and sources its zone name. */
export function sourceText(key, devices = [], sources = []) {
  const [kind, device_id = ""] = String(key || "").split(":");
  if (!kind) return "";
  if (!devices.length) return kind === "cv" ? "CV" : (SOURCE_KIND[kind] || kind).replace(/^Elektrische radiator/, "Radiator");
  return sourceName({ kind, device_id }, devices, sources.length ? sources : [{ kind, device_id }]);
}

/** What to do for a strategy: "Airco om 02:45 aanzetten in plaats van 04:15"; its label otherwise. */
export function actText(entry, st, tz = DEFAULT_TZ, now = Date.now(), devices = [], sources = []) {
  if (!st) return "";
  const src = sourceText(st.source, devices, sources);
  const ref = entry?.reference;
  const at = st.act_at || st.start;
  const verb = st.mode === "cool" ? "aanzetten (koelen)" : "aanzetten";
  if (at && (st.name === "earlier" || st.name === "later" || st.name === "precool")) {
    const was = ref?.act_at || ref?.start;
    return src + " " + whenText(at, tz, now) + " " + verb + (was ? " in plaats van " + clockOf(was, tz) : "");
  }
  if (st.name === "pause") return sentences(st.label, at ? src + " weer aan " + whenText(at, tz, now) : "").replace(/\.$/, "");
  return st.label || "";
}

/** The expected advantage of a strategy: "€ 0,15 verwacht voordeel · conservatief scenario € 0,11". */
export function advantageText(st) {
  const a = st?.expected_advantage || {};
  if (!isNum(a.median)) return "verwacht voordeel onbekend";
  const parts = [euroText(a.median) + " verwacht voordeel"];
  if (isNum(a.conservative)) parts.push(CONSERVATIVE + " " + euroText(Math.max(0, a.conservative)));
  return parts.join(" · ");
}

/** The comfort of a strategy at the target: "19,0 °C (conservatief 18,4)"; "onbekend" without a value. */
export function comfortText(st) {
  const s = st?.at_target_c || {};
  if (!isNum(s.median)) return "onbekend";
  return tempC(s.median) + (isNum(s.conservative) ? " (conservatief " + nf1.format(s.conservative) + ")" : "");
}

/** One row of the strategy table: [strategy, start, energy, cost, comfort at the target]. */
export function strategyRow(entry, st, tz = DEFAULT_TZ, now = Date.now()) {
  const start = st.start ? clockOf(st.start, tz) : "—";
  // not compared: the reason goes where its cost would be
  if (!st.compared) return [st.label || st.name, start, "niet vergeleken", st.reason || "onbekend", "—"];
  const kwh = st.expected_kwh || {};
  const cost = st.expected_cost || {};
  return [st.label || st.name, start,
    kwhText(kwh.median) + (isNum(st.settled_kwh?.median) && st.settled_kwh.median > 0 ? " (incl. " + kwhText(st.settled_kwh.median) + " verrekend tekort)" : "")
      + (isNum(kwh.median) && assumed(st.energy_origin) ? " · " + ASSUMED : ""),
    isNum(cost.median) ? "verwacht " + euroText(cost.median) + (isNum(cost.conservative) ? " (conservatief " + euroText(cost.conservative) + ")" : "") : "onbekend",
    comfortText(st)];
}

/** All strategies of an entry, the reference first, then the advice, then the rest. */
export function strategies(entry, { all = false } = {}) {
  const out = [];
  if (entry?.reference) out.push(entry.reference);
  if (entry?.advice) out.push({ ...entry.advice, label: "Advies: " + (entry.advice.label || "").replace(/^./, (c) => c.toLowerCase()) });
  const rest = (entry?.alternatives || []).filter((a) => !entry.advice || a.name !== entry.advice.name);
  if (all) return out.concat(rest);
  // one row per kind of strategy: its best compared start moment (the most expected advantage)
  const best = new Map();
  const score = (a) => (a.compared && isNum(a.expected_advantage?.median) ? a.expected_advantage.median : -Infinity);
  for (const a of rest) if (!best.has(a.name) || score(a) > score(best.get(a.name))) best.set(a.name, a);
  return out.concat([...best.values()]);
}

/** The risk of an advice in words, from the scenarios (never a percentage). */
export function riskText(entry) {
  const a = entry?.advice;
  if (!a) return "";
  if (a.reaches_conservative) return "Risico: laag · ook " + IN_CONSERVATIVE + " op tijd warm";
  if (a.reaches_median) return "Risico: middel · " + IN_CONSERVATIVE + " haalt het advies het doel niet op tijd";
  return "Risico: hoog · het doel wordt mogelijk niet gehaald";
}

/** How old the forecast behind an entry is: "Verwachting 12 min oud"; "Weersverwachting niet actueel" when stale. */
export function forecastAgeText(entry, tz = DEFAULT_TZ, now = Date.now()) {
  const at = entry?.weather?.issued_at;
  if (!entry?.weather_fresh) return at ? "Weersverwachting niet actueel · opgehaald " + ageText(at, now, tz) : "Weersverwachting niet actueel";
  return at ? "Verwachting " + ageText(at, now, tz).replace(/ geleden$/, " oud") : "";
}

/** "geldig tot vandaag 23:00 (of tot een nieuwe verwachting of prijs)". */
export function validityText(entry, tz = DEFAULT_TZ, now = Date.now()) {
  return entry?.valid_until ? "geldig tot " + whenText(entry.valid_until, tz, now) + " (of tot een nieuwe verwachting of prijs)" : "";
}

/**
 * The state of an entry: "advice" (firm or indicative), "prognosis" (no
 * saving advice, but a prognosis with the own schedule), "stale" (no fresh
 * forecast), "learning" (the profile is not usable yet), "unrepresentative"
 * (with the zone's view: its sensor is the return air of an air
 * conditioner) or "none" (no prognosis, with the gateway's reason).
 */
export function entryState(entry, view = null) {
  if (!entry) return "none";
  // the zone's sensor is not representative (the return air of an air conditioner): no advice, whatever the rest says;
  // the gateway judges it (entry.sensor, reason "sensor"), the zone's view is the fallback of an older answer
  if (entry.reason_code === SENSOR || (entry.sensor?.class && entry.sensor.representative === false) || view?.sensor?.class === "return_air") return "unrepresentative";
  if (entry.advice && entry.gate !== "none") return "advice";
  if (entry.reason_code === STALE) return "stale";
  if (entry.prognosis?.available) return "prognosis";
  if (entry.reason_code === NO_PROGNOSIS && entry.learning?.status && entry.learning.status !== "ready") return "learning";
  return "none";
}

/**
 * How reliable the profile behind an entry is, as on the profile page:
 * "Betrouwbaarheid redelijk", "Betrouwbaarheid hoog" (with the profile),
 * "Betrouwbaarheid: jouw aannames" (only own values yet); "" while it learns.
 * learning: the entry's learning state or the zone's view ({status, progress}).
 */
export function reliabilityText(learning, profile = null) {
  if (learning?.status !== "ready") return "";
  const [text] = zoneChip({ status: "ready", progress: learning.progress || [] }, profile);
  return text === "Eigen waarden" ? "Betrouwbaarheid: jouw aannames" : "Betrouwbaarheid " + text.toLowerCase();
}

/** The chip tone of a reliability: only own values is an assumption (muted), a learned profile ok. */
export const reliabilityTone = (text) => (/aannames/.test(text) ? "muted" : "ok");

/** The prognosis with the own schedule as key figures: at the target, warm-up, energy, cost; each unknown with its reason. */
export function prognosisKpis(entry, tz = DEFAULT_TZ, now = Date.now(), devices = [], sources = [], importOnly = false) {
  const p = entry?.prognosis || {};
  const t = entry?.target;
  const at = p.at_target;
  const out = [];
  out.push(at
    ? { label: "Verwacht om " + clockOf(at.at, tz), value: tempC(at.median), hint: "conservatief " + tempC(at.conservative) + (t ? " · doel " + tempText(t.target_c) : "") }
    : { label: t ? "Verwacht om " + clockOf(t.at, tz) : "Verwacht op het doel", value: "onbekend", muted: true, hint: p.at_target_reason || "geen comfortdoel" });
  const w = p.warm_up;
  out.push(w
    ? { label: "Opwarmtijd", value: w.minutes ? "±" + minutesText(w.minutes).replace(" uur", " u") : "niet nodig",
      hint: w.minutes ? "van " + nf1.format(w.from_c) + " naar " + nf1.format(w.to_c) + " °C" + (w.episodes ? " · " + w.episodes + " opwarmmomenten" : "") : "het doel wordt zonder opwarmen gehaald" }
    : { label: "Opwarmtijd", value: "onbekend", muted: true, hint: p.warm_up_reason || "" });
  const src = sourceText(w?.source || entry?.reference?.source, devices, sources);
  const own = assumed(p.energy_origin);
  out.push(isNum(p.expected_kwh)
    ? { label: "Energie", value: kwhText(p.expected_kwh), hint: (own ? "verwacht " + ASSUMED : "verwacht") + (src ? " · " + src.toLowerCase() : "") }
    : { label: "Energie", value: "onbekend", muted: true, hint: p.energy_reason || "" });
  out.push(isNum(p.expected_cost)
    ? { label: "Verwachte kosten", value: euroText(p.expected_cost),
      hint: [p.conditional ? "scenario: " + conditionalWhy(importOnly).replace(/^D/, "d") : "centrale kostenberekening", own ? ASSUMED : ""].filter(Boolean).join(" · ") }
    : { label: "Verwachte kosten", value: "onbekend", muted: true, hint: p.cost_reason || "" });
  return out;
}

/** The head of an entry's card: {kicker, title, sub, amount, chip}. */
export function adviceHead(entry, tz = DEFAULT_TZ, now = Date.now(), devices = [], sources = [], view = null, importOnly = false) {
  const state = entryState(entry, view);
  if (state === "unrepresentative") {
    return { kicker: "", title: UNREPRESENTATIVE[0], sub: "De temperatuur van deze zone komt van de retourlucht van de airco en is niet representatief: die meet tijdens verwarmen enkele graden te hoog. Koppel een kamersensor of thermostaatzone onder Zone aanpassen.", amount: "", chip: [UNREPRESENTATIVE[1], "warn"] };
  }
  const target = entry?.target;
  const day = target ? whenText(target.at, tz, now).split(" ")[0] : "";
  const kicker = [day ? (state === "advice" ? "Advies voor " : "Prognose voor ") + day : state === "advice" ? "Advies" : "Prognose", validityText(entry, tz, now)].filter(Boolean).join(" · ");
  if (state === "advice") {
    const a = entry.advice;
    const sub = [target ? "Doel " + tempText(target.target_c) + " om " + clockOf(target.at, tz) : "",
      a.reaches_conservative ? "het advies haalt het doel ook " + IN_CONSERVATIVE : a.reaches_median ? "het advies haalt het doel in het middenscenario" : ""].filter(Boolean).join(" · ");
    const cond = isConditional(entry);
    const why = cond ? "Scenario, geen zeker advies: " + conditionalWhy(importOnly).replace(/^D/, "d") : entry.gate === "indicative" ? entry.reason : "";
    return { kicker, title: actText(entry, a, tz, now, devices, sources), sub: why ? sentences(sub, why) : sub,
      amount: advantageText(a) + (assumed(a.energy_origin) ? " · " + ASSUMED : ""),
      // a conditional cost is never shown as firm, whatever the gate says
      chip: cond && entry.gate === "firm" ? GATE.indicative : GATE[entry.gate] || GATE.none };
  }
  if (state === "prognosis") {
    const at = entry.prognosis.at_target;
    return { kicker, title: "Geen besparingsadvies, wel prognose", sub: entry.reason || "",
      amount: at ? tempC(at.median) + " verwacht om " + clockOf(at.at, tz) + " · conservatief " + tempC(at.conservative) : "", chip: ["Prognose", "muted"] };
  }
  if (state === "stale") return { kicker: "", title: "Weersverwachting niet actueel", sub: "Zonder actuele verwachting geven we geen klimaatadvies; de andere adviezen blijven geldig.", amount: "", chip: ["Niet actueel", "warn"] };
  if (state === "learning") return { kicker: "", title: "HEW leert hoe snel deze ruimte opwarmt en afkoelt", sub: sentences(entry.reason, progressText({ progress: entry.learning.progress, config: { sources } }, devices)), amount: "", chip: ["In opbouw", "learn"] };
  return { kicker: "", title: "Nog geen klimaatprognose", sub: entry?.reason || "", amount: "", chip: ["Geen prognose", "muted"] };
}

/** The series of the chart: [{t, ref, adv, lo, hi}] per quarter hour, null where the model may not be shown (§8). */
export function chartSeries(entry) {
  const ref = entry?.reference?.path || entry?.prognosis?.path;
  if (!ref?.ends?.length) return [];
  const adv = entry?.advice?.path;
  const show = entry?.prognosis?.show || [];
  const band = adv || ref;
  return ref.ends.map((e, i) => {
    const ok = show[i] !== false;
    const v = (a) => (ok && isNum(a?.[i]) ? a[i] : null);
    return { t: Date.parse(e), ref: v(ref.median), adv: adv ? v(adv.median) : null, lo: v(band.conservative), hi: v(band.favourable) };
  });
}

/** Per hour as a table (the same data as the chart): [time, mean price, inside reference, inside advice] at the end of the hour's first quarter. */
export function hourRows(entry, tz = DEFAULT_TZ) {
  const series = chartSeries(entry);
  const price = new Map(hourPrices(entry).map((p) => [p.t - HOUR_MS / 2, p.v]));
  const rows = [];
  for (const p of series) {
    const start = p.t - QUARTER_MS; // a step ends at t
    if (start % HOUR_MS) continue;
    const pr = price.get(start);
    rows.push([clockOf(new Date(start).toISOString(), tz), isNum(pr) ? eur.format(pr) + "/kWh" : "onbekend", tempC(p.ref), entry.advice ? tempC(p.adv) : "—"]);
  }
  return rows;
}

/** The all-in price per hour (the mean of its known quarter hours) for the chart's bars: [{t, v}]. */
export function hourPrices(entry) {
  const byHour = new Map();
  for (const p of entry?.prices || []) {
    const t = Date.parse(p.start);
    const hour = t - (t % HOUR_MS);
    const list = byHour.get(hour) || [];
    if (isNum(p.eur_per_kwh)) list.push(p.eur_per_kwh);
    byHour.set(hour, list);
  }
  return [...byHour].sort((a, b) => a[0] - b[0]).map(([t, vs]) => ({ t: t + HOUR_MS / 2, v: vs.length ? vs.reduce((s, v) => s + v, 0) / vs.length : null }));
}

/** The kWh of a strategy per quarter hour by its start time: Map(ms → kWh). */
function kwhByQuarter(st) {
  const out = new Map();
  const t0 = Date.parse(st?.kwh_start || "");
  if (!Number.isFinite(t0)) return out;
  (st.kwh || []).forEach((v, i) => { if (isNum(v)) out.set(t0 + i * QUARTER_MS, v); });
  return out;
}

/**
 * The data of the three stacked panels on one time axis (§6 D): outside
 * (the hourly forecast of GET /api/weather), the all-in electricity price
 * per quarter hour (signed; by who heats in it) with the gas price or why
 * it is not there, and inside (scenario band, reference and advice, the
 * comfort band at the target, the night minimum and the measured value
 * now). Where the model may not be shown, the inside lines stay empty and
 * reason says why. Pure, for the chart and its test.
 */
export function chartPanels(entry, { weatherHours = [], view = null, now = Date.now() } = {}) {
  const series = chartSeries(entry);
  const prices = (entry?.prices || []).map((p) => ({ t: Date.parse(p.start), v: isNum(p.eur_per_kwh) ? p.eur_per_kwh : null })).filter((p) => Number.isFinite(p.t));
  const ts = [...series.map((p) => p.t), ...prices.map((p) => p.t + QUARTER_MS)];
  if (!ts.length) return null;
  const from = Math.min(now, ...series.map((p) => p.t - QUARTER_MS), ...prices.map((p) => p.t));
  const to = Math.max(...ts) + HOUR_MS / 3;
  // the price per quarter, drawn in the middle of its quarter, by who heats in it
  const advK = kwhByQuarter(entry?.advice), refK = kwhByQuarter(entry?.reference);
  const heats = (m, t) => (m.get(t) || 0) > 0;
  const price = { advice: [], reference: [], other: [] };
  for (const p of prices) {
    const who = entry?.advice && heats(advK, p.t) ? "advice" : heats(refK, p.t) ? "reference" : "other";
    price[who].push({ t: p.t + QUARTER_MS / 2, v: p.v });
  }
  const cv = (view?.config?.sources || []).some((s) => s.kind === "cv");
  const cvAlt = [entry?.advice, ...(entry?.alternatives || [])].find((a) => a?.name === "cv");
  const gasNote = cv ? "Gasprijs: niet in deze grafiek. " + (cvAlt?.reason || "Het gas van de CV wordt niet per graad gemeten; de CV wordt hier niet vergeleken.") : "";
  const outdoor = (weatherHours || []).map((x) => ({ t: Date.parse(x.valid_at || x.at), v: isNum(x.temp_c) ? x.temp_c : null }))
    .filter((p) => p.t >= from && p.t <= to);
  const c = view?.config?.comfort || {};
  const tgt = entry?.target;
  const band = isNum(entry?.band_c) ? entry.band_c : isNum(c.band_c) ? c.band_c : 0;
  const comfort = tgt && isNum(tgt.target_c) ? [Date.parse(tgt.at), Math.min(to, Date.parse(tgt.until || tgt.at))].map((t) => ({ t, lo: tgt.target_c - band, hi: tgt.target_c + band })) : [];
  const night = isNum(c.night_min_c) ? [{ t: from, v: c.night_min_c }, { t: to, v: c.night_min_c }] : [];
  const i = view?.indoor;
  const at = Date.parse(i?.at || "");
  const measured = i && isNum(i.value) && Number.isFinite(at) ? [{ t: at - QUARTER_MS, v: i.value }, { t: at, v: i.value }] : [];
  const shown = series.some((p) => [p.ref, p.adv, p.lo, p.hi].some(isNum));
  const reason = shown ? "" : entry?.prognosis?.at_target_reason || "Nog geen verwachting: het model is voor deze zone nog niet beter dan een eenvoudige voorspelling (gelijk blijven).";
  return { from, to, series, outdoor, price, gasNote, comfort, night, measured, shown, reason, target: tgt || null };
}

const degrees = (v) => (Number.isInteger(v) ? v + "°" : nf1.format(v));

function chart(entry, tz, { weatherHours = [], view = null } = {}) {
  const d = chartPanels(entry, { weatherHours, view });
  if (!d) return null;
  const adv = !!entry.advice;
  const today = dayKey(Date.now(), tz);
  const title = (t) => clockText(new Date(t).toISOString(), tz, today);
  const base = { from: d.from, to: d.to, tz, title };
  const nowMark = [{ t: Date.now(), label: "nu" }];
  const outdoorLayers = [{ kind: "line", name: "Buiten (verwachting)", color: "var(--export)", key: "key-line", points: d.outdoor }];
  const priceLayers = [
    { kind: "bars", axis: "left", step: QUARTER_MS, name: "Stroom all-in", color: "var(--muted)", key: "key-box", points: d.price.other },
    { kind: "bars", axis: "left", step: QUARTER_MS, name: adv ? "Stroom: eigen schema warmt op" : "Stroom: je schema warmt op", color: adv ? "var(--text-2)" : "var(--import)", key: "key-box", points: d.price.reference },
  ];
  if (adv) priceLayers.push({ kind: "bars", axis: "left", step: QUARTER_MS, name: "Stroom: advies warmt op", color: "var(--import)", key: "key-box", points: d.price.advice });
  const inLayers = [];
  if (d.comfort.length) inLayers.push({ kind: "band", name: "Comfortband", color: "var(--good)", key: "key-box", points: d.comfort });
  if (d.night.length) inLayers.push({ kind: "line", name: "Nachtminimum", color: "var(--muted)", dash: "2 3", key: "key-dash", points: d.night });
  if (d.shown) {
    inLayers.push({ kind: "band", name: adv ? "Advies: conservatief tot gunstig" : "Conservatief tot gunstig", color: "var(--import)", key: "key-box", points: d.series.map((p) => ({ t: p.t, lo: p.lo, hi: p.hi })) },
      { kind: "line", name: adv ? "Eigen schema (verwacht)" : "Verwacht met je eigen schema", color: adv ? "var(--text-2)" : "var(--import)", dash: "4 3", key: "key-dash", points: d.series.map((p) => ({ t: p.t, v: p.ref })) });
    if (adv) inLayers.push({ kind: "line", name: "Advies (verwacht)", color: "var(--import)", dash: "6 2", key: "key-dash", points: d.series.map((p) => ({ t: p.t, v: p.adv })) });
  }
  if (d.measured.length) inLayers.push({ kind: "line", name: "Gemeten", color: "var(--text)", key: "key-line", points: d.measured });
  const fmtLayer = (l, p) => (l.kind === "bars" ? (isNum(p.v) ? eur.format(p.v) + "/kWh" : "onbekend")
    : l.kind === "band" ? (isNum(p.lo) && isNum(p.hi) ? nf1.format(p.lo) + "–" + nf1.format(p.hi) + " °C" : "onbekend") : tempC(p.v));
  const panel = (name, note, opts) => {
    const box = h("div", { class: "chart climate-chart" });
    return { node: h("div", { class: "climate-panel" }, h("div", { class: "climate-panel-title" }, h("b", {}, name), note ? h("span", { class: "hint" }, " · " + note) : null), box), box, opts };
  };
  const panels = [
    panel("Buiten, verwachting (°C)", d.outdoor.length ? "" : "geen buitenverwachting beschikbaar",
      { ...base, height: 96, xLabels: false, marks: nowMark, layers: outdoorLayers, label: "Buitentemperatuur, verwachting", left: { format: degrees }, format: fmtLayer }),
    panel("Stroom all-in (€/kWh, per kwartier)", d.gasNote,
      { ...base, height: 110, xLabels: false, marks: nowMark, layers: priceLayers, label: "All-in stroomprijs per kwartier", left: { format: (v) => nf2.format(v) }, format: fmtLayer }),
    panel("Binnen (°C)", d.shown ? "" : d.reason,
      { ...base, height: 170, marks: [...nowMark, ...(d.target ? [{ t: Date.parse(d.target.at), label: "doel " + tempText(d.target.target_c) }] : [])],
        layers: inLayers, label: "Binnentemperatuur: verwachting, comfortband en gemeten", left: { format: degrees }, format: fmtLayer }),
  ];
  // drawn once they are in the page (each measures its width); one time axis: the same from, to and margins
  nextFrame(() => { for (const p of panels) if (p.box.isConnected) timeChart(p.box, p.opts); });
  const legend = [...priceLayers.filter((l) => l.points.length), ...inLayers];
  return h("div", { class: "climate-panels" }, ...panels.map((p) => p.node),
    h("div", { class: "legend climate-legend" }, ...legend.map((l) => {
      const key = h("i", { class: l.key, "aria-hidden": "true" });
      key.style?.setProperty?.(l.key === "key-dash" ? "border-top-color" : "background", l.color);
      return h("span", {}, key, l.name);
    })),
    h("p", { class: "hint" }, "Gemeten is doorgetrokken, verwacht gestreept. De prijs is all-in per kwartier (een negatieve prijs staat onder de lijn van € 0; een onbekende prijs blijft leeg). Waar het model niet beter is dan een eenvoudige voorspelling, blijft de binnenlijn leeg."));
}

/** The card of one zone's entry in Klimaatadvies. opts: {view, devices, now, tz}. */
export function adviceCard(entry, opts = {}) {
  const { view = null, devices = [], now = Date.now(), tz = DEFAULT_TZ } = opts;
  const sources = view?.config?.sources || [];
  const state = entryState(entry, view);
  const head = adviceHead(entry, tz, now, devices, sources, view, !!opts.importOnly);
  const reliability = reliabilityText(entry?.learning || view, opts.profile || null);
  const id = entry.zone_id;
  const kids = [
    entry.forecast ? h("p", { class: "advice-note" }, "Voorlopig · RuneFlow, voorspelde uurgemiddelden") : null,
    head.kicker ? h("div", { class: "sub" }, head.kicker) : null,
    h("div", { class: "appl-card-head" }, h("h3", {}, head.title), h("span", { class: "appl-spacer" }), chip(...head.chip)),
    head.sub ? h("p", { class: "sub" }, head.sub) : null,
    head.amount ? h("p", { class: "climate-amount" }, head.amount) : null,
  ];
  if (state === "advice" || state === "prognosis") {
    if (state === "prognosis") kids.push(kpiRow(prognosisKpis(entry, tz, now, devices, sources, !!opts.importOnly)));
    if (state === "advice" && (entry.explanation || []).length) kids.push(h("p", { class: "sub" }, entry.explanation[0]));
    const sts = strategies(entry);
    const every = strategies(entry, { all: true });
    if (sts.length > 1 || state === "advice") {
      const heads = ["Strategie", "Start", "Energie", "Kosten (verwacht)", "Comfort op het doel"];
      kids.push(table(heads, sts.map((st) => strategyRow(entry, st, tz, now)), "Strategieën"),
        every.length > sts.length ? h("details", { class: "climate-sub" }, h("summary", {}, "Alle vergeleken startmomenten (" + (every.length - (entry.reference ? 1 : 0)) + ")"),
          table(heads, every.map((st) => strategyRow(entry, st, tz, now)), "Alle startmomenten")) : null,
        h("p", { class: "hint" }, "Kosten = energie × all-in prijs per kwartier uit de centrale kostenberekening, met het extra verlies van eerder starten; vaste kosten tellen niet mee. Een verwacht voordeel is geen besparing: wat je werkelijk deed en verbruikte, zie je achteraf bij het profiel."));
    }
    kids.push(h("div", { class: "row climate-meta" },
      reliability ? chip(reliability, reliabilityTone(reliability)) : null,
      state === "advice" ? h("span", {}, riskText(entry)) : null,
      h("span", { class: "hint" }, forecastAgeText(entry, tz, now))));
    if ((entry.explanation || []).length) {
      kids.push(h("details", {}, h("summary", {}, state === "advice" ? "Waarom dit advies?" : "Waar de prognose op rust"),
        h("ul", { class: "advice-plain" }, ...entry.explanation.map((t) => h("li", {}, t))),
        h("p", { class: "hint" }, "Het conservatieve scenario (trage opwarming, kouder weer) is een scenario, geen kans: percentages toont HEW pas als genoeg eerdere prognoses zijn nagerekend.")));
    }
    const c = chart(entry, tz, { weatherHours: opts.weatherHours || [], view });
    if (c) {
      kids.push(h("h4", { class: "climate-sub" }, "Verwachting op één tijdas"), c);
      const rows = hourRows(entry, tz);
      if (rows.length) kids.push(h("details", {}, h("summary", {}, "Als tabel"), table(["Uur", "Stroom all-in", "Binnen, eigen schema", "Binnen, advies"], rows, "Per uur")));
    }
  } else if (state === "stale") {
    kids.push(h("p", { class: "advice-note" }, forecastAgeText(entry, tz, now) + "."));
  }
  kids.push(h("div", { class: "row advice-acts" },
    h("a", { class: "btn-link", href: ZONES + "/" + encodeURIComponent(id) }, "Profiel bekijken"),
    h("a", { class: "btn-link", href: COMFORT + "/" + encodeURIComponent(id) }, "Comfort instellen")));
  return h("section", { class: "card climate-card climate-advice" }, ...kids.filter(Boolean));
}

/**
 * The climate lines of the Energieadvies tile: {lines: [{name, text, hint}],
 * notes: [text]}. An advice and a prognosis get a line; a zone that learns
 * or a stale forecast a note (once).
 */
export function tileLines(result, now = Date.now()) {
  const tz = result?.timezone || DEFAULT_TZ;
  const lines = [], notes = [];
  const learning = [];
  let stale = null;
  // the climate advice failed in the gateway: say so, the appliance advice goes on
  if (result?.climate_status === "error") notes.push(result.climate_reason || "Het klimaatadvies kon niet worden berekend.");
  for (const e of Array.isArray(result?.climate) ? result.climate : []) {
    const state = entryState(e);
    if (state === "advice") {
      const a = e.advice;
      lines.push({ name: e.zone, text: [e.forecast ? "Voorlopig" : "", actText(e, a, tz, now).replace(/ in plaats van [0-9:]+$/, "").replace(/^./, (c) => c.toLowerCase()),
        e.target ? tempText(e.target.target_c) + " om " + clockOf(e.target.at, tz) + " verwacht" : "",
        isNum(a.expected_advantage?.median) ? "ca. " + euroText(a.expected_advantage.median) + " verwacht voordeel" : ""].filter(Boolean).join(" · "),
      hint: [isNum(a.expected_advantage?.conservative) ? "Conservatief scenario " + euroText(Math.max(0, a.expected_advantage.conservative)) : "",
        e.gate === "indicative" || isConditional(e) ? "indicatief" : "", reliabilityText(e.learning).replace(/^B/, "b")].filter(Boolean).join(" · ") });
    } else if (state === "prognosis") {
      const p = e.prognosis;
      const reach = p.at_target && e.target ? tempText(e.target.target_c) + " om " + clockOf(e.target.at, tz) + (p.at_target.conservative >= e.target.target_c - GOAL_TOL_C ? " haalbaar met je eigen schema" : " verwacht " + tempC(p.at_target.median)) : "";
      lines.push({ name: e.zone, text: [e.forecast ? "Voorlopig" : "", "geen besparingsadvies", reach, p.warm_up?.minutes ? "opwarmen ±" + minutesText(p.warm_up.minutes).replace(" uur", " u") : ""].filter(Boolean).join(" · "),
        hint: [isNum(p.expected_kwh) ? "Prognose · verwacht " + kwhText(p.expected_kwh) + (isNum(p.expected_cost) ? ", ca. " + euroText(p.expected_cost) : "") : "",
          reliabilityText(e.learning).replace(/^B/, "b")].filter(Boolean).join(" · ") });
    } else if (state === "unrepresentative") {
      lines.push({ name: e.zone, text: UNREPRESENTATIVE.join(" · "), hint: "" });
    } else if (state === "stale") {
      stale = e;
    } else if (state === "learning") {
      const prog = progressText({ progress: e.learning.progress, config: { sources: [] } }, []);
      learning.push(e.zone + (prog ? ": " + prog : ""));
    }
  }
  if (stale) notes.push(sentences(forecastAgeText(stale, tz, now), "Zonder actuele verwachting geven we geen klimaatadvies; de andere adviezen blijven geldig"));
  if (learning.length && !lines.length) notes.push(sentences("HEW leert hoe snel je woning opwarmt en afkoelt", learning.join(" · ")));
  return { lines, notes };
}

// ---------- the section Energieadvies › Klimaatadvies ----------

let chosenZone = ""; // the zone shown in Klimaatadvies, kept while the app runs

/**
 * The advice entries of a zone from GET /api/advice (climate[], K8): the
 * hook of the advice cards. [] when the answer has none (yet).
 */
export function climateEntries(result, zoneId) {
  return (Array.isArray(result?.climate) ? result.climate : []).filter((c) => c?.zone_id === zoneId);
}

/**
 * The head of Klimaatadvies for a zone: [{label, value, hint, muted}] —
 * inside now (its sensor), the next comfort target, outside now (the same
 * forecast revision as the weather tile) and the profile.
 */
export function climateKpis(view, { weather = null, devices = [], now = Date.now(), tz = DEFAULT_TZ } = {}) {
  const out = [];
  const indoor = indoorNow(view, devices);
  out.push(indoor
    ? { label: "Binnen nu", value: nf1.format(indoor.value) + " °C", chip: indoor.warn, hint: indoor.text + (indoor.at ? " · " + ageText(indoor.at, now, tz) : "") }
    : { label: "Binnen nu", value: "onbekend", muted: true, chip: sensorText(view, devices).warn, hint: sensorText(view, devices).text + " · geen actuele meting" });
  const c = view?.config?.comfort || {};
  const next = nextTarget(c, now, tz);
  const today = dayKey(now, tz);
  out.push(next
    ? { label: "Gewenst", value: tempText(next.target_c),
      hint: ["om " + next.at + (next.day === today ? "" : " (" + new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }).format(new Date(next.day + "T12:00:00Z")) + ")"),
        daysText(next.days), isNum(c.night_min_c) ? "nachtminimum " + tempText(c.night_min_c) : ""].filter(Boolean).join(" · ") }
    : { label: "Gewenst", value: "geen schema", muted: true, hint: "stel je comfort in" });
  const o = outdoorNow(weather, now, tz);
  out.push({ label: "Buiten nu", value: o.value, hint: o.hint, muted: !!o.muted });
  const [text] = zoneChip(view);
  const counts = view?.counts || {};
  out.push({ label: "Thermisch profiel", value: text, muted: view?.status !== "ready",
    hint: [counts.heat ? counts.heat + " opwarmmomenten" : "", counts.passive ? counts.passive + " afkoelperioden" : "",
      (view?.config?.sources || []).some((x) => x.kind === "cv" && !x.device_id) ? "CV niet gemeten" : ""].filter(Boolean).join(" · ") || "nog geen waarnemingen" });
  return out;
}

/**
 * What Klimaatadvies shows for a zone until the advice (GET /api/advice
 * climate[], K8) names it: why there is no advice yet, never a made-up
 * number. {title, text, notes}.
 */
export function pendingAdvice(view, weather, devices, now = Date.now(), tz = DEFAULT_TZ) {
  const notes = [];
  if (weather && (weather.status === "stale" || weather.status === "expired")) {
    notes.push("Weersverwachting niet actueel · opgehaald " + ageText(weather.fetched_at, now, tz) + ". Zonder actuele verwachting geven we geen klimaatadvies; de andere adviezen blijven geldig.");
  } else if (!weather || weather.status === "off") {
    notes.push("De weersverwachting staat uit of is er nog niet; die is nodig voor een klimaatadvies (Instellingen › Prognose).");
  }
  if (view?.sensor?.class === "return_air") {
    return { title: "Geen klimaatadvies mogelijk", text: "De temperatuur van deze zone komt van de retourlucht van de airco en is niet representatief. Koppel een kamersensor of thermostaatzone om te leren.", notes };
  }
  if (view?.status !== "ready") {
    const prog = progressText(view, devices);
    return { title: "HEW leert hoe snel deze ruimte opwarmt en afkoelt",
      text: sentences(prog || "De eerste analyse loopt", (view?.config?.sources || []).some((x) => x.kind === "cv" && !x.device_id) ? "CV-warmte wordt niet gemeten" : ""), notes };
  }
  return { title: "Nog geen klimaatadvies", text: "Het profiel is bruikbaar. De verwachte binnentemperatuur, opwarmtijd en een eventueel advies verschijnen hier zodra ze voor deze zone berekend zijn.", notes };
}

/**
 * The advice cards of a zone: its entry of climate[] (GET /api/advice) as
 * adviceCard; without one (the advice not loaded yet) why there is none yet.
 */
export function climateAdviceCards(entries, view, opts = {}) {
  const { weather = null, devices = [], now = Date.now(), tz = DEFAULT_TZ } = opts;
  if ((entries || []).length) return entries.map((e) => adviceCard(e, { ...opts, view, devices, now, tz }));
  const m = pendingAdvice(view, weather, devices, now, tz);
  if (opts.stale) m.notes.unshift("Het energieadvies is niet actueel; het klimaatadvies verschijnt weer na de volgende verversing.");
  return [h("section", { class: "card climate-card" }, h("div", { class: "sub" }, view?.config?.name || ""), h("h3", {}, m.title),
    h("p", { class: "sub" }, m.text), ...m.notes.map((n) => h("p", { class: "advice-note" }, n)),
    h("div", { class: "row advice-acts" },
      h("a", { class: "btn-link", href: ZONES + "/" + encodeURIComponent(view.config.id) }, "Profiel bekijken"),
      h("a", { class: "btn-link", href: COMFORT + "/" + encodeURIComponent(view.config.id) }, "Comfort instellen")))];
}

/** Energieadvies › Klimaatadvies: the zone now and its advice. */
export function climateSection(body, ctx = {}) {
  const A = thermalApi();
  const tz = tzOf(ctx);
  const feed = sharedAdviceFeed(api);
  const title = h("h2", { class: "vk-title" }, "Klimaatadvies");
  const pick = h("select", { class: "select", "aria-label": "Zone", hidden: true });
  const notice = h("p", { class: "form-error", role: "alert", hidden: true });
  // the advice's own state: a failed refresh (the shared notice) or a climate advice the gateway could not make
  const feedNotice = h("p", { class: "form-error", role: "status", hidden: true });
  const outlook = h("div", {});
  const content = h("div", { class: "climate" }, h("p", { class: "secondary" }, "Laden…"));
  body.append(h("div", { class: "vk-head" }, title, h("a", { class: "btn-link", href: "#/weer" }, "Weer bekijken"), h("span", { class: "appl-spacer" }), pick), notice, feedNotice, content, outlook);
  ctx.titleFocus?.(title);
  let res = null, feedState = null, stopped = false, loadedAt = 0, weatherHours = [];
  const profiles = new Map(); // zone id → its profile (for the reliability), read once per load
  pick.addEventListener("change", () => { chosenZone = pick.value; loadProfile(); draw(); });

  const loadProfile = async () => {
    const id = chosenZone;
    if (!id || profiles.has(id)) return;
    profiles.set(id, null);
    try {
      const pv = await A.profile(id);
      if (stopped) return;
      profiles.set(id, pv.profile || null);
      draw();
    } catch { /* the reliability then rests on the learning state alone */ }
  };
  const loadWeather = async () => {
    try {
      const v = await api("GET", "/api/weather");
      if (stopped) return;
      weatherHours = Array.isArray(v?.hours) ? v.hours : [];
      draw();
    } catch { weatherHours = []; }
  };
  const load = async () => {
    loadedAt = Date.now();
    try {
      const [list, sug] = await Promise.all([A.list(), A.suggest().catch(() => ({ suggestions: [] }))]);
      if (stopped) return;
      res = { ...list, suggestions: sug.suggestions || [] };
      profiles.clear();
      notice.hidden = true;
      draw();
      loadProfile();
    } catch (e) {
      if (stopped) return;
      notice.textContent = e.status === 503 ? "Klimaatzones zijn niet beschikbaar." : "Klimaatadvies niet geladen (" + failText(e) + ").";
      notice.hidden = false;
      if (!res) content.replaceChildren();
    }
  };

  function draw() {
    if (!res || stopped) return;
    const zones = res.zones || [];
    const devices = res.devices || [];
    const now = Date.now();
    const result = feedState?.result || null;
    const current = isCurrent(result, now, feedState?.error);
    outlook.replaceChildren();
    if (current && result?.forecast && result.week?.length) {
      const f = result.forecast;
      outlook.append(h("section", { class: "card climate-card" }, h("h3", {}, "Verwarmen deze week"),
        h("p", { class: "hint" }, forecastSource(f, tz) + ". Voorspelde uurprijzen zijn voorlopig. Het comfortadvies kijkt maximaal 24 uur vooruit."),
        table(["Dag", "Stroom per kWh", "Gas per m³ vanaf 06:00", "CV / warmtepomp"], result.week.map((p) => [
          new Date(p.day + "T12:00Z").toLocaleDateString("nl-NL", { weekday: "short", day: "numeric", timeZone: tz }),
          isNum(p.average) ? eur.format(p.average) + (p.forecast ? " · voorlopig" : "") + (p.known < p.total ? " · onvolledig" : "") : "Onbekend",
          isNum(p.gas) ? eur.format(p.gas) : "Onbekend",
          p.heating ? eur.format(p.heating.gas_eur_per_useful_kwh) + " / " + eur.format(p.heating.pump_eur_per_useful_kwh) : "Geen vergelijking",
        ]), "Variabele contractprijzen en verwarmingsscenario"),
        h("p", { class: "hint" }, "Gemiddelde stroomprijs over de beschikbare kwartieren. Vergelijking per kWh nuttige warmte bij gelijkmatige vraag, alleen met ingestelde aannames en volledige dagprijzen.")));
    }
    const failed = result?.climate_status === "error";
    feedNotice.textContent = feedState?.error ? refreshNotice(feedState, result?.timezone || tz)
      : failed ? sentences(result.climate_reason || "Het klimaatadvies kon niet worden berekend", "De andere adviezen blijven geldig") : "";
    feedNotice.hidden = !feedNotice.textContent;
    if (!zones.length) {
      pick.hidden = true;
      const open = (res.suggestions || []).filter((s) => !s.exists);
      content.replaceChildren(h("section", { class: "card climate-card" }, h("h3", {}, "Nog geen klimaatzones"),
        h("p", { class: "sub" }, "Klimaatadvies werkt per ruimte: een temperatuursensor en de bronnen die de ruimte verwarmen of koelen. HEW leert daaruit hoe snel ze opwarmt en afkoelt, en geeft dan een prognose en zo mogelijk een goedkoper moment om te verwarmen."),
        open.length ? h("p", { class: "sub" }, "HEW stelt " + (open.length === 1 ? "1 zone" : open.length + " zones") + " voor uit je koppelingen: " + open.map((s) => s.name).join(", ") + ".") : null,
        h("div", { class: "row advice-acts" }, h("a", { class: "btn primary", href: open.length ? ZONES + "/" + NEW + "/" + encodeURIComponent(open[0].sensor) : ZONES + "/" + NEW }, open.length ? "Voorstel bekijken" : "Zone toevoegen"),
          h("a", { class: "btn-link", href: "#/advies/apparaten" }, "Alle zones en voorstellen"))));
      return;
    }
    if (!zones.some((z) => z.config.id === chosenZone)) chosenZone = zones[0].config.id;
    pick.replaceChildren(...zones.map((z) => h("option", { value: z.config.id }, z.config.name)));
    pick.value = chosenZone;
    pick.hidden = zones.length < 2;
    const view = zones.find((z) => z.config.id === chosenZone);
    const weather = ctx.weather?.() || null;
    // an answer that is not current is not shown as advice (the same rule as the tile and Adviezen)
    const entries = current ? climateEntries(result, view.config.id) : [];
    keepUi(content, () => content.replaceChildren(
      kpiRow(climateKpis(view, { weather, devices, now, tz })),
      ...climateAdviceCards(entries, view, { weather, devices, now, tz, weatherHours, profile: profiles.get(view.config.id) || null,
        importOnly: !!result?.import_only, stale: !!result && !current }),
      h("p", { class: "hint" }, "HEW stuurt geen apparaten aan. Een klimaatadvies is een advies; zet je airco of verwarming zelf aan of pas je eigen schema aan.")));
  }

  load();
  loadWeather();
  const offFeed = feed.subscribe((st) => { feedState = st; draw(); });
  const offThermal = onThermal(ctx, load);
  // the weather follows the stream (a new forecast, or the first snapshot); the room value comes with the zones,
  // read again on new plugin readings (at most once a minute)
  const offLive = ctx.subscribe?.((c) => {
    if (c.type === "weather" || c.type === "snapshot") { draw(); loadWeather(); }
    else if ((c.type === "plugin" || c.type === "plugins") && Date.now() - loadedAt >= INDOOR_REFRESH_MS) load();
  }) || (() => {});
  return () => { stopped = true; offFeed(); offThermal(); offLive(); };
}
