// Klimaat in Energieadvies (#181 K9): the thermal zones the climate advice is
// about, what the gateway learned about each of them, the user's comfort per
// zone and the Klimaatadvies section. Routes (the shell is advice.js):
//   #/advies/klimaat                      Klimaatadvies: the zone now, its
//                                         profile state and the advice slot
//   #/advies/zones/nieuw[/<sensor>]       a new zone (from a suggestion)
//   #/advies/zones/<id>                   its thermal profile: values with
//                                         origin and confidence, model and
//                                         learning quality, episodes
//   #/advies/zones/<id>/bewerken          the zone editor (sensor, sources,
//                                         coupling)
//   #/advies/instellingen/comfort/<id>    the comfort of a zone
// The zone list is part of Apparaten en profielen (zonesCard). The gateway
// learns (internal/thermal) and publishes a profile per zone; this module only
// shows it and sends the user's choices, and it never switches a device. The
// stream's "thermal" event reloads what is shown. Amounts of an alternative
// that was not carried out are "verwacht", never "bespaard"; "gerealiseerd"
// only where the advice was carried out and measured (R4). The texts are
// built by the exported pure functions, which the tests check.
import { h, api, clockOf, clockText, dayKey, zonedISO, sentences } from "./util.js";
import { chip, originText, menu } from "./appliances.js";
import { track, formLifecycle } from "./unsaved.js";
import { ageText } from "./weather.js";

export const ADVICE = "#/advies";
export const CLIMATE = "#/advies/klimaat";
export const ZONES = "#/advies/zones";
export const COMFORT = "#/advies/instellingen/comfort";
export const NEW = "nieuw";
const EDIT = "bewerken";
export const DEFAULT_TZ = "Europe/Amsterdam"; // until the gateway names its zone

// the gateway's rules and limits (internal/thermal; start values of §5.4/§8)
export const MIN_EVIDENCE = 5; // observations for "redelijk"
const MIN_HORIZON_N = 24; // test origins before a horizon is judged
export const CALIBRATION_N = 30; // evaluated prognoses before percentages
const MAX_NAME = 60;
const MIN_TARGET_C = 5;
const MAX_TARGET_C = 30;
const MAX_BAND_C = 3;
const MIN_NIGHT_C = 5;
const MAX_NIGHT_C = 25;
const MIN_COOL_MAX_C = 18;
const MAX_COOL_MAX_C = 35;
const MAX_AWAY = 8;
const DEFAULT_MAX_FLEX_MIN = 240;
const DEFAULT_MAX_SCHEDULE = 28;
const DEFAULT_BAND_C = 0.5;
const FLEX_STEP_MIN = 15;
// the manual values the gateway accepts per field name (thermal fieldLimits)
export const FIELD_LIMITS = {
  k: [0, 0.5], rise_30: [-10, 10], rise_60: [-10, 10], rise_120: [-15, 15], afterrun: [-3, 3], kwh_per_c: [0, 20], kwh_per_h: [0, 10], afterrun_kwh: [0, 5],
};
const RELOAD_DEBOUNCE_MS = 400; // "thermal" events closer together than this give one reload
const MS_PER_MINUTE = 60000;
const MS_PER_DAY = 24 * 60 * MS_PER_MINUTE;
const DAYS_AHEAD = 8; // the next comfort target is looked for this many days ahead

const nf = (min, max) => new Intl.NumberFormat("nl-NL", { minimumFractionDigits: min, maximumFractionDigits: max });
const nf0 = nf(0, 0), nf1 = nf(1, 1), nf2 = nf(0, 2), nf3 = nf(0, 3);
const eur = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const isNum = (v) => typeof v === "number" && Number.isFinite(v);
const signed = (v, f = nf1) => (v > 0 ? "+" : v < 0 ? "−" : "") + f.format(Math.abs(v));

// ---------- labels ----------

export const SOURCE_KIND = { airco: "Airco", radiator: "Elektrische radiator", cv: "CV" };
const SOURCE_WORD = { airco: "airco", radiator: "radiator", cv: "CV" };
export const SENSOR_CLASS = { room: "kamersensor", in_device: "sensor in het apparaat", return_air: "retourlucht van de airco" };
// the state of a zone's profile: chip text and tone
export const ZONE_STATUS = {
  learning: ["Eerste analyse", "learn"],
  relearning: ["Wordt opnieuw geanalyseerd", "learn"],
  paused: ["Gepauzeerd", "muted"],
  building: ["In opbouw", "learn"],
  ready: ["Redelijk", "ok"],
};
export const EXECUTED = { advised: "ja, advies gevolgd", reference: "eigen schema", other: "anders dan gepland", unknown: "onbekend (niet gemeten)" };
export const WEEKDAY_SHORT = ["ma", "di", "wo", "do", "vr", "za", "zo"]; // 1 = maandag, as the gateway counts
// day groups of a comfort period, as the select offers them
export const DAY_GROUPS = [
  ["ma–vr", [1, 2, 3, 4, 5]], ["za–zo", [6, 7]], ["elke dag", [1, 2, 3, 4, 5, 6, 7]],
  ...WEEKDAY_SHORT.map((d, i) => [d, [i + 1]]),
];

/** The days of a comfort period as text: "ma–vr", "za–zo", "elke dag", else "ma, wo, vr". */
export function daysText(days) {
  const set = [...new Set(days || [])].sort((a, b) => a - b);
  const group = DAY_GROUPS.find(([, ds]) => ds.length === set.length && ds.every((d, i) => d === set[i]));
  if (group) return group[0];
  return set.map((d) => WEEKDAY_SHORT[d - 1]).filter(Boolean).join(", ") || "geen dagen";
}

/** "20 °C", "19,5 °C"; "onbekend" without a value. */
export function tempText(v) {
  return isNum(v) ? (Number.isInteger(v) ? nf0.format(v) + " °C" : nf1.format(v) + " °C") : "onbekend";
}

/** Minutes as "2 uur", "1 uur 30 min", "45 min"; "0 min" for none. */
export function minutesText(min) {
  if (!isNum(min) || min <= 0) return "0 min";
  const hours = Math.floor(min / 60), rest = Math.round(min % 60);
  if (!hours) return rest + " min";
  return hours + " uur" + (rest ? " " + rest + " min" : "");
}

// ---------- zones, sources and sensors ----------

const byId = (devices) => new Map((devices || []).map((d) => [d.id, d]));

/** The name of a source in a zone: "Airco", "CV (woning)"; with the device's name when the kind occurs twice. */
export function sourceName(src, devices, sources = [src]) {
  if (src.kind === "cv") return src.device_id ? "CV (woning)" : "CV (woning, niet gemeten)";
  const label = SOURCE_KIND[src.kind] || src.kind;
  const twice = sources.filter((s) => s.kind === src.kind).length > 1;
  const name = byId(devices).get(src.device_id)?.name;
  return twice && name ? label + " “" + name + "”" : label;
}

/** A source in a sentence: "de airco", "de radiator", "de CV". */
function sourceWord(src, devices, sources) {
  if (src.kind === "cv") return "de CV";
  const twice = (sources || []).filter((s) => s.kind === src.kind).length > 1;
  const name = byId(devices).get(src.device_id)?.name;
  return twice && name ? "“" + name + "”" : "de " + (SOURCE_WORD[src.kind] || src.kind);
}

/** The sources of a zone: "Airco · CV (woning)"; "geen bronnen". */
export function sourcesText(cfg, devices) {
  const list = cfg?.sources || [];
  return list.length ? list.map((s) => sourceName(s, devices, list)).join(" · ") : "geen bronnen";
}

/**
 * The zone's sensor in words with a warning chip when it is not a room
 * sensor: {text, warn: [text, tone] | null}. view: the zone as the API shows
 * it (config.sensor, sensor.class).
 */
export function sensorText(view, devices) {
  const id = view?.config?.sensor;
  const d = byId(devices).get(id);
  const cls = view?.sensor?.class || d?.sensor_class || "";
  const linked = d?.link_sensor && d?.sensor ? byId(devices).get(d.sensor) : null;
  if (!d) return { text: "sensor niet gevonden", warn: ["Niet beschikbaar", "warn"] };
  switch (cls) {
    case "room":
      return { text: linked ? "kamersensor (extern: " + linked.name + ")" : "kamersensor (" + d.name + ")", warn: null };
    case "in_device":
      return { text: "sensor in " + d.name, warn: ["in apparaat", "warn"] };
    case "return_air":
      return { text: "retourlucht van " + d.name, warn: ["niet representatief", "warn"] };
  }
  return { text: d.name, warn: null };
}

/** The zones a zone is coupled with, by name: "Kamer 4"; "—" when none. */
export function coupledText(cfg, zones) {
  const names = (cfg?.coupled_with || []).map((id) => (zones || []).find((z) => z.config.id === id)?.config.name).filter(Boolean);
  return names.length ? names.join(", ") : "—";
}

/** The chip of a zone's profile: its state, "Hoog" when what it rests on is learned with high confidence. */
export function zoneChip(view, profile = null) {
  const [text, tone] = ZONE_STATUS[view?.status] || ZONE_STATUS.building;
  // ready only through your own values: nothing learned yet, so no confidence to show
  const progress = view?.progress || [];
  if (view?.status === "ready" && progress.length && progress.every((p) => p.seen < p.needed)) return ["Eigen waarden", "muted"];
  if (view?.status !== "ready" || !profile) return [text, tone];
  const rise = (profile.sources || []).map((sp) => fieldOf(sp, "rise_60")).filter((f) => f?.value != null);
  const high = profile.k?.confidence === "high" && rise.some((f) => f.confidence === "high");
  return high ? ["Hoog", "ok"] : [text, tone];
}

/** How far learning is, from the zone's progress: "3 van minstens 5 opwarmmomenten met de airco gezien · …". */
export function progressText(view, devices) {
  const sources = view?.config?.sources || [];
  const parts = (view?.progress || []).map((p) => {
    const seen = p.seen + " van minstens " + p.needed;
    if (p.field === "k") return seen + " afkoelperioden zonder verwarming";
    const { source, mode } = fieldParts(p.field);
    // without the zone's sources (the advice's learning state) the kind in the key names it
    const [kind, device_id = ""] = source.split(":");
    const src = sources.find((s) => s.kind + ":" + s.device_id === source) || (kind ? { kind, device_id } : null);
    const what = mode === "cool" ? "koelmomenten" : "opwarmmomenten";
    return seen + " " + what + (src ? " met " + sourceWord(src, devices, sources) : "");
  });
  return parts.length ? parts.join(" · ") + " gezien" : "";
}

/** The notes of a zone: what makes its profile less certain (sensor, CV, coupling, pause, behaviour). */
export function zoneNotes(view, profile, zones) {
  const out = [];
  const cls = view?.sensor?.class;
  if (cls === "return_air") out.push("De temperatuur komt van de retourlucht van de airco: die meet tijdens verwarmen enkele graden te hoog. Geen stellig advies tot je een kamersensor koppelt.");
  else if (cls === "in_device") out.push("De sensor zit in het apparaat zelf: bruikbaar, maar hoogstens redelijk betrouwbaar.");
  // the gateway's own note, unless it says what the class note above already said
  if (view?.sensor?.note && !(cls === "in_device" || cls === "return_air")) out.push(view.sensor.note);
  if ((view?.config?.sources || []).some((s) => s.kind === "cv" && !s.device_id) || profile?.cv_unknown) {
    out.push("De CV-warmte wordt niet gemeten: die telt als achtergrondwarmte, met een wat bredere marge.");
  }
  if ((view?.config?.coupled_with || []).length) out.push("Gekoppeld met een andere zone: bredere onzekerheid en geen advies dat deze zone verwarmt “voor” de andere.");
  const suggested = (profile?.coupling_suggested || []).filter((id) => !(view?.config?.coupled_with || []).includes(id))
    .map((id) => (zones || []).find((z) => z.config.id === id)?.config.name).filter(Boolean);
  if (suggested.length) out.push("Voorstel: koppel deze zone met " + suggested.join(", ") + " — ze koelen vaak tegelijk en even snel af (bijvoorbeeld door een open deur). Je kiest dat zelf onder Aanpassen.");
  if (view?.status === "paused") out.push("Leren staat op pauze. Nieuwe metingen blijven bewaard en worden verwerkt zodra je hervat.");
  if (view?.status === "relearning") out.push("De zone wordt opnieuw geanalyseerd, bijvoorbeeld na een andere sensor of andere bronnen. Oude geleerde waarden tellen niet meer; de nieuwe verschijnen als de analyse klaar is.");
  if (view?.status === "learning") out.push("De eerste analyse van de historie loopt; dat kan even duren.");
  if ((profile?.behaviour || []).length) out.push("Gedrag veranderd: de laatste 4 weken wijken duidelijk af van de 90 dagen ervoor, dus het profiel volgt de laatste 4 weken.");
  return out;
}

// ---------- profile fields ----------

/** The parts of a field key: "airco:abc/heat/rise_60" -> {source, mode, name}; "k" -> {name: "k"}. */
export function fieldParts(key) {
  const parts = String(key || "").split("/");
  if (parts.length === 3) return { source: parts[0], mode: parts[1], name: parts[2] };
  return { source: "", mode: "", name: parts[0] };
}

/** A field of a source profile by name. */
function fieldOf(sp, name) {
  return (sp?.fields || []).find((f) => fieldParts(f.key).name === name) || null;
}

const RISE_AFTER = { rise_30: "na 30 min", rise_60: "na 1 u", rise_120: "na 2 u" };

/** The label of a field: "Passief afkoelen (k)", "Opwarmen airco na 1 u", "Energie per °C (airco)". */
/** A source in a label: "airco", "radiator", "CV"; its name when the zone has two of a kind. */
function shortSource(src, devices, sources) {
  return src.kind === "cv" ? "CV" : sourceName(src, devices, sources).replace(/^Elektrische radiator/, "radiator").replace(/^Airco/, "airco");
}

export function fieldLabel(key, sources, devices) {
  const { source, mode, name } = fieldParts(key);
  if (name === "k") return "Passief afkoelen (k)";
  const src = (sources || []).find((s) => s.kind + ":" + s.device_id === source) || { kind: source.split(":")[0], device_id: source.split(":")[1] || "" };
  const word = shortSource(src, devices, sources);
  if (RISE_AFTER[name]) return (mode === "cool" ? "Koelen " : "Opwarmen ") + word + " " + RISE_AFTER[name];
  if (name === "afterrun") return "Naloop na uitzetten (" + word + ")";
  if (name === "kwh_per_c") return "Energie per °C (" + word + ")";
  if (name === "kwh_per_h") return "Energie per uur aan (" + word + ")";
  if (name === "afterrun_kwh") return "Energie naloop (" + word + ")";
  return key;
}

/** The value of a field: "0,03 per uur", "+1,2 °C", "0,5 kWh per °C"; "onbekend" without a value. */
export function fieldValueText(f) {
  const v = f?.value;
  if (!isNum(v)) return "onbekend";
  switch (fieldParts(f.key).name) {
    case "k": return nf3.format(v) + " per uur";
    case "rise_30": case "rise_60": case "rise_120": case "afterrun": return signed(v) + " °C";
    case "kwh_per_c": return nf2.format(v) + " kWh per °C";
    case "kwh_per_h": return nf2.format(v) + " kWh per uur";
    case "afterrun_kwh": return nf2.format(v) + " kWh";
  }
  return nf2.format(v) + (f.unit ? " " + f.unit : "");
}

/** Whether a field can never be measured per zone: the energy of the house-wide CV, or a CV without any measurement. */
function unmeasurable(f, sp) {
  if (sp?.source?.kind !== "cv") return false;
  const name = fieldParts(f.key).name;
  return !sp.source.device_id || name.startsWith("kwh") || name === "afterrun_kwh";
}

/** Where a field's value comes from: "gemeten", "handmatig vastgezet", "niet meetbaar per zone", "nog niet gezien", "—". */
export function originLabel(f, sp = null) {
  if (f?.origin === "manual") return originText(f);
  if (f?.origin === "measured") return "gemeten";
  if (unmeasurable(f, sp)) return "niet meetbaar per zone";
  if (sp && !sp.episodes && sp.mode === "cool") return "seizoen nog niet gezien";
  if (f?.candidate) return "in opbouw";
  return "—";
}

/** How sure a field is as a chip: [text, tone]. A manual value is an assumption. */
export function confidenceChip(f, sp = null) {
  if (f?.origin === "manual") return ["Aanname", ""];
  if (unmeasurable(f, sp)) return ["Geen bron", "warn"];
  if (f?.value != null) {
    if (f.confidence === "high") return ["Hoog", "ok"];
    if (f.confidence === "medium") return ["Redelijk", "ok"];
    return ["In opbouw", "learn"];
  }
  if (f?.candidate || (isNum(f?.sample) && f.sample > 0)) return ["In opbouw", "learn"];
  return ["—", ""];
}

/** The spread of a field with its evidence: "0,02–0,04 (11)", "2 van 5", "—". */
export function spreadText(f, sp = null) {
  if (unmeasurable(f, sp) || f?.origin === "manual") return f?.origin === "manual" ? "jouw waarde" : "—";
  const n = isNum(f?.sample) ? f.sample : 0;
  const s = f?.spread;
  if (f?.value != null && s && isNum(s.p10) && isNum(s.p90)) {
    const show = (v) => fieldValueText({ ...f, value: v }).replace(/ (per uur|°C|kWh per °C|kWh per uur)$/, "");
    const lo = show(s.p10), hi = show(s.p90);
    return (lo === hi ? lo : lo + "–" + hi) + " (" + n + ")";
  }
  if (f?.value != null) return "(" + n + ")";
  return n < MIN_EVIDENCE ? n + " van " + MIN_EVIDENCE : "spreiding te groot (" + n + ")";
}

// the words before the value that lost to the shown one
const CANDIDATE_PREFIX = { manual: "jouw waarde", measured: "geleerd", unknown: "geleerd" };

/** The other value of a field below the shown one: "geleerd (in opbouw): +0,9 °C", "jouw waarde: 0,03 per uur"; "" when none. */
export function candidateText(f) {
  const c = f?.candidate;
  if (!c || !isNum(c.value)) return "";
  const text = fieldValueText({ ...f, value: c.value });
  if (f.value != null && text === fieldValueText(f)) return "";
  const prefix = CANDIDATE_PREFIX[c.origin] || CANDIDATE_PREFIX.measured;
  const unsure = c.origin !== "manual" && c.confidence !== "medium" && c.confidence !== "high" ? " (in opbouw)" : "";
  return prefix + unsure + ": " + text;
}

/** The rows of the field table: k first, then per source and mode its fields. [{f, sp}] */
export function fieldRows(profile) {
  if (!profile) return [];
  const rows = profile.k ? [{ f: profile.k, sp: null }] : [];
  for (const sp of profile.sources || []) for (const f of sp.fields || []) rows.push({ f, sp });
  return rows;
}

/** The manual value a learned value is pinned at: rounded as the gateway keeps it, within its limits. */
export function pinValue(f) {
  const [lo, hi] = FIELD_LIMITS[fieldParts(f.key).name] || [-Infinity, Infinity];
  return Math.min(hi, Math.max(lo, Math.round(f.value * 1000) / 1000));
}

/** The configuration with a field pinned (pin) or let go (unpin), its manual value kept as an assumption. */
export function withPin(cfg, f, pin) {
  const manual = { ...(cfg.manual || {}) };
  const pinned = new Set(cfg.pinned || []);
  if (pin) {
    if (!isNum(manual[f.key]) || f.origin !== "manual") manual[f.key] = pinValue(f);
    pinned.add(f.key);
  } else pinned.delete(f.key);
  return { ...cfg, manual, pinned: [...pinned] };
}

/** The configuration with a manual value set (value null: removed, and unpinned). */
export function withManual(cfg, key, value, pin) {
  const manual = { ...(cfg.manual || {}) };
  const pinned = new Set(cfg.pinned || []);
  if (value == null) { delete manual[key]; pinned.delete(key); } else {
    manual[key] = value;
    if (pin) pinned.add(key); else pinned.delete(key);
  }
  return { ...cfg, manual, pinned: [...pinned] };
}

/** Why a manual value is refused, or "" when it fits the gateway's limits. */
export function manualProblem(key, value) {
  const [lo, hi] = FIELD_LIMITS[fieldParts(key).name] || [];
  if (!isNum(value)) return "Vul een getal in.";
  if (isNum(lo) && (value < lo || value > hi)) return "Kies een waarde van " + nf3.format(lo) + " tot " + nf3.format(hi) + ".";
  return "";
}

// ---------- key figures and model quality ----------

/** The median difference inside − outside of the passive periods shown (°C), or null. */
function passiveDelta(episodes) {
  const d = (episodes || []).filter((e) => e.kind === "passive" && isNum(e.t_out)).map((e) => (e.t_start + e.t_end) / 2 - e.t_out).sort((a, b) => a - b);
  return d.length ? d[Math.floor(d.length / 2)] : null;
}

/**
 * The key figures of a profile: [{label, value, hint, muted}]: passive
 * cooling, the first source's heating in its first hour, its energy per °C
 * and the model at 3 hours against a simple prognosis.
 */
export function profileKpis(pv, devices) {
  const p = pv?.profile;
  const sources = pv?.config?.sources || [];
  const out = [];
  const k = p?.k;
  const delta = passiveDelta(pv?.episodes);
  if (k?.value != null) {
    const perHour = isNum(delta) ? nf1.format(k.value * delta) + " °C/u" : fieldValueText(k);
    const hint = [isNum(delta) ? "bij " + nf0.format(delta) + " °C verschil" : "", k.origin === "manual" ? "jouw waarde" : (k.sample || 0) + " perioden",
      k.spread && k.value ? "±" + nf0.format(Math.round(((k.spread.p90 - k.spread.p10) / 2 / k.value) * 100)) + " %" : ""].filter(Boolean).join(" · ");
    out.push({ label: "Afkoelen zonder verwarming", value: perHour, hint });
  } else {
    out.push({ label: "Afkoelen zonder verwarming", value: "onbekend", muted: true, hint: (k?.sample || 0) + " van minstens " + MIN_EVIDENCE + " perioden" });
  }
  const heat = (p?.sources || []).filter((sp) => sp.mode === "heat" && sp.source.kind !== "cv");
  const sp = heat.find((x) => fieldOf(x, "rise_60")?.value != null) || heat[0] || (p?.sources || [])[0];
  if (sp) {
    const word = shortSource(sp.source, devices, sources);
    const r = fieldOf(sp, "rise_60");
    out.push(r?.value != null
      ? { label: (sp.mode === "cool" ? "Koelen " : "Opwarmen ") + word + ", 1e uur", value: fieldValueText(r),
        hint: r.origin === "manual" ? "jouw waarde" : [sp.episodes + " momenten", spreadText(r, sp).replace(/ \(\d+\)$/, "")].filter(Boolean).join(" · ") }
      : { label: (sp.mode === "cool" ? "Koelen " : "Opwarmen ") + word + ", 1e uur", value: "onbekend", muted: true, hint: sp.episodes + " van minstens " + MIN_EVIDENCE + " momenten" });
    const e = fieldOf(sp, "kwh_per_c");
    // metered: the source has its own meter; energy "manual": its energy rests on your own value (an assumption)
    const metered = sp.capability?.metered ?? sp.capability?.energy === "metered";
    out.push(e?.value != null
      ? { label: "Energie per °C (" + word + ")", value: nf2.format(e.value) + " kWh", hint: e.origin === "manual" ? "jouw waarde (aanname)" : "gemeten · " + (e.sample || 0) + " momenten" }
      : sp.capability?.energy === "manual"
        ? { label: "Energie (" + word + ")", value: "jouw aanname", hint: metered ? "uit je eigen waarde per uur; de meter leert mee" : "uit je eigen waarde per uur; geen eigen meter" }
        : { label: "Energie per °C (" + word + ")", value: "onbekend", muted: true, hint: metered ? (e?.sample || 0) + " van minstens " + MIN_EVIDENCE + " momenten met meter" : "geen eigen meter: geen energie of bedrag" });
  }
  const hq = (p?.backtest?.horizons || []).find((x) => x.hours === 3);
  const base = hq ? [hq.persistence, hq.yesterday].filter(isNum) : [];
  out.push(hq && isNum(hq.model)
    ? { label: "Modelkwaliteit 3 u", value: nf1.format(hq.model) + " °C", hint: base.length ? "eenvoudige voorspelling " + nf1.format(Math.min(...base)) + " °C" : "nog geen vergelijking" }
    : { label: "Modelkwaliteit 3 u", value: "nog onbekend", muted: true, hint: (hq?.n || 0) + " van " + MIN_HORIZON_N + " toetsmomenten" });
  return out;
}

/** The rows of the model quality table: [horizon, profile, persistence, yesterday, shown]. */
export function horizonRows(backtest) {
  const c = (v) => (isNum(v) ? nf1.format(v) + " °C" : "—");
  return (backtest?.horizons || []).map((x) => {
    let shown;
    if (x.show) shown = "ja (n " + x.n + ")";
    else if ((x.n || 0) < MIN_HORIZON_N || !isNum(x.model)) shown = "nog niet: " + (x.n || 0) + " van " + MIN_HORIZON_N + " toetsmomenten";
    else {
      const pers = isNum(x.persistence) ? x.persistence : Infinity, yest = isNum(x.yesterday) ? x.yesterday : Infinity;
      shown = "nee: " + (pers <= yest ? "gelijk blijven" : "zelfde uur gisteren") + " is beter";
    }
    return [x.hours + " u", c(x.model), c(x.persistence), c(x.yesterday), shown];
  });
}

/** How long and from what the profile learned: "Geleerd uit 12 nov – 13 dec · laatste update 14:05 · leren aan". */
export function learnedText(pv, tz, today) {
  const p = pv?.profile;
  const parts = [];
  if (p?.period?.from && p?.period?.to) {
    const day = (iso) => new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "short", timeZone: tz }).format(new Date(iso));
    parts.push("Geleerd uit " + day(p.period.from) + " – " + day(p.period.to));
  } else parts.push("Nog geen bruikbare perioden");
  const c = p?.counts || pv?.counts;
  if (c) parts.push(c.passive + " afkoelperioden, " + c.heat + " keer opwarmen" + (c.cool ? ", " + c.cool + " keer koelen" : ""));
  parts.push(pv?.analysed_at ? "laatste analyse " + clockText(pv.analysed_at, tz, today) : "nog niet geanalyseerd");
  parts.push(pv?.config?.learning === "paused" ? "leren gepauzeerd" : "leren aan");
  return parts.join(" · ");
}

// ---------- learning quality (R4) ----------

/** The plan of a recorded forecast in words: "prognose bij je eigen schema · airco aan 05:15". */
export function planText(f, cfg, devices, tz, today) {
  const kind = f.kind === "strategy" ? "advies" + (f.strategy ? " (" + f.strategy + ")" : "") : "prognose bij je eigen schema";
  const first = (f.plan || []).find((s) => (s.on || []).length);
  if (!first) return kind + " · niets aan";
  const sources = cfg?.sources || [];
  const src = sources.find((s) => s.kind + ":" + s.device_id === first.on[0].source);
  const word = src ? sourceName(src, devices, sources).toLowerCase().replace(/^elektrische /, "") : "bron";
  return kind + " · " + word + " aan " + clockText(first.at, tz, today);
}

/**
 * One row of the recorded forecasts: [issued, plan, executed, target,
 * error, energy, cost]. Measured values say "gemeten"; an amount is
 * "gerealiseerd" only where the advice was carried out and measured; a plan
 * not carried out keeps "verwacht" (R4). Never "bespaard".
 */
export function forecastRow(f, cfg, devices, tz, today) {
  const o = f.outcome;
  const issued = clockText(f.issued_at, tz, today);
  const plan = planText(f, cfg, devices, tz, today);
  if (!o) {
    const exp = [isNum(f.expected_kwh) ? "verwacht " + nf2.format(f.expected_kwh) + " kWh" : "", isNum(f.expected_cost) ? "verwacht " + eur.format(f.expected_cost) : ""];
    return [issued, plan, "nog niet nagerekend (na " + clockText(f.horizon_end, tz, today) + ")", "—", "—", exp[0] || "onbekend", exp[1] || "onbekend"];
  }
  const target = o.target_hit == null ? "geen doel in de horizon" : o.target_hit ? "gehaald" : "niet gehaald";
  const errs = Object.entries(o.temp_err || {}).map(([k, v]) => [parseInt(k, 10), v]).filter(([hr, v]) => isNum(hr) && isNum(v))
    .sort((a, b) => a[0] - b[0]).map(([hr, v]) => hr + " u " + signed(v) + " °C");
  const energy = isNum(o.measured_kwh)
    ? nf2.format(o.measured_kwh) + " kWh gemeten" + (isNum(f.expected_kwh) ? " (verwacht " + nf2.format(f.expected_kwh) + ")" : "")
    : isNum(f.expected_kwh) ? "verwacht " + nf2.format(f.expected_kwh) + " kWh · niet gemeten" : "onbekend";
  const realised = o.executed === "advised" && isNum(o.measured_cost);
  const cost = isNum(o.measured_cost)
    ? eur.format(o.measured_cost) + (realised ? " gerealiseerd (gemeten)" : " gemeten")
    : isNum(f.expected_cost) ? "verwacht " + eur.format(f.expected_cost) + " · niet gemeten" : "onbekend";
  return [issued, plan, EXECUTED[o.executed] || EXECUTED.unknown, target, errs.length ? errs.join(" · ") : "niet gemeten", energy, cost];
}

/**
 * The key figures of the learning quality: [{label, value, hint, muted}]
 * from GET /quality and the recorded forecasts. No percentage of reaching a
 * target before the prognoses are calibrated (R2).
 */
export function qualityKpis(q, forecasts) {
  const out = [];
  const hz = (q?.horizons || []).filter((x) => x.n > 0 && isNum(x.mae));
  const best = hz.sort((a, b) => b.n - a.n || a.hours - b.hours)[0];
  out.push(best
    ? { label: "Prognosefout " + best.hours + " u", value: nf1.format(best.mae) + " °C", hint: best.n + " prognoses · gemiddeld" }
    : { label: "Prognosefout", value: "nog onbekend", muted: true, hint: "nog geen prognose nagerekend" });
  out.push(q?.target_n > 0 && isNum(q.target_hit)
    ? { label: "Doel gehaald (conservatief)", value: Math.round(q.target_hit * q.target_n) + " van " + q.target_n, hint: "waar het scenario dat voorspelde" }
    : { label: "Doel gehaald (conservatief)", value: "nog onbekend", muted: true, hint: "nog geen doel om aan te toetsen" });
  const done = (forecasts || []).filter((f) => f.outcome && (f.outcome.executed === "advised" || f.outcome.executed === "reference")
    && isNum(f.outcome.measured_kwh) && isNum(f.expected_kwh) && f.expected_kwh > 0);
  if (done.length) {
    const m = done.reduce((s, f) => s + f.outcome.measured_kwh, 0), e = done.reduce((s, f) => s + f.expected_kwh, 0);
    const diff = Math.round((m / e - 1) * 100);
    out.push({ label: "Energie gemeten vs verwacht", value: (diff > 0 ? "+" : diff < 0 ? "−" : "") + Math.abs(diff) + " %",
      hint: done.length + " uitgevoerde " + (done.length === 1 ? "plan" : "plannen") + " met meter" });
  } else out.push({ label: "Energie gemeten vs verwacht", value: "onbekend", muted: true, hint: "nog geen uitgevoerd plan met meter" });
  out.push(q?.calibrated
    ? { label: "Percentages", value: "ja", hint: "gekalibreerd op " + q.evaluated + " prognoses" }
    : { label: "Percentages", value: "nog niet", muted: true, hint: "pas na " + CALIBRATION_N + " nagerekende prognoses die kloppen" });
  return out;
}

/** The chip of the calibration: ["Kalibratie: 12 van 30", "learn"] or ["Gekalibreerd", "ok"]. */
export function calibrationChip(q) {
  if (q?.calibrated) return ["Gekalibreerd", "ok"];
  return ["Kalibratie: " + Math.min(q?.evaluated || 0, CALIBRATION_N) + " van " + CALIBRATION_N, "learn"];
}

/** The rows of the measured quality per horizon: [horizon, n, error, bias, in band]. */
export function outcomeRows(q) {
  return (q?.horizons || []).map((x) => [x.hours + " u", String(x.n || 0),
    isNum(x.mae) ? nf1.format(x.mae) + " °C" : "—",
    isNum(x.bias) ? signed(x.bias) + " °C" : "—",
    isNum(x.coverage) ? nf0.format(x.coverage * 100) + " %" : "—"]);
}

// ---------- comfort ----------

/** The weekday (1 Monday .. 7 Sunday) of a calendar day "YYYY-MM-DD". */
function isoWeekday(day) {
  const d = new Date(day + "T12:00:00Z").getUTCDay();
  return d === 0 ? 7 : d;
}
const addDays = (day, n) => new Date(Date.parse(day + "T12:00:00Z") + n * MS_PER_DAY).toISOString().slice(0, 10);

/** The first comfort target at or after now: {day, at, target_c, days} or null (away periods skipped). */
export function nextTarget(comfort, now, tz) {
  const today = dayKey(now, tz);
  const away = (comfort?.away || []).map((a) => [Date.parse(a.from), Date.parse(a.to)]);
  for (let i = 0; i < DAYS_AHEAD; i++) {
    const day = addDays(today, i);
    const wd = isoWeekday(day);
    const hits = (comfort?.schedule || []).filter((p) => (p.days || []).includes(wd)).sort((a, b) => a.at.localeCompare(b.at));
    for (const p of hits) {
      const when = Date.parse(zonedISO(day, p.at, tz));
      if (when < now || away.some(([f, t]) => when >= f && when < t)) continue;
      return { day, at: p.at, target_c: p.target_c, days: p.days };
    }
  }
  return null;
}


/** The comfort of a zone in one line: "ma–vr 07:00 20 °C · ±0,5 °C · nachtminimum 15 °C". */
export function comfortSummary(comfort) {
  const c = comfort || {};
  const sched = (c.schedule || []).slice().sort((a, b) => daysText(a.days).localeCompare(daysText(b.days)) || a.at.localeCompare(b.at))
    .map((p) => daysText(p.days) + " " + p.at + " " + tempText(p.target_c));
  const parts = [sched.length ? sched.join(", ") : "geen schema"];
  parts.push("±" + nf1.format(isNum(c.band_c) && c.band_c > 0 ? c.band_c : DEFAULT_BAND_C) + " °C");
  if (isNum(c.night_min_c)) parts.push("nachtminimum " + tempText(c.night_min_c));
  if (isNum(c.cool_max_c)) parts.push("koelen tot " + tempText(c.cool_max_c));
  if (c.flex?.earlier_min) parts.push("tot " + minutesText(c.flex.earlier_min) + " eerder");
  if (c.flex?.later_min) parts.push("tot " + minutesText(c.flex.later_min) + " later");
  if ((c.away || []).length) parts.push((c.away.length === 1 ? "1 afwezigheid" : c.away.length + " afwezigheden"));
  if (c.notify) parts.push("melding aan");
  return parts.join(" · ");
}

/** Why a comfort setting is refused (the gateway's rules, in its words), or "". limits: the zone list's limits. */
export function comfortProblem(c, limits = {}) {
  const maxSchedule = isNum(limits.max_schedule) ? limits.max_schedule : DEFAULT_MAX_SCHEDULE;
  const maxFlex = isNum(limits.max_flex_min) ? limits.max_flex_min : DEFAULT_MAX_FLEX_MIN;
  if ((c.schedule || []).length > maxSchedule) return "Hoogstens " + maxSchedule + " tijdvakken in het schema.";
  for (const p of c.schedule || []) {
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(p.at || "")) return "Vul bij elk tijdvak een tijd in (UU:MM).";
    if (!isNum(p.target_c) || p.target_c < MIN_TARGET_C || p.target_c > MAX_TARGET_C) return "De gewenste temperatuur ligt tussen " + MIN_TARGET_C + " en " + MAX_TARGET_C + " °C.";
    if (!(p.days || []).length) return "Kies de dagen van het tijdvak om " + p.at + ".";
  }
  const seen = new Set();
  for (const p of c.schedule || []) for (const d of p.days) {
    const key = d + " " + p.at;
    if (seen.has(key)) return "Twee tijdvakken beginnen op " + WEEKDAY_SHORT[d - 1] + " om " + p.at + ".";
    seen.add(key);
  }
  if (!isNum(c.band_c) || c.band_c < 0 || c.band_c > MAX_BAND_C) return "De bandbreedte ligt tussen 0 en " + MAX_BAND_C + " °C.";
  if (c.night_min_c != null && (!isNum(c.night_min_c) || c.night_min_c < MIN_NIGHT_C || c.night_min_c > MAX_NIGHT_C)) return "Het nachtminimum ligt tussen " + MIN_NIGHT_C + " en " + MAX_NIGHT_C + " °C.";
  if (c.cool_max_c != null && (!isNum(c.cool_max_c) || c.cool_max_c < MIN_COOL_MAX_C || c.cool_max_c > MAX_COOL_MAX_C)) return "Het maximum bij koelen ligt tussen " + MIN_COOL_MAX_C + " en " + MAX_COOL_MAX_C + " °C.";
  for (const v of [c.flex?.earlier_min, c.flex?.later_min]) if (!isNum(v) || v < 0 || v > maxFlex) return "Eerder of later starten kan hoogstens " + minutesText(maxFlex) + ".";
  if ((c.away || []).length > MAX_AWAY) return "Hoogstens " + MAX_AWAY + " afwezigheidsperioden.";
  for (const a of c.away || []) {
    if (!a.from || !a.to || !(Date.parse(a.to) > Date.parse(a.from))) return "Een afwezigheid eindigt na haar begin.";
  }
  return "";
}

// ---------- the gateway ----------

/** The thermal API (internal/server thermal.go). */
export function thermalApi(call = api) {
  const z = (id) => "/api/thermal/zones/" + encodeURIComponent(id);
  return {
    list: () => call("GET", "/api/thermal/zones"),
    suggest: () => call("GET", "/api/thermal/zones/suggest"),
    get: (id) => call("GET", z(id)),
    create: (cfg) => call("POST", "/api/thermal/zones", { zone: cfg }),
    update: (id, revision, cfg) => call("PUT", z(id), { revision, zone: cfg }),
    remove: (id, revision) => call("DELETE", z(id) + "?revision=" + encodeURIComponent(revision)),
    profile: (id) => call("GET", z(id) + "/profile"),
    learning: (id, action, clearManual = false) => call("POST", z(id) + "/learning", { action, clear_manual: clearManual }),
    quality: (id) => call("GET", z(id) + "/quality"),
    comfortSuggest: (id) => call("GET", z(id) + "/comfort/suggest"),
    forecasts: (id, from, to) => call("GET", z(id) + "/forecasts?from=" + encodeURIComponent(from) + "&to=" + encodeURIComponent(to)),
  };
}

/** The configuration a PUT sends: the stored one with changes (the service sets id, learning and location). */
export function configOf(view, patch = {}) {
  const c = view.config;
  return { name: c.name, sensor: c.sensor, sources: c.sources || [], comfort: c.comfort, coupled_with: c.coupled_with || [],
    manual: c.manual || {}, pinned: c.pinned || [], ...patch };
}

/**
 * The zone's current room temperature as the gateway reports it (the
 * precedence rule: a linked room sensor first, else the device's own
 * sensor): {value, at, text} or null. The text names where it comes from;
 * return air is never called external.
 */
export function indoorNow(view, devices) {
  const i = view?.indoor;
  if (!i || !isNum(i.value)) return null;
  const name = byId(devices).get(i.device)?.name || "het apparaat";
  let text;
  if (i.origin === "external") text = "kamersensor (extern: " + name + ")";
  else if (i.class === "return_air") text = "retourlucht van " + name + " (eigen sensor)";
  else if (i.class === "in_device") text = "sensor in " + name;
  else text = "kamersensor (" + name + ")";
  const warn = i.class === "return_air" || i.representative === false ? ["niet representatief", "warn"] : i.class === "in_device" ? ["in apparaat", "warn"] : null;
  return { value: i.value, at: i.at || null, text, warn };
}

/** The outdoor value now from the stream's weather summary: {value, hint} (never a stale value as now). */
export function outdoorNow(sum, now, tz) {
  if (!sum) return { value: "onbekend", hint: "nog geen weersverwachting", muted: true };
  if (sum.status === "off") return { value: "onbekend", hint: "weersverwachting staat uit", muted: true };
  const c = sum.current;
  if (sum.status === "fresh" && c && isNum(c.temp_c)) {
    return { value: nf1.format(c.temp_c) + " °C", hint: (c.origin === "measured" ? "gemeten" : "modelwaarde") + " · verwachting " + ageText(sum.fetched_at, now, tz).replace(" geleden", " oud") };
  }
  if (sum.status === "stale" || sum.status === "expired") return { value: "onbekend", hint: "Weersverwachting niet actueel · opgehaald " + ageText(sum.fetched_at, now, tz), muted: true };
  return { value: "onbekend", hint: "nog geen weersverwachting", muted: true };
}

// ---------- shared view parts ----------

const backLink = (text, href) => h("a", { class: "btn-link appl-back", href }, "‹ " + text);
const card = (title, ...children) => h("section", { class: "card climate-card" }, title ? h("h3", {}, title) : null, ...children);
export const tzOf = (ctx) => ctx?.tz?.() || DEFAULT_TZ;

/** A row of key figures (the KPI cards of the profiles); chip: [text, tone] before the hint (e.g. a sensor warning). */
export function kpiRow(items) {
  return h("div", { class: "appl-kpis" }, ...items.map((k) => h("div", { class: "card kpi" },
    h("div", { class: "lbl" }, k.label), h("div", { class: k.muted ? "val muted" : "val" }, k.value),
    k.hint || k.chip ? h("div", { class: "hint" }, k.chip ? chip(...k.chip) : null, k.chip && k.hint ? " " : null, k.hint || null) : null)));
}

/** A table that becomes labelled rows on a phone (every cell names its column). */
export function table(headers, rows, label = "") {
  return h("div", { class: "climate-tblwrap" }, h("table", { class: "climate-table", "aria-label": label || null },
    h("thead", {}, h("tr", {}, ...headers.map((t) => h("th", {}, t)))),
    h("tbody", {}, ...rows.map((r) => h("tr", {}, ...r.map((c, i) => h("td", { "data-label": headers[i] || "" }, c)))))));
}

function field(label, input, hint) {
  return h("label", { class: "field" }, h("span", {}, label), input, hint ? h("small", { class: "hint" }, hint) : null);
}
const numberIn = (value, attrs) => h("input", { type: "number", inputmode: "decimal", value: value == null ? "" : String(value), ...attrs });
const numOrNull = (input) => (input.value.trim() === "" ? null : Number(input.value.replace(",", ".")));

/** Reloads (debounced) on the stream's "thermal" event and after a reconnect; returns the stop function. */
export function onThermal(ctx, fn, filter = () => true) {
  let timer = null;
  const off = ctx?.subscribe?.((c) => {
    if ((c.type === "thermal" && filter(c)) || c.type === "snapshot") {
      clearTimeout(timer);
      timer = setTimeout(fn, RELOAD_DEBOUNCE_MS);
    }
  }) || (() => {});
  return () => { clearTimeout(timer); off(); };
}

/** The message of a failed thermal call; a 409 says to load again. */
export const failText = (e) => (e?.status === 409 ? sentences(e.message, "Laad de nieuwste versie en probeer het opnieuw.") : e?.message || "Onbekende fout.");

// ---------- Apparaten en profielen: the zones ----------

/**
 * The card "Ruimtes en zones" below the appliances: every zone with its
 * sensor, sources, coupling and profile state, and the zones HEW proposes
 * from the existing links. Returns {node, stop}.
 */
export function zonesCard(ctx = {}) {
  const A = thermalApi();
  const add = h("a", { class: "btn", href: ZONES + "/" + NEW }, "Zone toevoegen");
  const status = h("p", { class: "secondary", role: "status" }, "Laden…");
  const list = h("div", {});
  const node = h("section", { class: "card climate-card climate-zones", "aria-label": "Ruimtes en zones" },
    h("div", { class: "appl-card-head" }, h("b", {}, "Ruimtes en zones"), h("span", { class: "appl-spacer" }), add), status, list,
    h("p", { class: "hint" }, "Voorgesteld uit bestaande koppelingen (klimaatapparaten, thermostaatzones, radiatoren). CV is één woningbrede bron: HEW stuurt die niet per kamer en telt CV-kosten nooit per zone op. Gekoppelde zones (open verbinding) krijgen een bredere onzekerheid."));
  let stopped = false;
  const load = async () => {
    try {
      const [res, sug] = await Promise.all([A.list(), A.suggest().catch(() => ({ suggestions: [] }))]);
      if (stopped) return;
      draw(res, sug.suggestions || []);
    } catch (e) {
      if (stopped) return;
      status.textContent = e.status === 503 ? "Klimaatzones zijn niet beschikbaar." : "Zones niet geladen (" + failText(e) + ").";
    }
  };
  const draw = (res, suggestions) => {
    const zones = res.zones || [];
    const devices = res.devices || [];
    const max = res.limits?.max_zones;
    add.hidden = isNum(max) && zones.length >= max;
    const open = suggestions.filter((s) => !s.exists);
    status.textContent = zones.length || open.length ? (add.hidden ? "Je hebt het maximum van " + max + " zones." : "")
      : "Nog geen klimaatzones. Een zone is een ruimte met een temperatuursensor en de bronnen die haar verwarmen of koelen; HEW leert daaruit hoe snel ze opwarmt en afkoelt. Koppel eerst een thermostaat, kamersensor, airco of radiator onder Instellingen › Plugins.";
    if (!zones.length && !open.length) { list.replaceChildren(); return; }
    const rows = zones.map((z) => {
      const s = sensorText(z, devices);
      const href = ZONES + "/" + encodeURIComponent(z.config.id);
      const prog = z.status === "building" || z.status === "learning" ? progressText(z, devices) : "";
      return [h("a", { class: "appl-name", href }, z.config.name),
        h("span", {}, s.text, s.warn ? " " : null, s.warn ? chip(...s.warn) : null),
        sourcesText(z.config, devices), coupledText(z.config, zones),
        h("span", {}, chip(...zoneChip(z)), prog ? h("div", { class: "hint" }, prog) : null),
        h("a", { class: "btn-link", href, "aria-label": z.config.name + " bekijken" }, "Bekijken")];
    });
    for (const s of open) {
      const cls = SENSOR_CLASS[s.sensor_class] || "sensor";
      rows.push([h("span", {}, h("b", {}, "Voorstel: " + s.name), s.note ? h("div", { class: "hint" }, s.note) : null),
        h("span", {}, cls, s.sensor_class === "room" ? null : " ", s.sensor_class === "room" ? null : chip(s.sensor_class === "return_air" ? "niet representatief" : "in apparaat", "warn")),
        sourcesText(s, devices), "—", chip("Voorstel"),
        add.hidden ? "" : h("a", { class: "btn-link", href: ZONES + "/" + NEW + "/" + encodeURIComponent(s.sensor) }, "Overnemen")]);
    }
    list.replaceChildren(table(["Zone", "Binnensensor", "Bronnen", "Gekoppeld met", "Profiel", ""], rows, "Ruimtes en zones"));
  };
  load();
  const off = onThermal(ctx, load);
  return { node, stop: () => { stopped = true; off(); } };
}

/** #/advies/zones/…: a new zone, a zone's profile or its editor. */
export function renderZones(body, rest, ctx = {}) {
  const [first = "", second = ""] = String(rest || "").split("/");
  if (first === NEW) return zoneEditorView(body, null, second ? decodeURIComponent(second) : "", ctx);
  if (first && second === EDIT) return zoneEditorView(body, decodeURIComponent(first), "", ctx);
  if (first) return zoneProfileView(body, decodeURIComponent(first), ctx);
  location.hash = "#/advies/apparaten";
  return () => {};
}

// ---------- the thermal profile of a zone ----------

const EPISODE_KIND = { passive: "Afkoelen (passief)", heat: "Opwarmen", cool: "Koelen" };
const EPISODE_LABEL = {
  cv_unknown: "CV mogelijk aan (niet gemeten)", cv_active: "CV verwarmde ook", sensor_in_device: "sensor in apparaat",
  return_air: "retourlucht", model_outdoor: "buiten: modelwaarde",
};

/** One episode as a table row: [kind, source, start, length, inside, outside, note]. */
export function episodeRow(e, cfg, devices, tz, today) {
  const sources = cfg?.sources || [];
  const src = sources.find((s) => s.kind + ":" + s.device_id === e.source);
  const mins = (Date.parse(e.end) - Date.parse(e.start)) / MS_PER_MINUTE;
  const inside = nf1.format(e.t_start) + " → " + nf1.format(e.t_end) + " °C";
  const extra = [];
  if (e.kind === "passive" && isNum(e.k)) extra.push("k " + nf3.format(e.k) + " per uur");
  if (e.kind !== "passive" && isNum(e.rise?.[1])) extra.push(signed(e.rise[1]) + " °C na 1 u");
  if (isNum(e.kwh)) extra.push(nf2.format(e.kwh) + " kWh gemeten");
  for (const l of e.labels || []) extra.push(EPISODE_LABEL[l] || l);
  return [EPISODE_KIND[e.kind] || e.kind, src ? sourceName(src, devices, sources) : e.kind === "passive" ? "alles uit" : "—",
    clockText(e.start, tz, today), minutesText(mins), inside, isNum(e.t_out) ? nf1.format(e.t_out) + " °C" : "onbekend", extra.join(" · ") || "—"];
}

/** The sensor periods of a zone: "sinds 3 dec" and the sensor before it, or "". */
function sensorHistory(view, devices, tz) {
  const periods = view?.sensors || [];
  if (periods.length < 2) return "";
  const day = (iso) => new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "short", timeZone: tz }).format(new Date(iso));
  const now = periods.find((p) => !p.to) || periods[periods.length - 1];
  const before = periods.filter((p) => p !== now).map((p) => byId(devices).get(p.device_id)?.name || "een andere sensor");
  return "sinds " + day(now.from) + " · daarvoor " + before.join(", ");
}

/** The outdoor source of the profile: the measured KNMI hours of the station, model values for the last hours. */
function outdoorText(location, weather) {
  const station = weather?.location?.name;
  const m = /^knmi:(\d+)(@|$)/.exec(location || "");
  const name = station || (m ? "station " + m[1] : location || "de ingestelde locatie");
  return "KNMI-uurmeting " + name + " (gemeten) · de laatste uren: modelwaarde van de verwachting";
}

function zoneProfileView(body, id, ctx) {
  const A = thermalApi();
  const tz = tzOf(ctx);
  const today = () => dayKey(Date.now(), tz);
  const head = h("div", { class: "vk-head appl-head" });
  const sub = h("p", { class: "sub appl-subline" });
  const notices = h("div", {});
  const panel = h("div", {});
  const msg = h("p", { class: "hint", role: "status", hidden: true });
  const main = h("div", { class: "climate-profile" }, h("p", { class: "secondary" }, "Laden…"));
  body.append(backLink("Apparaten en profielen", "#/advies/apparaten"), head, sub, notices, msg, panel, main);
  let pv = null, zones = [], devices = [], quality = null, forecasts = [];
  let stopped = false, focused = false, pending = false;
  const open = new Set();
  const say = (text) => { msg.textContent = text; msg.hidden = !text; };

  async function load() {
    try {
      const to = new Date(), from = new Date(to.getTime() - 7 * MS_PER_DAY);
      const [p, list, q, f] = await Promise.all([A.profile(id), A.list(),
        A.quality(id).catch(() => null), A.forecasts(id, from.toISOString(), to.toISOString()).catch(() => ({ forecasts: [] }))]);
      if (stopped) return;
      pv = p; zones = list.zones || []; devices = list.devices || []; quality = q; forecasts = f?.forecasts || [];
      draw();
    } catch (e) {
      if (stopped) return;
      head.replaceChildren(h("h2", { class: "vk-title" }, e.status === 404 ? "Zone niet gevonden" : "Profiel niet geladen"));
      main.replaceChildren(h("p", { class: "secondary" }, e.status === 404 ? "Deze zone bestaat niet (meer)." : failText(e)),
        h("button", { class: "btn", type: "button", onclick: load }, "Opnieuw proberen"));
    }
  }
  const reload = () => { if (open.size) { pending = true; say("Er is een nieuwe analyse; die verschijnt zodra je het open formulier sluit."); } else load(); };

  async function learning(action, done, clearManual = false) {
    say("");
    try { await A.learning(id, action, clearManual); say(done); await load(); } catch (e) { say(failText(e)); }
  }

  /** Saves a changed configuration on the revision shown (a 409 loads the newest). */
  async function saveConfig(patch, done) {
    say("");
    try {
      await A.update(id, pv.revision, configOf(pv, patch));
      say(done);
      await load();
    } catch (e) {
      say(failText(e));
      if (e.status === 409) await load();
      throw e;
    }
  }

  function inline(title, fields, submitText, onSubmit, { danger = false } = {}) {
    for (const f of [...open]) f.close();
    const error = h("p", { class: "form-error", role: "alert", hidden: true });
    const submit = h("button", { class: danger ? "btn danger" : "btn primary", type: "submit" }, submitText);
    const form = h("form", { class: "card appl-inline", novalidate: true }, h("h3", {}, title), ...fields, error,
      h("div", { class: "row" }, submit, h("button", { class: "btn", type: "button", onclick: () => entry.close() }, "Annuleren")));
    const guard = track(form);
    guard.loaded();
    const entry = {
      close() {
        guard.drop(); form.remove(); open.delete(entry);
        if (!stopped && !open.size && pending) { pending = false; load(); }
      },
    };
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      error.hidden = true;
      submit.disabled = true;
      const sent = guard.begin();
      try { await onSubmit(); guard.saved(sent); entry.close(); } catch (err) { error.textContent = failText(err); error.hidden = false; } finally { submit.disabled = false; }
    });
    open.add(entry);
    panel.append(form);
    form.querySelector("input, button")?.focus();
  }

  function resetPanel() {
    const keep = h("input", { type: "checkbox", checked: true });
    inline("Leerhistorie wissen?", [
      h("p", { class: "sub" }, "De waarnemingen en het geleerde profiel van deze zone verdwijnen; HEW analyseert de bewaarde historie daarna opnieuw. De metingen zelf blijven altijd bewaard."),
      h("label", { class: "check" }, keep, "Handmatige waarden bewaren"),
    ], "Wissen", async () => {
      await A.learning(id, "reset", !keep.checked);
      say("De leerhistorie is gewist.");
      pending = true;
    }, { danger: true });
  }

  function manualPanel(f, label) {
    const [lo, hi] = FIELD_LIMITS[fieldParts(f.key).name] || [];
    const cur = pv.config.manual?.[f.key];
    const input = numberIn(isNum(cur) ? cur : isNum(f.value) ? pinValue(f) : null, { step: "any", min: isNum(lo) ? String(lo) : null, max: isNum(hi) ? String(hi) : null, "aria-label": label });
    const pin = h("input", { type: "checkbox", checked: !!(pv.config.pinned || []).includes(f.key) });
    inline(label + ": eigen waarde", [
      h("p", { class: "sub" }, "Een eigen waarde is een aanname. Zonder vastzetten telt hij alleen zolang HEW zelf nog niets betrouwbaars heeft geleerd."),
      field(label + " (" + (FIELD_UNIT[fieldParts(f.key).name] || "") + ")", input, isNum(lo) ? "Van " + nf3.format(lo) + " tot " + nf3.format(hi) : ""),
      h("label", { class: "check" }, pin, "Vastzetten: wint altijd van wat HEW leert"),
    ], "Opslaan", async () => {
      const v = numOrNull(input);
      const problem = manualProblem(f.key, v);
      if (problem) throw new Error(problem);
      await saveConfig(withManual(pv.config, f.key, v, pin.checked), label + ": jouw waarde " + fieldValueText({ ...f, value: v }) + (pin.checked ? " staat vast." : " is opgeslagen."));
    });
  }

  function drawHead() {
    const paused = pv.config.learning === "paused";
    const title = h("h2", { class: "vk-title" }, pv.config.name + " · thermisch profiel");
    const items = [paused ? ["Leren hervatten", () => learning("resume", "Leren hervat.")] : ["Leren pauzeren", () => learning("pause", "Leren gepauzeerd.")]];
    if (!paused) items.push(["Opnieuw analyseren", () => learning("reanalyse", "De analyse begint opnieuw; dat kan even duren.")]);
    items.push(["Leerhistorie wissen…", resetPanel, true]);
    head.replaceChildren(title, chip(...zoneChip(pv, pv.profile)), h("span", { class: "appl-spacer" }),
      h("a", { class: "btn", href: ZONES + "/" + encodeURIComponent(id) + "/" + EDIT }, "Aanpassen"),
      h("a", { class: "btn", href: COMFORT + "/" + encodeURIComponent(id) }, "Comfort"),
      menu("Meer acties: leren pauzeren, opnieuw analyseren, leerhistorie wissen", items));
    sub.textContent = learnedText(pv, tz, today());
    notices.replaceChildren(...zoneNotes(pv, pv.profile, zones).map((n) => h("p", { class: "appl-note" }, n)));
    if (!focused) { focused = true; ctx.titleFocus?.(title); }
  }

  function fieldsCard() {
    const sources = pv.config.sources || [];
    const pinnedKeys = new Set(pv.config.pinned || []);
    const rows = fieldRows(pv.profile).map(({ f, sp }) => {
      const label = fieldLabel(f.key, sources, devices);
      const cand = candidateText(f);
      let action = null;
      if (unmeasurable(f, sp)) action = null;
      else if (pinnedKeys.has(f.key)) action = h("button", { class: "btn-link", type: "button", onclick: () => saveConfig(withPin(pv.config, f, false), label + " volgt weer wat HEW leert.").catch(() => {}) }, "Terug naar automatisch");
      else if (f.origin === "measured" && isNum(f.value)) action = h("button", { class: "btn-link", type: "button", onclick: () => saveConfig(withPin(pv.config, f, true), label + " staat vast op " + fieldValueText({ ...f, value: pinValue(f) }) + ".").catch(() => {}) }, "Vastzetten");
      else action = h("button", { class: "btn-link", type: "button", onclick: () => manualPanel(f, label) }, f.origin === "manual" ? "Wijzigen" : "Eigen waarde");
      const clear = f.origin === "manual" || isNum(pv.config.manual?.[f.key])
        ? h("button", { class: "btn-link", type: "button", onclick: () => saveConfig(withManual(pv.config, f.key, null), label + ": jouw waarde is gewist.").catch(() => {}) }, "Eigen waarde wissen") : null;
      return [label,
        h("span", {}, f.value == null ? h("span", { class: "muted" }, fieldValueText(f)) : f.pinned ? h("b", {}, fieldValueText(f)) : fieldValueText(f),
          cand ? h("div", { class: "cand" }, cand) : null),
        originLabel(f, sp), chip(...confidenceChip(f, sp)), spreadText(f, sp), h("span", { class: "climate-acts" }, action, clear)];
    });
    return card("Kenmerken",
      rows.length ? table(["Kenmerk", "Waarde", "Herkomst", "Betrouwbaarheid", "Spreiding (n)", ""], rows, "Kenmerken van het profiel")
        : h("p", { class: "secondary" }, "Nog geen profiel: de eerste analyse loopt."),
      h("p", { class: "hint" }, "Geleerde waarden tellen pas vanaf redelijk betrouwbaar. Een eigen waarde is een aanname; vastgezet wint hij altijd. Geen rendement (COP) en geen warmteverlies in watt: zonder gemeten geleverde warmte zijn die niet te bepalen."));
  }

  function backtestCard() {
    const bt = pv.profile?.backtest;
    const notes = [];
    for (const r of bt?.rise || []) {
      const src = (pv.config.sources || []).find((s) => s.kind + ":" + s.device_id === r.key);
      if (r.n) notes.push((r.mode === "cool" ? "Koelen" : "Opwarmen") + " " + (src ? sourceName(src, devices, pv.config.sources).toLowerCase() : "") + " na 2 u, vooruit getoetst: fout " + nf1.format(r.mae) + " °C (max " + nf1.format(r.max) + ", n " + r.n + ").");
    }
    if (bt?.passive?.n) notes.push("Eindtemperatuur na een passieve periode, vooruit getoetst: fout " + nf1.format(bt.passive.mae) + " °C (max " + nf1.format(bt.passive.max) + ", n " + bt.passive.n + ").");
    return h("details", { class: "card climate-card" }, h("summary", {}, "Modelkwaliteit tegen eenvoudige voorspelling"),
      bt ? table(["Horizon", "Profiel", "Gelijk blijven", "Zelfde uur gisteren", "Getoond?"], horizonRows(bt), "Modelkwaliteit per horizon")
        : h("p", { class: "secondary" }, "Nog niet getoetst."),
      ...notes.map((n) => h("p", { class: "hint" }, n)),
      h("p", { class: "hint" }, "Gemiddelde fout van de laatste 28 dagen, zonder kennis van later. Een verwachting wordt per horizon alleen getoond als het profiel daar niet slechter is dan de beste eenvoudige voorspelling."));
  }

  function qualityCard() {
    const q = quality;
    const rows = forecasts.slice().sort((a, b) => Date.parse(b.issued_at) - Date.parse(a.issued_at)).slice(0, 20)
      .map((f) => forecastRow(f, pv.config, devices, tz, today()));
    return card(null,
      h("div", { class: "appl-card-head" }, h("b", {}, "Leerkwaliteit · prognoses nagerekend"), h("span", { class: "appl-spacer" }), chip(...calibrationChip(q))),
      kpiRow(qualityKpis(q, forecasts)),
      q?.reason ? h("p", { class: "sub" }, q.reason) : null,
      h("details", {}, h("summary", {}, "Per horizon"), table(["Horizon", "Nagerekend", "Fout", "Afwijking (verwacht − gemeten)", "In de band"], outcomeRows(q), "Leerkwaliteit per horizon")),
      rows.length ? table(["Uitgifte", "Plan", "Uitgevoerd", "Comfortdoel", "Verwacht − gemeten", "Energie", "Kosten"], rows, "Prognoses van de laatste 7 dagen")
        : h("p", { class: "secondary" }, "Nog geen prognoses vastgelegd in de laatste 7 dagen. HEW legt een prognose vast zodra het profiel en de weersverwachting dat toelaten."),
      h("p", { class: "hint" }, "Elke prognose wordt bewaard met de gebruikte weersverwachting, profielversie en prijzen, en na afloop vergeleken met wat er gemeten is. Gemeten bedragen gelden alleen voor wat werkelijk is gedaan; een niet uitgevoerd alternatief blijft een verwachting."));
  }

  function draw() {
    if (!pv) return;
    drawHead();
    const sources = pv.config.sources || [];
    const s = sensorText(pv, devices);
    const hist = sensorHistory(pv, devices, tz);
    const capLines = (pv.profile?.sources || []).filter((sp) => sp.mode === "heat" || sp.episodes)
      .map((sp) => sourceName(sp.source, devices, sources) + (sp.mode === "cool" ? " (koelen)" : "") + (sp.capability?.note ? ": " + sp.capability.note : ""));
    const prog = progressText(pv, devices);
    const parts = [
      card(null, h("dl", { class: "kv" },
        h("dt", {}, "Binnensensor"), h("dd", {}, s.text, s.warn ? " " : null, s.warn ? chip(...s.warn) : null,
          hist ? h("span", { class: "hint" }, " · " + hist + " ") : null, hist ? chip("bronwissel") : null),
        h("dt", {}, "Buiten"), h("dd", {}, outdoorText(pv.profile?.location || pv.config.location, ctx.weather?.())),
        h("dt", {}, "Bronnen"), h("dd", {}, capLines.length ? h("ul", { class: "climate-plain" }, ...capLines.map((l) => h("li", {}, l))) : sourcesText(pv.config, devices)),
        h("dt", {}, "Gekoppeld met"), h("dd", {}, coupledText(pv.config, zones)))),
      kpiRow(profileKpis(pv, devices)),
    ];
    if (prog) parts.push(h("p", { class: "sub" }, "Nog nodig: " + prog + "."));
    parts.push(fieldsCard(), backtestCard(), qualityCard());
    const eps = pv.episodes || [];
    parts.push(h("details", { class: "card climate-card" }, h("summary", {}, "Waarnemingen (" + (eps.length ? "laatste " + eps.length : "nog geen") + ")"),
      eps.length ? table(["Soort", "Bron", "Begin", "Duur", "Binnen", "Buiten", "Bijzonderheden"], eps.map((e) => episodeRow(e, pv.config, devices, tz, today())), "Waarnemingen")
        : h("p", { class: "secondary" }, "Nog geen perioden gevonden waarin de ruimte aantoonbaar passief afkoelde of door één bron werd verwarmd of gekoeld.")));
    parts.push(h("p", { class: "hint" }, "HEW stuurt geen apparaten aan: dit profiel is alleen voor prognoses en advies."));
    main.replaceChildren(...parts);
  }

  load();
  const off = onThermal(ctx, reload, (c) => !c.id || c.id === id);
  return () => { stopped = true; off(); for (const f of [...open]) f.close(); };
}

const FIELD_UNIT = { k: "per uur", rise_30: "°C", rise_60: "°C", rise_120: "°C", afterrun: "°C", kwh_per_c: "kWh per °C", kwh_per_h: "kWh per uur", afterrun_kwh: "kWh" };

// ---------- the zone editor ----------

/** The sources a device can be in a zone ({kind, device_id}), as the editor offers them. */
export function sourceChoices(devices) {
  const out = (devices || []).filter((d) => d.kind).map((d) => ({ kind: d.kind, device_id: d.id, name: d.name }));
  out.push({ kind: "cv", device_id: "", name: "" });
  return out;
}

/** Why a zone's configuration is refused before it is sent, or "". */
export function zoneProblem(c, limits = {}) {
  if (!c.name || c.name.length > MAX_NAME) return "Geef de zone een naam van hoogstens " + MAX_NAME + " tekens.";
  if (!c.sensor) return "Kies de temperatuursensor van de ruimte.";
  const maxSources = isNum(limits.max_sources) ? limits.max_sources : Infinity;
  if (c.sources.length > maxSources) return "Hoogstens " + maxSources + " bronnen per zone.";
  if (c.sources.filter((s) => s.kind === "cv").length > 1) return "De centrale verwarming is één bron voor de hele woning: kies er één.";
  return "";
}

function zoneEditorView(body, id, sensorHint, ctx) {
  const A = thermalApi();
  const back = backLink(id ? "Profiel" : "Apparaten en profielen", id ? ZONES + "/" + encodeURIComponent(id) : "#/advies/apparaten");
  const title = h("h2", { class: "vk-title" }, id ? "Zone aanpassen" : "Zone toevoegen");
  const slot = h("div", {}, h("p", { class: "secondary" }, "Laden…"));
  body.append(back, h("div", { class: "vk-head" }, title), slot);
  ctx.titleFocus?.(title);
  let life = null, stopped = false, afterCancel = () => {};

  const load = async () => {
    life?.cancel();
    life = null;
    slot.replaceChildren(h("p", { class: "secondary" }, "Laden…"));
    try {
      const [res, sug] = await Promise.all([A.list(), id ? null : A.suggest().catch(() => ({ suggestions: [] }))]);
      if (stopped) return;
      const view = id ? (res.zones || []).find((z) => z.config.id === id) : null;
      if (id && !view) throw Object.assign(new Error("Deze zone bestaat niet (meer)."), { status: 404 });
      if (view) title.textContent = view.config.name + " aanpassen";
      const suggestion = !id && sensorHint ? (sug?.suggestions || []).find((s) => s.sensor === sensorHint) : null;
      slot.replaceChildren(zoneForm(res, view, suggestion));
    } catch (e) {
      if (stopped) return;
      slot.replaceChildren(h("p", { class: "form-error", role: "alert" }, failText(e)), h("button", { class: "btn", type: "button", onclick: load }, "Opnieuw proberen"));
    }
  };

  function zoneForm(res, view, suggestion) {
    const devices = res.devices || [];
    const zones = (res.zones || []).filter((z) => z.config.id !== id);
    const c = view?.config || { name: suggestion?.name || "", sensor: suggestion?.sensor || sensorHint || "", sources: suggestion?.sources || [], coupled_with: [] };
    const name = h("input", { type: "text", maxlength: String(MAX_NAME), required: true, value: c.name, placeholder: "bijv. Woonkamer", autocomplete: "off" });
    const sensors = devices.filter((d) => d.has_room);
    const sensor = h("select", { "aria-label": "Temperatuursensor" }, h("option", { value: "" }, "Kies een sensor"),
      ...sensors.map((d) => h("option", { value: d.id }, d.name + " — " + (SENSOR_CLASS[d.sensor_class] || "sensor"))));
    if (c.sensor && !sensors.some((d) => d.id === c.sensor)) sensor.append(h("option", { value: c.sensor }, "(sensor niet meer beschikbaar)"));
    sensor.value = c.sensor || "";
    const sensorNote = h("p", { class: "appl-note", role: "status", hidden: true });
    const choices = sourceChoices(devices);
    const has = (s) => (c.sources || []).some((x) => x.kind === s.kind && x.device_id === s.device_id);
    const boxes = choices.map((s) => h("input", { type: "checkbox", checked: has(s) }));
    for (const s of c.sources || []) {
      if (!choices.some((x) => x.kind === s.kind && x.device_id === s.device_id)) { choices.push({ ...s, name: "(apparaat niet meer beschikbaar)" }); boxes.push(h("input", { type: "checkbox", checked: true })); }
    }
    const sourceRows = choices.map((s, i) => h("label", { class: "check climate-check" }, boxes[i], h("span", {},
      h("b", {}, s.kind === "cv" ? (s.device_id ? "CV (woning) via " + s.name : "CV zonder meting") : (SOURCE_KIND[s.kind] || s.kind) + ": " + s.name),
      h("small", { class: "hint" }, s.kind === "cv"
        ? (s.device_id ? "woningbreed · de warmtevraag van deze thermostaat zegt wanneer de CV verwarmt; gas alleen via de ketelsplitsing" : "woningbreed · niet gemeten (bijv. collectief): alleen achtergrondwarmte, geen kosten")
        : s.kind === "airco" ? "verwarmen en koelen apart geleerd · energie alleen met een gekoppelde meter" : "verwarmt met eigen thermostaat · energie uit de gekoppelde meter"))));
    const coupleBoxes = zones.map((z) => h("input", { type: "checkbox", checked: (c.coupled_with || []).includes(z.config.id) }));
    const error = h("p", { class: "form-error", role: "alert", hidden: true });
    const save = h("button", { class: "btn primary", type: "submit" }, id ? "Opslaan" : "Zone toevoegen");
    const cancel = h("button", { class: "btn", type: "button" }, "Annuleren");
    const reloadBtn = h("button", { class: "btn", type: "button", hidden: true }, "Nieuwste versie laden");
    const remove = id ? h("button", { class: "btn danger", type: "button" }, "Zone verwijderen") : null;
    const form = h("form", { class: "card appl-form climate-form", novalidate: true },
      h("div", { class: "form-grid" }, field("Naam", name), field("Temperatuursensor van de ruimte", sensor, "De kamertemperatuur zoals HEW die bewaart: een gekoppelde externe sensor gaat voor de eigen sensor van het apparaat.")),
      sensorNote,
      h("fieldset", {}, h("legend", {}, "Bronnen in deze zone"), ...sourceRows,
        h("p", { class: "hint" }, "Kies wat deze ruimte verwarmt of koelt. De CV is één bron voor de hele woning: HEW stuurt die niet per kamer en telt CV-kosten nooit per zone op.")),
      h("fieldset", {}, h("legend", {}, "Gekoppeld met een andere zone"),
        ...(zones.length ? zones.map((z, i) => h("label", { class: "check climate-check" }, coupleBoxes[i], h("span", {}, z.config.name)))
          : [h("p", { class: "secondary" }, "Er zijn nog geen andere zones.")]),
        h("p", { class: "hint" }, "Bij een open verbinding (trap, open deur): bredere onzekerheid, geen advies dat deze zone verwarmt “voor” de andere.")),
      error, h("div", { class: "row" }, save, cancel, reloadBtn, remove));
    const payload = () => ({
      name: name.value.trim(), sensor: sensor.value,
      sources: choices.filter((s, i) => boxes[i].checked).map((s) => ({ kind: s.kind, device_id: s.device_id })),
      coupled_with: zones.filter((z, i) => coupleBoxes[i].checked).map((z) => z.config.id),
    });
    const sync = () => {
      const d = devices.find((x) => x.id === sensor.value);
      const notes = [];
      if (d?.sensor_class === "return_air") notes.push("Dit is de retourlucht van de airco: die meet tijdens verwarmen enkele graden te hoog. Koppel bij de airco een kamersensor voor een betrouwbaar profiel; tot dan geen stellig advies.");
      if (d?.sensor_class === "in_device") notes.push("De sensor zit in het apparaat zelf: bruikbaar, maar hoogstens redelijk betrouwbaar.");
      if (view && sensor.value !== view.config.sensor) notes.push("Een andere sensor telt vanaf nu; de zone leert opnieuw. De periode van de oude sensor blijft bewaard.");
      sensorNote.textContent = notes.join(" ");
      sensorNote.hidden = !notes.length;
    };
    sensor.addEventListener("change", sync);
    sync();
    const backTo = id ? ZONES + "/" + encodeURIComponent(id) : "#/advies/apparaten";
    afterCancel = () => { location.hash = backTo; };
    life = formLifecycle(form, payload, { error, save, onCancel: () => afterCancel() });
    cancel.addEventListener("click", () => { afterCancel = () => { location.hash = backTo; }; life.cancel(); });
    reloadBtn.addEventListener("click", () => {
      if (form.dataset.dirty === "true" && !globalThis.confirm("De nieuwste versie laden? Je wijzigingen in dit formulier gaan dan verloren.")) return;
      afterCancel = load;
      life.cancel();
    });
    remove?.addEventListener("click", async () => {
      if (!globalThis.confirm("‘" + view.config.name + "’ verwijderen? Het geleerde profiel en de vastgelegde prognoses van deze zone gaan verloren; de metingen blijven.")) return;
      error.hidden = true;
      remove.disabled = true;
      try {
        await A.remove(id, view.revision);
        afterCancel = () => { location.hash = "#/advies/apparaten"; };
        life.cancel();
      } catch (e) {
        error.textContent = failText(e);
        error.hidden = false;
        reloadBtn.hidden = e.status !== 409;
      } finally { remove.disabled = false; }
    });
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      reloadBtn.hidden = true;
      const r = await life.submit(async (p) => {
        const problem = zoneProblem(p, res.limits);
        if (problem) throw new Error(problem);
        try {
          return view ? await A.update(id, view.revision, configOf(view, p))
            : await A.create({ ...p, comfort: { schedule: [], band_c: DEFAULT_BAND_C, away: [], flex: { earlier_min: 0, later_min: 0 } } });
        } catch (err) {
          if (err.status !== 409) throw err;
          reloadBtn.hidden = false;
          throw new Error(sentences(err.message, "Je invoer is bewaard: laad de nieuwste versie om verder te gaan."));
        }
      });
      if (!r.ok) return;
      const saved = r.res?.config?.id || id;
      location.hash = saved ? ZONES + "/" + encodeURIComponent(saved) : "#/advies/apparaten";
    });
    return form;
  }

  load();
  return () => { stopped = true; afterCancel = () => {}; life?.cancel(); };
}

// ---------- comfort per zone (Energieadvies › Instellingen) ----------

/** The comfort card of Instellingen: every zone with its comfort in one line and a link to set it. Returns {node, stop}. */
export function comfortCard(ctx = {}) {
  const A = thermalApi();
  const list = h("div", {}, h("p", { class: "secondary" }, "Laden…"));
  const node = h("section", { class: "card advice-form climate-comfort-card" }, h("h3", {}, "Comfort per zone"),
    h("p", { class: "hint" }, "Gewenste temperatuur per tijdvak, bandbreedte, nachtminimum, maximum bij koelen, afwezigheid en hoeveel eerder of later een bron mag starten. HEW verandert je comfortgrenzen nooit zelf."), list);
  let stopped = false;
  const load = async () => {
    try {
      const res = await A.list();
      if (stopped) return;
      const zones = res.zones || [];
      list.replaceChildren(zones.length
        ? h("ul", { class: "advice-plain climate-comfort-list" }, ...zones.map((z) => h("li", {},
          h("a", { href: COMFORT + "/" + encodeURIComponent(z.config.id) }, z.config.name), h("div", { class: "hint" }, comfortSummary(z.config.comfort)))))
        : h("p", { class: "secondary" }, "Nog geen klimaatzones. ", h("a", { href: ZONES + "/" + NEW }, "Zone toevoegen"), " onder Apparaten en profielen."));
    } catch (e) {
      if (!stopped) list.replaceChildren(h("p", { class: "secondary" }, e.status === 503 ? "Klimaatzones zijn niet beschikbaar." : "Zones niet geladen (" + failText(e) + ")."));
    }
  };
  load();
  const off = onThermal(ctx, load);
  return { node, stop: () => { stopped = true; off(); } };
}

/** The local "YYYY-MM-DDTHH:MM" of an instant in tz (for a datetime-local input). */
export function localInput(iso, tz) {
  return iso ? dayKey(iso, tz) + "T" + clockOf(iso, tz) : "";
}
/** The instant of a datetime-local value in tz, or "" when empty. */
export function fromLocalInput(v, tz) {
  const m = /^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})/.exec(v || "");
  return m ? zonedISO(m[1], m[2], tz) : "";
}

/**
 * The rows of a comfort proposal (GET …/comfort/suggest) as the form shows
 * them: [days, from, target, evidence]; a period in which the device is
 * usually off reads "uit" (it is saved as the night minimum or 5 °C).
 */
export function proposalRows(sugg) {
  return (sugg?.details || []).map((p) => [daysText(p.days), p.at, p.off ? "uit" : tempText(p.target_c),
    isNum(p.seen) && p.seen > 0 ? "op " + Math.round((p.share || 0) * p.seen) + " van " + p.seen + " dagen" : ""]);
}

/** #/advies/instellingen/comfort/<id>: the comfort form of one zone. */
export function comfortView(body, id, ctx = {}) {
  const A = thermalApi();
  const tz = tzOf(ctx);
  const back = backLink("Instellingen", ADVICE + "/instellingen");
  const title = h("h2", { class: "vk-title" }, "Comfort");
  const slot = h("div", {}, h("p", { class: "secondary" }, "Laden…"));
  body.append(back, h("div", { class: "vk-head" }, title, h("span", { class: "appl-spacer" }), h("span", { class: "hint" }, "Niet opgeslagen wijzigingen worden bewaakt")), slot);
  ctx.titleFocus?.(title);
  let life = null, stopped = false, afterCancel = () => {};

  const load = async () => {
    life?.cancel();
    life = null;
    slot.replaceChildren(h("p", { class: "secondary" }, "Laden…"));
    try {
      const res = await A.list();
      if (stopped) return;
      const view = (res.zones || []).find((z) => z.config.id === id);
      if (!view) throw new Error("Deze zone bestaat niet (meer).");
      title.textContent = "Comfort · " + view.config.name;
      slot.replaceChildren(form(view, res));
    } catch (e) {
      if (stopped) return;
      slot.replaceChildren(h("p", { class: "form-error", role: "alert" }, failText(e)), h("button", { class: "btn", type: "button", onclick: load }, "Opnieuw proberen"));
    }
  };

  function form(view, res) {
    const c = view.config.comfort || {};
    const limits = res.limits || {};
    const maxSchedule = isNum(limits.max_schedule) ? limits.max_schedule : DEFAULT_MAX_SCHEDULE;
    const maxFlex = isNum(limits.max_flex_min) ? limits.max_flex_min : DEFAULT_MAX_FLEX_MIN;
    const devices = res.devices || [];
    const rows = h("div", { class: "climate-sched" });
    const schedule = [];
    const addRow = (p) => {
      const days = h("select", { "aria-label": "Dagen" }, ...DAY_GROUPS.map(([text], i) => h("option", { value: String(i) }, text)));
      const custom = !DAY_GROUPS.some(([, ds]) => daysText(ds) === daysText(p.days));
      if (custom) days.append(h("option", { value: "custom" }, daysText(p.days)));
      days.value = custom ? "custom" : String(DAY_GROUPS.findIndex(([, ds]) => daysText(ds) === daysText(p.days)));
      const at = h("input", { type: "time", value: p.at || "", "aria-label": "Vanaf", step: "60" });
      const target = numberIn(p.target_c, { min: String(MIN_TARGET_C), max: String(MAX_TARGET_C), step: "0.5", "aria-label": "Gewenste temperatuur in °C" });
      const entry = { days, at, target, custom: p.days };
      const del = h("button", { class: "btn-link", type: "button", onclick: () => { schedule.splice(schedule.indexOf(entry), 1); row.remove(); syncAdd(); } }, "verwijderen");
      const row = h("div", { class: "climate-sched-row" }, days, at, h("span", { class: "climate-unit" }, target, " °C"), del);
      schedule.push(entry);
      rows.append(row);
    };
    for (const p of (c.schedule || []).slice().sort((a, b) => daysText(a.days).localeCompare(daysText(b.days)) || a.at.localeCompare(b.at))) addRow(p);
    const addBtn = h("button", { class: "btn", type: "button", onclick: () => { addRow({ days: [1, 2, 3, 4, 5], at: "07:00", target_c: 20 }); syncAdd(); } }, "Tijdvak toevoegen");
    // "Overnemen": a proposal from the setpoint history; it only fills the rows, saving stays the user's step
    const proposal = h("div", { class: "climate-proposal", role: "status", hidden: true });
    const replaceRows = (list) => {
      schedule.length = 0;
      rows.replaceChildren();
      for (const p of list.slice().sort((a, b) => daysText(a.days).localeCompare(daysText(b.days)) || a.at.localeCompare(b.at))) addRow(p);
      syncAdd();
    };
    const proposeBtn = h("button", { class: "btn", type: "button", onclick: async () => {
      proposeBtn.disabled = true;
      proposal.hidden = false;
      proposal.replaceChildren(h("p", { class: "secondary" }, "Voorstel ophalen…"));
      try {
        const s = await A.comfortSuggest(id);
        if (!(s.schedule || []).length) {
          proposal.replaceChildren(h("p", {}, s.reason || "Geen voorstel."), h("button", { class: "btn-link", type: "button", onclick: () => { proposal.hidden = true; } }, "Sluiten"));
          return;
        }
        const offs = (s.details || []).filter((p) => p.off);
        proposal.replaceChildren(
          h("p", {}, h("b", {}, "Voorstel uit de stand van je apparaten"), s.summary ? " · " + s.summary : ""),
          table(["Dagen", "Vanaf", "Gewenst", "Gezien"], proposalRows(s), "Voorstel comfortschema"),
          h("p", { class: "hint" }, "Wat je apparaten in de laatste 4 weken meestal deden. Dat is niet per se wat je wilt: controleer het schema hierboven na het overnemen en sla het pas dan op."
            + (offs.length ? " “uit” wordt in het schema " + (isNum(c.night_min_c) ? "je nachtminimum (" + tempText(c.night_min_c) + ")." : tempText(MIN_TARGET_C) + ".") : "")),
          h("div", { class: "row" },
            h("button", { class: "btn primary", type: "button", onclick: () => { replaceRows(s.schedule); proposal.hidden = true; } },
              (c.schedule || []).length || schedule.length ? "Overnemen (vervangt het schema)" : "Overnemen"),
            h("button", { class: "btn", type: "button", onclick: () => { proposal.hidden = true; } }, "Niet overnemen")));
      } catch (e) {
        proposal.replaceChildren(h("p", { class: "form-error" }, "Geen voorstel (" + failText(e) + ")."));
      } finally {
        proposeBtn.disabled = false;
      }
    } }, "Voorstel uit mijn apparaten");
    const syncAdd = () => { addBtn.hidden = schedule.length >= maxSchedule; };
    syncAdd();
    const band = numberIn(isNum(c.band_c) ? c.band_c : DEFAULT_BAND_C, { min: "0", max: String(MAX_BAND_C), step: "0.1", "aria-label": "Bandbreedte in °C" });
    const night = numberIn(c.night_min_c, { min: String(MIN_NIGHT_C), max: String(MAX_NIGHT_C), step: "0.5", placeholder: "geen", "aria-label": "Nachtminimum in °C" });
    const coolMax = numberIn(c.cool_max_c, { min: String(MIN_COOL_MAX_C), max: String(MAX_COOL_MAX_C), step: "0.5", placeholder: "geen", "aria-label": "Maximum bij koelen in °C" });
    const flexOptions = () => Array.from({ length: Math.floor(maxFlex / FLEX_STEP_MIN) + 1 }, (_, i) => i * FLEX_STEP_MIN)
      .map((m) => h("option", { value: String(m) }, m ? minutesText(m) : "niet"));
    const earlier = h("select", { "aria-label": "Maximaal eerder starten" }, ...flexOptions());
    const later = h("select", { "aria-label": "Later starten toegestaan" }, ...flexOptions());
    for (const [sel, v] of [[earlier, c.flex?.earlier_min || 0], [later, c.flex?.later_min || 0]]) {
      if (v % FLEX_STEP_MIN || v > maxFlex) sel.append(h("option", { value: String(v) }, minutesText(v)));
      sel.value = String(v);
    }
    const awayRows = h("div", { class: "climate-sched" });
    const away = [];
    const addAway = (a) => {
      const from = h("input", { type: "datetime-local", value: localInput(a.from, tz), "aria-label": "Afwezig vanaf" });
      const to = h("input", { type: "datetime-local", value: localInput(a.to, tz), "aria-label": "Afwezig tot" });
      const entry = { from, to };
      const row = h("div", { class: "climate-sched-row" }, h("span", { class: "climate-unit" }, "van ", from), h("span", { class: "climate-unit" }, "tot ", to),
        h("button", { class: "btn-link", type: "button", onclick: () => { away.splice(away.indexOf(entry), 1); row.remove(); syncAway(); } }, "verwijderen"));
      away.push(entry);
      awayRows.append(row);
    };
    for (const a of c.away || []) addAway(a);
    const awayBtn = h("button", { class: "btn", type: "button", onclick: () => { addAway({}); syncAway(); } }, "Afwezigheid toevoegen");
    const awayNone = h("p", { class: "secondary" }, "Geen periode.");
    const syncAway = () => { awayBtn.hidden = away.length >= MAX_AWAY; awayNone.hidden = away.length > 0; };
    syncAway();
    const notify = h("input", { type: "checkbox", checked: !!c.notify });
    const sources = view.config.sources || [];
    const error = h("p", { class: "form-error", role: "alert", hidden: true });
    const save = h("button", { class: "btn primary", type: "submit" }, "Opslaan");
    const cancel = h("button", { class: "btn", type: "button" }, "Annuleren");
    const reloadBtn = h("button", { class: "btn", type: "button", hidden: true }, "Nieuwste versie laden");
    const node = h("form", { class: "card appl-form climate-form", novalidate: true },
      h("fieldset", {}, h("legend", {}, "Gewenste temperatuur"), rows, h("div", { class: "row" }, addBtn, proposeBtn), proposal,
        h("p", { class: "hint" }, "Vanaf de tijd geldt de temperatuur tot het volgende tijdvak. Wil je 's avonds minder warm, voeg dan een tijdvak met een lagere temperatuur toe (bijv. 22:30 → 16 °C). De stand van je airco of thermostaat is geen voorkeur: die neemt HEW alleen over als je zelf een voorstel overneemt en opslaat.")),
      h("fieldset", {}, h("legend", {}, "Grenzen en flexibiliteit"),
        h("div", { class: "form-grid" },
          field("Bandbreedte (± °C)", band, "Hoeveel de temperatuur van je doel mag afwijken"),
          field("Nachtminimum (°C)", night, "Leeg: geen minimum"),
          field("Maximum bij koelen (°C)", coolMax, "Leeg: geen maximum"),
          field("Max. eerder starten", earlier, "Hoeveel eerder dan nodig een bron mag starten"),
          field("Later starten toegestaan", later, "Alleen binnen de bandbreedte"))),
      h("fieldset", {}, h("legend", {}, "Afwezig"), awayNone, awayRows, awayBtn,
        h("p", { class: "hint" }, "In een afwezigheid geldt geen comfortdoel.")),
      h("fieldset", {}, h("legend", {}, "Bronnen in deze zone"),
        h("ul", { class: "climate-plain" }, ...(sources.length ? sources.map((s) => h("li", {}, h("b", {}, sourceName(s, devices, sources)),
          h("span", { class: "hint" }, " · " + (s.kind === "cv" ? (s.device_id ? "woningbreed · warmtevraag gemeten, gas alleen woningbreed" : "woningbreed · niet gemeten · kosten onbekend · alleen als achtergrondwarmte")
            : devices.find((d) => d.id === s.device_id)?.meter ? "meter gekoppeld" : "geen eigen meter: geen bedrag"))))
          : [h("li", {}, "Geen bronnen: alleen een prognose van de temperatuur.")])),
        h("p", { class: "hint" }, ((view.config.coupled_with || []).length ? "Gekoppeld met " + coupledText(view.config, res.zones) + ". " : "Niet gekoppeld met een andere zone. "), h("a", { href: ZONES + "/" + encodeURIComponent(id) + "/" + EDIT }, "Zone aanpassen"))),
      h("label", { class: "check" }, notify, "Melding bij een klimaatadvies voor deze zone (hoogstens één per dag)"),
      error, h("div", { class: "row" }, save, cancel, reloadBtn),
      h("p", { class: "hint" }, "HEW verandert je comfortgrenzen nooit zelf en stuurt geen apparaten aan. Weer en locatie stel je in onder ", h("a", { href: "#/instellingen/prognose" }, "Instellingen › Prognose"), "."));
    const payload = () => ({
      schedule: schedule.map((e) => ({ days: e.days.value === "custom" ? e.custom : DAY_GROUPS[Number(e.days.value)][1], at: e.at.value, target_c: numOrNull(e.target) })),
      band_c: numOrNull(band) ?? 0, night_min_c: numOrNull(night), cool_max_c: numOrNull(coolMax),
      away: away.map((e) => ({ from: fromLocalInput(e.from.value, tz), to: fromLocalInput(e.to.value, tz) })),
      flex: { earlier_min: Number(earlier.value), later_min: Number(later.value) }, notify: notify.checked,
    });
    const backTo = ADVICE + "/instellingen";
    afterCancel = () => { location.hash = backTo; };
    life = formLifecycle(node, payload, { error, save, onCancel: () => afterCancel() });
    cancel.addEventListener("click", () => { afterCancel = () => { location.hash = backTo; }; life.cancel(); });
    reloadBtn.addEventListener("click", () => {
      if (node.dataset.dirty === "true" && !globalThis.confirm("De nieuwste versie laden? Je wijzigingen in dit formulier gaan dan verloren.")) return;
      afterCancel = load;
      life.cancel();
    });
    node.addEventListener("submit", async (e) => {
      e.preventDefault();
      reloadBtn.hidden = true;
      const r = await life.submit(async (comfort) => {
        const problem = comfortProblem(comfort, limits);
        if (problem) throw new Error(problem);
        try {
          return await A.update(id, view.revision, configOf(view, { comfort }));
        } catch (err) {
          if (err.status !== 409) throw err;
          reloadBtn.hidden = false;
          throw new Error(sentences(err.message, "Je invoer is bewaard: laad de nieuwste versie om verder te gaan."));
        }
      });
      if (r.ok) location.hash = backTo;
    });
    return node;
  }

  load();
  return () => { stopped = true; afterCancel = () => {}; life?.cancel(); };
}
