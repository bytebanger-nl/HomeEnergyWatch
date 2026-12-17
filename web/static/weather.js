// Weer (#181): the dashboard tile, the details screen (#/weer) and the
// weather part of Instellingen › Prognose. The gateway's weather service
// (internal/weather) fetches and stores everything; this module only shows
// it: the tile reads the compact summary of the stream (snapshot and
// "weather" events), the details read GET /api/weather (the same revision,
// from the store only). Nothing here asks a weather source. A value the
// source did not give stays unknown ("onbekend"), never 0 or sunshine. The
// text the user reads is built by the pure functions below, so the tests
// check exactly that text.
import { h, api, dayKey, clockOf, sentences, keepUi } from "./util.js";
import { weatherIcon, weatherCode, windArrow } from "./icons.js";
import { timeChart, timeChartMargins, windRow } from "./charts.js";
import { track, saveTracked } from "./unsaved.js";

export const DEFAULT_TZ = "Europe/Amsterdam"; // until the gateway names its zone
export const ROUTE = "#/weer";
export const SETTINGS_ROUTE = "#/instellingen/prognose";
export const UNKNOWN = "onbekend";

const MS_PER_MINUTE = 60e3;
const HOUR_MS = 60 * MS_PER_MINUTE;
const DAY_MS = 24 * HOUR_MS;
const MS_TO_KMH = 3.6;
const AGE_REDRAW_MS = MS_PER_MINUTE; // "bijgewerkt 12 min geleden" stays right
const WIND_EVERY_H = 3; // one wind arrow per 3 hours under the chart

const nf = (min, max) => new Intl.NumberFormat("nl-NL", { minimumFractionDigits: min, maximumFractionDigits: max });
const nf0 = nf(0, 0), nf1 = nf(1, 1), nf2 = nf(2, 2);
const known = (v) => typeof v === "number" && Number.isFinite(v);

// ---------- values ----------

/** A temperature with one decimal ("6,4"); null when unknown. */
export const tempNum = (v) => (known(v) ? nf1.format(v) : null);
/** "6,4 °C" or "onbekend". */
export const tempText = (v) => (known(v) ? `${nf1.format(v)} °C` : UNKNOWN);
/** A whole degree for compact places ("8°"); "–" when unknown. */
export const degText = (v) => (known(v) ? `${nf0.format(v)}°` : "–");
/** "0,2 mm"; "–" when unknown (compact) or "onbekend". */
export const mmText = (v, unknown = UNKNOWN) => (known(v) ? `${nf1.format(v)} mm` : unknown);
/** "40 %"; "–" when unknown (compact) or "onbekend". */
export const pctText = (v, unknown = UNKNOWN) => (known(v) ? `${nf0.format(v)} %` : unknown);
/** Wind speed in whole km/u, null when unknown. */
export const kmh = (ms) => (known(ms) ? Math.round(ms * MS_TO_KMH) : null);

const COMPASS = ["N", "NO", "O", "ZO", "Z", "ZW", "W", "NW"];
/** The compass point the wind comes from ("ZW"); null when unknown. */
export function compass(dir) {
  if (!known(dir)) return null;
  return COMPASS[Math.round((((dir % 360) + 360) % 360) / 45) % 8];
}

// upper bounds (m/s) of Beaufort 0..11; above them 12
const BEAUFORT = [0.3, 1.6, 3.4, 5.5, 8.0, 10.8, 13.9, 17.2, 20.8, 24.5, 28.5, 32.7];
/** The Beaufort number of a mean wind speed (m/s); null when unknown. */
export function beaufort(ms) {
  if (!known(ms)) return null;
  const i = BEAUFORT.findIndex((top) => ms < top);
  return i < 0 ? 12 : i;
}

/** "ZW 18 km/u · stoten 41 km/u" (parts that are unknown say so). */
export function windText(ms, dir, gust) {
  const speed = kmh(ms);
  if (speed == null) return "Wind onbekend";
  const from = compass(dir);
  const g = kmh(gust);
  return `${from ? `${from} ` : ""}${speed} km/u${g != null ? ` · stoten ${g} km/u` : ""}`;
}

/** How long ago iso was, against now (ms): "zojuist", "12 min geleden", "5 u geleden", else the date. */
export function ageText(iso, now, tz = DEFAULT_TZ) {
  if (!iso) return "nooit";
  const s = Math.round((now - Date.parse(iso)) / 1000);
  if (s < 60) return "zojuist";
  if (s < 3600) return `${Math.round(s / 60)} min geleden`;
  if (s < 86400) return `${Math.round(s / 3600)} u geleden`;
  return when(iso, tz, now);
}

/** A moment with its day in words: "vandaag 14:00", "morgen 10:00", "gisteren 22:00", else "za 13 dec 10:00". */
export function when(iso, tz, now) {
  const day = dayKey(iso, tz);
  const today = dayKey(now, tz);
  const shift = (n) => dayKey(now + n * DAY_MS, tz);
  const word = day === today ? "vandaag" : day === shift(1) ? "morgen" : day === shift(-1) ? "gisteren"
    : new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz }).format(new Date(iso));
  return `${word} ${clockOf(iso, tz)}`;
}

/** "za 13 dec" (long) or "za 13" of a local date YYYY-MM-DD. */
export function dayLabel(date, long = true) {
  const d = new Date(`${date}T12:00:00Z`);
  return new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", ...(long ? { month: "short" } : {}), timeZone: "UTC" }).format(d);
}

/** Whether instant t (ms) is between sunset and sunrise of its local day (days: the forecast days); false when unknown. */
export function isNight(t, days, tz) {
  const d = (days || []).find((x) => x.date === dayKey(t, tz));
  if (!d?.sunrise || !d?.sunset) return false;
  return t < Date.parse(d.sunrise) || t >= Date.parse(d.sunset);
}

const SOURCE_NAME = { "open-meteo": "Open-Meteo.com" };
const MODEL_NAME = { knmi_seamless: "KNMI HARMONIE" };
/** "Open-Meteo.com (KNMI HARMONIE)" from a source and model. */
export function sourceName(source, model) {
  const s = SOURCE_NAME[source] || source || "de weerbron";
  const m = MODEL_NAME[model];
  return m ? `${s} (${m})` : s;
}

// ---------- warnings ----------

const COLOR = { yellow: "geel", orange: "oranje", red: "rood" };
const LEVEL_COLOR = { 2: "geel", 3: "oranje", 4: "rood" };
// MeteoAlarm awareness types (CAP) in Dutch
const AWARENESS = {
  wind: "wind", "snow-ice": "sneeuw en ijzel", "snow/ice": "sneeuw en ijzel", thunderstorm: "onweer", thunderstorms: "onweer",
  fog: "mist", "high-temperature": "hitte", "high temperature": "hitte", "low-temperature": "kou", "low temperature": "kou",
  "coastalevent": "kust", "coastal event": "kust", "forest-fire": "natuurbrand", "forest fire": "natuurbrand", avalanches: "lawines",
  rain: "regen", flooding: "overstroming", "rain-flood": "regen en overstroming", "rain/flood": "regen en overstroming",
};

/** "Code geel · mist" of a CAP warning. */
export function alertTitle(a) {
  const color = COLOR[a.color] || LEVEL_COLOR[a.level] || "onbekend";
  const type = AWARENESS[String(a.type || "").toLowerCase()] || (a.event ? a.event.toLowerCase() : "") || "waarschuwing";
  return `Code ${color} · ${type}`;
}

/** When a warning holds: "tot morgen 10:00" (active) or "vandaag 22:00 tot morgen 10:00" (announced). */
export function alertWhen(a, tz, now) {
  const until = when(a.expires, tz, now);
  if (a.active || !a.onset) return `tot ${until}`;
  return `${when(a.onset, tz, now)} tot ${until}`;
}

/** Who issued it: "KNMI via MeteoAlarm". */
export const alertSource = (a) => `${a?.sender_name || "KNMI"} via MeteoAlarm`;

/**
 * The warnings in words. state: active (items), none, unknown, off; text
 * for none, unknown and off. "Geen waarschuwingen" only when the gateway
 * says none (a check within the last hour); in doubt it is unknown.
 */
export function alertsModel(feed, tz, now) {
  if (!feed || !feed.state) return { state: "unknown", items: [], text: "Waarschuwingen onbekend · nog niet gecontroleerd." };
  const checked = feed.checked_at ? `gecontroleerd ${ageText(feed.checked_at, now, tz)}` : null;
  if (feed.state === "off") return { state: "off", items: [], text: "Waarschuwingen staan uit." };
  if (feed.state === "active" && feed.alerts?.length) {
    return {
      state: "active", text: "",
      items: feed.alerts.map((a) => ({
        level: a.level, title: alertTitle(a), when: alertWhen(a, tz, now), source: alertSource(a), active: !!a.active,
        headline: a.headline || "", description: a.description || "", instruction: a.instruction || "", area: a.area || "", web: a.web || "",
      })),
    };
  }
  if (feed.state === "none") {
    return { state: "none", items: [], text: `Geen waarschuwingen voor dit gebied · ${checked || "gecontroleerd"} (KNMI via MeteoAlarm).` };
  }
  const why = feed.refresh?.error ? "de waarschuwingsbron was niet bereikbaar, " : "";
  const last = feed.checked_at ? `laatst gecontroleerd ${ageText(feed.checked_at, now, tz)}` : "nog niet gecontroleerd";
  return { state: "unknown", items: [], text: `Waarschuwingen onbekend · ${why}${last}.` };
}

// ---------- rain nowcast ----------

const SLOT_MS = 5 * MS_PER_MINUTE;
const RAIN_SOURCE = { buienradar: "Buienradar" };
const RAIN_UNKNOWN = "Neerslag komende 2 uur onbekend";
const RAIN_OFF = "Neerslag komende 2 uur: niet ingeschakeld";
/** An intensity: "1,2 mm/u"; unknown: "onbekend" (or the given text). */
export const mmhText = (v, unknown = UNKNOWN) => (known(v) ? `${nf1.format(v)} mm/u` : unknown);
/** The amount of one 5-minute slot: "0,10 mm"; unknown: "onbekend". */
export const mm5Text = (v, unknown = UNKNOWN) => (known(v) ? `${nf2.format(v)} mm` : unknown);

/** The periods of the nowcast that have not ended at now (ms), with their times in ms. */
function upcoming(rain, now) {
  return (rain?.periods || []).map((p) => ({ ...p, s: Date.parse(p.start), e: Date.parse(p.end) })).filter((p) => p.e > now);
}

/**
 * The nowcast in one sentence, seen from now: "Regen verwacht over circa
 * 15 minuten", "Regen tot circa 14:35", "Komende 2 uur naar verwachting
 * droog" (only when every slot of the 2 hours is known). An old, failed or
 * missing nowcast is unknown, never dry.
 */
export function rainText(rain, now, tz = DEFAULT_TZ) {
  if (!rain || rain.state === "off") return RAIN_OFF;
  if (rain.state === "error" && rain.refresh?.loading) return "Neerslagverwachting wordt opgehaald…";
  if (rain.state === "error" || rain.state === "expired") return RAIN_UNKNOWN;
  const ps = upcoming(rain, now);
  if (!ps.length) return RAIN_UNKNOWN;
  const cur = ps[0];
  if (cur.kind === "rain") {
    const next = ps[1];
    if (next?.kind === "dry") return `Regen tot circa ${clockOf(cur.e, tz)}`;
    if (!next) return `Regen, aanhoudend tot na ${clockOf(cur.e, tz)}`;
    return "Regen; wanneer het droog wordt is onbekend";
  }
  const i = ps.findIndex((p) => p.kind === "rain");
  if (i >= 0) {
    const min = Math.max(5, Math.round((ps[i].s - now) / SLOT_MS) * 5);
    const before = ps.slice(0, i).some((p) => p.kind === "unknown") ? "; daarvoor deels onbekend" : "";
    return (min <= 5 ? "Regen verwacht binnen 5 minuten" : `Regen verwacht over circa ${min} minuten`) + before;
  }
  if (ps.every((p) => p.kind === "dry")) {
    // the window shrinks as the nowcast ages: "2 uur" only while it is current
    return rain.state === "fresh" ? "Komende 2 uur naar verwachting droog" : `Droog tot ten minste ${clockOf(ps[ps.length - 1].e, tz)}`;
  }
  if (cur.kind === "dry") return `Droog tot ten minste ${clockOf(cur.e, tz)}; daarna onbekend`;
  return RAIN_UNKNOWN;
}

/** How current the nowcast is: "bijgewerkt 3 min geleden", "niet actueel, opgehaald 20 min geleden", "nog niet opgehaald"; a failed last attempt says so. */
export function rainAge(rain, now, tz = DEFAULT_TZ) {
  const failed = rain?.refresh?.error ? `laatste poging mislukt: ${rain.refresh.error}` : null;
  const age = !rain?.fetched_at ? "nog niet opgehaald"
    : rain.state === "fresh" ? `bijgewerkt ${ageText(rain.fetched_at, now, tz)}` : `niet actueel, opgehaald ${ageText(rain.fetched_at, now, tz)}`;
  return [age, failed].filter(Boolean).join(" · ");
}

/** The source with its age, for the tile: "Neerslag: Buienradar · bijgewerkt 3 min geleden". */
export function rainSource(rain, now, tz = DEFAULT_TZ) {
  return `Neerslag: ${RAIN_SOURCE[rain?.source] || "Buienradar"} · ${rainAge(rain, now, tz)}`;
}

/**
 * rainModel(rain, {now, tz}) is what the tile and the details show of the
 * nowcast: null when absent; off (the default, see the settings): only
 * that, never a claim about rain or dry; else the sentence, the source
 * line, the slots from now (t, mmh, mm; unknown null), the unknown ranges
 * (shaded in the chart), the total and peak, and one row per shower, dry
 * period and unknown stretch. stale: shown grey, with its age.
 */
export function rainModel(rain, { now = Date.now(), tz = DEFAULT_TZ } = {}) {
  if (!rain) return null;
  if (rain.state === "off") {
    return { state: "off", off: true, muted: true, text: RAIN_OFF, src: "", age: "", slots: [], shade: [], complete: false, attribution: [], total: UNKNOWN, peak: UNKNOWN, periods: [] };
  }
  const slots = (rain.slots || []).map((s) => ({ t: Date.parse(s.at), mmh: known(s.mm_h) ? s.mm_h : null, mm: known(s.mm) ? s.mm : null }))
    .filter((s) => s.t + SLOT_MS > now);
  const shade = [];
  for (const s of slots) {
    if (s.mmh != null) continue;
    const last = shade[shade.length - 1];
    if (last && last.to === s.t) last.to = s.t + SLOT_MS;
    else shade.push({ from: s.t, to: s.t + SLOT_MS, label: "onbekend" });
  }
  // the facts are the gateway's (one place); only the slots that passed since are dropped here
  const span = (p) => `${p.s <= now ? "nu" : clockOf(p.s, tz)}–${clockOf(p.e, tz)}`;
  const periods = upcoming(rain, now).map((p) => ({
    kind: p.kind, when: span(p),
    text: p.kind === "rain" ? `bui · ${mm5Text(p.mm)} · tot ${mmhText(p.max_mm_h)}` : p.kind === "dry" ? "droog" : "onbekend",
  }));
  return {
    state: rain.state, muted: rain.state !== "fresh", text: rainText(rain, now, tz), src: rainSource(rain, now, tz), age: rainAge(rain, now, tz),
    slots, shade, complete: !!rain.complete, attribution: rain.attribution || [],
    total: known(rain.total_mm) ? `${rain.complete ? "" : "minstens "}${mm5Text(rain.total_mm)}` : UNKNOWN,
    peak: mmhText(rain.max_mm_h),
    periods,
  };
}

/** The bars of a rainModel on one time axis (2 hours): intensity in mm/u, unknown greyed out, never a 0. */
function rainChart(container, r, tz, { compact = false } = {}) {
  const from = r.slots.length ? r.slots[0].t : Date.now();
  const to = r.slots.length ? r.slots[r.slots.length - 1].t + SLOT_MS : from + 24 * SLOT_MS;
  const peak = Math.max(1, ...r.slots.map((s) => s.mmh).filter(known));
  return timeChart(container, {
    from, to, tz, height: compact ? 74 : 180, xStep: (compact ? 60 : 30) * MS_PER_MINUTE,
    label: "Neerslag komende 2 uur per 5 minuten (mm/u)",
    left: { min: 0, max: peak, format: (x) => nf1.format(x) },
    shade: r.shade.map((s) => ({ ...s, label: compact ? "" : s.label })),
    layers: [{ kind: "bars", axis: "left", step: SLOT_MS, name: "neerslag", color: "var(--import)",
      points: r.slots.map((s) => ({ t: s.t + SLOT_MS / 2, v: s.mmh, mm: s.mm })) }],
    title: (t) => `${clockOf(t - SLOT_MS / 2, tz)}–${clockOf(t + SLOT_MS / 2, tz)}`,
    format: (l, p) => (known(p.v) ? `${mmhText(p.v)} · ${mm5Text(p.mm)} in 5 min` : UNKNOWN),
  });
}

/** The rain block of the tile: the sentence, a compact chart of 2 hours and the source with its age. */
function rainBlock(r, tz) {
  if (!r) return null;
  if (r.off) return h("div", { class: "wx-rain muted", "data-state": "off" }, h("div", { class: "wx-small" }, r.text));
  const chart = h("div", { class: "chart wx-rain-chart" });
  const node = h("div", { class: `wx-rain${r.muted ? " muted" : ""}`, "data-state": r.state },
    h("div", { class: "wx-rain-text" }, r.text), chart, h("div", { class: "wx-small" }, r.src));
  if (r.slots.length) rainChart(chart, r, tz, { compact: true });
  else chart.remove();
  return node;
}

// ---------- tile ----------

/**
 * tileModel(sum, {now, tz}) turns the stream's weather summary into what
 * the tile shows. state: loading (nothing yet), normal (fresh), stale
 * (older than 3 hours: grey values, no claim about now), expired (does not
 * cover now: only its age), error (never fetched), off.
 */
export function tileModel(sum, { now = Date.now(), tz = DEFAULT_TZ } = {}) {
  const stationLabel = sum?.location?.name ? `Weer · ${sum.location.name}` : "Weer";
  const station = sum?.location?.point ? "Weer · eigen locatie" : stationLabel;
  const base = { station, attribution: sum?.attribution || [], facts: [], blocks: [], days: [], notes: [], src: "", alert: null, alertsLine: "",
    rain: rainModel(sum?.rain, { now, tz }), tz };
  if (!sum) return { ...base, state: "loading", big: null, cond: "Weersverwachting wordt opgehaald…", sub: [] };
  const alerts = alertsModel(sum.alerts, tz, now);
  if (alerts.state === "active") base.alert = alerts.items[0];
  else if (alerts.state === "unknown") base.alertsLine = alerts.text;
  const attempt = [sum.last_attempt ? `laatste poging ${clockOf(sum.last_attempt, tz)}` : null,
    sum.next_attempt ? `volgende poging ${clockOf(sum.next_attempt, tz)}` : null].filter(Boolean).join(" · ");
  if (sum.status === "off") {
    return { ...base, alert: null, alertsLine: "", state: "off", big: null, cond: "Weersverwachting staat uit", sub: ["Zet hem aan onder Instellingen › Prognose."] };
  }
  if (!sum.revision) {
    if (sum.loading) {
      return { ...base, state: "loading", big: null, cond: "Weersverwachting wordt opgehaald…",
        sub: ["De eerste verwachting komt meestal binnen een minuut. Graaddagen en prognoses werken intussen gewoon."] };
    }
    const retry = sum.next_attempt ? `HEW probeert het om ${clockOf(sum.next_attempt, tz)} opnieuw.` : "HEW probeert het later opnieuw.";
    return { ...base, state: "error", big: null, cond: "Nog geen weergegevens",
      sub: [sentences(sum.error ? `De weerbron gaf geen antwoord (${sum.error})` : "De weerbron gaf nog geen antwoord", retry, "Controleer of de gateway internet heeft")] };
  }
  const days = (sum.days || []).map((d) => ({ label: dayLabel(d.date, false), code: d.code, max: degText(d.max_c), min: degText(d.min_c),
    prob: pctText(d.precip_prob, "–"), mm: mmText(d.precip_mm, "–") }));
  const blocks = (sum.blocks || []).map((b) => {
    const t = Date.parse(b.at);
    return { time: clockOf(b.at, tz), code: b.code, night: isNight(t, sum.days, tz), temp: degText(b.temp_c), prob: pctText(b.precip_prob, "–"), mm: mmText(b.precip_mm, "–") };
  });
  const fetched = sum.fetched_at;
  if (sum.status === "expired") {
    return { ...base, state: "expired", big: null, cond: "Geen actuele weergegevens",
      notes: [sentences(`Weersverwachting verlopen · opgehaald ${ageText(fetched, now, tz)}`, "Zonder nieuwe verwachting tonen we geen waarden voor nu")],
      src: [`Modelwaarde · ${sourceName(sum.source, sum.model)}`, attempt].filter(Boolean).join(" · "), sub: [] };
  }
  if (sum.status === "stale") {
    const e = sum.expected_now;
    return { ...base, state: "stale", blocks, days: [],
      notes: [sentences(`Weersverwachting niet actueel · opgehaald ${ageText(fetched, now, tz)} (${when(fetched, tz, now)})`,
        sum.error ? "De gateway kan de weerbron nu niet bereiken" : "")],
      code: e?.code, night: e ? isNight(Date.parse(e.valid_at), sum.days, tz) : false,
      big: e ? tempNum(e.temp_c) : null,
      cond: e ? `verwacht voor ${clockOf(e.valid_at, tz)} volgens de verwachting van ${clockOf(fetched, tz)}` : "geen verwachting voor dit uur",
      sub: [], src: [`Modelwaarde · ${sourceName(sum.source, sum.model)}`, attempt].filter(Boolean).join(" · ") };
  }
  // fresh
  const c = sum.current;
  const t = sum.today;
  const first = sum.blocks?.[0];
  const facts = c ? [
    { label: "Regen", strong: pctText(first?.precip_prob), rest: known(c.precip_mm) ? ` · ${nf1.format(c.precip_mm)} mm/u` : "", title: "Kans op neerslag in de komende uren en neerslag nu per uur" },
    { label: "Wind", dir: c.wind_dir, strong: kmh(c.wind_ms) != null ? String(kmh(c.wind_ms)) : UNKNOWN,
      pre: compass(c.wind_dir) ? `${compass(c.wind_dir)} ` : "", rest: kmh(c.wind_ms) != null ? ` km/u${kmh(c.gust_ms) != null ? ` · stoten ${kmh(c.gust_ms)}` : ""}` : "" },
    { label: "Vocht", strong: pctText(c.rh) },
  ] : [];
  return { ...base, state: "normal", blocks, days, facts,
    code: c?.code, night: c ? isNight(Date.parse(c.at), sum.days, tz) : false,
    big: c ? tempNum(c.temp_c) : null,
    cond: c ? [weatherCode(c.code, isNight(Date.parse(c.at), sum.days, tz)).text, known(c.feels_c) ? `voelt als ${tempText(c.feels_c)}` : null].filter(Boolean).join(" · ") : "Actuele waarde onbekend",
    sub: t ? [`Vandaag ${degText(t.min_c)} / ${degText(t.max_c)}`] : [],
    src: `Modelwaarde · ${sourceName(sum.source, sum.model)} · bijgewerkt ${ageText(fetched, now, tz)}` };
}

function attributionLine(list) {
  const parts = (list || []).filter((a) => a?.text).map((a) => (a.url ? h("a", { href: a.url, target: "_blank", rel: "noopener" }, a.text) : h("span", {}, a.text)));
  return parts.flatMap((p, i) => (i ? [" · ", p] : [p]));
}

function alertNote(a, full) {
  const node = h("div", { class: "wx-alert", role: "note", "data-level": String(a.level || 2) },
    h("b", {}, a.title), ` · ${a.when}`,
    full && a.area ? ` · gebied: ${a.area}` : null,
    full ? null : ` · ${a.source}`);
  if (full) {
    const detail = sentences(a.headline, a.description, a.instruction);
    node.append(h("div", { class: "hint" }, detail ? `${detail} · ` : "", `Bron: ${a.source} (EUMETNET, CC BY 4.0)`,
      a.web ? " · " : null, a.web ? h("a", { href: a.web, target: "_blank", rel: "noopener" }, "KNMI-waarschuwingen") : null));
  }
  return node;
}

/** The tile's nodes for a tileModel. */
export function tileContent(m) {
  const out = [h("div", { class: "label" }, h("span", {}, m.station))];
  for (const n of m.notes) out.push(h("p", { class: "wx-note" }, n));
  const muted = m.state !== "normal";
  const big = m.big == null
    ? h("div", { class: "wx-big muted" }, m.state === "error" ? "Onbekend" : "—")
    : h("div", { class: `wx-big${muted ? " muted" : ""}` }, m.big, h("small", {}, "°C"));
  if (m.state !== "expired") {
    out.push(h("div", { class: "wx-now" },
      weatherIcon(m.state === "normal" || m.state === "stale" ? m.code : null, { night: m.night }),
      h("div", {}, big, h("div", { class: "sub" }, m.cond), ...m.sub.map((s) => h("div", { class: "sub" }, s)))));
  }
  if (m.alert) out.push(alertNote(m.alert, false));
  if (m.facts.length) {
    out.push(h("div", { class: "wx-facts" }, ...m.facts.map((f) => h("span", f.title ? { title: f.title } : {},
      `${f.label} `, f.label === "Wind" ? windArrow(f.dir) : null, f.pre || "", h("b", {}, f.strong), f.rest || ""))));
  }
  if (m.state === "loading") out.push(h("div", { class: "wx-skel", "aria-hidden": "true" }), h("div", { class: "wx-skel short", "aria-hidden": "true" }));
  if (m.rain) out.push(rainBlock(m.rain, m.tz));
  if (m.blocks.length) {
    // it scrolls on a phone: reachable with the keyboard, named for a screen reader
    out.push(h("div", { class: `wx-hours${muted ? " muted" : ""}`, role: "list", tabindex: "0", "aria-label": "Komende uren (scrolt)" }, ...m.blocks.map((b) => h("div", { class: "wx-hour", role: "listitem" },
      h("span", {}, b.time), weatherIcon(b.code, { night: b.night }), h("b", {}, b.temp), h("span", { class: "wx-small", title: "neerslagkans" }, b.prob), h("span", { class: "wx-small", title: "neerslag" }, b.mm)))));
  }
  if (m.days.length) {
    out.push(h("div", { class: "wx-days" }, ...m.days.map((d) => h("div", { class: "wx-day" },
      h("span", {}, d.label), weatherIcon(d.code), h("span", {}, h("b", {}, d.max), ` / ${d.min}`),
      h("span", { class: "wx-small" }, d.prob), h("span", { class: "wx-small" }, d.mm)))));
  }
  const src = [m.src ? h("div", {}, m.src) : null, m.alertsLine ? h("div", {}, m.alertsLine) : null,
    m.attribution.length ? h("div", {}, ...attributionLine(m.attribution)) : h("div", {}, "Weerdata: Open-Meteo.com (CC BY 4.0), KNMI")].filter(Boolean);
  out.push(h("div", { class: "wx-src" }, ...src));
  out.push(h("div", { class: "advice-tile-acts" },
    m.state === "error" || m.state === "off" ? h("a", { class: "btn-link", href: SETTINGS_ROUTE }, "Weerinstellingen") : null,
    h("a", { class: "btn-link", href: ROUTE }, "Weer bekijken")));
  return out;
}

/**
 * The dashboard tile (standard, shown by default, can be hidden). opts:
 * summary() the stream's weather summary (null before the snapshot),
 * tz() the gateway's time zone.
 */
export function weatherTile(opts) {
  return {
    // shown by default, also at the end of a layout saved before it existed
    key: "weather", label: "Weer", size: "m", atEnd: true,
    make() {
      const node = h("section", { class: "card tile wx-tile", "aria-label": "Weer" });
      node.addEventListener("click", (e) => {
        if (!e.target.closest("a, button, input, select")) location.hash = ROUTE;
      });
      const draw = () => node.replaceChildren(...tileContent(tileModel(opts.summary(), { tz: opts.tz() || DEFAULT_TZ })));
      draw();
      const timer = setInterval(draw, AGE_REDRAW_MS);
      return {
        node,
        update(change) { if (change.type === "weather" || change.type === "snapshot") draw(); },
        stop() { clearInterval(timer); },
      };
    },
  };
}

// ---------- details (#/weer) ----------

/** The summary at the top of #/weer: now, today, sun, and the facts of the coming hour. */
export function detailModel(v, { now = Date.now(), tz = DEFAULT_TZ } = {}) {
  const sum = { ...v, loading: v.forecast?.loading, error: v.forecast?.error, last_attempt: v.forecast?.last_attempt, next_attempt: v.forecast?.next_attempt, blocks: [], days: v.days };
  const m = tileModel(sum, { now, tz });
  const t = v.today;
  const sun = t ? [t.sunrise ? `Zon op ${clockOf(t.sunrise, tz)}` : null, t.sunset ? `onder ${clockOf(t.sunset, tz)}` : null].filter(Boolean).join(" · ") : "";
  const c = v.current;
  const next = v.hours?.[1] || v.hours?.[0];
  const facts = m.state === "normal" && c ? [
    `Regen komende uur ${pctText(next?.precip_prob)} · ${mmText(next?.precip_mm)}`,
    windText(c.wind_ms, c.wind_dir, c.gust_ms),
    `Vocht ${pctText(c.rh)}`,
    `Bewolking ${pctText(c.cloud_pct)}`,
    `Zon ${known(c.rad_wm2) ? `${nf0.format(c.rad_wm2)} W/m²` : UNKNOWN}`,
  ] : [];
  return {
    ...m, facts, windDir: c?.wind_dir,
    sub: m.state === "normal" ? [[m.cond, ...m.sub.map((s) => s.toLowerCase())].join(" · "), sun].filter(Boolean) : m.sub,
    cond: m.state === "normal" ? "" : m.cond,
    updated: v.fetched_at ? `bijgewerkt ${ageText(v.fetched_at, now, tz)}` : "",
    // the age is in the heading already
    src: m.state === "normal" ? `Modelwaarde · ${sourceName(v.source, v.model)}` : m.src,
  };
}

/** The rows of the hours table: one per forecast hour, every value in words. */
export function hourRows(v, tz = DEFAULT_TZ) {
  return (v.hours || []).map((x) => {
    const t = Date.parse(x.valid_at);
    return [
      new Intl.DateTimeFormat("nl-NL", { weekday: "short", hour: "2-digit", minute: "2-digit", timeZone: tz }).format(t),
      weatherCode(x.code, isNight(t, v.days, tz)).text, tempText(x.temp_c), tempText(x.feels_c), mmText(x.precip_mm), pctText(x.precip_prob),
      windText(x.wind_ms, x.wind_dir, x.gust_ms), pctText(x.rh),
    ];
  });
}

/** The rows of the 7 days: day, code, "2° / 8°", "1,4 mm · 70 %", "ZW 24 km/u (4 Bft)". */
export function dayRows(v) {
  return (v.days || []).map((d) => {
    const speed = kmh(d.wind_ms);
    const wind = speed == null ? UNKNOWN : `${compass(d.wind_dir) ? `${compass(d.wind_dir)} ` : ""}${speed} km/u (${beaufort(d.wind_ms)} Bft)`;
    return { day: dayLabel(d.date), code: d.code, min: degText(d.min_c), max: degText(d.max_c), rain: `${mmText(d.precip_mm)} · ${pctText(d.precip_prob)}`, wind };
  });
}

function hoursChartCard(v, tz) {
  const hours = (v.hours || []).map((x) => ({ ...x, t: Date.parse(x.valid_at) }));
  if (!hours.length) return null;
  const from = hours[0].t, to = hours[hours.length - 1].t;
  const dayFmt = new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz });
  const marks = hours.filter((x) => x.t > from && clockOf(x.t, tz) === "00:00").map((x) => ({ t: x.t, label: dayFmt.format(x.t) }));
  const opts = {
    from, to, tz, height: 200, marks,
    label: "Uurverwachting: temperatuur, neerslag en neerslagkans",
    left: { format: (x) => `${nf0.format(x)}°` },
    right: { min: 0, max: 100, format: (x) => `${nf0.format(x)}%` },
    layers: [
      { kind: "bars", name: "neerslag", color: "var(--import)", points: hours.map((x) => ({ t: x.t, v: x.precip_mm })) },
      { kind: "line", name: "neerslagkans", color: "var(--text-2)", axis: "right", dash: "4 3", points: hours.map((x) => ({ t: x.t, v: x.precip_prob })) },
      { kind: "line", name: "temperatuur", color: "var(--export)", points: hours.map((x) => ({ t: x.t, v: x.temp_c })) },
    ],
    title: (t) => new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", timeZone: tz }).format(t),
    format: (l, p) => (l.name === "temperatuur" ? tempText(p.v) : l.name === "neerslag" ? `${mmText(p.v)} per uur` : pctText(p.v)),
  };
  const chart = h("div", { class: "chart" });
  const plot = h("div", { class: "wx-plot" }, chart);
  const scroll = h("div", { class: "wx-scroll", tabindex: "0", role: "region", "aria-label": "Uurverwachting, 48 uur (scrolt)" }, plot);
  const table = h("div", { class: "wx-table", hidden: true });
  const toggle = h("button", { class: "btn-link", type: "button", "aria-expanded": "false", "data-key": "wx-hours-table" }, "Als tabel");
  toggle.addEventListener("click", () => {
    const open = table.hidden;
    table.hidden = !open;
    toggle.setAttribute("aria-expanded", String(open));
    toggle.textContent = open ? "Tabel verbergen" : "Als tabel";
    if (open && !table.firstChild) {
      table.append(h("table", { class: "data first-nowrap" },
        h("thead", {}, h("tr", {}, ...["Tijd", "Weer", "Temperatuur", "Voelt als", "Neerslag", "Kans", "Wind", "Vocht"].map((x) => h("th", { scope: "col" }, x)))),
        h("tbody", {}, ...hourRows(v, tz).map((r) => h("tr", {}, ...r.map((c) => h("td", {}, c)))))));
    }
  });
  const maxMM = Math.max(0, ...hours.map((x) => x.precip_mm).filter(known));
  const node = h("section", { class: "card wx-card" },
    h("div", { class: "chart-head" }, h("h3", {}, "Komende 48 uur"),
      h("span", { class: "legend" },
        h("span", {}, h("i", { class: "key-line temp" }), "temperatuur °C"),
        h("span", {}, h("i", { class: "key-box rain" }), maxMM > 0 ? `neerslag mm/u (hoogste ${nf1.format(maxMM)})` : "neerslag mm/u"),
        h("span", {}, h("i", { class: "key-dash" }), "neerslagkans %"))),
    scroll,
    h("p", { class: "hint" }, "Wind in km/u, stoten klein eronder. Neerslag is een verwachting per uur, geen live radar. ", toggle),
    table);
  // drawn once the card is in the page (the chart needs its width)
  const draw = () => {
    const margins = timeChart(chart, opts);
    const items = hours.filter((x) => Number(clockOf(x.t, tz).slice(0, 2)) % WIND_EVERY_H === 0).map((x) => {
      const s = kmh(x.wind_ms), g = kmh(x.gust_ms);
      return { t: x.t, dir: x.wind_dir, speed: s == null ? "–" : String(s), gust: g == null ? "–" : String(g), label: windText(x.wind_ms, x.wind_dir, x.gust_ms) };
    });
    plot.querySelector(".wind-row")?.remove();
    plot.append(windRow(items, { from, to, margins: margins || timeChartMargins(opts) }));
  };
  return { node, draw };
}

/** The rain card of #/weer: the sentence, total and peak, the chart of 120 minutes, the showers and dry periods, a table per 5 minutes. */
function rainCard(r, tz) {
  if (!r) return null;
  if (r.off) {
    return { node: h("section", { class: "card wx-card wx-rain-card muted", "data-state": "off" },
      h("h3", {}, "Neerslag komende 2 uur"),
      h("p", { class: "wx-note neutral" }, "Niet ingeschakeld. De neerslagverwachting per 5 minuten komt van Buienradar en staat standaard uit vanwege hun voorwaarden; je kunt hem zelf aanzetten. ",
        h("a", { href: SETTINGS_ROUTE }, "Weerinstellingen"))), draw: () => {} };
  }
  const chart = h("div", { class: "chart" });
  const table = h("div", { class: "wx-table", hidden: true });
  const toggle = h("button", { class: "btn-link", type: "button", "aria-expanded": "false", "data-key": "wx-rain-table" }, "Per 5 minuten als tabel");
  toggle.addEventListener("click", () => {
    const open = table.hidden;
    table.hidden = !open;
    toggle.setAttribute("aria-expanded", String(open));
    toggle.textContent = open ? "Tabel verbergen" : "Per 5 minuten als tabel";
    if (open && !table.firstChild) table.append(h("table", { class: "data first-nowrap" },
      h("thead", {}, h("tr", {}, ...["Tijd", "Intensiteit", "Hoeveelheid (5 min)"].map((x) => h("th", { scope: "col" }, x)))),
      h("tbody", {}, ...rainRows(r, tz).map((row) => h("tr", {}, ...row.map((c) => h("td", {}, c)))))));
  });
  const node = h("section", { class: `card wx-card wx-rain-card${r.muted ? " muted" : ""}`, "data-state": r.state },
    h("div", { class: "chart-head" }, h("h3", {}, "Neerslag komende 2 uur"),
      h("span", { class: "legend" },
        h("span", {}, h("i", { class: "key-box rain" }), "intensiteit mm/u"),
        h("span", {}, h("i", { class: "key-box unknown" }), "onbekend"))),
    h("p", { class: "wx-rain-text" }, r.text),
    h("div", { class: "wx-facts" }, h("span", {}, "Totaal ", h("b", {}, r.total)), h("span", {}, "Piek ", h("b", {}, r.peak))),
    r.slots.length ? chart : null,
    r.periods.length ? h("ul", { class: "wx-periods" }, ...r.periods.map((p) => h("li", { "data-kind": p.kind }, h("b", {}, p.when), ` · ${p.text}`))) : null,
    h("p", { class: "hint" }, ...attributionLine(r.attribution), ` · ${r.age}. Hoeveelheid per 5 minuten = intensiteit (mm/u) ÷ 12. Een verwachting, geen meting. `, toggle),
    table);
  return { node, draw: () => { if (r.slots.length) rainChart(chart, r, tz); } };
}

/** The rows of the rain table: time, intensity, amount per 5 minutes; unknown says so. */
export function rainRows(r, tz = DEFAULT_TZ) {
  return (r?.slots || []).map((s) => [`${clockOf(s.t, tz)}–${clockOf(s.t + SLOT_MS, tz)}`, mmhText(s.mmh), mm5Text(s.mm)]);
}

function daysCard(v) {
  const rows = dayRows(v);
  if (!rows.length) return null;
  return h("section", { class: "card wx-card" }, h("h3", {}, "7 dagen"),
    h("div", { class: "wx-tblwrap" }, h("table", { class: "data wx-days-table" },
      h("thead", {}, h("tr", {}, ...["Dag", "", "Min / max", "Neerslag", "Wind"].map((x) => h("th", { scope: "col" }, x || h("span", { class: "sr-only" }, "Weer"))))),
      h("tbody", {}, ...rows.map((r) => h("tr", {}, h("td", {}, r.day), h("td", {}, weatherIcon(r.code)), h("td", {}, `${r.min} / `, h("b", {}, r.max)), h("td", {}, r.rain), h("td", {}, r.wind)))))),
    h("p", { class: "hint" }, v.model === "knmi_seamless" ? "Dag 1–2: KNMI HARMONIE · daarna ECMWF. " : "", ...attributionLine(v.attribution)));
}

/** The warnings block of #/weer: active (each warning), none or unknown, never mixed up. */
export function alertsBlock(feed, tz, now) {
  const am = alertsModel(feed, tz, now);
  if (am.state === "active") return h("div", { class: "wx-alerts" }, ...am.items.map((a) => alertNote(a, true)));
  return h("p", { class: "wx-note neutral", "data-state": am.state }, am.text,
    am.state === "unknown" ? " Kijk bij twijfel op knmi.nl." : "",
    am.state === "off" ? h("span", {}, " ", h("a", { href: SETTINGS_ROUTE }, "Aanzetten")) : null);
}

/** #/weer. opts: subscribe(fn) to the app's changes, tz() the gateway's zone. */
export function renderWeather(view, opts = {}) {
  const tz = () => opts.tz?.() || DEFAULT_TZ;
  const root = h("div", { class: "wx-page" }, h("section", { class: "card" }, h("p", { class: "secondary" }, "Laden…")));
  view.append(root);
  let last = null;
  let revision = null;
  const updated = h("span", { class: "hint" });
  const draw = () => {
    if (!last) return;
    const v = last;
    const now = Date.now();
    const m = detailModel(v, { now, tz: tz() });
    updated.textContent = m.updated;
    const head = h("section", { class: "card wx-card" },
      h("div", { class: "wx-head" }, h("h2", {}, m.station), updated),
      ...m.notes.map((n) => h("p", { class: "wx-note" }, n)),
      m.state === "expired" ? null : h("div", { class: "wx-now" },
        weatherIcon(m.state === "normal" || m.state === "stale" ? m.code : null, { night: m.night }),
        h("div", {}, m.big == null ? h("div", { class: "wx-big muted" }, m.state === "error" ? "Onbekend" : "—")
          : h("div", { class: `wx-big${m.state === "normal" ? "" : " muted"}` }, m.big, h("small", {}, "°C")),
        m.cond ? h("div", { class: "sub" }, m.cond) : null, ...m.sub.map((s) => h("div", { class: "sub" }, s)))),
      m.facts.length ? h("div", { class: "wx-facts" }, ...m.facts.map((f, i) => h("span", {}, i === 1 ? windArrow(m.windDir) : null, f))) : null,
      alertsBlock(v.alerts, tz(), now),
      m.src ? h("p", { class: "wx-src" }, m.src) : null);
    const rain = rainCard(m.rain, tz());
    const chart = m.state === "normal" || m.state === "stale" ? hoursChartCard(v, tz()) : null;
    const days = m.state === "normal" || m.state === "stale" ? daysCard(v) : null;
    const foot = h("p", { class: "hint" }, ...(days ? [] : [...attributionLine(v.attribution), " · "]), h("a", { href: SETTINGS_ROUTE }, "Weerinstellingen"),
      v.location?.point ? " · Een verwachting is geen meting; HEW stuurt alleen je locatie, afgerond op ongeveer 1 km, naar de weerbronnen."
        : " · Een verwachting is geen meting; HEW stuurt alleen de afgeronde locatie van het KNMI-station naar de weerbronnen.");
    // a new revision redraws the page: what the reader opened and the focus stay
    keepUi(root, () => {
      root.replaceChildren(...[head, rain?.node, chart?.node, days, foot].filter(Boolean));
      rain?.draw();
      chart?.draw();
    });
  };
  const load = async () => {
    try {
      last = await api("GET", "/api/weather");
      revision = last.revision ?? null;
      draw();
    } catch (e) {
      root.replaceChildren(h("section", { class: "card" }, h("p", { class: "form-error" }, `Weer niet geladen: ${e.message}`)));
    }
  };
  load();
  const off = opts.subscribe?.((change) => {
    // a new revision or state: fetch the view again (from the store)
    if (change.type === "weather" || (change.type === "snapshot" && revision === null)) load();
  });
  // the age goes on; the rest changes only with a new revision
  const timer = setInterval(() => { if (last) updated.textContent = detailModel(last, { tz: tz() }).updated; }, AGE_REDRAW_MS);
  return () => { off?.(); clearInterval(timer); };
}

// ---------- Instellingen › Prognose ----------

const SOURCE_WORDS = { "knmi-script": "het KNMI-script", kdp: "het KNMI Dataplatform" };
/** The status of the measured days and hours in words, for the settings. */
export function measuredText(st, keySet, tz = DEFAULT_TZ, now = Date.now()) {
  const days = st?.day_data || {};
  const hours = st?.hours || {};
  const dayLine = days.state === "off" ? "Uit (de weercorrectie staat uit)"
    : [days.source ? `Via ${SOURCE_WORDS[days.source] || days.source}` : null, days.last ? `laatste dag ${dayLabel(days.last)}` : "nog geen dagen"].filter(Boolean).join(" · ");
  let dayPill = null, dayHint = "";
  if (days.state === "needs_key") {
    dayPill = "sleutel nodig";
    dayHint = `KNMI-sleutel nodig: daggegevens na ${days.last ? dayLabel(days.last) : "de laatste dag"} ontbreken. De bestaande historie blijft.`;
  } else if (days.state === "error") {
    dayPill = "fout";
    dayHint = sentences(`Niet opgehaald: ${days.error || "onbekende fout"}`, days.checked_at ? `laatste poging ${ageText(days.checked_at, now, tz)}` : "");
  } else if (days.source === "knmi-script" && !keySet) {
    dayPill = "sleutel nodig";
    dayHint = "Het script stopt in 2027; stel een KNMI-sleutel in, anders ontbreken daarna nieuwe daggegevens (bestaande historie blijft).";
  }
  if (st && st.ready === false && days.state !== "off") {
    dayHint = sentences(dayHint, `De daggegevens van ${st.station_name || "het station"} worden nog opgehaald (${st.days ?? 0} dagen binnen); tot die er zijn rekent de prognose zonder weercorrectie`);
  }
  if (days.key_error) dayHint = sentences(dayHint, `De KNMI-sleutel werkte niet (${days.key_error}); het script vulde aan`);
  const hourLine = hours.state === "off" ? "Uit"
    : [`KNMI-uurgegevens${hours.source ? ` via ${SOURCE_WORDS[hours.source] || hours.source}` : ""}`,
      hours.last ? `laatste uur ${when(hours.last, tz, now)}` : "nog geen uren", "loopt 1–2 dagen achter"].join(" · ");
  const hourHint = hours.state === "needs_key" ? "KNMI-sleutel nodig voor nieuwe uurmetingen."
    : hours.error ? `Laatste poging mislukt: ${hours.error}` : "";
  return { dayLine, dayPill, dayHint, hourLine, hourHint };
}

/** The refresh status of the forecast in words, with when "Nu verversen" can. */
export function refreshText(f, tz = DEFAULT_TZ, now = Date.now()) {
  if (!f || f.state === "off") return { line: "De weersverwachting staat uit.", can: false, hint: "" };
  const parts = [];
  if (f.fetched_at) parts.push(`${when(f.fetched_at, tz, now)} · gelukt`);
  else parts.push("nog niet gelukt");
  if (f.error) parts.push(`laatste poging mislukt: ${f.error}`);
  if (f.next_attempt) parts.push(`volgende ±${clockOf(f.next_attempt, tz)}`);
  const wait = f.manual_at && Date.parse(f.manual_at) > now;
  const cap = f.daily_cap ? `vandaag ${f.requests_today ?? 0} van ${f.daily_cap} verwachtingen opgehaald (dagplafond)` : "";
  return { line: parts.join(" · "), can: !wait, hint: [wait ? f.manual_reason || `kan weer om ${clockOf(f.manual_at, tz)}` : null, cap || null].filter(Boolean).join(" · ") };
}

/** The forecast settings this card owns, as a patch of forecast.Settings (undefined: automatic/default). */
export function weatherPatch({ station, correction, forecast, alerts, nowcast }, defaults) {
  // a switch is stored only when it differs from its default
  const own = (v, def) => (v !== "off") === (def !== false) ? undefined : v !== "off";
  return {
    weather_station: Number(station) === defaults.weather_station ? undefined : Number(station),
    weather: own(correction, defaults.weather),
    weather_forecast: own(forecast, defaults.weather_forecast),
    weather_alerts: own(alerts, defaults.weather_alerts),
    weather_nowcast: own(nowcast, defaults.weather_nowcast),
  };
}

const coordText = (v, pos, neg) => (known(v) ? `${nf2.format(Math.abs(v))}° ${v >= 0 ? pos : neg}` : UNKNOWN);

/**
 * The weather location in words, for the settings: the user's place
 * (rounded, with the nearest station) or the station's own coordinates.
 */
export function placeText(st) {
  const loc = st?.location;
  if (!loc) return { line: "Locatie onbekend", own: false, hint: "" };
  const where = `${coordText(loc.lat, "N", "Z")}, ${coordText(loc.lon, "O", "W")}`;
  if (!loc.point) {
    return { own: false, line: `Locatie van het KNMI-station ${loc.name || ""} (${where})`.replace("  ", " "),
      hint: "Vul je postcode en huisnummer in voor de verwachting, waarschuwingen en neerslag van je eigen omgeving." };
  }
  const s = st.suggested_station;
  const near = s ? `Dichtstbijzijnde KNMI-station: ${s.name} (${nf0.format(s.km)} km)` : "";
  const other = s && s.id !== loc.station ? `; je gebruikt nu ${loc.name || `station ${loc.station}`}` : "";
  return { own: true, line: `Eigen locatie: ${where} (afgerond, ongeveer 1 km)`, hint: near ? `${near}${other}.` : "", suggested: s && s.id !== loc.station ? s : null };
}

/** The refresh status of the rain nowcast in words, for the settings. */
export function nowcastLine(f, tz = DEFAULT_TZ, now = Date.now()) {
  if (!f || f.state === "off") return "Uit";
  return ["Buienradar, elke 5 minuten",
    f.last_attempt && !f.error ? `laatste keer ${ageText(f.last_attempt, now, tz)}` : null,
    f.loading ? "eerste keer wordt opgehaald" : null,
    f.error ? `laatste poging mislukt: ${f.error}` : null,
    f.daily_cap ? `vandaag ${f.requests_today ?? 0} van ${f.daily_cap} (dagplafond)` : null].filter(Boolean).join(" · ");
}

/**
 * The card "Weer en locatie" of Instellingen › Prognose: the KNMI station
 * (the one location of HEW), the weather correction, the forecast and the
 * warnings switches, the refresh status with "Nu verversen", the KNMI key
 * with the status of the daily data, and the credits. settings is the
 * shared forecast settings model of the section ({ready, data, save(patch),
 * reload()}): both cards of the section save through it, so neither drops
 * the other's values.
 */
export function weatherSettingsCard(settings) {
  const form = h("form", {});
  const status = h("dl", { class: "info-list wx-status" });
  const keyBox = h("div", {});
  const msg = h("div", { class: "form-error", role: "alert", hidden: true });
  const credits = h("p", { class: "hint" });
  const placeBox = h("div", { class: "wx-place" });
  const node = h("section", { class: "card wx-settings", "aria-label": "Weer en locatie" },
    h("div", { class: "wx-head" }, h("h3", {}, "Weer en locatie"), h("span", { class: "hint" }, "één locatie voor heel HEW")),
    placeBox, form, status, keyBox, msg, credits);
  let stationSelect = null;

  // the place: looked up once by postcode and house number; only the
  // rounded coordinates are kept (the gateway never stores the address)
  function drawPlace(st) {
    const pt = placeText(st);
    const postcode = h("input", { type: "text", inputmode: "text", autocomplete: "off", maxlength: "7", size: "8", placeholder: "1234 AB", "aria-label": "Postcode" });
    const number = h("input", { type: "number", min: "1", max: "99999", autocomplete: "off", placeholder: "nr.", "aria-label": "Huisnummer" });
    const find = h("button", { class: "btn", type: "submit" }, "Opzoeken");
    const clear = pt.own ? h("button", { class: "btn danger", type: "button" }, "Wissen") : null;
    const use = pt.suggested && stationSelect ? h("button", { class: "btn-link", type: "button" }, `Kies ${pt.suggested.name}`) : null;
    const note = h("div", { class: "hint" }, h("span", { role: "status" }, pt.hint), use ? " " : null, use);
    const lookup = h("form", { class: "wx-lookup" },
      h("label", { class: "field" }, h("span", {}, pt.own ? "Andere locatie" : "Eigen locatie (postcode en huisnummer)"),
        h("div", { class: "row" }, postcode, number, find)),
      h("small", { class: "hint" }, "Huisnummer zonder toevoeging. Eén keer opgezocht bij PDOK (Kadaster); HEW bewaart alleen de coördinaten, afgerond op ongeveer 1 km. Postcode en huisnummer worden niet bewaard."));
    use?.addEventListener("click", () => {
      stationSelect.value = String(pt.suggested.id);
      stationSelect.dispatchEvent(new Event("change", { bubbles: true }));
      report(`${pt.suggested.name} gekozen; klik Opslaan om het station te gebruiken.`);
    });
    const run = async (call, done) => {
      find.disabled = true;
      if (clear) clear.disabled = true;
      report("");
      try {
        await call();
        drawStatus(await settings.reload());
        report(done);
      } catch (e) {
        report(e.message, true);
        find.disabled = false;
        if (clear) clear.disabled = false;
      }
    };
    lookup.addEventListener("submit", (e) => {
      e.preventDefault();
      const nr = Number(number.value);
      if (!postcode.value.trim() || !nr) { report("Vul een postcode en een huisnummer in.", true); return; }
      run(() => api("PUT", "/api/weather/location", { postcode: postcode.value, number: nr }), "Locatie ingesteld. De weerbronnen vragen nu het weer voor deze plek op.");
    });
    clear?.addEventListener("click", () => {
      if (!confirm("De eigen locatie wissen? Daarna gebruikt HEW weer de locatie van het KNMI-station.")) return;
      run(() => api("DELETE", "/api/weather/location"), "Locatie gewist; het weer is weer voor de locatie van het KNMI-station.");
    });
    placeBox.replaceChildren(h("p", { class: "wx-place-line" }, h("b", {}, pt.line), clear ? " " : null, clear), note, lookup);
  }
  const report = (text, error = false) => {
    msg.textContent = text;
    msg.style.color = error ? "" : "var(--success-text)";
    msg.hidden = !text;
  };
  const onOff = (label, value, def) => {
    const s = h("select", { "aria-label": label }, h("option", { value: "" }, "Aan"), h("option", { value: "off" }, "Uit"));
    s.value = (value ?? def) === false ? "off" : "";
    return s;
  };
  let keySet = false;
  let alertsView = null;

  function drawForm(data) {
    const set = data.settings || {}, def = data.defaults || {};
    const station = h("select", { "aria-label": "KNMI-station" },
      ...(data.stations || []).map((s) => h("option", { value: String(s.id) }, `${s.name}${s.id === def.weather_station ? " (standaard)" : ""}`)));
    station.value = String(set.weather_station ?? def.weather_station);
    const correction = onOff("Weercorrectie prognose", set.weather, def.weather);
    const forecast = onOff("Weersverwachting", set.weather_forecast, def.weather_forecast);
    const alerts = onOff("Waarschuwingen", set.weather_alerts, def.weather_alerts);
    const nowcast = onOff("Neerslag komende 2 uur", set.weather_nowcast, def.weather_nowcast);
    stationSelect = station;
    const row = (label, control, hint) => h("div", { class: "forecast-row" }, h("label", { class: "field" }, h("span", {}, label), control), h("small", { class: "hint" }, hint));
    const save = h("button", { class: "btn primary", type: "submit" }, "Opslaan");
    form.replaceChildren(
      row("KNMI-station", station, "De metingen (graaddagen, gemeten uren) komen van dit station. Kies het station het dichtst bij je huis; zonder eigen locatie stuurt HEW alleen de afgeronde stationslocatie naar de weerbronnen, nooit je adres."),
      row("Weercorrectie prognose", correction, "Gas voor verwarming en de stroom van een airco (de meter die je eraan koppelde) hangen af van het weer. Met de weercorrectie rekent de prognose voor de rest van de periode met normaal weer (het gemiddelde van de laatste 20 jaar, in graaddagen en, voor koelen, koelgraaddagen van dit KNMI-station) in plaats van met het weer van vorig jaar, en haalt het weer uit de trend. De buitensensor van de airco wordt niet gebruikt."),
      row("Weersverwachting", forecast, "Voor de weertegel, de weerdetails en het klimaatadvies (Open-Meteo, KNMI HARMONIE)."),
      row("Waarschuwingen", alerts, "Officiële waarschuwingen van het KNMI via MeteoAlarm; HEW maakt zelf nooit een waarschuwing."),
      row("Neerslag komende 2 uur", nowcast, "Standaard uit. Verwachte neerslag per 5 minuten van Buienradar, elke 5 minuten ververst, voor de weertegel en de weerdetails. Buienradar staat zijn gratis weerdata alleen toe voor niet-commercieel gebruik, met bronvermelding; voor mobiele toepassingen en commercieel gebruik vraagt Buienradar toestemming. Zet dit alleen aan als jouw gebruik daaronder valt (zie de handleiding). Uit: HEW vraagt Buienradar niets."),
      h("div", { class: "row form-actions" }, save));
    const guard = track(form);
    form.onsubmit = (e) => {
      e.preventDefault();
      save.disabled = true;
      report("");
      const patch = weatherPatch({ station: station.value, correction: correction.value, forecast: forecast.value, alerts: alerts.value, nowcast: nowcast.value }, def);
      saveTracked(guard, () => settings.save(patch), (res) => { drawForm(res); drawStatus(res); })
        .then(({ kept }) => report(kept ? "Opgeslagen. Je hebt intussen nieuwe wijzigingen die nog niet zijn opgeslagen." : "Opgeslagen. Een ander station of aan/uit geldt meteen; de verwachting wordt opnieuw opgehaald."))
        .catch((err) => report(err.message, true))
        .finally(() => { save.disabled = false; });
    };
    guard.loaded();
  }

  function drawStatus(data) {
    const st = data.weather;
    const now = Date.now();
    if (!st) { status.replaceChildren(); return; }
    const rf = refreshText(st.forecast, DEFAULT_TZ, now);
    const ms = measuredText(st, keySet, DEFAULT_TZ, now);
    const refresh = h("button", { class: "btn", type: "button", disabled: !rf.can }, "Nu verversen");
    const refreshMsg = h("small", { class: "hint", role: "status" }, rf.hint);
    refresh.addEventListener("click", async () => {
      refresh.disabled = true;
      refreshMsg.textContent = "Verversen…";
      try {
        await api("POST", "/api/weather/refresh");
        drawStatus(await settings.reload());
      } catch (e) {
        refreshMsg.textContent = e.message;
        refresh.disabled = e.status === 429 || e.status === 409;
      }
    });
    const am = alertsView ? alertsModel(alertsView, DEFAULT_TZ, now) : null;
    const alertsLine = st.alerts?.state === "off" ? "Uit"
      : [`KNMI via MeteoAlarm`, st.alerts?.last_attempt ? `gecontroleerd ${ageText(st.alerts.last_attempt, now)}` : "nog niet gecontroleerd",
        am?.state === "active" ? (am.items.length === 1 ? "1 actieve waarschuwing" : `${am.items.length} waarschuwingen`) : am?.state === "none" ? "geen waarschuwingen" : am?.state === "unknown" ? "onbekend" : null,
        st.alerts?.error ? `laatste poging mislukt: ${st.alerts.error}` : null].filter(Boolean).join(" · ");
    const pill = (text) => h("span", { class: "pill warn" }, text);
    status.replaceChildren(
      h("dt", {}, "Laatste verversing"), h("dd", {}, rf.line, " ", refresh, " ", refreshMsg),
      h("dt", {}, "Gemeten historie"), h("dd", {}, ms.hourLine, ms.hourHint ? h("div", { class: "hint" }, ms.hourHint) : null),
      h("dt", {}, "Daggegevens (graaddagen)"), h("dd", {}, ms.dayLine, ms.dayPill ? " " : null, ms.dayPill ? pill(ms.dayPill) : null, ms.dayHint ? h("div", { class: "hint" }, ms.dayHint) : null),
      h("dt", {}, "Waarschuwingen"), h("dd", {}, alertsLine),
      h("dt", {}, "Neerslag"), h("dd", {}, nowcastLine(st.nowcast, DEFAULT_TZ, now)));
    drawPlace(st);
    credits.replaceChildren(...attributionLine(st.attribution), ". Een verwachting is geen meting.");
  }

  function drawKey() {
    const input = h("input", { type: "password", autocomplete: "off", "aria-label": "KNMI-sleutel", placeholder: keySet ? "ingesteld (wordt niet getoond)" : "niet ingesteld" });
    const save = h("button", { class: "btn", type: "submit" }, "Sleutel opslaan");
    const remove = keySet ? h("button", { class: "btn danger", type: "button" }, "Verwijderen") : null;
    const keyForm = h("form", { class: "wx-key" },
      h("label", { class: "field" }, h("span", {}, "KNMI-sleutel"), h("div", { class: "row" }, input, save, remove)),
      h("small", { class: "hint" }, keySet ? "Er is een sleutel ingesteld. " : "", "Gratis sleutel van het KNMI Dataplatform voor de daggegevens en uurmetingen; wordt nooit teruggetoond."));
    const guard = track(keyForm);
    const put = async (key, done) => {
      save.disabled = true;
      if (remove) remove.disabled = true;
      report("");
      try {
        const res = await saveTracked(guard, () => api("PUT", "/api/settings/knmi", { key }), async (r) => {
          keySet = !!r.configured;
          drawKey();
          drawStatus(await settings.reload());
        });
        report(res.kept ? "Opgeslagen. Je hebt intussen een nieuwe sleutel getypt die nog niet is opgeslagen." : done);
      } catch (e) {
        report(e.message, true);
      } finally {
        save.disabled = false;
        if (remove) remove.disabled = false;
      }
    };
    keyForm.addEventListener("submit", (e) => {
      e.preventDefault();
      if (!input.value.trim()) { report("Vul een sleutel in, of kies Verwijderen.", true); return; }
      put(input.value.trim(), "Sleutel opgeslagen.");
    });
    remove?.addEventListener("click", () => {
      if (!confirm("De KNMI-sleutel verwijderen? Daarna haalt HEW de daggegevens via het KNMI-script, zolang dat werkt.")) return;
      input.value = "";
      put("", "Sleutel verwijderd.");
    });
    keyBox.replaceChildren(keyForm);
    guard.loaded();
  }

  Promise.all([settings.ready, api("GET", "/api/settings/knmi").catch(() => null), api("GET", "/api/weather").catch(() => null)])
    .then(([data, knmi, view]) => {
      keySet = !!knmi?.configured;
      alertsView = view?.alerts || null;
      drawForm(data);
      drawStatus(data);
      if (knmi) drawKey();
    })
    .catch((e) => form.replaceChildren(h("p", { class: "form-error" }, e.message)));
  return { node };
}
