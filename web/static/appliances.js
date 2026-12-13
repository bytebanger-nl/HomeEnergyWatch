// Energieadvies › Apparaten en profielen (#174): the appliances the advice is
// about, what the gateway learned about each of them, and the user's own
// values. Routes (the shell is advice.js):
//   #/advies/apparaten               the list
//   #/advies/apparaten/nieuw         a new appliance
//   #/advies/apparaten/<id>          its profile: key figures, pattern, months,
//                                    values with origin and confidence, why,
//                                    and the moments of use (confirm, correct,
//                                    reject, split, merge, register)
//   #/advies/apparaten/<id>/bewerken the editor
// The gateway learns (internal/appliance) and publishes a profile per
// appliance; this module only shows it and sends the user's choices. The list
// and the advice come from the shared feed (advicefeed.js), which refreshes on
// the gateway's "appliances" event, so an open profile follows a new analysis.
// The texts are built by the exported pure functions, which the tests check.
import { h, api, dayKey, clockOf, clockText, zonedISO, sentences } from "./util.js";
import { iconSpan } from "./icons.js";
import { heatGrid } from "./charts.js";
import { track, formLifecycle } from "./unsaved.js";
import { sharedAdviceFeed } from "./advicefeed.js";

export const ROUTE = "#/advies/apparaten";
const NEW = "nieuw";
const EDIT = "bewerken";
export const DEFAULT_TZ = "Europe/Amsterdam"; // until the first answer names the gateway's zone
const MIN_PER_HOUR = 60;
const DAYS_PER_YEAR = 365; // for "ruim N jaar" in the meter history note
const DAYS_PER_MONTH = 30; // for "ruim N maanden"
const QUARTER_MIN = 15;
const MAX_DURATION_MIN = 24 * MIN_PER_HOUR; // the gateway's limit for a run or a registration
const MAX_ENERGY_KWH = 200; // the gateway's limits for manual values
const MAX_POWER_KW = 50;
const MAX_NAME = 60;
const MAX_PER_WEEK = 7 * 24; // the gateway's limit: at most one use per hour
export const MAX_MIN_SAVING_EUR = 10; // the gateway's limit for a minimum saving
const MIN_COMFORT_C = 5; // the gateway's comfort limits
const MAX_COMFORT_C = 35;
const MONTH_NOTE_MIN = 3; // complete months needed before one is compared with their average
const MONTH_NOTE_COVERAGE = 0.9; // ... and only months measured at least this well
const FIRST_YEAR = 2; // a date in year 1 (Go's zero time) is no date
const HEAT_BLOCK_HOURS = 3; // a phone shows the pattern in blocks of three hours
const TEMP_BIN_C = 4; // the temperature panel groups days per 4 °C of daily mean
const YEAR_MONTHS = 12; // a year pattern is claimed only after this many measured months
const SOME_SHARE = 1 / 3; // a pattern cell below this share of the busiest cell reads "soms"
const MS_PER_DAY = 24 * MIN_PER_HOUR * 60000;
const NARROW = "(max-width: 640px)";

// ---------- labels and formats (shared with advice.js) ----------

export const WEEKDAYS = ["ma", "di", "wo", "do", "vr", "za", "zo"]; // 0 = maandag, as the gateway counts
export const WEEKDAY_NAMES = ["maandag", "dinsdag", "woensdag", "donderdag", "vrijdag", "zaterdag", "zondag"];
const MONTHS = ["jan", "feb", "mrt", "apr", "mei", "jun", "jul", "aug", "sep", "okt", "nov", "dec"];
const MONTH_NAMES = ["januari", "februari", "maart", "april", "mei", "juni", "juli", "augustus", "september", "oktober", "november", "december"];
export const CONFIDENCE = { none: "geen", low: "laag", medium: "redelijk", high: "hoog" };
// the state of an appliance: the chip in the list, the chip on its profile, the tone
export const STATUS = {
  auto: { text: "Automatisch", head: "Automatisch afgeleid", tone: "ok" },
  learning: { text: "In opbouw", head: "In opbouw", tone: "learn" },
  manual: { text: "Handmatig", head: "Handmatig", tone: "warn" },
  mixed: { text: "Gemengd", head: "Gemengd", tone: "" },
  // after a change of meter or type, a reset or a reanalysis: the learned values are not shown until the analysis is done
  relearning: { text: "Wordt opnieuw geanalyseerd", head: "Wordt opnieuw geanalyseerd", tone: "learn" },
};
// what a summary asks the user to look at (Summary.attention)
export const ATTENTION = { migration: "Uit oud profiel overgenomen — controleer" };
// the values of an old (#143) advice profile, by their JSON key, as the migration names them
const KEPT_LABEL = {
  from: "Beschikbaar vanaf", until: "Beschikbaar tot", quiet_from: "Stille uren vanaf", quiet_until: "Stille uren tot",
  deadline: "Klaar om", duration_min: "Duur", power_kw: "Vermogen", energy_kwh: "Energie per keer",
  min_saving_eur: "Minimale besparing", notify: "Melding", device_id: "Meter", name: "Naam",
};
// the mode of an airco moment or temperature relation
export const MODE = { heat: "Verwarmen", cool: "Koelen", other: "Anders" };
// how firm a profile is, in the words of the list (the mockup)
export const CONFIDENCE_WORD = { high: "Betrouwbaar", medium: "Redelijk", low: "Nog onzeker", none: "Onbekend" };
export const ORIGIN = { measured: "gemeten", derived: "afgeleid", manual: "handmatig", default: "standaard geschat", unknown: "onbekend" };
const ORIGIN_TONE = { measured: "ok", derived: "", manual: "warn", default: "warn", unknown: "" };
const USAGE = { cycle: "Per cyclus", continuous: "Continu", variable: "Variabel" };
const EVENT_STATE = { confirmed: ["bevestigd", "ok"], corrected: ["gecorrigeerd", "ok"], rejected: ["afgewezen", "muted"] };
const EVENT_ORIGIN = { measured: "gemeten", registered: "geregistreerd", activity: "uit de airco" };
// the manual fields that can be pinned (they then win over what is learned)
const PINNABLE = ["energy_kwh", "duration_min", "power_kw", "per_week"];
const CYCLE_ONLY = ["duration_min", "power_kw"]; // manual fields the editor shows for a cycle only
// the profile fields in the order of the table, with their label per kind of use
const FIELD_ORDER = ["energy_kwh", "kwh_per_day", "duration_min", "power_kw", "per_week", "usual_start", "active_hours_day", "active_hours_week", "temperature"];
const FIELD_LABEL = {
  energy_kwh: "Energie per cyclus", kwh_per_day: "Energie per dag", duration_min: "Duur", power_kw: "Gemiddeld vermogen",
  per_week: "Hoe vaak", usual_start: "Meest gebruikelijk", temperature: "Temperatuur",
  active_hours_day: "Aan per dag", active_hours_week: "Aan per week",
};

const nf = new Intl.NumberFormat("nl-NL", { maximumFractionDigits: 2 });
const nf1 = new Intl.NumberFormat("nl-NL", { maximumFractionDigits: 1 });
const eurFmt = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const eurText = (v) => eurFmt.format(v);
const isNum = (v) => typeof v === "number" && Number.isFinite(v);
const pad2 = (n) => String(n).padStart(2, "0");
const narrow = () => !!globalThis.matchMedia?.(NARROW).matches;

/** A duration in minutes: "1u 45m", "2u 00m", "45m". */
export function durationText(min) {
  if (!isNum(min)) return "onbekend";
  const m = Math.round(min);
  const hr = Math.floor(m / MIN_PER_HOUR);
  return hr ? `${hr}u ${pad2(m % MIN_PER_HOUR)}m` : `${m}m`;
}
export const kwhText = (v) => (isNum(v) ? `${nf.format(v)} kWh` : "onbekend");
export const perWeekText = (v) => (isNum(v) ? `${nf1.format(v)}× per week` : "onbekend");
/** The usual moment: "zaterdag 09:00–11:00". */
export function usualText(u) {
  if (!u || !isNum(u.weekday) || !WEEKDAY_NAMES[u.weekday]) return "onbekend";
  return `${WEEKDAY_NAMES[u.weekday]} ${u.from}–${u.until}`;
}
/** A chip: text in a tone (ok, learn, warn, muted); the text says it, the colour only helps. */
export function chip(text, tone = "") {
  return h("span", { class: tone ? `pill ${tone}` : "pill" }, text);
}
/** The appliance type of a TypeInfo list by key, or a stand-in. */
export function typeInfo(types, type) {
  return (types || []).find((t) => t.type === type) || { type, label: "Overig", usage: "cycle", icon: "plug", band: null };
}

/** The one-line summary of an appliance in the list. */
export function summaryLine(a) {
  if (a.status === "relearning") return "Geleerde waarden volgen na de analyse";
  const s = a.summary || {};
  const parts = [];
  if (a.usage === "cycle") {
    if (isNum(s.kwh_per_cycle)) parts.push(`${nf.format(s.kwh_per_cycle)} kWh/cyclus`);
    if (isNum(s.duration_min)) parts.push(durationText(s.duration_min));
  } else if (isNum(s.kwh_per_day)) {
    // without its own meter an airco's energy is the stated power × its hours on
    parts.push(`${activityOnly(a) ? "aanname " : ""}ca. ${nf1.format(s.kwh_per_day)} kWh/dag`);
  }
  if (isNum(s.active_hours_day)) parts.push(`ca. ${nf1.format(s.active_hours_day)} uur aan per dag`);
  // from registrations alone the rate is a lower bound
  if (isNum(s.per_week)) parts.push(s.per_week_bound === "min" ? `minstens ${perWeekText(s.per_week)}` : perWeekText(s.per_week));
  return parts.length ? parts.join(" · ") : "Nog geen waarden";
}

/** Whether an appliance learns from an airco's on/off times only (an activity source, no meter of its own). */
export const activityOnly = (a) => !!a?.activity && !a?.source;

/** The learning progress in usable observations, never a percentage: "3 van minstens 5 bruikbare cycli". */
export function progressText(p, a = null) {
  if (!p || !isNum(p.usable) || !isNum(p.needed)) return "";
  // an airco without a meter counts the days its plugin reported on/off, not measured days
  if (p.unit === "dagen" && activityOnly(a)) return `${p.usable} van minstens ${p.needed} dagen met aan/uit-gegevens van de airco`;
  return p.unit === "dagen"
    ? `${p.usable} van minstens ${p.needed} dagen gemeten`
    : `${p.usable} van minstens ${p.needed} bruikbare cycli`;
}

/** Where the measurements of an appliance come from; kind: the device kind of its meter (a socket reads "Stekker"). */
export function sourceText(a, kind) {
  // an airco's on/off times (an activity source) are no energy measurement: a missing meter is still said
  const act = a.activity ? (a.activity.name ? `Activiteit uit airco “${a.activity.name}”` : "Activiteit uit airco") : "";
  if (!a.source) return act ? `${act} · geen energiemeter` : "Geen energiemeter";
  const name = a.source.device_name || "onbekende meter";
  const what = kind === "socket" ? "stekker" : "meter";
  const meter = a.source.shared ? `Gedeelde ${what} “${name}”` : `${what === "stekker" ? "Stekker" : "Meter"} “${name}”`;
  return act ? `${meter} · ${act.charAt(0).toLowerCase()}${act.slice(1)}` : meter;
}

/** The second line of the status in the list: the progress while learning, an assumption, or how firm. */
export function firmText(a) {
  if (a.status === "relearning") return "Oude geleerde waarden zijn niet meer geldig";
  if (a.status === "learning" && progressText(a.progress, a)) return progressText(a.progress, a);
  if (a.status === "manual") return "Aanname";
  return CONFIDENCE_WORD[a.confidence] || CONFIDENCE_WORD.none;
}

/** An ISO moment that is really known: null, unparsable and Go's zero time (year 1) are not. */
export function knownDate(iso) {
  if (!iso) return false;
  const t = Date.parse(iso);
  return Number.isFinite(t) && new Date(t).getUTCFullYear() >= FIRST_YEAR;
}

/** A moment in the gateway's zone, short: today's time, else the date ("3 dec"). */
export function whenText(iso, tz, today) {
  if (!iso) return "nog niet";
  if (dayKey(iso, tz) === today) return clockOf(iso, tz);
  return new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "short", timeZone: tz }).format(new Date(iso));
}

/** The value of a profile field as text. */
export function fieldValueText(f) {
  const v = f?.value;
  // a lower bound from registrations that do not yet span enough days
  if (v == null) return f?.key === "per_week" && f.bound === "min" ? TOO_FEW_REGISTRATIONS : "onbekend";
  // a lower bound (only registrations, never measured): "minstens 2× per week"
  if (f.bound === "min") return `minstens ${fieldValueText({ ...f, bound: undefined })}`;
  switch (f.key) {
    case "energy_kwh": return kwhText(v);
    case "duration_min": return durationText(v);
    case "per_week": return perWeekText(v);
    case "power_kw": return isNum(v) ? `${nf.format(v)} kW` : "onbekend";
    case "kwh_per_day": return isNum(v) ? `${nf1.format(v)} kWh per dag` : "onbekend";
    case "usual_start": return usualText(v);
    case "temperature": return isNum(v) ? `${nf.format(v)} kWh per dag per °C` : "onbekend";
    case "active_hours_day": return isNum(v) ? `${nf1.format(v)} uur per dag` : "onbekend";
    case "active_hours_week": return isNum(v) ? `${nf1.format(v)} uur per week` : "onbekend";
    default: return isNum(v) ? `${nf.format(v)}${f.unit ? ` ${f.unit}` : ""}` : String(v);
  }
}

/** The spread of a field as text ("0,45–0,70"), or "". */
export function spreadText(f) {
  const s = f?.spread;
  if (!s || !isNum(s.p10) || !isNum(s.p90)) return "";
  const show = f.key === "duration_min" ? durationText : (v) => nf.format(v);
  const [lo, hi] = [show(s.p10), show(s.p90)];
  return lo === hi ? "" : `${lo}–${hi}`; // no spread to show when both ends read the same
}

const sampleUnit = (usage, n) => (usage === "cycle" ? (n === 1 ? "cyclus" : "cycli") : n === 1 ? "dag" : "dagen");
const dayMonth = (iso, tz) => new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "short", timeZone: tz }).format(new Date(iso));

/** How sure a field is, with its evidence: "hoog · 74 cycli, 30 sep–11 dec". */
export function confidenceText(f, usage, tz) {
  if (f?.bound === "min") return `${CONFIDENCE.low} · ${BOUND_NOTE}`;
  if (!f || f.origin === "manual" || f.origin === "default" || f.origin === "unknown") return "—";
  const parts = [];
  if (isNum(f.sample) && f.sample > 0) parts.push(`${f.sample} ${sampleUnit(usage, f.sample)}`);
  if (f.period?.from && f.period?.to) parts.push(`${dayMonth(f.period.from, tz)}–${dayMonth(f.period.to, tz)}`);
  const level = CONFIDENCE[f.confidence] || CONFIDENCE.none;
  return parts.length ? `${level} · ${parts.join(", ")}` : level;
}

// why a value is only a lower bound
export const BOUND_NOTE = "alleen uit registraties";
export const TOO_FEW_REGISTRATIONS = "nog te weinig registraties";

/** A field the gateway only knows as a lower bound: "minstens 2× per week (alleen uit registraties)". */
export function boundText(f) {
  return f?.bound === "min" && f.value != null ? `${fieldValueText(f)} (${BOUND_NOTE})` : fieldValueText(f);
}

/** The chip of how firm a field is when that needs saying: a lower bound from registrations is an assumption. */
export function fieldChip(f) {
  return f?.bound === "min" ? ["Aanname · laag", "warn"] : null;
}

/** A value the migration kept, as text: a clock or a number as such, a switch as aan/uit. */
function keptValueText(v) {
  if (v == null || v === "") return "leeg";
  if (typeof v === "boolean") return v ? "aan" : "uit";
  if (isNum(v)) return nf.format(v);
  if (typeof v === "string") return v;
  return JSON.stringify(v);
}

/**
 * What the migration of an old advice profile kept for the user to check,
 * one line each: "Beschikbaar vanaf: 07:00 — <reason>". [] when nothing.
 */
export function keptLines(migration) {
  return (migration?.kept || []).map((k) => {
    const label = KEPT_LABEL[k.field] || k.field;
    return `${label}: ${keptValueText(k.value)}${k.reason ? ` — ${k.reason}` : ""}`;
  });
}

/**
 * The energy per day of an airco without a meter: the stated power times the
 * hours on ("aanname: 0,9 kW × 3,5 uur per dag"), or "" when not that.
 */
export function assumedEnergyText(f) {
  const pw = f?.detail?.power_kw, hours = f?.detail?.active_hours_day;
  if (f?.origin !== "manual" || !isNum(pw) || !isNum(hours)) return "";
  return `aanname: ${nf.format(pw)} kW × ${nf1.format(hours)} uur per dag (opgegeven vermogen)`;
}

// shifting that the migration of an old advice profile left off stays off until the user switches it on
export const MIGRATION_SHIFT_NOTE = "Verschuiven blijft uit tot je het onder Aanpassen aanzet.";
// why shifting is off, by the gateway's reason (shift_off_reason)
export const SHIFT_OFF = { migration: "Verschuiven staat uit sinds de overname; zet het aan onder Aanpassen." };

/** Whether the profile has moments or hours from an airco plugin (an activity source). */
export function fromActivity(profile) {
  // the gateway lists the hours on only for an appliance with an activity source
  return (profile?.events || []).some((e) => e.origin === "activity") || (profile?.fields || []).some((f) => f.key === "active_hours_day");
}

/** The chips of what an appliance asks the user to look at (Summary.attention). */
export function attentionChips(a) {
  return (a?.attention || []).filter((k) => ATTENTION[k]).map((k) => [ATTENTION[k], "warn"]);
}

/** The origin of a field in words; a pinned manual value says so. */
export function originText(f) {
  if (!f) return ORIGIN.unknown;
  if (f.origin === "manual") return f.pinned ? "handmatig vastgezet" : ORIGIN.manual;
  return ORIGIN[f.origin] || ORIGIN.unknown;
}

/** The text of a moment of use: "wo 11 dec 14:00–15:30". */
export function eventSpan(ev, tz) {
  const e = ev.effective || ev;
  const day = new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz }).format(new Date(e.start));
  const end = e.end ? clockText(e.end, tz, dayKey(e.start, tz)) : "";
  return end ? `${day} ${clockOf(e.start, tz)}–${end}` : `${day} ${clockOf(e.start, tz)}`;
}

/** The chips of a moment: its origin and the user's judgement, linked or orphaned. */
export function eventChips(ev, mergedLabel = () => "samengevoegd") {
  if (ev.merged) return [[mergedLabel(ev), "muted"]]; // merged away: it lives on in the other moment, no actions
  const out = [];
  const st = EVENT_STATE[ev.user_state];
  out.push(st ? st : [EVENT_ORIGIN[ev.origin] || ev.origin, ""]);
  if (st && ev.origin === "registered") out.unshift([EVENT_ORIGIN.registered, ""]);
  if (ev.origin === "activity" && MODE[ev.mode]) out.push([MODE[ev.mode], ev.mode === "other" ? "muted" : ""]);
  if (ev.linked) out.push(["gekoppeld aan meting", ""]);
  if (ev.orphan) out.push(["meting gewijzigd, controleer", "warn"]);
  return out;
}

/** Why the profile is what it is, in one paragraph. */
export function whyText(p, usage, tz, today) {
  const w = p?.why;
  if (!w) return "Er is nog niets geanalyseerd.";
  const unit = usage === "cycle" ? "bruikbare cycli" : "gemeten dagen";
  const out = [];
  if (knownDate(w.from) && knownDate(w.to)) {
    const cov = isNum(w.coverage) ? `, ${Math.round(w.coverage * 100)}% gemeten` : "";
    out.push(isNum(w.usable) && w.usable > 0
      ? `Gebaseerd op ${w.usable} ${unit} tussen ${dayMonth(w.from, tz)} en ${dayMonth(w.to, tz)}${cov}.`
      : `Nog geen ${unit} sinds ${dayMonth(w.from, tz)}.`);
  } else {
    out.push("Nog geen meetperiode om op te baseren.");
  }
  if (isNum(w.dropped_gaps) && w.dropped_gaps > 0) {
    const [one, many] = usage === "cycle" ? ["cyclus", "cycli"] : ["dag", "dagen"];
    out.push(w.dropped_gaps === 1 ? `1 ${one} viel weg door een meetgat.` : `${w.dropped_gaps} ${many} vielen weg door meetgaten.`);
  }
  // the rule usually names the standby itself: then it is said once
  if (isNum(w.standby_w) && !/sluimer/i.test(w.rule || "")) out.push(`Sluimerverbruik ca. ${nf1.format(w.standby_w)} W.`);
  if (w.rule) out.push(w.rule);
  if (p.analysed_at) out.push(`Laatste analyse: ${clockText(p.analysed_at, tz, today)}.`);
  return sentences(...out);
}

/** The pattern in one sentence, from the usual moment of the summary. */
export function patternSentence(a) {
  const u = a?.summary?.usual;
  if (!u || !WEEKDAY_NAMES[u.weekday]) return "Nog geen duidelijk patroon.";
  return `Meestal op ${WEEKDAY_NAMES[u.weekday]} tussen ${u.from} en ${u.until}.`;
}

/** Days per temperature band of 4 °C: [{from, to, kwh (median), days}], coldest first. */
export function temperatureBins(points) {
  const bins = new Map();
  for (const p of points || []) {
    if (!isNum(p.temp_c) || !isNum(p.kwh)) continue;
    const from = Math.floor(p.temp_c / TEMP_BIN_C) * TEMP_BIN_C;
    if (!bins.has(from)) bins.set(from, []);
    bins.get(from).push(p.kwh);
  }
  return [...bins.entries()].sort((a, b) => a[0] - b[0]).map(([from, vals]) => {
    const s = [...vals].sort((a, b) => a - b);
    const mid = Math.floor(s.length / 2);
    const median = s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
    return { from, to: from + TEMP_BIN_C, kwh: median, days: s.length };
  });
}

/** The temperature relation in words, or why there is none yet. */
export function temperatureText(t) {
  if (!t) return "Nog geen temperatuurrelatie: daarvoor zijn minstens 20 gemeten dagen nodig met minstens 8 °C verschil in daggemiddelde (KNMI).";
  const out = [];
  if (isNum(t.slope_kwh_per_c) && t.slope_kwh_per_c !== 0) {
    const per = nf.format(Math.abs(t.slope_kwh_per_c));
    out.push(t.slope_kwh_per_c < 0 ? `Per graad kouder ca. ${per} kWh per dag meer.` : `Per graad warmer ca. ${per} kWh per dag meer.`);
  }
  if (t.mode === "heat") out.push("Gemeten modus: verwarmen.");
  else if (t.mode === "cool") out.push("Gemeten modus: koelen.");
  else out.push("Verwarmen en koelen zijn niet gescheiden: daarvoor is de modus van de airco nodig.");
  return out.join(" ");
}

/** A month label ("2026-01" → "jan"). */
const monthShort = (ym) => MONTHS[Number(String(ym).slice(5, 7)) - 1] || String(ym);
const monthLong = (ym) => `${MONTH_NAMES[Number(String(ym).slice(5, 7)) - 1] || ym} ${String(ym).slice(0, 4)}`;

/** The appliance API of the gateway (contract #174). */
export function applianceApi(call = api) {
  const A = "/api/appliances";
  const e = encodeURIComponent;
  return {
    list: () => call("GET", A),
    get: (id) => call("GET", `${A}/${e(id)}`),
    create: (cfg) => call("POST", A, { appliance: cfg }),
    update: (id, revision, cfg) => call("PUT", `${A}/${e(id)}`, { revision, appliance: cfg }),
    remove: (id, revision) => call("DELETE", `${A}/${e(id)}?revision=${e(revision)}`),
    profile: (id, before) => call("GET", `${A}/${e(id)}/profile${before ? `?before=${e(before)}` : ""}`),
    register: (id, body) => call("POST", `${A}/${e(id)}/events`, body),
    eventAction: (id, eid, body) => call("PUT", `${A}/${e(id)}/events/${e(eid)}`, body),
    removeEvent: (id, eid) => call("DELETE", `${A}/${e(id)}/events/${e(eid)}`),
    learning: (id, action, keepManual = true) => call("POST", `${A}/${e(id)}/learning`, { action, keep_manual: keepManual }),
    feedback: (body) => call("POST", "/api/advice/feedback", body),
    meterHistory: (device) => call("GET", `${A}/meter-history?device=${e(device)}`),
  };
}

// ---------- shared view helpers ----------

/** The first state of the feed that has the appliance list (or an error). */
function feedReady(feed) {
  return new Promise((resolve) => {
    let off = null;
    let done = false;
    off = feed.subscribe((st) => {
      if (done || (!st.appliances && !st.error)) return;
      done = true;
      resolve(st);
      queueMicrotask(() => off?.());
    });
  });
}

const tzOf = (st) => st?.result?.timezone || DEFAULT_TZ;
const backLink = (text, href) => h("a", { class: "btn-link appl-back", href }, `‹ ${text}`);
const card = (title, ...children) => h("section", { class: "card appl-card" }, title ? h("h3", {}, title) : null, ...children);
const iconOf = (types, type) => iconSpan(typeInfo(types, type).icon, "appl-icon");

/**
 * The view of #/advies/apparaten…: rest is the part after "apparaten". Returns
 * its cleanup. ctx.titleFocus(node) moves the focus to the heading.
 */
export function renderAppliances(body, rest, ctx = {}) {
  const [first = "", second = ""] = rest.split("/");
  if (first === NEW) return editorView(body, null, ctx);
  if (first && second === EDIT) return editorView(body, first, ctx);
  if (first) return profileView(body, first, ctx);
  return listView(body, ctx);
}

// ---------- the list ----------

function listView(body, ctx) {
  const feed = sharedAdviceFeed(api);
  const add = h("a", { class: "btn primary", href: `${ROUTE}/${NEW}` }, "+ Apparaat toevoegen");
  const title = h("h2", { class: "vk-title" }, "Apparaten en profielen");
  const status = h("p", { class: "secondary", role: "status" }, "Laden…");
  const list = h("div", {});
  body.append(h("div", { class: "vk-head" }, title, h("span", { class: "appl-spacer" }), add), status, list);
  ctx.titleFocus?.(title);

  const draw = (st) => {
    const data = st.appliances;
    if (!data) {
      status.textContent = st.error ? `Apparaten niet geladen (${st.error}).` : "Laden…";
      return;
    }
    const tz = tzOf(st);
    const today = dayKey(Date.now(), tz);
    const items = data.appliances || [];
    const max = data.limits?.max_appliances;
    const full = isNum(max) && items.length >= max;
    add.hidden = full;
    status.textContent = st.error ? `Niet bijgewerkt (${st.error}); de lijst kan verouderd zijn.`
      : full ? `Je hebt het maximum van ${max} apparaten.` : "";
    if (!items.length) {
      list.replaceChildren(card(null,
        h("p", {}, h("b", {}, "Nog geen apparaten")),
        h("p", { class: "secondary" }, "Voeg een wasmachine, droger, vaatwasser of ander apparaat toe. Met een eigen meter (stekker of kWh-meter) leert de app zelf hoeveel en wanneer het verbruikt; zonder meter vul je het zelf in.")));
      return;
    }
    list.replaceChildren(h("table", { class: "appl-table" },
      h("thead", {}, h("tr", {}, h("th", {}, h("span", { class: "sr-only" }, "Type")), h("th", {}, "Apparaat"), h("th", {}, "Bron"),
        h("th", {}, "Status"), h("th", {}, "Samenvatting"), h("th", {}, "Bijgewerkt"), h("th", {}, h("span", { class: "sr-only" }, "Acties")))),
      h("tbody", {}, ...items.map((a) => listRow(a, data.types, tz, today, ctx.devices?.())))));
  };
  let last = null;
  let stopped = false;
  const off = feed.subscribe((st) => { last = st; draw(st); });
  // the meters load beside the list: then a socket reads "Stekker"
  ctx.devicesLoaded?.then(() => { if (!stopped && last) draw(last); });
  return () => { stopped = true; off(); };
}

function listRow(a, types, tz, today, devices) {
  const st = STATUS[a.status] || STATUS.manual;
  const t = typeInfo(types, a.type);
  const progress = a.status === "learning" ? progressText(a.progress, a) : "";
  const share = a.progress && isNum(a.progress.usable) && a.progress.needed > 0 ? Math.min(1, a.progress.usable / a.progress.needed) : null;
  const statusCell = [chip(a.learning === "paused" ? "Gepauzeerd" : st.text, a.learning === "paused" ? "muted" : st.tone),
    h("div", { class: "hint" }, firmText(a))];
  if (share != null && a.status === "learning") {
    const bar = h("span", { class: "meter appl-progress", role: "img", "aria-label": progress }, h("span", {}));
    bar.firstChild.style.width = `${Math.round(share * 100)}%`;
    statusCell.push(bar);
  }
  const href = `${ROUTE}/${encodeURIComponent(a.id)}`;
  return h("tr", {},
    h("td", { class: "appl-icon-cell" }, iconOf(types, a.type)),
    h("td", {}, h("a", { class: "appl-name", href }, a.name), h("div", { class: "hint" }, t.label),
      ...attentionChips(a).map(([text, tone]) => h("div", {}, chip(text, tone)))),
    h("td", { "data-label": "Bron" }, sourceText(a, devices?.get(a.source?.device_id)?.kind)),
    h("td", { "data-label": "Status" }, ...statusCell),
    h("td", { "data-label": "Samenvatting" }, summaryLine(a)),
    h("td", { "data-label": "Bijgewerkt" }, whenText(a.analysed_at || a.updated_at, tz, today)),
    h("td", { class: "appl-open" }, h("a", { class: "btn-link", href, "aria-label": `${a.name} bekijken of aanpassen` }, "Bekijken / aanpassen")));
}

// ---------- the editor ----------

let uidSeq = 0; // radio groups need a name unique on the page
// the activity of an airco plugin is no measurement of energy
export const ACTIVITY_NOTE = "Aan/uit-tijden komen uit de airco; dat is geen energiemeting.";
const NOMINAL_INFO = "Alleen ter informatie; nooit als gemiddelde gebruikt";
const POWER_INFO = "Nominaal vermogen (typeplaatje) is geen gemiddeld vermogen";
export const POWER_ASSUMPTION = "Zonder meter rekent de app dit vermogen maal de aan-uren uit de airco: een aanname (opgegeven vermogen), geen meting.";

/**
 * The meter linked to an airco in its plugin, offered when it is not the
 * meter chosen: {id, text: "Stekker “Airco” gekoppeld aan deze airco
 * gebruiken?"}, or null. meters: the sockets and kWh meters; current: the
 * chosen meter ("" for none).
 */
/**
 * What the editor says about the history of a newly chosen meter (GET
 * /api/appliances/meter-history): since when it measured and that the app
 * fills in the values from it after saving; "" when unknown.
 */
export function meterHistoryText(hist, { shared = false, kind = "socket", cycle = true } = {}) {
  if (!hist) return "";
  const what = kind === "kwh" ? "deze kWh-meter" : "deze stekker";
  if (shared) return `Gedeelde meter: de app leert uit de metingen van ${what} geen energie of gebruiksmomenten, omdat er meer apparaten op zitten. Vul je eigen waarden in.`;
  if (!knownDate(hist.from)) return `Er zijn nog geen metingen van ${what}. De app leert vanaf nu en vult de waarden zelf in zodra er genoeg gebruik gemeten is.`;
  const since = new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "short", year: "numeric" }).format(new Date(hist.from));
  const days = isNum(hist.days) ? hist.days : 0;
  const span = days >= DAYS_PER_YEAR ? `ruim ${Math.floor(days / DAYS_PER_YEAR)} jaar`
    : days >= DAYS_PER_MONTH ? `ruim ${Math.floor(days / DAYS_PER_MONTH)} maanden` : days === 1 ? "1 dag" : `${days} dagen`;
  const values = cycle ? "energie per keer, duur, hoe vaak en wanneer je hem gebruikt" : "het verbruik per dag en wanneer je hem gebruikt";
  const window = days > DAYS_PER_YEAR ? " (het laatste jaar telt mee)" : "";
  return `Er zijn metingen van ${what} sinds ${since} (${span}). Na het opslaan leert de app daaruit zelf ${values}${window}; dat duurt een paar seconden. Vul hieronder alleen iets in als je een eigen waarde wilt gebruiken.`;
}

export function linkedMeterOffer(source, meters, current) {
  const id = source?.linked_meter_id;
  if (!id || id === current) return null;
  const m = (meters || []).find((d) => d.id === id);
  if (!m) return null;
  const what = m.kind === "socket" ? "Stekker" : "Meter";
  return { id, text: `${what} gekoppeld aan deze airco: “${m.name}”. Gebruiken als energiemeter?` };
}


/**
 * The configuration of a new appliance of type t. defaults: the advice
 * settings for new appliances (learn_new, notify_default); the minimum saving
 * stays empty, which is the default threshold.
 */
export function blankConfig(t, defaults = {}) {
  return {
    id: "", name: "", type: t?.type || "other", usage: fixedUsage(t) || t?.usage || "cycle", source: null,
    learning: defaults.learn_new === false ? "paused" : "on",
    manual: { energy_kwh: null, power_kw: null, duration_min: null, nominal_kw: null, per_week: null, days: null, windows: [], months: null },
    pinned: [], use_default: false,
    flex: { shiftable: true, max_delay_min: null, deadline: "", quiet_from: "", quiet_until: "", comfort_min_c: null, comfort_max_c: null },
    notify: defaults.notify_default === true, min_saving_eur: null,
  };
}

const QUARTER_CLOCK = /^([01]\d|2[0-3]):(00|15|30|45)$/;
const NUMBER_FIELDS = [
  ["energy_kwh", "de energie", MAX_ENERGY_KWH, "kWh"], ["power_kw", "het vermogen", MAX_POWER_KW, "kW"],
  ["nominal_kw", "het nominale vermogen", MAX_POWER_KW, "kW"], ["per_week", "hoe vaak per week", MAX_PER_WEEK, "keer"],
];

/** Whether a type fixes its kind of use (every type but "other"), and to what. */
export function fixedUsage(t) {
  return t && t.type !== "other" && t.usage ? t.usage : null;
}

/**
 * What is wrong with a configuration before it is sent, in Dutch, or null. The
 * same rules as the gateway (internal/appliance/config.go), so the input is
 * kept and the problem said at once. others: the other appliances (unique
 * names); limits: max_windows; types: the type table (a type fixes its usage).
 */
export function validateConfig(cfg, { others = [], limits = {}, types = [] } = {}) {
  if (!cfg.name) return "Geef het apparaat een naam.";
  if ([...cfg.name].length > MAX_NAME) return `De naam mag hoogstens ${MAX_NAME} tekens hebben.`;
  const lower = cfg.name.toLocaleLowerCase("nl-NL");
  if (others.some((o) => o.id !== cfg.id && String(o.name).toLocaleLowerCase("nl-NL") === lower)) return "Er is al een apparaat met deze naam.";
  const t = types.find((x) => x.type === cfg.type);
  if (types.length && !t) return "Kies het type apparaat.";
  const fixed = fixedUsage(t);
  if (fixed && cfg.usage !== fixed) return `Een ${t.label.toLowerCase()} gebruikt energie ${USAGE[fixed].toLowerCase()}.`;
  if (cfg.source && !cfg.source.device_id) return "Kies de meter van dit apparaat, of kies ‘Geen energiemeter’.";
  const m = cfg.manual || {};
  for (const [key, label, max, unit] of NUMBER_FIELDS) {
    const v = m[key];
    if (v == null) continue;
    if (!isNum(v) || v <= 0 || v > max) return `Vul bij ${label} een getal groter dan 0 en hoogstens ${nf.format(max)} ${unit} in.`;
  }
  if (m.energy_kwh != null && m.power_kw != null) return "Vul de energie óf het vermogen in, niet allebei.";
  if (m.duration_min != null) {
    if (!isNum(m.duration_min) || m.duration_min <= 0 || m.duration_min > MAX_DURATION_MIN || m.duration_min % QUARTER_MIN) {
      return "De duur is een veelvoud van 15 minuten, hoogstens 24 uur.";
    }
  }
  if (m.power_kw != null) {
    // with an airco's hours on, the power alone gives the energy per day
    if (m.duration_min == null && !cfg.activity) return "Bij een vermogen hoort een duur.";
    if ((m.power_kw * m.duration_min) / MIN_PER_HOUR > MAX_ENERGY_KWH) return `Dit vermogen over deze duur is meer dan ${MAX_ENERGY_KWH} kWh.`;
  }
  if (m.energy_kwh != null && m.duration_min != null && (m.energy_kwh * MIN_PER_HOUR) / m.duration_min > MAX_POWER_KW) {
    return `Deze energie in deze duur vraagt meer dan ${MAX_POWER_KW} kW.`;
  }
  const windows = m.windows || [];
  const maxWindows = isNum(limits.max_windows) ? limits.max_windows : windows.length;
  if (windows.length > maxWindows) return `Hoogstens ${maxWindows} tijdvensters.`;
  for (const w of windows) {
    if (!w.from || !w.until) return "Vul bij elk tijdvenster een begin en een einde in.";
    if (!QUARTER_CLOCK.test(w.from) || !QUARTER_CLOCK.test(w.until)) return "Tijden zijn hele kwartieren (bijv. 19:00 of 19:15).";
    if (w.from === w.until) return "Een tijdvenster heeft een begin en een ander einde nodig.";
  }
  const f = cfg.flex || {};
  if (f.max_delay_min != null && (!isNum(f.max_delay_min) || f.max_delay_min < 0 || f.max_delay_min > MAX_DURATION_MIN || f.max_delay_min % QUARTER_MIN)) {
    return "Uitstellen kan in kwartieren, tot hoogstens 24 uur.";
  }
  for (const c of [f.deadline, f.quiet_from, f.quiet_until]) {
    if (c && !QUARTER_CLOCK.test(c)) return "Tijden zijn hele kwartieren (bijv. 19:00 of 19:15).";
  }
  if (!!f.quiet_from !== !!f.quiet_until) return "Vul bij de stille uren een begin en een einde in, of laat ze allebei leeg.";
  if (f.quiet_from && f.quiet_from === f.quiet_until) return "De stille uren hebben een begin en een ander einde nodig.";
  for (const c of [f.comfort_min_c, f.comfort_max_c]) {
    if (c != null && (!isNum(c) || c < MIN_COMFORT_C || c > MAX_COMFORT_C)) return `Comforttemperaturen liggen tussen ${MIN_COMFORT_C} en ${MAX_COMFORT_C} °C.`;
  }
  if (isNum(f.comfort_min_c) && isNum(f.comfort_max_c) && f.comfort_min_c >= f.comfort_max_c) return "De laagste comforttemperatuur moet onder de hoogste liggen.";
  if (cfg.min_saving_eur != null && (!isNum(cfg.min_saving_eur) || cfg.min_saving_eur < 0 || cfg.min_saving_eur > MAX_MIN_SAVING_EUR)) {
    return `De minimale besparing ligt tussen € 0 en € ${MAX_MIN_SAVING_EUR}.`;
  }
  return null;
}

/** A labelled field; hint below it. */
function field(label, input, hint) {
  return h("label", { class: "field" }, h("span", {}, label), input, hint ? h("small", { class: "hint" }, hint) : null);
}
const numberIn = (value, attrs) => h("input", { type: "number", inputmode: "decimal", value: value == null ? "" : String(value), ...attrs });
const timeIn = (value, label) => h("input", { type: "time", step: String(QUARTER_MIN * 60), value: value || "", "aria-label": label });
const numOrNull = (input) => (input.value.trim() === "" ? null : Number(input.value));
/** The energy of one moment of use, as the gateway allows it (more than 0, at most MAX_ENERGY_KWH). */
export const energyOk = (v) => isNum(v) && v > 0 && v <= MAX_ENERGY_KWH;
const ENERGY_RANGE = `Vul bij de energie een getal groter dan 0 en hoogstens ${MAX_ENERGY_KWH} kWh in.`;

/** Text of a type's default band: "0,9–1,3 kWh per cyclus, 2u 00m–3u 30m". */
export function bandText(band) {
  if (!band) return "";
  const parts = [];
  if (isNum(band.kwh_min) && isNum(band.kwh_max)) parts.push(`${nf.format(band.kwh_min)}–${nf.format(band.kwh_max)} kWh per cyclus`);
  if (isNum(band.duration_min_min) && isNum(band.duration_min_max)) parts.push(`${durationText(band.duration_min_min)}–${durationText(band.duration_min_max)}`);
  return parts.join(", ");
}

function editorView(body, id, ctx) {
  const feed = sharedAdviceFeed(api);
  const A = applianceApi();
  const back = backLink(id ? "Profiel" : "Apparaten en profielen", id ? `${ROUTE}/${encodeURIComponent(id)}` : ROUTE);
  const title = h("h2", { class: "vk-title" }, id ? "Apparaat aanpassen" : "Apparaat toevoegen");
  const slot = h("div", {}, h("p", { class: "secondary" }, "Laden…"));
  body.append(back, h("div", { class: "vk-head" }, title), slot);
  ctx.titleFocus?.(title);
  let form = null;
  let stopped = false;

  const load = async () => {
    form?.drop();
    form = null;
    slot.replaceChildren(h("p", { class: "secondary" }, "Laden…"));
    try {
      const [got, devices, st, settings] = await Promise.all([id ? A.get(id) : null, api("GET", "/api/devices").catch(() => []), feedReady(feed),
        // the defaults for a new appliance; an unset minimum saving is the gateway's default
        api("GET", "/api/advice/settings").then((r) => ({ ...(r?.settings || {}), min_saving_eur: r?.settings?.min_saving_eur ?? r?.limits?.default_min_saving_eur }))
          .catch(() => ({}))]);
      if (stopped) return;
      if (!st.appliances) throw new Error(`De apparaattypen konden niet worden geladen (${st.error || "onbekende fout"}).`);
      if (got) title.textContent = `${got.appliance.name} aanpassen`;
      form = applianceForm({ id, config: got?.appliance || null, revision: got?.revision ?? null, devices: devices || [], data: st.appliances, defaults: settings, reload: load });
      slot.replaceChildren(form.node);
    } catch (e) {
      if (stopped) return;
      slot.replaceChildren(h("p", { class: "form-error", role: "alert" }, e.message),
        h("button", { class: "btn", type: "button", onclick: load }, "Opnieuw proberen"));
    }
  };
  load();
  return () => { stopped = true; form?.drop(); };
}

function applianceForm({ id, config, revision, devices, data, defaults = {}, reload }) {
  const A = applianceApi();
  const feed = sharedAdviceFeed(api);
  const types = data.types || [];
  const limits = data.limits || {};
  const maxWindows = isNum(limits.max_windows) ? limits.max_windows : 0;
  const others = data.appliances || [];
  const c = config || blankConfig(types[0], defaults);
  const man = { ...blankConfig().manual, ...(c.manual || {}) };
  const flex = { ...blankConfig().flex, ...(c.flex || {}) };
  const uid = ++uidSeq;
  const backTo = id ? `${ROUTE}/${encodeURIComponent(id)}` : ROUTE;

  // 1. the appliance
  const name = h("input", { type: "text", maxlength: String(MAX_NAME), required: true, value: c.name || "", placeholder: "bijv. Wasmachine", autocomplete: "off" });
  const typeRadios = types.map((t) => h("input", { type: "radio", name: `appl-type-${uid}`, value: t.type, checked: t.type === c.type }));
  const typeBox = h("div", { class: "appl-types" }, ...types.map((t, i) =>
    h("label", { class: "appl-type" }, typeRadios[i], iconSpan(t.icon, "appl-icon"), h("span", {}, t.label))));
  const typeNow = () => typeRadios.find((r) => r.checked)?.value || c.type;

  // 2. the measuring source
  const meters = devices.filter((d) => d.kind === "socket" || d.kind === "kwh");
  const srcMeter = h("input", { type: "radio", name: `appl-src-${uid}`, value: "meter", checked: !!c.source });
  const srcNone = h("input", { type: "radio", name: `appl-src-${uid}`, value: "none", checked: !c.source });
  const device = h("select", { "aria-label": "Meter" }, h("option", { value: "" }, "Kies een stekker of kWh-meter"),
    ...meters.map((d) => h("option", { value: d.id }, `${d.name} (${d.kind === "socket" ? "stekker" : "kWh-meter"})`)));
  if (c.source?.device_id && !meters.some((d) => d.id === c.source.device_id)) {
    device.append(h("option", { value: c.source.device_id }, "(meter niet meer beschikbaar)"));
  }
  device.value = c.source?.device_id || "";
  const shared = h("input", { type: "checkbox", checked: !!c.source?.shared });
  const sourceNote = h("p", { class: "appl-note", role: "status", hidden: true });
  // what the chosen meter already measured: the app learns from it after saving
  const historyNote = h("p", { class: "appl-note", role: "status", hidden: true });
  const histories = new Map(); // meter id -> its history (or a promise of it)
  let historyFor = "";
  // 2b. when an airco or heater ran, from its plugin (variable use): times, never energy
  const sources = Array.isArray(data.activity_sources) ? data.activity_sources : null;
  const activity = h("select", { "aria-label": "Activiteit uit airco-plugin" }, h("option", { value: "" }, "Geen"),
    ...(sources || []).map((s) => h("option", { value: s.id }, s.plugin ? `${s.name} (${s.plugin})` : s.name)));
  if (c.activity?.plugin_device_id && !(sources || []).some((s) => s.id === c.activity.plugin_device_id)) {
    activity.append(h("option", { value: c.activity.plugin_device_id }, "(apparaat niet meer beschikbaar)"));
  }
  activity.value = c.activity?.plugin_device_id || "";
  const suggestion = h("div", { class: "appl-note", role: "status", hidden: true });
  const activityBox = h("div", { class: "appl-sub appl-activity" },
    field("Activiteit uit airco-plugin", activity, ACTIVITY_NOTE), suggestion);
  const meterBox = h("div", { class: "appl-sub" },
    field("Meter", device, meters.length ? null : "Er is nog geen stekker of kWh-meter toegevoegd (Apparaten)."),
    h("label", { class: "check" }, shared, "Deze meter meet ook andere apparaten (gedeeld): dan leert de app er geen energie uit"));

  // 3. the usage
  const usageRadios = ["cycle", "continuous", "variable"].map((u) =>
    h("input", { type: "radio", name: `appl-usage-${uid}`, value: u, checked: (c.usage || "cycle") === u, class: "sr-only" }));
  const usageBox = h("div", { class: "segmented appl-seg", role: "radiogroup", "aria-label": "Soort verbruik" },
    ...usageRadios.map((r) => h("label", {}, r, USAGE[r.value])));
  const usageNow = () => usageRadios.find((r) => r.checked)?.value || "cycle";
  // a type other than "Overig" fixes its kind of use: the choice is then not offered
  const usageWrap = h("div", { class: "field" }, h("span", {}, "Soort verbruik"), usageBox);
  const energy = numberIn(man.energy_kwh, { min: "0", max: String(MAX_ENERGY_KWH), step: "0.01" });
  const duration = numberIn(man.duration_min, { min: String(QUARTER_MIN), max: String(MAX_DURATION_MIN), step: String(QUARTER_MIN) });
  const power = numberIn(man.power_kw, { min: "0", max: String(MAX_POWER_KW), step: "0.01" });
  const nominal = numberIn(man.nominal_kw, { min: "0", max: String(MAX_POWER_KW), step: "0.01" });
  const perWeek = numberIn(man.per_week, { min: "0", step: "0.5" });
  const pinBoxes = Object.fromEntries(PINNABLE.map((k) => [k, h("input", { type: "checkbox", checked: (c.pinned || []).includes(k) })]));
  const pinLabel = (k) => h("label", { class: "check appl-pin" }, pinBoxes[k], "Vastzetten");
  const energyField = field("Energie per cyclus (kWh)", energy, "Óf vermogen × duur, niet allebei");
  const durationField = field("Duur (minuten)", duration);
  const durationHint = h("small", { class: "hint" });
  durationField.append(durationHint);
  const powerField = field("Gemiddeld vermogen (kW)", power, POWER_INFO);
  // an airco's hours on make the energy per day only with an average power: an assumption
  const assumedPower = (usage) => usage === "variable" && !srcMeter.checked && !!sources && !!activity.value;
  const nominalField = field("Nominaal vermogen (kW)", nominal, NOMINAL_INFO);
  energyField.append(pinLabel("energy_kwh"));
  durationField.append(pinLabel("duration_min"));
  powerField.append(pinLabel("power_kw"));
  let useDefault = !!c.use_default;
  let bandOpen = false; // the typical band is shown only on request
  const bandBox = h("p", { class: "hint appl-band" });

  // 4. the pattern
  const perWeekField = field("Hoe vaak per week", perWeek);
  perWeekField.append(pinLabel("per_week"));
  const dayBoxes = WEEKDAYS.map((d, i) => h("input", { type: "checkbox", checked: (man.days || []).includes(i), "aria-label": WEEKDAY_NAMES[i] }));
  const daysBox = h("div", { class: "appl-days", role: "group", "aria-label": "Dagen" }, ...dayBoxes.map((b, i) => h("label", { class: "day-check" }, b, WEEKDAYS[i])));
  const monthBoxes = MONTHS.map((m, i) => h("input", { type: "checkbox", checked: (man.months || []).includes(i + 1), "aria-label": MONTH_NAMES[i] }));
  const monthSummary = h("summary", {});
  const monthsBox = h("details", { class: "appl-months" }, monthSummary,
    h("div", { class: "appl-days" }, ...monthBoxes.map((b, i) => h("label", { class: "day-check" }, b, MONTHS[i]))));
  const windowRows = h("div", { class: "appl-windows" });
  const addWindow = h("button", { class: "btn", type: "button" }, "+ Tijdvenster");
  const windowRow = (w = { from: "", until: "" }) => {
    const from = timeIn(w.from, "Van");
    const until = timeIn(w.until, "Tot");
    const row = h("div", { class: "row appl-window" }, from, h("span", { "aria-hidden": "true" }, "–"), until,
      h("button", { class: "btn-ghost", type: "button", "aria-label": "Tijdvenster verwijderen", onclick: () => { row.remove(); drawWindows(); } }, "×"));
    row.read = () => ({ from: from.value, until: until.value });
    return row;
  };
  const drawWindows = () => {
    addWindow.hidden = windowRows.children.length >= maxWindows;
  };
  addWindow.addEventListener("click", () => {
    if (windowRows.children.length >= maxWindows) return;
    const row = windowRow();
    windowRows.append(row);
    drawWindows();
    row.querySelector("input")?.focus();
  });
  for (const w of man.windows || []) windowRows.append(windowRow(w));

  // 5. flexibility, 6. notification
  const shiftable = h("input", { type: "checkbox", checked: flex.shiftable !== false });
  const maxDelay = numberIn(isNum(flex.max_delay_min) ? flex.max_delay_min / MIN_PER_HOUR : null, { min: "0", max: String(MAX_DURATION_MIN / MIN_PER_HOUR), step: "0.25" });
  const deadline = timeIn(flex.deadline, "Klaar om");
  const quietFrom = timeIn(flex.quiet_from, "Stille uren vanaf");
  const quietUntil = timeIn(flex.quiet_until, "Stille uren tot");
  const comfortMin = numberIn(flex.comfort_min_c, { step: "0.5" });
  const comfortMax = numberIn(flex.comfort_max_c, { step: "0.5" });
  const comfortBox = h("div", { class: "form-grid" }, field("Comfort vanaf (°C)", comfortMin), field("Comfort tot (°C)", comfortMax));
  const notify = h("input", { type: "checkbox", checked: !!c.notify });
  const defaultSaving = isNum(defaults.min_saving_eur) ? eurText(defaults.min_saving_eur) : "";
  const minSaving = numberIn(c.min_saving_eur, { min: "0", max: String(MAX_MIN_SAVING_EUR), step: "0.01", placeholder: defaultSaving ? `standaard ${defaultSaving}` : "" });

  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const reloadBtn = h("button", { class: "btn", type: "button", hidden: true }, "Nieuwste versie laden");
  const save = h("button", { class: "btn primary", type: "submit" }, "Opslaan");
  const cancel = h("button", { class: "btn", type: "button" }, "Annuleren");
  const remove = id ? h("button", { class: "btn-ghost danger appl-remove", type: "button" }, "Verwijderen") : null;

  const form = h("form", { class: "appl-form", novalidate: true },
    h("fieldset", {}, h("legend", {}, "1. Apparaat"),
      field("Naam", name),
      h("fieldset", { class: "appl-typeset" }, h("legend", {}, "Type"), typeBox)),
    h("fieldset", {}, h("legend", {}, "2. Meetbron"),
      h("label", { class: "appl-option" }, srcMeter, h("span", {}, h("b", {}, "Gekoppelde energiemeter"),
        h("small", { class: "hint" }, "Een stekker of kWh-meter die dit apparaat meet. De app vult de waarden dan zelf in uit de metingen."))),
      meterBox,
      historyNote,
      h("label", { class: "appl-option" }, srcNone, h("span", {}, h("b", {}, "Geen energiemeter — handmatig profiel"),
        h("small", { class: "hint" }, "De app kan het verbruik dan niet zelf meten; jouw waarden zijn aannames tot je een meter koppelt."))),
      sourceNote, activityBox),
    h("fieldset", {}, h("legend", {}, "3. Verbruik"),
      usageWrap,
      h("div", { class: "form-grid appl-grid" }, energyField, durationField, powerField, nominalField),
      bandBox),
    h("fieldset", {}, h("legend", {}, "4. Gebruikspatroon"),
      h("div", { class: "form-grid appl-grid" }, perWeekField, h("div", { class: "field" }, h("span", {}, "Dagen"), daysBox)),
      monthsBox,
      h("div", { class: "field" }, h("span", {}, `Meestal tussen (hoogstens ${maxWindows} tijdvensters)`), windowRows, h("div", {}, addWindow))),
    h("fieldset", {}, h("legend", {}, "5. Flexibiliteit"),
      h("label", { class: "check" }, shiftable, h("b", {}, "Mag verschoven worden")),
      h("div", { class: "form-grid appl-grid" },
        field("Hoogstens uitstellen (uur)", maxDelay),
        field("Klaar om", deadline),
        h("div", { class: "field" }, h("span", {}, "Stille uren"), h("div", { class: "row appl-window" }, quietFrom, h("span", { "aria-hidden": "true" }, "–"), quietUntil), h("small", { class: "hint" }, "Leeg: geen"))),
      comfortBox,
      h("p", { class: "hint" }, "Dit zijn jouw voorwaarden. De app verruimt ze nooit zelf, ook niet als je gedrag verandert.")),
    h("fieldset", {}, h("legend", {}, "6. Melding"),
      h("label", { class: "check" }, notify, "Melding sturen als een verschuiving loont (hoogstens één per dag)"),
      h("div", { class: "form-grid appl-grid" }, field("Minimale besparing (€)", minSaving, defaultSaving ? `Leeg: de standaard uit Instellingen (${defaultSaving})` : "Leeg: de standaard uit Instellingen"))),
    error,
    h("div", { class: "row form-actions" }, save, cancel, reloadBtn, remove,
      h("span", { class: "hint" }, "Niet-opgeslagen wijzigingen worden bewaakt; bij een opslagfout blijft je invoer staan.")));

  const typeOf = () => typeInfo(types, typeNow());
  const payload = () => {
    const usage = fixedUsage(typeOf()) || usageNow();
    const cycle = usage === "cycle";
    const metered = srcMeter.checked;
    const days = dayBoxes.map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
    const months = monthBoxes.map((b, i) => (b.checked ? i + 1 : 0)).filter(Boolean);
    const manual = {
      ...man,
      energy_kwh: numOrNull(energy),
      power_kw: cycle || assumedPower(usage) ? numOrNull(power) : null,
      duration_min: cycle ? numOrNull(duration) : null,
      nominal_kw: numOrNull(nominal),
      per_week: usage === "variable" ? null : numOrNull(perWeek),
      days: days.length && days.length < WEEKDAYS.length ? days : null,
      windows: [...windowRows.children].map((r) => r.read()).filter((w) => w.from || w.until),
      months: months.length && months.length < YEAR_MONTHS ? months : null,
    };
    const pinned = [...(c.pinned || []).filter((k) => !PINNABLE.includes(k)),
      ...PINNABLE.filter((k) => manual[k] != null && (!metered || pinBoxes[k].checked))];
    return {
      ...c,
      id: id || "",
      name: name.value.trim(),
      type: typeNow(),
      usage,
      source: metered ? { device_id: device.value, shared: shared.checked } : null,
      // only a gateway that offers activity sources knows the field
      ...(sources ? { activity: usage === "variable" && activity.value ? { plugin_device_id: activity.value } : null } : {}),
      learning: c.learning || "on",
      manual,
      pinned,
      use_default: useDefault && !!typeOf().band,
      flex: {
        ...flex,
        shiftable: shiftable.checked,
        max_delay_min: maxDelay.value.trim() === "" ? null : Math.round(Number(maxDelay.value) * MIN_PER_HOUR / QUARTER_MIN) * QUARTER_MIN,
        deadline: deadline.value, quiet_from: quietFrom.value, quiet_until: quietUntil.value,
        comfort_min_c: usage === "variable" ? numOrNull(comfortMin) : null,
        comfort_max_c: usage === "variable" ? numOrNull(comfortMax) : null,
      },
      notify: notify.checked,
      min_saving_eur: numOrNull(minSaving),
    };
  };

  // what depends on other choices: labels, visible fields, the band, the source note
  const sync = () => {
    const fixed = fixedUsage(typeOf());
    if (fixed) for (const x of usageRadios) x.checked = x.value === fixed;
    usageWrap.hidden = !!fixed;
    const usage = usageNow();
    const cycle = usage === "cycle";
    const metered = srcMeter.checked;
    meterBox.hidden = !metered;
    energyField.firstChild.textContent = cycle ? "Energie per cyclus (kWh)" : "Energie per dag (kWh)";
    energyField.querySelector("small.hint").hidden = !cycle;
    durationField.hidden = !cycle;
    powerField.hidden = !cycle && !assumedPower(usage);
    powerField.querySelector("small.hint").textContent = cycle ? POWER_INFO : POWER_ASSUMPTION;
    perWeekField.hidden = usage === "variable"; // heating or cooling has no "how often"
    // the activity of an airco plugin: only for heating or cooling, and a meter linked to it is offered
    activityBox.hidden = !(sources?.length || c.activity?.plugin_device_id) || usage !== "variable";
    const offer = activityBox.hidden ? null : linkedMeterOffer(sources.find((s) => s.id === activity.value), meters, metered ? device.value : "");
    suggestion.hidden = !offer;
    if (offer) {
      suggestion.replaceChildren(`${offer.text} `, h("button", { class: "btn-link", type: "button", onclick: () => {
        srcMeter.checked = true;
        device.value = offer.id;
        sync();
        device.focus();
      } }, "Gebruiken"));
    }
    // without a meter the energy of heating or cooling is the stated power: an assumption
    comfortBox.hidden = usage !== "variable";
    for (const k of PINNABLE) pinBoxes[k].parentElement.hidden = !metered;
    const d = Number(duration.value);
    durationHint.textContent = duration.value && isNum(d) && d > 0 ? `= ${durationText(d)}` : "";
    const chosen = months();
    monthSummary.textContent = chosen ? `Maanden: ${chosen}` : "Maanden: hele jaar";
    drawWindows();
    // the band of the type: only on request, and then as an estimate
    const t = typeOf();
    if (!t.band || !cycle) {
      bandBox.replaceChildren();
      bandBox.hidden = true;
    } else if (useDefault) {
      bandBox.hidden = false;
      bandBox.replaceChildren(chip("standaard geschat", "warn"), ` ${bandText(t.band)} (typische bandbreedte voor een ${t.label.toLowerCase()}, geen meting). `,
        h("button", { class: "btn-link", type: "button", onclick: () => { useDefault = false; sync(); } }, "Niet meer gebruiken"));
    } else if (bandOpen) {
      bandBox.hidden = false;
      bandBox.replaceChildren(`Typische waarde voor een ${t.label.toLowerCase()}: ${bandText(t.band)}. `,
        h("button", { class: "btn-link", type: "button", onclick: () => { useDefault = true; sync(); } }, "Gebruik als schatting"),
        " — wordt getoond als ‘standaard geschat’, niet als meting.");
    } else {
      bandBox.hidden = false;
      bandBox.replaceChildren(h("button", { class: "btn-link", type: "button", onclick: () => { bandOpen = true; sync(); } }, "Typische waarde tonen"),
        " Geen eigen waarde? De app kan een typische bandbreedte als schatting gebruiken.");
    }
    // the history of a newly chosen meter, which the app learns from after saving
    const pick = metered && device.value && device.value !== c.source?.device_id ? device.value : "";
    if (pick !== historyFor) {
      historyFor = pick;
      historyNote.hidden = true;
      if (pick) {
        if (!histories.has(pick)) histories.set(pick, A.meterHistory(pick).catch(() => null));
        histories.get(pick).then((hist) => {
          if (historyFor !== pick) return;
          const kind = meters.find((d) => d.id === pick)?.kind;
          historyNote.textContent = meterHistoryText(hist, { shared: shared.checked, kind, cycle });
          historyNote.hidden = !historyNote.textContent;
        });
      }
    } else if (pick && !historyNote.hidden) {
      const kind = meters.find((d) => d.id === pick)?.kind;
      Promise.resolve(histories.get(pick)).then((hist) => {
        if (historyFor === pick) historyNote.textContent = meterHistoryText(hist, { shared: shared.checked, kind, cycle });
      });
    }
    // a change of meter starts a new measuring period from now
    const was = c.source?.device_id;
    const now = metered ? device.value : "";
    sourceNote.hidden = !id || !was || was === now;
    if (!sourceNote.hidden) {
      const wasName = devices.find((x) => x.id === was)?.name || "de oude meter";
      sourceNote.textContent = now
        ? `Na het opslaan meet ${devices.find((x) => x.id === now)?.name || "de nieuwe meter"} dit apparaat. Wat ${wasName} tot nu mat, blijft bij dit apparaat.`
        : `Na het opslaan is ${wasName} ontkoppeld. Wat tot nu gemeten is, blijft; de app leert dan niet meer bij.`;
    }
  };
  const months = () => {
    const picked = monthBoxes.map((b, i) => (b.checked ? MONTHS[i] : "")).filter(Boolean);
    return picked.length && picked.length < YEAR_MONTHS ? picked.join(" ") : "";
  };
  for (const r of typeRadios) {
    r.addEventListener("change", () => {
      useDefault = false;
      bandOpen = false;
      sync();
    });
  }
  for (const r of usageRadios) r.addEventListener("change", sync);
  // typing a value with a meter pins it: the user's value then wins over learning
  for (const [k, input] of [["energy_kwh", energy], ["duration_min", duration], ["power_kw", power], ["per_week", perWeek]]) {
    input.addEventListener("input", () => { if (input.value.trim() !== "") pinBoxes[k].checked = true; });
  }
  form.addEventListener("input", sync);
  form.addEventListener("change", sync);
  sync();

  let afterCancel = () => { location.hash = backTo; };
  const life = formLifecycle(form, payload, { error, save, onCancel: () => afterCancel() });
  cancel.addEventListener("click", () => { afterCancel = () => { location.hash = backTo; }; life.cancel(); });
  reloadBtn.addEventListener("click", () => {
    if (form.dataset.dirty === "true" && !globalThis.confirm("De nieuwste versie laden? Je wijzigingen in dit formulier gaan dan verloren.")) return;
    afterCancel = reload;
    life.cancel();
  });
  remove?.addEventListener("click", async () => {
    if (!globalThis.confirm(`‘${c.name}’ verwijderen? Het profiel, de gebruiksmomenten en de feedback van dit apparaat gaan verloren; de metingen van de meter blijven.`)) return;
    error.hidden = true;
    remove.disabled = true;
    try {
      await A.remove(id, revision);
      afterCancel = () => { location.hash = ROUTE; };
      feed.refresh();
      life.cancel();
    } catch (e) {
      error.textContent = e.status === 409 ? sentences(e.message, "Laad de nieuwste versie en probeer het opnieuw.") : e.message;
      error.hidden = false;
      reloadBtn.hidden = e.status !== 409;
    } finally {
      remove.disabled = false;
    }
  });
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    reloadBtn.hidden = true;
    const r = await life.submit(async (cfg) => {
      const problem = validateConfig(cfg, { others, limits, types });
      if (problem) throw new Error(problem);
      try {
        return id ? await A.update(id, revision, cfg) : await A.create(cfg);
      } catch (err) {
        if (err.status !== 409) throw err;
        reloadBtn.hidden = false;
        throw new Error(sentences(err.message, "Je invoer is bewaard: laad de nieuwste versie om verder te gaan."));
      }
    });
    if (!r.ok) return;
    feed.refresh();
    const savedId = r.res?.appliance?.id || id;
    location.hash = savedId ? `${ROUTE}/${encodeURIComponent(savedId)}` : ROUTE;
  });
  return { node: form, drop: () => { afterCancel = () => {}; life.cancel(); } };
}

// ---------- the profile ----------

/** The key figures of a profile: [label, field key, hint builder] per kind of use. */
export function kpiSpec(usage, activity = false) {
  // the period a learned value comes from, in days ("laatste 28 dagen")
  const recent = (f) => {
    if (!(f?.origin === "measured" || f?.origin === "derived") || !knownDate(f.period?.from) || !knownDate(f.period?.to)) return "";
    const days = Math.max(1, Math.round((Date.parse(f.period.to) - Date.parse(f.period.from)) / MS_PER_DAY));
    return days === 1 ? "laatste dag" : `laatste ${days} dagen`;
  };
  if (usage === "cycle") {
    return [
      ["Per cyclus", "energy_kwh", (f) => (f?.origin === "default" ? bandHint(f)
        : [spreadText(f), isNum(f?.sample) && f.sample > 0 ? `${f.sample} cycli` : ""].filter(Boolean).join(" · "))],
      ["Duur", "duration_min", (f) => (f?.origin === "default" ? bandHint(f) : spreadText(f) ? `meestal ${spreadText(f)}` : "")],
      ["Hoe vaak", "per_week", (f) => [recent(f), baseText(f)].filter(Boolean).join("; ")],
      ["Meest gebruikelijk", "usual_start", (f) => (f?.value?.from ? `${f.value.from}–${f.value.until}` : "")],
    ];
  }
  // the fields the gateway learns per kind of use (internal/appliance effective.go fieldOrder)
  const perDay = ["Per dag", "kwh_per_day", (f) => assumedEnergyText(f) || spreadText(f)];
  const power = ["Vermogen", "power_kw", (f) => spreadText(f)];
  const temperature = ["Temperatuur", "temperature", () => ""];
  if (usage === "variable") {
    // with an activity source the hours on are known, its energy only from a meter
    if (activity) return [perDay, ["Aan per dag", "active_hours_day", () => "uit de airco, geen meting"], temperature];
    return [perDay, power, temperature];
  }
  return [perDay, power, ["Hoe vaak", "per_week", recent], temperature];
}

/**
 * The frequency over the longer base window next to a value that follows
 * the recent weeks (a changed behaviour): "langere periode: 2,9×", or "".
 */
function baseText(f) {
  const base = f?.detail?.base;
  const recentRate = f?.detail?.recent;
  if (!isNum(base) || !isNum(recentRate) || !isNum(f.value) || f.value !== recentRate || nf1.format(base) === nf1.format(recentRate)) return "";
  return `langere periode: ${nf1.format(base)}×`;
}

/** The hint of a value from the type's default band: "typisch 2u 00m–3u 30m (schatting)". */
const bandHint = (f) => (spreadText(f) ? `typisch ${spreadText(f)} (schatting)` : "schatting");

/** The value of a key figure: a usual start shows only its weekday (the hours are the hint). */
const kpiValue = (f) => (f?.key === "usual_start" && f.value && WEEKDAY_NAMES[f.value.weekday] ? WEEKDAY_NAMES[f.value.weekday] : fieldValueText(f));

function kpis(profile, usage) {
  const byKey = new Map((profile.fields || []).map((f) => [f.key, f]));
  return h("div", { class: "appl-kpis" }, ...kpiSpec(usage, fromActivity(profile)).map(([label, key, hint]) => {
    const f = byKey.get(key);
    const known = f && f.value != null;
    const extra = known && f.origin !== "measured" && f.origin !== "derived" ? originText(f) : "";
    // a lower bound from registrations says so, instead of a measuring period
    const line = known && f.bound === "min" ? BOUND_NOTE : [hint(f), extra].filter(Boolean).join(" · ");
    const firm = known ? fieldChip(f) : null;
    return h("div", { class: "card kpi" }, h("div", { class: "lbl" }, label),
      h("div", { class: known ? "val" : "val muted" }, known ? kpiValue(f) : fieldValueText(f || {})),
      line ? h("div", { class: "hint" }, line) : null,
      firm ? chip(...firm) : null);
  }));
}

/** The words of a pattern cell: the value against the busiest cell. */
function cellWord(v, max) {
  if (v == null) return "onbekend (niet gemeten)";
  if (v === 0) return "gemeten, geen gebruik";
  return max > 0 && v / max < SOME_SHARE ? "soms" : "vaak";
}

/** A cell's registered starts in words, after its measured value: "; 2 geregistreerde starts". */
const markWord = (n) => (n > 0 ? `; ${n} ${n === 1 ? "geregistreerde start" : "geregistreerde starts"}` : "");

/**
 * The weekday × hour pattern (starts or active) as a grid; a phone gets
 * blocks of three hours. registered: the starts the user registered per cell
 * (shown as a ring, apart from what was measured), or null.
 */
export function patternGrid(cells, kind, compact, registered = null) {
  const what = kind === "active" ? "actief" : "starts";
  return heatGrid(cells, {
    marks: registered || undefined,
    rows: WEEKDAYS,
    cols: Array.from({ length: 24 }, (_, hr) => (hr % HEAT_BLOCK_HOURS === 0 ? String(hr) : "")),
    caption: `Gebruikspatroon (${what}) per weekdag en uur, lokale tijd`,
    compact: compact ? HEAT_BLOCK_HOURS : 1,
    legend: true,
    labels: {
      cell: (r, from, to, v, max, mark) => `${WEEKDAY_NAMES[r]} ${pad2(from)}:00–${pad2(to % 24)}:00: ${cellWord(v, max)}${markWord(mark)}`,
      row: (r, values) => {
        const measured = values.filter((v) => v != null);
        if (!measured.length) return `${WEEKDAY_NAMES[r]}: onbekend (niet gemeten)`;
        const top = Math.max(...measured);
        if (top === 0) return `${WEEKDAY_NAMES[r]}: gemeten, geen gebruik`;
        const hr = values.indexOf(top);
        return `${WEEKDAY_NAMES[r]}: het meest rond ${pad2(hr)}:00`;
      },
    },
  });
}

/** The bars per month (count for cycles, else kWh); a month not complete is hatched. */
function monthBars(months, usage) {
  const list = months || [];
  const valueOf = (m) => (usage === "cycle" ? m.count : m.kwh);
  const max = Math.max(0, ...list.map(valueOf).filter(isNum));
  const unit = usage === "cycle" ? "cycli" : "kWh";
  const bars = h("ul", { class: "appl-mbars", "aria-label": `${unit} per maand` }, ...list.map((m) => {
    const v = valueOf(m);
    const cov = isNum(m.coverage) ? Math.round(m.coverage * 100) : 0;
    const reg = registeredOnly(m, usage);
    const text = reg ? `${monthLong(m.month)}: ${nf1.format(v)} ${unit} geregistreerd, geen meting`
      : isNum(v) ? `${monthLong(m.month)}: ${nf1.format(v)} ${unit}, ${cov}% gemeten${m.complete ? "" : ", nog niet compleet"}`
        : `${monthLong(m.month)}: geen metingen`;
    const bar = h("span", { class: reg ? "bar reg" : m.complete ? "bar" : "bar part" });
    bar.style.height = `${max > 0 && isNum(v) ? Math.max(2, Math.round((v / max) * 100)) : 0}%`;
    return h("li", { title: text, "aria-label": text }, h("span", { class: "slot" }, bar), h("em", { "aria-hidden": "true" }, monthShort(m.month)));
  }));
  const measured = list.filter((m) => isNum(m.coverage) && m.coverage > 0).length;
  const note = measured < YEAR_MONTHS
    ? `Een jaarpatroon tonen we pas na ${YEAR_MONTHS} maanden metingen; nu: ${measured} ${measured === 1 ? "maand" : "maanden"}.`
    : "Twaalf maanden gemeten: de maanden zijn onderling te vergelijken.";
  const regMonths = list.filter((m) => registeredOnly(m, usage)).map((m) => monthShort(m.month));
  const regNote = regMonths.length ? `Geen meting, alleen geregistreerd (stippellijn): ${regMonths.join(", ")}.` : "";
  return [bars, h("p", { class: "hint" }, [regNote, monthNote(list, usage), note].filter(Boolean).join(" "))];
}

/** A month known only from registrations: use, but nothing measured (coverage 0). */
export function registeredOnly(m, usage) {
  const v = usage === "cycle" ? m?.count : m?.kwh;
  return isNum(v) && v > 0 && !(isNum(m.coverage) && m.coverage > 0);
}

/**
 * The complete, well measured month that differs most from the average of
 * such months, in words ("Augustus lager (11 tegen gemiddeld 12)."), or ""
 * when too few months qualify or none differs.
 */
export function monthNote(months, usage) {
  const valueOf = (m) => (usage === "cycle" ? m.count : m.kwh);
  const done = (months || []).filter((m) => m.complete && isNum(valueOf(m)) && isNum(m.coverage) && m.coverage >= MONTH_NOTE_COVERAGE);
  if (done.length < MONTH_NOTE_MIN) return "";
  const avg = done.reduce((s, m) => s + valueOf(m), 0) / done.length;
  if (!(avg > 0)) return "";
  const top = done.reduce((a, m) => (Math.abs(valueOf(m) - avg) > Math.abs(valueOf(a) - avg) ? m : a));
  const v = valueOf(top);
  const fmt = (x) => (usage === "cycle" ? String(Math.round(x)) : `${nf1.format(x)} kWh`);
  if (fmt(v) === fmt(avg)) return "";
  const name = MONTH_NAMES[Number(String(top.month).slice(5, 7)) - 1] || monthLong(top.month);
  return `${name.charAt(0).toUpperCase()}${name.slice(1)} ${v > avg ? "hoger" : "lager"} (${fmt(v)} tegen gemiddeld ${fmt(avg)}).`;
}

/**
 * The temperature relations of a profile: one per mode (heat, cool) when the
 * airco tells its mode, else the one relation; [null] when there is none yet.
 */
export function temperatureRelations(profile) {
  const per = (profile?.temperatures || []).filter(Boolean);
  if (per.length) return per;
  return [profile?.temperature || null];
}

function temperaturePanel(t) {
  const bins = t ? temperatureBins(t.points) : [];
  const max = Math.max(0, ...bins.map((b) => b.kwh));
  return card(t?.mode && MODE[t.mode] ? `Temperatuur · ${MODE[t.mode]}` : "Temperatuur",
    h("p", { class: "sub" }, temperatureText(t)),
    bins.length ? h("ul", { class: "appl-temp" }, ...bins.map((b) => {
      const bar = h("span", { class: "meter" }, h("span", {}));
      bar.firstChild.style.width = `${max > 0 ? Math.round((b.kwh / max) * 100) : 0}%`;
      return h("li", {}, h("span", {}, `${b.from} tot ${b.to} °C`), bar,
        h("span", {}, `ca. ${nf1.format(b.kwh)} kWh per dag (${b.days} ${b.days === 1 ? "dag" : "dagen"})`));
    })) : null,
    h("p", { class: "hint" }, "Buitentemperatuur: daggemiddelde van het KNMI. Eerder of later verwarmen adviseren we niet zonder comfortgrenzen en het warmteverlies van de woning."));
}

/**
 * The pin that holds a field, as the gateway names it (internal/appliance
 * effective.go pinKey): the energy per day of continuous or variable use is
 * pinned as energy_kwh, like the energy per cycle.
 */
export function pinKey(key) {
  return key === "kwh_per_day" ? "energy_kwh" : key;
}

/** Whether a learned value can be pinned: energy, duration or frequency, learned, and above 0 (the gateway refuses 0). */
export function canPin(f) {
  return ["energy_kwh", "duration_min", "per_week"].includes(pinKey(f?.key)) && isNum(f.value) && f.value > 0
    && (f.origin === "measured" || f.origin === "derived");
}

// the words before the value that lost to the shown one, by its origin
const CANDIDATE_PREFIX = { manual: "jouw waarde", default: "standaard geschat", measured: "automatisch", derived: "automatisch" };

/**
 * The other value of a field, below the shown one: what was learned next to a
 * pinned value, or the user's unpinned value when learning wins ("jouw waarde:
 * 1,2 kWh"). "" when there is none or it reads the same.
 */
export function candidateText(f) {
  const c = f?.candidate;
  if (!c || c.value == null) return "";
  const text = fieldValueText({ ...f, value: c.value });
  if (text === fieldValueText(f)) return "";
  return `${CANDIDATE_PREFIX[c.origin] || CANDIDATE_PREFIX.measured}: ${text}`;
}

/** The minutes from the earliest start to the latest end of two moments. */
function joinedMinutes(a, b) {
  const s = (x) => Date.parse((x.effective || x).start);
  const e = (x) => Date.parse((x.effective || x).end || (x.effective || x).start);
  return (Math.max(e(a), e(b)) - Math.min(s(a), s(b))) / 60000;
}

/**
 * The moment a merged-away moment lives on in: the other moment of the list
 * whose span covers its start (the gateway says only that it was merged).
 */
export function mergedInto(ev, list) {
  const at = Date.parse((ev.effective || ev).start);
  return (list || []).find((x) => {
    if (x === ev || x.id === ev.id || x.merged) return false;
    const e = x.effective || x;
    return Date.parse(e.start) <= at && at <= Date.parse(e.end || e.start);
  }) || null;
}

/** The actions on a moment of use: [label, action] visible, and the rest in a menu. A merged-away moment has none. */
export function eventActions(ev, previous) {
  if (ev.merged) return { shown: [], more: [] };
  if (ev.origin === "registered") return { shown: [["Corrigeren", "correct"], ["Verwijderen", "delete"]], more: [] };
  if (ev.user_state === "rejected") return { shown: [["Toch goed", "confirm"]], more: [] };
  const more = [["Splitsen", "split"]];
  // the gateway keeps a moment within a day: a merge that would not fit is not offered
  if (previous && joinedMinutes(ev, previous) <= MAX_DURATION_MIN) more.push(["Samenvoegen met vorige", "merge"]);
  if (ev.user_state === "none") return { shown: [["Klopt", "confirm"], ["Klopt niet", "reject"]], more: [["Corrigeren", "correct"], ...more] };
  return { shown: [["Corrigeren", "correct"]], more: [["Klopt niet", "reject"], ...more] };
}

/** A small menu of buttons behind "⋯". */
export function menu(label, items) {
  const list = h("div", { class: "auto-menu-list" });
  const box = h("details", { class: "auto-menu" }, h("summary", { class: "btn", "aria-label": label, title: label }, "⋯"), list);
  for (const [text, fn, danger] of items) {
    list.append(h("button", { class: danger ? "auto-menu-item danger" : "auto-menu-item", type: "button", onclick: () => { box.open = false; fn(); } }, text));
  }
  box.addEventListener("keydown", (e) => { if (e.key === "Escape" && box.open) { box.open = false; box.querySelector("summary").focus(); } });
  return box;
}

/** The end of a span typed as clock times: an end before the start is on the next day; an end equal to the start is refused. */
function spanISO(date, from, until, tz) {
  const start = zonedISO(date, from, tz);
  if (!until) return { start, end: null };
  if (until === from) throw new Error("Begin en einde zijn gelijk: vul een later einde in (een einde vóór het begin valt op de volgende dag).");
  let end = zonedISO(date, until, tz);
  if (Date.parse(end) <= Date.parse(start)) {
    const next = new Date(Date.parse(`${date}T12:00:00Z`) + MS_PER_DAY).toISOString().slice(0, 10);
    end = zonedISO(next, until, tz);
  }
  return { start, end };
}

function profileView(body, id, ctx) {
  const feed = sharedAdviceFeed(api);
  const A = applianceApi();
  const editHref = `${ROUTE}/${encodeURIComponent(id)}/${EDIT}`;
  const head = h("div", { class: "vk-head appl-head" });
  const sub = h("p", { class: "sub appl-subline" });
  const notices = h("div", { class: "appl-notices" });
  const msg = h("p", { class: "form-error", role: "alert", hidden: true });
  const status = h("p", { class: "appl-status", role: "status", hidden: true });
  const panel = h("div", {});
  const main = h("div", { class: "appl-profile" }, h("p", { class: "secondary" }, "Laden…"));
  body.append(backLink("Apparaten en profielen", ROUTE), head, sub, notices, status, msg, panel, main);

  let alive = true;
  let summary = null;
  let types = [];
  let tz = DEFAULT_TZ;
  let profile = null;
  let events = [];
  let nextBefore = null;
  let seen = null;         // what the shown profile was loaded for (summary revision and analysis)
  let heatKind = null;     // starts | active
  let loading = 0;         // the newest load; an older answer is dropped
  let focused = false;
  const open = new Set();  // the inline forms that are open (a refresh waits for them)
  let pending = false;     // a new analysis arrived while a form was open
  const media = globalThis.matchMedia?.(NARROW);

  const say = (text) => { status.textContent = text; status.hidden = !text; };
  const fail = (e) => { msg.textContent = e.message; msg.hidden = false; };
  // the meters load beside the profile: then a socket reads "Stekker"
  ctx.devicesLoaded?.then(() => { if (alive && summary) drawHead(); });
  /** The chip of a merged-away moment: the moment it lives on in, when the list has it. */
  const mergedText = (ev) => {
    const into = typeof ev.merged === "string" ? events.find((x) => x.id === ev.merged) : mergedInto(ev, events);
    return into ? `samengevoegd met ${eventSpan(into, tz)}` : "samengevoegd met een ander moment";
  };
  const today = () => dayKey(Date.now(), tz);

  async function load() {
    const my = ++loading;
    try {
      const p = await A.profile(id);
      if (!alive || my !== loading) return;
      profile = p;
      events = p.events || [];
      nextBefore = p.next_before || null;
      draw();
    } catch (e) {
      if (!alive || my !== loading) return;
      if (!profile) main.replaceChildren(h("p", { class: "form-error", role: "alert" }, `Profiel niet geladen: ${e.message}`),
        h("button", { class: "btn", type: "button", onclick: load }, "Opnieuw proberen"));
      else fail(e);
    }
  }
  /** After a change: the profile and the shared feed again. */
  const changed = () => { feed.changed(); return load(); };

  const off = feed.subscribe((st) => {
    if (!st.appliances) {
      if (st.error && !summary) main.replaceChildren(h("p", { class: "form-error", role: "alert" }, `Niet geladen: ${st.error}`));
      return;
    }
    tz = tzOf(st);
    types = st.appliances.types || [];
    summary = (st.appliances.appliances || []).find((a) => a.id === id) || null;
    if (!summary) {
      head.replaceChildren(h("h2", { class: "vk-title" }, "Apparaat niet gevonden"));
      sub.textContent = "";
      main.replaceChildren(h("p", { class: "secondary" }, "Dit apparaat bestaat niet (meer)."));
      return;
    }
    drawHead();
    const key = [summary.revision, summary.analysed_at, summary.updated_at, summary.learning].join("|");
    if (key === seen) return;
    const first = seen === null;
    seen = key;
    if (first || !open.size) load();
    else { pending = true; say("Er is een nieuwe analyse; die verschijnt zodra je het open formulier sluit."); }
  });

  function drawHead() {
    const st = STATUS[summary.status] || STATUS.manual;
    const paused = summary.learning === "paused";
    const title = h("h2", { class: "vk-title" }, summary.name);
    const items = [];
    if (summary.source) {
      items.push(paused ? ["Leren hervatten", () => learning("resume", "Leren hervat.")] : ["Leren pauzeren", () => learning("pause", "Leren gepauzeerd.")]);
      if (!paused) items.push(["Opnieuw analyseren", () => learning("reanalyse", "De analyse begint opnieuw; dat kan even duren.")]);
    }
    items.push(["Leerhistorie wissen…", resetPanel, true]);
    head.replaceChildren(iconOf(types, summary.type), title,
      chip(paused ? "Gepauzeerd" : st.head, paused ? "muted" : st.tone),
      h("span", { class: "appl-spacer" }),
      h("a", { class: "btn", href: editHref }, "Aanpassen"),
      h("button", { class: "btn", type: "button", onclick: registerPanel }, "Gebruik registreren"),
      menu("Meer acties: leren pauzeren, opnieuw analyseren, leerhistorie wissen", items));
    const parts = [sourceText(summary, ctx.devices?.().get(summary.source?.device_id)?.kind)];
    if (knownDate(summary.source?.from)) parts[0] += ` (sinds ${new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "short", year: "numeric", timeZone: tz }).format(new Date(summary.source.from))})`;
    parts.push(summary.analysed_at ? `laatste analyse ${clockText(summary.analysed_at, tz, today())}` : "nog niet geanalyseerd");
    if (summary.status === "learning" && summary.progress) parts.push(progressText(summary.progress, summary));
    sub.textContent = parts.filter(Boolean).join(" · ");
    const notes = [];
    if (paused) notes.push("Leren staat op pauze. Nieuwe metingen blijven bewaard en worden verwerkt zodra je hervat.");
    if (summary.source?.shared) notes.push("Gedeelde meter: deze meter meet ook andere apparaten, dus de app leert er geen energie uit.");
    if (!summary.source) notes.push(fromActivity(profile) ? "Geen energiemeter: de energie per dag is een aanname (opgegeven gemiddeld vermogen × de aan-uren uit de airco)."
      : "Geen energiemeter: de waarden zijn jouw aannames; registreer gebruik om het patroon te laten zien.");
    if (summary.status === "relearning") notes.push("De app analyseert dit apparaat opnieuw, bijvoorbeeld na een andere meter of een ander type, gewijzigde gebruiksmomenten of Opnieuw analyseren. Oude geleerde waarden tonen we niet meer; de nieuwe verschijnen als de analyse klaar is.");
    if (fromActivity(profile)) notes.push(ACTIVITY_NOTE);
    const off = SHIFT_OFF[profile?.shift_off_reason ?? summary.shift_off_reason];
    if (off) notes.push(off);
    if (profile?.shift) notes.push("Je gebruik is veranderd: de laatste 4 weken wijken duidelijk af van de 90 dagen ervoor, dus het profiel volgt de laatste 4 weken.");
    notices.replaceChildren(...notes.map((n) => h("p", { class: "appl-note" }, n)), ...[migrationBanner()].filter(Boolean));
    if (!focused) { focused = true; ctx.titleFocus?.(title); }
  }

  /** What the migration of the old advice profile kept: the values with their reason, to check, save or dismiss. */
  function migrationBanner() {
    const lines = keptLines(profile?.migration);
    if (!lines.length && !(summary.attention || []).includes("migration")) return null;
    return h("section", { class: "appl-note appl-migration", "aria-label": ATTENTION.migration },
      h("b", {}, ATTENTION.migration),
      h("p", {}, `Deze waarden uit je oude energieadvies hebben hier geen vaste plek. Ze tellen niet mee tot je ze onder Aanpassen invult. ${MIGRATION_SHIFT_NOTE}`),
      lines.length ? h("ul", {}, ...lines.map((l) => h("li", {}, l))) : null,
      h("div", { class: "row" },
        h("a", { class: "btn", href: editHref }, "Aanpassen en opslaan"),
        h("button", { class: "btn-ghost", type: "button", onclick: () => learning("dismiss_migration", `De melding is gesloten. ${MIGRATION_SHIFT_NOTE}`) }, "Gezien, melding sluiten (verschuiven blijft uit)")));
  }

  async function learning(action, done, keepManual = true) {
    msg.hidden = true;
    try {
      await A.learning(id, action, keepManual);
      say(done);
      await changed();
    } catch (e) { fail(e); }
  }

  /** An inline form with its unsaved-input guard; close() removes it. */
  function inline(slot, title, fields, submitText, onSubmit, { danger = false } = {}) {
    for (const f of [...open]) if (f.slot === slot) f.close(false);
    const error = h("p", { class: "form-error", role: "alert", hidden: true });
    const submit = h("button", { class: danger ? "btn danger" : "btn primary", type: "submit" }, submitText);
    const form = h("form", { class: "card appl-inline", novalidate: true }, h("h3", {}, title), ...fields, error,
      h("div", { class: "row" }, submit, h("button", { class: "btn", type: "button", onclick: () => entry.close(false) }, "Annuleren")));
    const guard = track(form);
    guard.loaded();
    const entry = {
      slot,
      /** Removes the form; reload: something was saved, so the profile is loaded again (also when a new analysis waited). */
      close(reload) {
        guard.drop();
        form.remove();
        open.delete(entry);
        if (alive && !open.size && (reload || pending)) { pending = false; load(); }
      },
    };
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      error.hidden = true;
      submit.disabled = true;
      const sent = guard.begin();
      try {
        await onSubmit();
        guard.saved(sent);
        entry.close(true);
      } catch (err) {
        error.textContent = err.message;
        error.hidden = false;
      } finally {
        submit.disabled = false;
      }
    });
    open.add(entry);
    slot.append(form);
    form.querySelector("input, button")?.focus();
    return form;
  }

  function resetPanel() {
    const keep = h("input", { type: "checkbox", checked: true });
    inline(panel, "Leerhistorie wissen?", [
      h("p", { class: "sub" }, "De gemeten gebruiksmomenten en het geleerde profiel verdwijnen; de app leert opnieuw vanaf nu. De metingen van de meter blijven altijd bewaard."),
      h("label", { class: "check" }, keep, "Handmatige waarden en registraties bewaren"),
    ], "Wissen", async () => {
      await A.learning(id, "reset", keep.checked);
      say("De leerhistorie is gewist.");
      feed.changed();
    }, { danger: true });
  }

  function registerPanel() {
    const date = h("input", { type: "date", value: today(), max: today(), "aria-label": "Datum" });
    const from = h("input", { type: "time", "aria-label": "Begin" });
    const until = h("input", { type: "time", "aria-label": "Einde" });
    const minutes = numberIn(null, { min: "1", max: String(MAX_DURATION_MIN), step: "1" });
    const kwh = numberIn(null, { min: "0.01", max: String(MAX_ENERGY_KWH), step: "0.01" });
    inline(panel, "Gebruik registreren", [
      h("p", { class: "sub" }, "Leg vast wanneer je het apparaat gebruikte. Een registratie die samenvalt met een meting telt één keer mee."),
      h("div", { class: "form-grid appl-grid" },
        field("Datum", date), field("Begin", from), field("Einde", until, "Of vul de duur in"),
        field("Duur (minuten)", minutes), field("Energie (kWh)", kwh, "Alleen als je die weet")),
    ], "Registreren", async () => {
      if (!date.value || !from.value) throw new Error("Vul de datum en het begin in.");
      if (until.value && minutes.value) throw new Error("Vul het einde óf de duur in, niet allebei.");
      const span = spanISO(date.value, from.value, until.value, tz);
      if (Date.parse(span.start) > Date.now()) throw new Error("Het begin ligt in de toekomst.");
      const dur = minutes.value ? Number(minutes.value) : null;
      if (dur != null && (!Number.isInteger(dur) || dur <= 0 || dur > MAX_DURATION_MIN)) throw new Error("De duur is een heel aantal minuten, hoogstens 24 uur.");
      if (span.end && Date.parse(span.end) - Date.parse(span.start) > MAX_DURATION_MIN * 60000) throw new Error("Een gebruik duurt hoogstens 24 uur.");
      const e = numOrNull(kwh);
      if (e != null && !energyOk(e)) throw new Error(ENERGY_RANGE);
      try {
        await A.register(id, { start: span.start, end: span.end, duration_min: dur, kwh: e });
      } catch (err) {
        if (err.status === 409 && err.data?.event) throw new Error(sentences(err.message, `Bestaande registratie: ${eventSpan(err.data.event, tz)}.`));
        throw err;
      }
      say("Gebruik geregistreerd.");
      feed.changed();
    });
  }

  function draw() {
    if (!profile || !summary) return;
    drawHead();
    const usage = summary.usage || typeInfo(types, summary.type).usage;
    heatKind ??= usage === "cycle" ? "starts" : "active";
    const parts = [kpis(profile, usage), patternCard(usage), card(null,
      h("div", { class: "appl-card-head" }, h("b", {}, "Per maand"),
        h("span", { class: "hint" }, [`${usage === "cycle" ? "cycli" : "kWh"} per maand`, "gearceerd: maand nog niet compleet",
          (profile.months || []).some((m) => registeredOnly(m, usage)) ? "stippellijn: geen meting" : ""].filter(Boolean).join(" · "))),
      ...monthBars(profile.months, usage))];
    if (usage === "variable") parts.push(...temperatureRelations(profile).map(temperaturePanel));
    parts.push(fieldsCard(usage), whyCard(usage), eventsCard());
    main.replaceChildren(...parts);
  }

  let patternSlot = null;
  function patternCard(usage) {
    patternSlot = h("div", {});
    const seg = h("div", { class: "segmented", role: "group", "aria-label": "Patroon" },
      ...[["starts", "Startmomenten"], ["active", "Actief"]].map(([k, text]) =>
        h("button", { type: "button", "aria-pressed": String(heatKind === k), onclick: () => { heatKind = k; drawPattern(); } }, text)));
    const node = card(null, h("div", { class: "appl-card-head" }, h("b", {}, "Gebruikspatronen"), h("span", { class: "appl-spacer" }), seg), patternSlot);
    node.dataset.usage = usage;
    drawPattern();
    return node;
  }
  function drawPattern() {
    if (!patternSlot || !profile) return;
    const seg = patternSlot.parentElement?.querySelector(".segmented");
    seg?.querySelectorAll("button").forEach((b, i) => b.setAttribute("aria-pressed", String((i === 0 ? "starts" : "active") === heatKind)));
    const cells = profile.heatmap?.[heatKind];
    const compact = !!media?.matches;
    const any = Array.isArray(cells) && cells.some((row) => row.some((v) => v != null));
    // registered starts are shown apart from what was measured, on the start pattern only
    const registered = heatKind === "starts" && Array.isArray(profile.heatmap?.registered) ? profile.heatmap.registered : null;
    const anyRegistered = !!registered?.some((row) => (row || []).some((n) => n > 0));
    patternSlot.replaceChildren(
      h("p", { class: "sub" }, `Laatste 90 dagen, per uur en weekdag (lokale tijd).${compact ? " Per blok van 3 uur." : ""}`),
      any || anyRegistered ? patternGrid(Array.isArray(cells) ? cells : WEEKDAYS.map(() => Array(24).fill(null)), heatKind, compact, registered) : h("p", { class: "secondary" }, "Nog geen metingen om een patroon te tonen."),
      h("p", { class: "sub" }, patternSentence(summary)));
  }
  media?.addEventListener("change", drawPattern);

  function fieldsCard(usage) {
    const rows = FIELD_ORDER.map((k) => (profile.fields || []).find((f) => f.key === k)).filter(Boolean);
    const metered = !!summary.source && !summary.source.shared;
    return card("Profielwaarden",
      h("table", { class: "appl-fields" },
        h("thead", {}, h("tr", {}, h("th", {}, "Veld"), h("th", {}, "Waarde"), h("th", {}, "Herkomst"), h("th", {}, "Betrouwbaarheid"), h("th", {}, h("span", { class: "sr-only" }, "Actie")))),
        h("tbody", {}, ...rows.map((f) => {
          const candText = candidateText(f);
          const cand = candText ? h("div", { class: "cand" }, candText) : null;
          let action = null;
          if (f.pinned && metered) action = h("button", { class: "btn-link", type: "button", onclick: () => setPin(f, false) }, "Terug naar automatisch");
          else if (!f.pinned && metered && canPin(f)) {
            action = h("button", { class: "btn-link", type: "button", onclick: () => setPin(f, true) }, "Vastzetten");
          } else if (PINNABLE.includes(pinKey(f.key)) && (usage === "cycle" || !CYCLE_ONLY.includes(f.key))) {
            // only where the editor shows the field: power and duration belong to a cycle
            action = h("a", { class: "btn-link", href: editHref }, "Aanpassen");
          }
          const label = f.key === "energy_kwh" && usage !== "cycle" ? "Energie per keer" : FIELD_LABEL[f.key] || f.key;
          return h("tr", {},
            h("td", { "data-label": "Veld" }, label),
            h("td", { "data-label": "Waarde" }, f.value == null ? h("span", { class: "muted" }, fieldValueText(f)) : (f.pinned ? h("b", {}, boundText(f)) : boundText(f)), cand),
            h("td", { "data-label": "Herkomst" }, chip(originText(f), ORIGIN_TONE[f.origin] || "")),
            h("td", { "data-label": "Betrouwbaarheid" }, f.key === "temperature" && usage !== "variable" ? "niet van toepassing"
              : fieldChip(f) ? chip(...fieldChip(f)) : confidenceText(f, usage, tz)),
            h("td", {}, action));
        }))),
      h("p", { class: "hint" }, "Jouw voorkeuren (verschuiven, klaar om, stille uren) staan onder Aanpassen en worden niet geleerd."));
  }

  /** Pins the learned value of a field (it then wins over learning) or lets learning decide again. */
  async function setPin(f, pin) {
    msg.hidden = true;
    const key = pinKey(f.key);
    try {
      const got = await A.get(id);
      const cfg = got.appliance;
      const manual = { ...(cfg.manual || {}) };
      const pinned = new Set(cfg.pinned || []);
      if (pin) {
        manual[key] = key === "duration_min" ? Math.max(QUARTER_MIN, Math.round(f.value / QUARTER_MIN) * QUARTER_MIN)
          : Math.round(f.value * 100) / 100;
        pinned.add(key);
        if (key === "energy_kwh") { manual.power_kw = null; pinned.delete("power_kw"); } // energy or power × duration, never both
      } else {
        pinned.delete(key);
      }
      await A.update(id, got.revision, { ...cfg, manual, pinned: [...pinned] });
      say(pin ? `${FIELD_LABEL[f.key]} staat vast op ${fieldValueText({ ...f, value: manual[key] })}.` : `${FIELD_LABEL[f.key]} volgt weer wat de app leert.`);
      await changed();
    } catch (e) {
      fail(e.status === 409 ? new Error(sentences(e.message, "Het apparaat is intussen gewijzigd; probeer het opnieuw.")) : e);
    }
  }

  function whyCard(usage) {
    return card("Waarom dit profiel?",
      h("p", { class: "sub" }, whyText(profile, usage, tz, today())),
      h("details", { class: "appl-how" }, h("summary", {}, "Hoe wordt dit berekend?"),
        h("ul", { class: "sub" },
          h("li", {}, "Een cyclus loopt van het eerste kwartier boven het sluimerverbruik van de meter tot het eerste kwartier zonder verbruik. Een korte pauze hoort er alleen bij als de minuutmetingen laten zien dat het apparaat niet stilstond."),
          h("li", {}, "Energie, duur en patroon komen uit de laatste 90 dagen, met recente weken zwaarder; hoe vaak komt uit de laatste 4 weken als je gebruik daar duidelijk anders is."),
          h("li", {}, "Een week zonder gebruik telt alleen als nul als die week helemaal gemeten is; ontbrekende metingen tellen niet mee."),
          h("li", {}, "Betrouwbaarheid: in opbouw onder 5 bruikbare cycli, redelijk vanaf 5, hoog vanaf 15 met een kleine spreiding."),
          h("li", {}, "Het totaalverbruik van de P1-meter wordt nooit aan een apparaat toegerekend."))));
  }

  function eventsCard() {
    const list = h("div", { class: "appl-events" });
    const shown = events.filter(Boolean);
    shown.forEach((ev, i) => list.append(eventRow(ev, shown.slice(i + 1).find((x) => x.origin === "measured" && x.user_state !== "rejected" && !x.merged))));
    const more = nextBefore ? h("button", { class: "btn", type: "button" }, "Oudere gebruiksmomenten") : null;
    more?.addEventListener("click", async () => {
      more.disabled = true;
      try {
        const p = await A.profile(id, nextBefore);
        events = [...events, ...(p.events || [])];
        nextBefore = p.next_before || null;
        main.querySelector(".appl-events-card")?.replaceWith(eventsCard());
      } catch (e) { fail(e); more.disabled = false; }
    });
    const node = card("Recente gebruiksmomenten",
      shown.length ? list : h("p", { class: "secondary" }, "Nog geen gebruiksmomenten."), more);
    node.classList.add("appl-events-card");
    return node;
  }

  function eventRow(ev, previous) {
    const e = ev.effective || ev;
    const slot = h("div", { class: "appl-ev-forms" });
    const { shown, more } = eventActions(ev, previous);
    const act = (action) => () => eventAction(ev, action, previous, slot);
    const kwh = isNum(e.kwh) ? kwhText(e.kwh) : ev.origin === "activity" ? "geen energiemeting" : "kWh onbekend";
    const row = h("div", { class: ev.user_state === "rejected" ? "ev rejected" : "ev" },
      h("span", { class: "ev-when" }, eventSpan(ev, tz)),
      ...eventChips(ev, mergedText).map(([text, tone]) => chip(text, tone)),
      h("span", {}, kwh),
      h("span", { class: "ev-acts" },
        ...shown.map(([text, action]) => h("button", { class: "btn-link", type: "button", onclick: act(action) }, text)),
        more.length ? menu(`Meer acties voor ${eventSpan(ev, tz)}`, more.map(([text, action]) => [text, act(action)])) : null));
    return h("div", { class: "appl-ev" }, row, slot);
  }

  async function put(ev, body, done) {
    msg.hidden = true;
    await A.eventAction(id, ev.id, body);
    say(done);
    feed.changed();
  }
  async function eventAction(ev, action, previous, slot) {
    const e = ev.effective || ev;
    try {
      if (action === "confirm") { await put(ev, { action: "confirm" }, "Bevestigd."); await load(); return; }
      if (action === "reject") { await put(ev, { action: "reject" }, "Afgewezen: dit moment telt nergens meer mee."); await load(); return; }
      if (action === "merge") {
        if (!globalThis.confirm(`${eventSpan(ev, tz)} samenvoegen met ${eventSpan(previous, tz)}?`)) return;
        await put(ev, { action: "merge", with: previous.id }, "Samengevoegd."); await load(); return;
      }
      if (action === "delete") {
        if (!globalThis.confirm(`De registratie van ${eventSpan(ev, tz)} verwijderen?`)) return;
        await A.removeEvent(id, ev.id);
        say("Registratie verwijderd."); feed.changed(); await load(); return;
      }
    } catch (err) { fail(err); return; }
    const date = h("input", { type: "date", value: dayKey(e.start, tz), "aria-label": "Datum" });
    if (action === "split") {
      // a measured moment is made of quarter hours: it splits on a quarter
      const measured = ev.origin === "measured";
      const at = h("input", { type: "time", step: String((measured ? QUARTER_MIN : 1) * 60), "aria-label": "Splitsen om" });
      inline(slot, "Splitsen", [h("p", { class: "sub" }, "Waren dit twee keer gebruik? Kies het moment waarop het tweede begon."), field("Splitsen om", at)], "Splitsen", async () => {
        if (!at.value) throw new Error("Kies het moment van splitsen.");
        if (measured && !QUARTER_CLOCK.test(at.value)) throw new Error("Een gemeten gebruik splits je op een heel kwartier (bijv. 19:00 of 19:15).");
        if (at.value === clockOf(e.start, tz)) throw new Error("Het moment ligt niet binnen dit gebruik.");
        const when = spanISO(dayKey(e.start, tz), clockOf(e.start, tz), at.value, tz).end;
        if (!e.end || Date.parse(when) <= Date.parse(e.start) || Date.parse(when) >= Date.parse(e.end)) throw new Error("Het moment ligt niet binnen dit gebruik.");
        await put(ev, { action: "split", at: when }, "Gesplitst.");
      });
      return;
    }
    // correct: start, end and energy as the user knows them
    const from = h("input", { type: "time", value: clockOf(e.start, tz), "aria-label": "Begin" });
    const until = h("input", { type: "time", value: e.end ? clockOf(e.end, tz) : "", "aria-label": "Einde" });
    const kwh = numberIn(isNum(e.kwh) ? e.kwh : null, { min: "0.01", max: String(MAX_ENERGY_KWH), step: "0.01" });
    inline(slot, "Corrigeren", [h("div", { class: "form-grid appl-grid" }, field("Datum", date), field("Begin", from), field("Einde", until), field("Energie (kWh)", kwh, "Leeg: onbekend"))], "Opslaan", async () => {
      if (!date.value || !from.value || !until.value) throw new Error("Vul de datum, het begin en het einde in.");
      const span = spanISO(date.value, from.value, until.value, tz);
      if (Date.parse(span.end) - Date.parse(span.start) > MAX_DURATION_MIN * 60000) throw new Error("Een gebruik duurt hoogstens 24 uur.");
      const k = numOrNull(kwh);
      if (k != null && !energyOk(k)) throw new Error(ENERGY_RANGE);
      await put(ev, { action: "correct", start: span.start, end: span.end, kwh: k },
        ev.origin === "registered" ? "Registratie aangepast." : "Gecorrigeerd: jouw waarden gelden, ook na een nieuwe analyse.");
    });
  }

  return () => {
    alive = false;
    off();
    media?.removeEventListener("change", drawPattern);
    for (const f of [...open]) f.close(false);
  };
}
