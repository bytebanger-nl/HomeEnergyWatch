// adviceoutcome.js: the outcome of the energy advice per appliance and day
// (#191), the one model the dashboard tile and Adviezen both draw. For every
// tracked appliance it says the usual moment, the advised moment, the
// expected duration, the cost of both, the saving and a short reason, or
// why there is none (normally not used that day, no prices yet, still
// learning, the usual time has passed). Every value comes from the gateway's
// answer (GET /api/advice): this module formats and never prices anything
// itself. Every text is a string, never null, undefined or NaN.
import { clockText, dayKey, zonedISO } from "./util.js";
import { conditionalWhy } from "./advicefeed.js";
import { durationText, progressText, STATUS } from "./appliances.js";

const eur = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const num2 = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
const isNum = (v) => typeof v === "number" && Number.isFinite(v);
const MS_PER_MINUTE = 60 * 1000;
const MS_PER_DAY = 24 * 60 * MS_PER_MINUTE;
// the gateway's verdicts (DayAdvice.why) with a cheaper run it does not advise
const CANDIDATE = new Set(["below_threshold", "uncertain", "incomplete"]);

// what decided that there is no firm advice (R5)
export const DECISIVE = { energy: "de energie per cyclus", duration: "de duur", shape: "het verloop van het vermogen" };
// where the energy of a profile comes from, in a word
const ORIGIN = { measured: "verbruik geleerd", derived: "verbruik afgeleid", manual: "verbruik handmatig", default: "verbruik geschat" };

/** A window as text: "13:00–14:00". */
export function span(w, tz, today) {
  return `${clockText(w.start, tz, today)}–${clockText(w.end, tz, today)}`;
}

/** The day after day (YYYY-MM-DD). */
export const nextDay = (day) => new Date(Date.parse(`${day}T12:00:00Z`) + MS_PER_DAY).toISOString().slice(0, 10);

/** The weekday of a day (YYYY-MM-DD) in words: "zaterdag". */
export const weekdayName = (day) => new Intl.DateTimeFormat("nl-NL", { weekday: "long", timeZone: "UTC" }).format(new Date(`${day}T12:00:00Z`));

/** The saving of an advised shift with its range over the scenarios: "ca. € 0,21 (€ 0,16–0,27)". */
export function savingText(d) {
  if (!isNum(d?.saving_eur)) return "";
  const range = rangeText(d.saving_range);
  return `ca. ${eur.format(d.saving_eur)}${range ? ` (${range})` : ""}`;
}

/** A saving range as "€ 0,16–0,27"; empty when there is none or both ends read the same. */
export function rangeText(r) {
  if (!r || !isNum(r.min) || !isNum(r.max)) return "";
  const lo = num2.format(r.min), hi = num2.format(r.max);
  return lo === hi ? "" : `${eur.format(r.min)}–${hi}`;
}

/**
 * How long the advised run takes: the window the gateway planned holds the
 * whole run, rounded up to quarter hours, so when it is longer than the
 * duration it says so ("duurt tot ca. 2u 15m (ruim genomen)"). The client
 * never rounds the duration itself.
 */
export function runLengthText(durationMin, best) {
  const planned = best ? (Date.parse(best.end) - Date.parse(best.start)) / MS_PER_MINUTE : NaN;
  if (isNum(planned) && planned > 0 && (!isNum(durationMin) || planned > durationMin)) return `duurt tot ca. ${durationText(planned)} (ruim genomen)`;
  return isNum(durationMin) ? durationText(durationMin) : "";
}

/** The chip of how firm an advice is: an assumption, or the confidence of what was learned. */
export function confidenceChip(pa, appliance) {
  const kind = pa?.energy?.kind;
  if (kind === "manual" || kind === "default" || appliance?.status === "manual") return ["Aanname", "warn"];
  if (pa?.confidence === "high") return ["Betrouwbaar", "ok"];
  if (pa?.confidence === "medium") return ["Redelijk", "ok"];
  return ["In opbouw", "learn"];
}

/** Where the figures of an advice come from: "verbruik geleerd · tijd geleerd". */
export function originText(pa, d) {
  const energy = ORIGIN[pa?.energy?.kind] || "";
  const time = d?.usual?.start ? "tijd geleerd" : pa?.status === "ok" ? "geen vaste tijd" : "";
  return [energy, time].filter(Boolean).join(" · ");
}

/** The usual moment of the day in words, with the cost of a run then when the gateway priced it. */
export function usualOfDay(d, tz) {
  const u = d?.usual;
  const day = d?.day || "";
  if (!u) return { text: "onbekend", cost: "" };
  const at = u.start && u.end ? span(u, tz, day) : u.start ? clockText(u.start, tz, day) : "";
  switch (u.state) {
    case "priced": return { text: at, cost: d.reference && isNum(d.reference.eur) ? eur.format(d.reference.eur) : "" };
    case "passed": return { text: `${clockText(u.start, tz, day)} · vandaag voorbij`, cost: "" };
    case "unpriced": return { text: `${at} · prijs nog onbekend`, cost: "" };
    case "outside": return { text: `${at} · buiten je voorwaarden`, cost: "" };
    case "not_used": return { text: `niet op ${weekdayName(day)}`, cost: "" };
    case "none": return { text: `geen vaste tijd op ${weekdayName(day)}`, cost: "" };
    default: return { text: "nog geen patroon", cost: "" };
  }
}

/**
 * Prices of a day not (all) known yet, in words; "" when they are. Shared by
 * the tile and Adviezen, so both say the same.
 */
export function dayPriceNote(res, day) {
  const p = res?.week?.find((x) => x.day === day);
  if (p?.forecast) return "Voorlopig · RuneFlow, voorspelde uurprijzen. Controleer opnieuw na publicatie.";
  if (p) return !p.known ? "Geen contractprijzen beschikbaar." : p.known < p.total ? "Onvolledige prijzen. Alleen uitvoerbare vensters vóór het eerste ontbrekende tarief tellen mee." : "";
  if (!res?.prices_known_to) return "";
  const known = Date.parse(res.prices_known_to);
  const tz = res.timezone || "Europe/Amsterdam";
  const today = dayKey(res.now || Date.now(), tz);
  const start = (key) => Date.parse(zonedISO(key, "00:00", tz));
  if (known >= start(nextDay(day))) return "";
  const which = day === today ? "vandaag" : day === nextDay(today) ? "morgen" : day;
  if (known <= start(day) || (day === today && known <= Date.parse(res.now))) {
    return `De prijzen voor ${which} zijn nog niet bekend${which === "morgen" ? " (meestal na 13:00)" : ""}. Zonder prijzen noemen we geen tijd of kosten.`;
  }
  return `De prijzen voor ${which} zijn bekend tot ${clockText(res.prices_known_to, tz, day)}; runs die later eindigen tellen nog niet mee.`;
}

/** Why there is no advice for an appliance that has none (its status). */
function withoutAdvice(pa, a) {
  switch (pa?.status) {
    case "no_shift":
      return { kind: "no_shift", conclusion: "Geen verschuifadvies", reason: pa.reason || "" };
    case "not_shiftable":
      return { kind: "not_shiftable", conclusion: "Verschuiven staat uit", reason: pa.reason || "" };
    case "device_missing":
      return { kind: "missing", conclusion: "Meter ontbreekt", reason: pa.reason || "" };
    case undefined:
    case "insufficient_data": {
      if (!pa && a?.status !== "learning" && a?.status !== "relearning") return { kind: "none", conclusion: "Nog geen advies", reason: "" };
      const learning = a?.status === "learning" || a?.status === "relearning";
      const progress = a?.status === "relearning" ? STATUS.relearning.text : learning ? progressText(a.progress, a) : "";
      return { kind: "learning", conclusion: learning ? "Profiel in opbouw" : "Te weinig gegevens",
        reason: progress ? `${progress[0].toUpperCase()}${progress.slice(1)}.` : pa.reason || "" };
    }
    default:
      return { kind: "none", conclusion: "Geen advies", reason: pa?.reason || "" };
  }
}

/**
 * The outcome of one appliance on one day: pa is its profile advice, d its
 * day (null when the answer has none), a the appliance of GET
 * /api/appliances (may be null). ctx: { tz, now, current, importOnly }.
 * Every decision comes from the gateway (shift_advised, provisional_shift,
 * provisional, conditional, usual.state); this only chooses the words.
 * kind: shift (a shift is advised), provisional_shift (the gateway found a
 * shift that holds in every scenario within the known prices, while later
 * prices may still change it: shown, labelled voorlopig, never notified),
 * keep (the usual start is the advice, or without a usual start no moment
 * is clearly cheaper), passed (today's usual start has passed),
 * usual_outside and usual_unpriced (the usual start cannot be compared
 * that day), scenario, provisional, not_used, no_prices, no_run, stale (the
 * advice or the moment it compares with has begun: refreshed, not offered),
 * not_shiftable (only the usual time), and for an appliance without an
 * advice learning, no_shift, missing or none. tone: good, ok, warn, muted or
 * stale. usual is the learned or manual pattern of the day; reference the
 * earliest possible run, only ever shown as a comparison, never as a start
 * advice; advised the start that is actually advised. short is the reason
 * in a few words for the tile, reason the whole one; hint a cheaper moment
 * that is not firm.
 */
export function dayOutcome(pa, d, a, ctx) {
  const { tz, now, current, importOnly } = ctx;
  const day = d?.day || "";
  const name = pa?.profile?.name || a?.name || "Apparaat";
  const id = pa?.profile?.id || pa?.appliance?.id || a?.id || "";
  const out = {
    id, name, type: a?.type || pa?.appliance?.type || "", kind: "none", tone: "muted", conclusion: "",
    usual: { text: "", cost: "" }, reference: { label: "", text: "", cost: "" }, advised: { label: "Advies", text: "", cost: "" },
    duration: "", saving: "", reason: "", short: "", extra: "", hint: "", origin: originText(pa, d), chip: confidenceChip(pa, a),
  };
  if (pa?.status === "not_shiftable") {
    // no advice, but the pattern stays visible: the usual time of the day, priced when the gateway could
    const usual = current && d ? usualOfDay(d, tz) : { text: "", cost: "" };
    return { ...out, ...withoutAdvice(pa, a), usual, short: "Je gebruikelijke tijd, ter informatie; geen advies",
      reason: `Verschuiven staat uit voor dit apparaat, dus geen advies.${usual.text ? " Je gebruikelijke tijd staat er alleen ter informatie bij." : ""}` };
  }
  if (!pa || pa.status !== "ok") return { ...out, ...withoutAdvice(pa, a) };
  out.usual = usualOfDay(d, tz);
  const stale = (reason) => ({ ...out, kind: "stale", tone: "stale", usual: { ...out.usual, cost: "" }, short: "Advies wordt ververst", reason });
  if (!current) return { ...stale("Het advies wordt ververst; een verouderd venster tonen we niet."), conclusion: "Niet actueel" };
  if (!d) return { ...out, conclusion: "Geen advies voor deze dag" };
  const u = d.usual;
  const passed = u?.state === "passed";
  if (u?.state === "not_used") {
    // the gateway says whether the cheapest run may be named (run_anyway); a begun window never is
    const firm = d.run_anyway && d.best && Date.parse(d.best.start) > now;
    return { ...out, kind: "not_used", conclusion: `Normaal niet op ${weekdayName(day)}`, short: "Op deze dag normaal niet gebruikt",
      reason: "Volgens je gebruikspatroon draait dit apparaat op deze dag niet; we raden niet aan het aan te zetten.",
      extra: firm ? `Gebruik je het toch, dan is ${span(d.best, tz, day)} het goedkoopst (${eur.format(d.best.eur)}).` : "" };
  }
  if (!d.best) {
    if (d.reason === "not_decided") {
      return { ...out, kind: "no_prices", tone: "warn", conclusion: "Prijzen nog niet bekend", short: "Nog onvoldoende prijzen bekend",
        reason: "Zonder prijzen noemen we geen tijd of kosten; het advies volgt zodra ze bekend zijn." };
    }
    return { ...out, kind: "no_run", conclusion: passed ? "Vandaag niet meer" : "Geen moment past",
      short: passed ? "Vandaag past geen run meer" : "Geen run past binnen je voorwaarden",
      reason: passed ? "Je gebruikelijke tijd is voorbij en vandaag past geen run meer binnen je voorwaarden."
        : "Geen run past op deze dag binnen de beschikbaarheid, stille uren en deadline." };
  }
  const ref = d.reference || d.best;
  if (Date.parse(d.best.start) <= now || Date.parse(ref.start) <= now) {
    // the advice or the moment it compares with has begun: never offered, and no saving against a time that cannot be run
    const begun = Date.parse(d.best.start) <= now ? d.best : ref;
    return { ...stale(`Het venster ${span(begun, tz, day)} is al begonnen of voorbij; tegenover een tijd die niet meer kan noemen we geen besparing. Het advies wordt ververst.`),
      conclusion: "Venster al begonnen" };
  }
  const netted = (w) => (w?.netted ? " Een deel van de energie wordt gesaldeerd." : "");
  const earliest = d.reference_kind !== "usual";
  const refWords = earliest ? `direct starten om ${clockText(ref.start, tz, day)}` : "je gebruikelijke start";
  const comparison = earliest ? { label: "Vroegst", text: `${span(ref, tz, day)} · ter vergelijking`, cost: eur.format(ref.eur) } : out.reference;
  const direction = Date.parse(d.best.start) > Date.parse(ref.start) ? "Later" : "Eerder";
  if (d.shift_advised || d.provisional_shift) {
    const shifted = { ...out, reference: comparison, advised: { label: "Advies", text: span(d.best, tz, day), cost: eur.format(d.best.eur) },
      duration: runLengthText(pa.profile?.duration_min, d.best), saving: eur.format(d.saving_eur) };
    const vs = `${savingText(d)} minder dan ${refWords}${earliest ? ` (${eur.format(ref.eur)})` : ""}`;
    if (d.shift_advised) {
      return { ...shifted, kind: "shift", tone: "good", conclusion: `${eur.format(d.saving_eur)} goedkoper`,
        short: `${direction} starten is goedkoper door lagere stroomprijzen`,
        reason: `${passed ? "Je gebruikelijke tijd is vandaag voorbij. " : ""}Het goedkoopste moment binnen je voorwaarden: ${vs}.${netted(d.best)}` };
    }
    if (d.forecast) return { ...shifted, kind: "provisional_shift", tone: "warn", conclusion: "Voorlopig · mogelijk " + shifted.saving + " goedkoper",
      short: "Gebaseerd op voorspelde uurprijzen", reason: "Naar verwachting " + vs + ". Controleer de definitieve prijs voor je start." };
    return { ...shifted, kind: "provisional_shift", tone: "warn", conclusion: `Voorlopig ${eur.format(d.saving_eur)} goedkoper`,
      short: "Goedkoper met de bekende prijzen; kan nog goedkoper worden",
      reason: `Het goedkoopste moment met de prijzen die al bekend zijn: ${vs}, in elk scenario. Het kan nog goedkoper worden zodra alle prijzen van deze dag bekend zijn; tot dan is het voorlopig en komt er geen melding.${netted(d.best)}` };
  }
  // no shift: with a usual start that start is the advice; without one the earliest run is only a comparison
  const base = { ...out, duration: runLengthText(pa.profile?.duration_min, ref),
    ...(earliest ? { reference: passed ? { ...comparison, label: "Nog mogelijk", text: span(ref, tz, day) } : comparison }
      : { advised: { label: "Advies", text: span(ref, tz, day), cost: eur.format(ref.eur) } }) };
  // a cheaper run the gateway does not advise: named as a possibility, never as the advice
  const cheaper = !!d.reference && CANDIDATE.has(d.why);
  const maybe = cheaper ? `Mogelijk goedkoper om ${clockText(d.best.start, tz, day)} (${eur.format(d.best.eur)}), nog niet zeker.` : "";
  if (u?.state === "outside" || u?.state === "unpriced") {
    const at = clockText(u.start, tz, day);
    return u.state === "outside"
      ? { ...base, kind: "usual_outside", tone: "warn", conclusion: "Gebruikelijke tijd valt buiten je voorwaarden", hint: maybe,
        short: "Je gebruikelijke tijd past niet binnen je voorwaarden",
        reason: `Je gebruikelijke start (${at}) past niet binnen je tijdvensters, stille uren of deadline. Vroegst mogelijk is ${clockText(ref.start, tz, day)} (${eur.format(ref.eur)}), alleen ter vergelijking.${maybe ? ` ${maybe}` : ""}${netted(ref)}` }
      : { ...base, kind: "usual_unpriced", tone: "warn", conclusion: "Prijs gebruikelijke tijd nog onbekend", hint: maybe,
        short: "Nog onvoldoende prijzen bekend voor je gebruikelijke tijd",
        reason: `Voor je gebruikelijke start (${at}) zijn nog niet alle prijzen bekend, dus die vergelijken we nog niet. Vroegst mogelijk met bekende prijzen is ${clockText(ref.start, tz, day)} (${eur.format(ref.eur)}), alleen ter vergelijking.${maybe ? ` ${maybe}` : ""}${netted(ref)}` };
  }
  if (d.conditional) {
    return { ...base, kind: "scenario", tone: "warn", conclusion: "Scenario, nog geen zeker advies", hint: maybe,
      short: "Hangt af van teruglevering; nog geen zeker advies",
      reason: `${conditionalWhy(importOnly)}, dus geen verschuiving.${netted(ref)}` };
  }
  if (d.forecast) return { ...base, kind: "provisional", tone: "warn", conclusion: "Voorlopig", short: "Voorspelde uurprijzen", reason: "Geen overtuigend voordeel op basis van de prijsverwachting." };
  if (d.provisional) {
    return { ...base, kind: "provisional", tone: "warn", conclusion: "Voorlopig", hint: maybe, short: "Nog onvoldoende prijzen bekend",
      reason: `${maybe ? `${maybe} ` : ""}Nog niet alle prijzen voor andere runs van deze dag zijn bekend; het advies kan nog veranderen.${netted(ref)}` };
  }
  // the gateway's verdict (why) in words; the amounts are only quoted
  let why, short;
  if (cheaper) {
    const other = `Een ander moment (${clockText(d.best.start, tz, day)}, ${eur.format(d.best.eur)}) scheelt ca. ${eur.format(d.saving_eur)}`;
    const unsure = DECISIVE[d.decisive] || "";
    if (d.why === "below_threshold") {
      why = `${other}${isNum(pa.min_saving_eur) ? `, minder dan je drempel van ${eur.format(pa.min_saving_eur)}` : ", minder dan je drempel"}: niet verschuiven.`;
      short = "Het alternatief bespaart minder dan je drempel";
    } else if (d.why === "incomplete") {
      why = `${other}, maar niet elk scenario (energie, duur, verloop) kon worden doorgerekend: niet verschuiven.`;
      short = "Besparing niet in elk scenario bekend";
    } else {
      why = `${other}, maar niet in elk scenario${unsure ? `; de onzekerheid in ${unsure} geeft de doorslag` : ""}: niet verschuiven.`;
      short = unsure ? `Besparing te onzeker door ${unsure}` : "Besparing niet in elk scenario zeker";
    }
  } else if (earliest) {
    why = "Er is geen vaste gebruikelijke tijd; geen moment is duidelijk goedkoper dan direct starten. Het vroegste moment is alleen ter vergelijking, geen startadvies.";
    short = "Geen moment duidelijk goedkoper";
  } else {
    why = "Je gebruikelijke tijd is al het goedkoopst.";
    short = why.slice(0, -1);
  }
  if (passed) {
    return { ...base, kind: "passed", tone: "muted", conclusion: "Gebruikelijke tijd voorbij", short: "Je gebruikelijke tijd is vandaag voorbij",
      reason: `Je gebruikelijke tijd is vandaag voorbij. Draai je het vandaag nog, dan kan dat vanaf ${clockText(ref.start, tz, day)}. ${why}${netted(ref)}` };
  }
  return { ...base, kind: "keep", tone: "ok", conclusion: earliest ? "Geen duidelijk goedkoper moment" : "Geen verschuiving nodig", short,
    reason: `${why}${netted(ref)}` };
}

/**
 * The outcomes of every tracked appliance on one day, in the order of the
 * advice, with appliances the advice does not list yet at the end (still
 * being set up). res: the answer; appliances: GET /api/appliances.
 */
export function dayOutcomes(res, appliances, day, ctx) {
  const list = appliances?.appliances || [];
  const byId = new Map(list.map((a) => [a.id, a]));
  const seen = new Set();
  const out = [];
  for (const pa of res?.profiles || []) {
    const id = pa.profile?.id || pa.appliance?.id;
    seen.add(id);
    out.push(dayOutcome(pa, (pa.days || []).find((d) => d.day === day) || null, byId.get(id) || null, ctx));
  }
  for (const a of list) if (!seen.has(a.id)) out.push(dayOutcome(null, null, a, ctx));
  return out;
}
