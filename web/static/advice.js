// Energieadvies (#/advies, #143 and #174): when to run an appliance at the
// cheapest price, what the gateway learned about each appliance, and the
// assumptions. The gateway computes everything (GET /api/advice, the learning
// in internal/appliance); this module shows it and prices nothing itself.
// The screen is a master-detail like Instellingen: Adviezen (#/advies, on a
// phone #/advies/adviezen), Apparaten en profielen (#/advies/apparaten…, in
// appliances.js) and Instellingen (#/advies/instellingen). The dashboard tile
// is here too. Tile and screens share one feed (advicefeed.js) and draw the
// same outcome per appliance and day (adviceoutcome.js, #191). The text the
// user reads is built by pure functions, so the tests check exactly that
// text.
import { h, api, clockOf, clockText, dayKey, onOffSwitch, sentences } from "./util.js";
import { forecastSource, sharedAdviceFeed, createAdviceSettings, isCurrent, refreshNotice, conditionalWhy } from "./advicefeed.js";
import { track } from "./unsaved.js";
import {
  renderAppliances, applianceApi, ROUTE as APPLIANCES, DEFAULT_TZ, typeInfo, chip,
  progressText, summaryLine, STATUS, WEEKDAYS, MAX_MIN_SAVING_EUR,
} from "./appliances.js";
import { iconSpan } from "./icons.js";
import { renderZones, zonesCard, comfortCard, comfortView, table } from "./climate.js";
import { climateSection, tileLines as climateTileLines } from "./climateadvice.js";
import {
  span, nextDay, savingText, rangeText, runLengthText, confidenceChip, DECISIVE, dayOutcome, dayOutcomes, dayPriceNote, weekdayName,
} from "./adviceoutcome.js";

export { span, savingText, runLengthText, confidenceChip, dayOutcome, dayOutcomes, dayPriceNote } from "./adviceoutcome.js";

export { offsetAt, dayKey, clockText } from "./util.js";

const ROUTE = "#/advies";
const eur = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const eur3 = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 3, maximumFractionDigits: 3 });
const num = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 0, maximumFractionDigits: 2 });
const num2 = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
const pct = (v) => `${Math.round(v * 100)}%`;
const isNum = (v) => typeof v === "number" && Number.isFinite(v);
const QUARTER_MS = 15 * 60 * 1000;
const ISO_WEEKDAY = { Mon: 1, Tue: 2, Wed: 3, Thu: 4, Fri: 5, Sat: 6, Sun: 7 }; // the automation's time window counts 1..7 from Monday

const VERDICT = { warmtepomp: "Warmtepomp is goedkoper", gas: "Gas is goedkoper", gelijk: "Gas en warmtepomp kosten evenveel" };
const REASON = {
  no_feasible: "Geen run past op deze dag binnen de beschikbaarheid, stille uren en deadline.",
  not_decided: "Nog geen zekere prijs voor een run op deze dag.",
};
const HEATING_WHY = {
  no_assumptions: "Vul onder Instellingen je aannames in (gasenergie-inhoud, ketelrendement, COP) om gas en een warmtepomp te vergelijken.",
  no_prices: "Niet voor elk kwartier van de gasdag zijn gas- en stroomprijzen bekend, dus geen vergelijking.",
};
// the user's verdicts on an advice (POST /api/advice/feedback)
const VERDICTS = [["relevant", "Relevant"], ["not_relevant", "Niet relevant"], ["planned", "Gepland"], ["done", "Uitgevoerd"]];
const VERDICT_SAID = { relevant: "relevant", not_relevant: "niet relevant", planned: "gepland", done: "uitgevoerd" };
const given = new Map(); // "id|day" -> the verdict given in this session (the gateway keeps the last one)

/** The label of a day: "Vandaag", or the date. */
export function dayLabel(day, tz) {
  const d = new Date(`${day}T12:00:00Z`);
  return day === dayKey(Date.now(), tz)
    ? "Vandaag"
    : new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz }).format(d);
}

export { isCurrent }; // shared with Klimaatadvies (advicefeed.js)

/**
 * One line of advice for one day of one profile. tone: good (a shift is advised,
 * final), provisional (not final yet), conditional (rests on export not known),
 * stale (the advice is out of date), muted. A window that already started is not
 * offered.
 */
/**
 * Why a cost is a scenario (d.conditional). Without the import-only statement:
 * the feed-in after the run is not known. With it, only one thing can leave a
 * cost open: this year's netting position, when part of the year was not
 * measured and export was measured that could still be netted.
 */
export { conditionalWhy }; // shared with Klimaatadvies (advicefeed.js)

export function dayLine(d, tz, today, ctx = { now: Date.now(), current: true }) {
  const label = dayLabel(d.day, tz);
  if (!ctx.current) return { label, tone: "stale", text: "Verouderd advies: ververs het advies voordat je een venster gebruikt." };
  if (!d.best) return { label, tone: "muted", text: REASON[d.reason] || "Geen haalbaar venster." };
  if (Date.parse(d.best.start) <= ctx.now) return { label, tone: "muted", text: `Het venster ${span(d.best, tz, today)} is al begonnen of voorbij.` };
  const netted = d.best.netted ? " Een deel van de energie wordt gesaldeerd." : "";
  if (d.conditional) {
    const cmp = d.reference
      ? ` Tegenover ${eur.format(d.reference.eur)} voor ${refWords(d)} (om ${clockText(d.reference.start, tz, today)}): ${eur.format(d.saving_eur)} verschil.`
      : "";
    return {
      label, tone: "conditional",
      text: `Scenario, geen zeker advies: goedkoopste venster ${span(d.best, tz, today)} (${eur.format(d.best.eur)} voor de run).${cmp} ${conditionalWhy(ctx.importOnly)}, dus geen verschuiving.${netted}`,
    };
  }
  if (d.provisional) {
    return {
      label, tone: "provisional",
      text: `Voorlopig: goedkoopste venster ${span(d.best, tz, today)} (${eur.format(d.best.eur)} voor de run). Nog niet alle prijzen voor andere runs van deze dag zijn bekend; het advies kan nog veranderen.${netted}`,
    };
  }
  if (!d.shift_advised) {
    const why = d.decisive && DECISIVE[d.decisive] ? ` Geen stellig advies: de onzekerheid in ${DECISIVE[d.decisive]} gaf de doorslag.` : "";
    return { label, tone: "muted", text: `Goedkoopste venster ${span(d.best, tz, today)} bespaart te weinig om te verschuiven.${why}${netted}` };
  }
  return {
    label, tone: "good",
    text: d.reference
      ? `Start om ${clockText(d.best.start, tz, today)}: ${eur.format(d.best.eur)} voor de run, ${eur.format(d.saving_eur)} minder dan ${refWords(d)} (om ${clockText(d.reference.start, tz, today)}).${netted}`
      : `Start om ${clockText(d.best.start, tz, today)}: ${eur.format(d.best.eur)} voor de run.${netted}`,
  };
}

/** What the reference start is, in words. */
const refWords = (d) => (d.reference_kind === "usual" ? "je gebruikelijke start" : "direct starten");

/** The uncertainty of an advice in words (R5): the range, what decided, or that a value is an assumption. */
export function uncertaintyText(pa, d) {
  const out = [];
  const e = pa.energy || {};
  if (e.kind === "manual" && isNum(e.kwh_per_run)) out.push(`Handmatig profiel: ${num.format(e.kwh_per_run)} kWh is een aanname, niet gemeten.`);
  if (e.kind === "default") out.push("Standaardwaarde: een typische bandbreedte voor dit soort apparaat, geen meting.");
  const range = rangeText(d?.saving_range);
  if (range) {
    const n = isNum(d.scenarios) && d.scenarios > 1 ? ` over ${d.scenarios} scenario's (energie, duur en verloop)` : "";
    out.push(`Besparing ${range}${n}.`);
  }
  // a scenario or a provisional price has its own reason in the advice line
  if (d && !d.shift_advised && !d.conditional && !d.provisional && d.best && d.decisive && DECISIVE[d.decisive]) out.push(`De onzekerheid in ${DECISIVE[d.decisive]} gaf de doorslag: geen stellig advies.`);
  return out.join(" ");
}

/** When the appliance usually runs: the learned usual start, else the reference the advice compares with. */
export function usualLine(pa, d, tz, today) {
  const u = pa.usual;
  if (u?.start && u?.end) {
    const day = isNum(u.weekday) && WEEKDAYS[u.weekday] ? `${WEEKDAYS[u.weekday]} ` : "";
    const often = isNum(u.count) && isNum(u.of) && u.of > 0 ? `meestal; ${u.count} van ${u.of} keer` : "meestal";
    return `${day}${u.start}–${u.end} (${often})`;
  }
  const ref = d?.reference ? ` — ter vergelijking: direct starten om ${clockText(d.reference.start, tz, today)}` : "";
  return `geen patroon bekend${ref}`;
}

/**
 * The pattern of a profile on a day: the most usual moment of the week
 * (usualLine) and, when it differs, the usual start on the chosen weekday,
 * which is what Gebruikelijk shows.
 */
export function patternText(pa, d, tz, today) {
  const week = usualLine(pa, d, tz, today);
  if (!pa.usual || !d?.usual?.start || !d.day) return week;
  return `${week}: het vaakste moment van de week. Op ${weekdayName(d.day)} start je meestal rond ${clockText(d.usual.start, tz, d.day)}.`;
}

/** Where the energy of a profile comes from: the measurements, or the value entered. */
export function energyText(pa, tz, today) {
  const e = pa.energy || {};
  if (pa.status !== "ok") return pa.reason || "Geen advies.";
  if (!isNum(e.kwh_per_run)) return "Energie per run onbekend.";
  if (e.kind === "measured") {
    const est = e.estimate;
    if (est && isNum(est.runs) && isNum(est.coverage)) {
      return `${num.format(e.kwh_per_run)} kWh per run, de mediaan van ${est.runs} gemeten runs van ${e.device_name} (${est.run_minutes} min, ${pct(est.coverage)} van de kwartieren gemeten, ${clockText(est.measured_from, tz, today)} tot ${clockText(est.measured_to, tz, today)}). Een schatting uit het verleden, geen belofte.`;
    }
    return `${num.format(e.kwh_per_run)} kWh per run, geleerd uit de metingen${e.device_name ? ` van ${e.device_name}` : ""}. Een schatting uit het verleden, geen belofte.`;
  }
  if (e.kind === "default") return `${num.format(e.kwh_per_run)} kWh per run: een typische waarde (standaard geschat), geen meting.`;
  return `${num.format(e.kwh_per_run)} kWh per run (ingevoerd).`;
}

/** The price source of a profile: contracts, market, coverage, basis. */
export function priceText(price, tz, today) {
  const contracts = price.contracts?.length ? price.contracts.join(", ") : "geen contract";
  const coverage = `${price.known_quarters} van ${price.total_quarters} kwartieren bekend`;
  const until = price.known_quarters < price.total_quarters ? `, tot ${clockText(price.known_to, tz, today)}` : "";
  return `Prijzen: ${contracts}; markt ${price.market}; ${coverage}${until}. Basis: ${price.basis}, zonder vaste kosten.`;
}

/** When the advice is from, until when it is valid, and until when the prices are known. */
export function freshnessText(res, tz, today) {
  const at = clockOf(res.now, tz);
  if (res.week?.length) return "Advies van " + at + ", geldig tot " + clockText(res.valid_until, tz, today) + ". Bedragen per kWh zijn inclusief btw, opslag en belasting.";
  const known = res.prices_known_to
    ? `Prijzen zijn bekend tot ${clockText(res.prices_known_to, tz, today)}; runs die later eindigen worden niet vergeleken.`
    : "Alle prijzen tot de horizon zijn bekend.";
  return `Advies van ${at}, geldig tot ${clockText(res.valid_until, tz, today)}. ${known}`;
}

/** Gas versus heat pump: the text lines, or the reason there is no comparison. */
export function heatingText(res, tz, today) {
  const period = `gasdag ${clockText(res.heating_from, tz, today)} tot ${clockText(res.heating_to, tz, today)}`;
  if (res.heating_status !== "ok" || !res.heating) {
    return { ok: false, text: HEATING_WHY[res.heating_status] || "Geen vergelijking beschikbaar.", period };
  }
  const hz = res.heating;
  return {
    ok: true,
    verdict: `${hz.forecast ? "Voorlopig · " : ""}${VERDICT[hz.verdict]}.`,
    text: `Een scenario bij een gelijkmatige warmtevraag over de ${period}, geen actueel advies: het hangt af van hoeveel warmte je werkelijk nodig hebt en wanneer.`,
    gas: eur3.format(hz.gas_eur_per_useful_kwh),
    pump: eur3.format(hz.pump_eur_per_useful_kwh),
    breakevenElec: `${eur3.format(hz.breakeven_elec_eur)} per kWh`,
    breakevenCOP: hz.breakeven_cop == null ? "n.v.t. bij deze prijzen" : num.format(hz.breakeven_cop),
    assumptions: `Aannames: ${num.format(hz.assumptions.gas_kwh_per_m3)} kWh/m³, ketelrendement ${pct(hz.assumptions.boiler_efficiency)}, COP ${num.format(hz.assumptions.cop)}. Gasprijs ${eur.format(hz.prices.gas_eur_per_m3)}/m³, stroom gemiddeld ${eur3.format(hz.prices.elec_eur_per_kwh)}/kWh over dezelfde periode.`,
    cases: (hz.cases || []).map((c) => `${c.label} (COP ${num.format(c.cop)}, ketel ${pct(c.boiler_efficiency)}): ${VERDICT[c.verdict]}`),
    notes: [
      ...(hz.contract_switch ? ["Er is een contractwissel in de gasdag: gas en stroom zijn over die hele dag gemiddeld."] : []),
      "Het gebruik van de stroom van de warmtepomp valt ook onder de saldering van dit jaar; dat is hier niet meegerekend.",
    ],
  };
}

/** The assumption the costs rest on, in words. */
export function assumptionText(res) {
  return res.import_only
    ? "Aanname: de meter neemt alleen stroom van het net af (geen eigen opwek of opslag)."
    : "Aanname: niet ingevuld. Zonder die aanname is elke kostprijs een scenario, ook als er geen teruglevering is.";
}

// ---------- the dashboard tile ----------

const TILE_ROWS = 4; // more appliances than this fold into "Nog N apparaten"
// the tone of a conclusion as a chip (the text says it, the colour only helps)
const CONCLUSION_TONE = { good: "ok", ok: "ok", warn: "warn", muted: "muted", stale: "muted" };

/** Share the local day labels between the dashboard and the full advice. */
const dayButton = (day, today, tz) => day === today ? "Vandaag" : day === nextDay(today) ? "Morgen"
  : day === nextDay(nextDay(today)) ? "Overmorgen" : dayLabel(day, tz);

/**
 * What the tile shows: { state, title, sub, rows, notes, add, days, day,
 * dayNote }. state: loading, error, A1 (no appliances), stale, or advice:
 * then rows holds the outcome of every tracked appliance on day (#191),
 * also when none needs a shift, and days lists the available local dates.
 * Every text is a string, never null, undefined or NaN. input: the
 * feed state ({result, appliances, error}), now, device(id), the live view
 * of a meter (for an offline note), and the day the user chose.
 */
export function tileModel({ result, appliances, error }, now = Date.now(), device = () => null, chosen = null) {
  const empty = { title: "", sub: "", rows: [], notes: [], add: false, days: [], day: "", dayNote: "" };
  if (!result && !appliances) {
    return error ? { ...empty, state: "error", title: "Energieadvies niet beschikbaar", sub: `Niet geladen (${error}).` }
      : { ...empty, state: "loading", title: "Energieadvies", sub: "Laden…" };
  }
  const list = appliances?.appliances || [];
  if (appliances && !list.length) {
    return { ...empty, state: "A1", add: true, title: "Nog geen persoonlijk energieadvies",
      sub: "Voeg een apparaat toe. Met een eigen meter leert de app zelf wanneer en hoeveel het verbruikt." };
  }
  const tz = result?.timezone || DEFAULT_TZ;
  const today = dayKey(result?.now || now, tz);
  const notes = [];
  for (const a of list) {
    const d = a.source ? device(a.source.device_id) : null;
    if (d?.status !== "offline") continue;
    const what = d.kind === "socket" ? "de stekker" : "de meter";
    notes.push(d.last_seen
      ? `${a.name}: geen metingen sinds ${clockText(d.last_seen, tz, today)} — ${what} is offline.`
      : `${a.name}: ${what} is offline.`);
  }
  if (!result) return { ...empty, notes, state: "error", title: "Energieadvies niet beschikbaar", sub: error ? `Niet geladen (${error}).` : "Laden…" };
  const current = isCurrent(result, now, error);
  if (!current) {
    return { ...empty, notes, state: "stale", title: "Advies niet actueel",
      sub: error ? `Niet bijgewerkt (${error}). Een verouderd venster tonen we niet.` : "Het advies wordt ververst. Een verouderd venster tonen we niet." };
  }
  const days = adviceDays(result, today);
  const day = days.includes(chosen) ? chosen : days[0];
  const rows = dayOutcomes(result, appliances, day, { tz, now, current, importOnly: !!result.import_only });
  return { ...empty, notes, state: "advice", rows, day, dayNote: dayPriceNote(result, day),
    days: days.map((x) => ({ day: x, label: dayButton(x, today, tz) })) };
}

/** The times of one outcome: the usual and the advised moment with their costs, as label, time and cost. */
export function timeRows(o) {
  const rows = [];
  if (o.usual.text) rows.push(["Gebruikelijk", o.usual.text, ["shift", "provisional_shift", "not_shiftable"].includes(o.kind) ? o.usual.cost : ""]);
  if (o.reference.text) rows.push([o.reference.label, o.reference.text, o.reference.cost]);
  if (o.advised.text) rows.push([o.advised.label, o.advised.text, o.advised.cost]);
  return rows;
}

/** One appliance on the tile: name and conclusion, the times with costs, and where the figures come from. */
function tileRow(o) {
  const times = timeRows(o);
  const facts = [o.chip[0], o.origin, o.duration].filter(Boolean).join(" · ");
  return h("li", { class: "advice-row", "data-kind": o.kind },
    h("div", { class: "advice-row-head" }, h("b", {}, o.name),
      o.kind === "shift" ? h("span", { class: "advice-row-save" }, o.conclusion) : chip(o.conclusion, CONCLUSION_TONE[o.tone] || "muted")),
    times.length ? h("div", { class: "advice-times" }, ...times.flatMap(([k, v, c]) => [
      h("span", { class: "advice-times-k" }, k), h("span", { class: "advice-times-v" }, v), h("span", { class: "advice-times-c" }, c)])) : null,
    h("div", { class: "advice-why" }, times.length && o.short ? o.short : o.reason),
    o.hint ? h("div", { class: "hint" }, o.hint) : null,
    facts ? h("div", { class: "hint" }, facts) : null);
}

/**
 * The tile's content for a model: no null or undefined ever reaches the DOM,
 * and the link has its own line. choose(day) switches between visible days (null: no switch).
 */
export function tileContent(m, choose = null) {
  const head = h("div", { class: "label secondary" }, h("span", {}, "Energieadvies"));
  if (m.days?.length > 1 && choose) {
    head.append(h("div", { class: "segmented", role: "group", "aria-label": "Dag" },
      ...m.days.map((x) => h("button", { type: "button", "aria-pressed": String(x.day === m.day), onclick: () => choose(x.day) }, x.label))));
  }
  const out = [head];
  if (m.rows?.length) {
    if (m.dayNote) out.push(h("p", { class: "hint" }, m.dayNote));
    out.push(h("ul", { class: "advice-rows" }, ...m.rows.slice(0, TILE_ROWS).map(tileRow)));
    const rest = m.rows.slice(TILE_ROWS);
    if (rest.length) {
      out.push(h("details", { class: "advice-more" }, h("summary", {}, `Nog ${rest.length} ${rest.length === 1 ? "apparaat" : "apparaten"}`),
        h("ul", { class: "advice-rows" }, ...rest.map(tileRow))));
    }
  } else {
    if (m.title) out.push(h("p", { class: "advice-tile-title" }, h("b", {}, m.title)));
    if (m.sub) out.push(h("p", { class: "sub" }, m.sub));
  }
  for (const n of m.notes) out.push(h("p", { class: "advice-note" }, n));
  // the climate zones (#181): an advice or prognosis per zone, a note while they learn or the forecast is stale
  const climate = m.climate || { lines: [], notes: [] };
  if (climate.lines.length) {
    out.push(h("ul", { class: "advice-tile-lines" }, ...climate.lines.map((l) => h("li", {},
      h("b", {}, l.name), ` · ${l.text}`, l.hint ? h("div", { class: "hint" }, l.hint) : null))));
  }
  for (const n of climate.notes) out.push(h("p", { class: "advice-note" }, n));
  out.push(h("div", { class: "advice-tile-acts" },
    m.add ? h("a", { class: "btn primary", href: `${APPLIANCES}/nieuw` }, "Apparaat toevoegen") : null,
    h("a", { class: "btn-link", href: ROUTE }, "Details en instellingen")));
  return out.filter(Boolean);
}

/** The dashboard tile (opt-in): sharing the feed with the screens of #/advies. opts.device(id): the live view of a meter. */
export function adviceTile(opts = {}) {
  return {
    key: "advice", label: "Energieadvies", size: "m",
    make() {
      const node = h("div", { class: "card tile advice-tile" });
      const feed = sharedAdviceFeed(api);
      let last = null;
      let day = null; // the day the user chose; null: today
      const draw = () => {
        if (!last) return;
        const now = Date.now();
        const m = tileModel(last, now, opts.device, day);
        // a stale answer shows no climate lines either (the same rule as the appliances)
        if (last.result && isCurrent(last.result, now, last.error)) m.climate = climateTileLines(last.result, now);
        const open = node.querySelector(".advice-more")?.open;
        node.replaceChildren(...tileContent(m, (x) => { day = x; draw(); node.querySelector('.segmented button[aria-pressed="true"]')?.focus(); }));
        if (open) { const more = node.querySelector(".advice-more"); if (more) more.open = true; }
      };
      const unsubscribe = feed.subscribe((st) => { last = st; draw(); });
      // a window that passed or an advice past its validity is not offered when the page is shown again
      const onVisible = () => { if (document.visibilityState === "visible") { draw(); feed.refresh(); } };
      document.addEventListener("visibilitychange", onVisible);
      node.replaceChildren(...tileContent(tileModel({ result: null, appliances: null, error: null })));
      return { node, stop: () => { unsubscribe(); document.removeEventListener("visibilitychange", onVisible); } };
    },
  };
}

// ---------- Adviezen ----------

/** The draft automation for an advised start: switch the socket on at the start of the window (not saved). */
export function draftRule(name, deviceId, best, tz) {
  const from = clockOf(best.start, tz);
  const to = clockOf(new Date(Date.parse(best.start) + QUARTER_MS).toISOString(), tz);
  const weekday = ISO_WEEKDAY[new Intl.DateTimeFormat("en-US", { weekday: "short", timeZone: tz }).format(new Date(best.start))];
  return {
    kind: "automation", name: `${name}: starten om ${from}`, enabled: true, match: "all", for_s: 0,
    conditions: [{ device: "time", metric: "window", op: "=", value: 1, days: [weekday], from, to }],
    actions: [{ type: "switch", device: deviceId, on: true }], else_actions: [],
    hint: `Concept uit Energieadvies: de stekker van ${name} gaat aan op het advies (${from}). Een apparaat start daar alleen van als het klaarstaat en na stroomuitval doorgaat. Niets is opgeslagen; pas het aan en sla op als je dit wilt.`,
  };
}

function feedbackRow(pa, d, say) {
  const id = pa.profile?.id || pa.appliance?.id;
  const key = `${id}|${d.day}`;
  const buttons = VERDICTS.map(([verdict, text]) => h("button", { class: "btn", type: "button", "aria-pressed": String((given.get(key) ?? d.feedback) === verdict) }, text));
  buttons.forEach((b, i) => b.addEventListener("click", async () => {
    const verdict = VERDICTS[i][0];
    buttons.forEach((x) => { x.disabled = true; });
    try {
      await applianceApi().feedback({ appliance_id: id, day: d.day, verdict });
      given.set(key, verdict);
      buttons.forEach((x, j) => x.setAttribute("aria-pressed", String(j === i)));
      say(`Opgeslagen: ${VERDICT_SAID[verdict]}. Bedankt.`);
    } catch (e) {
      say(sentences("Niet opgeslagen", e.message));
    } finally {
      buttons.forEach((x) => { x.disabled = false; });
    }
  }));
  return h("div", { class: "row advice-feedback", role: "group", "aria-label": "Wat vind je van dit advies?" }, ...buttons);
}

function adviceCard(pa, d, appliance, ctx) {
  const { tz, today, types, devices } = ctx;
  const id = pa.profile?.id || pa.appliance?.id || "";
  // the same outcome as the tile (#191): the card adds the pattern, the uncertainty and the source
  const o = dayOutcome(pa, d, appliance, ctx);
  const good = o.kind === "shift";
  const [chipText, chipTone] = o.chip;
  const status = h("p", { class: "hint", role: "status" });
  const say = (text) => { status.textContent = text; };
  const rows = [];
  for (const [k, v, c] of timeRows(o)) rows.push([k, h("span", {}, h("b", {}, v), c ? ` · ${c}` : "")]);
  if (o.duration) rows.push(["Duur", o.duration]);
  if (good || o.kind === "provisional_shift") rows.push([d.forecast ? "Geschat voordeel" : "Besparing", `${savingText(d)}${isNum(pa.min_saving_eur) ? ` (drempel ${eur.format(pa.min_saving_eur)})` : ""}`]);
  rows.push(["Waarom", sentences(o.reason, o.extra)]);
  // the pattern stays visible when shifting is off (#191 SA R3)
  if (pa.status === "ok" || pa.status === "not_shiftable") rows.push(["Patroon", patternText(pa, d, tz, today)]);
  const unsure = pa.status === "ok" ? uncertaintyText(pa, d) : "";
  if (unsure) rows.push(["Onzekerheid", unsure]);
  const runs = pa.energy?.estimate?.runs;
  // a meter that has not given the energy yet says so, so the source never contradicts the origin
  const meterWord = pa.energy?.kind === "measured" ? "Gekoppelde meter" : "Gekoppelde meter (verbruik nog niet uit metingen)";
  const source = appliance?.source
    ? [meterWord, appliance.progress && isNum(appliance.progress.usable)
      ? `${appliance.progress.usable} bruikbare ${appliance.progress.unit === "dagen" ? "dagen" : "cycli"}`
      : isNum(runs) && runs > 0 ? `${runs} bruikbare ${runs === 1 ? "cyclus" : "cycli"}` : "",
      appliance.analysed_at ? `laatste analyse ${clockText(appliance.analysed_at, tz, today)}` : ""].filter(Boolean).join(" · ")
    : "Handmatig profiel, geen meter";
  rows.push(["Bron", [source, o.origin].filter(Boolean).join(" · ")]);
  const meter = appliance?.source ? devices.get(appliance.source.device_id) : null;
  const acts = [h("a", { class: "btn", href: `${APPLIANCES}/${encodeURIComponent(id)}` }, "Details")];
  if (good && meter?.can_switch) {
    acts.push(h("button", { class: "btn", type: "button", onclick: () => {
      const rule = draftRule(pa.profile?.name || appliance.name, meter.id, d.best, tz);
      import("./automations.js").then((m) => m.openDraft(rule)).catch((e) => say(e.message));
    } }, "Conceptautomatisering"));
  }
  return h("section", { class: "card advice-card", "data-kind": o.kind },
    iconSpan(typeInfo(types, appliance?.type || pa.appliance?.type).icon, "appl-icon"),
    h("div", { class: "advice-card-name" }, h("b", {}, o.name), " ", chip(chipText, chipTone), " ",
      good ? null : chip(o.conclusion, CONCLUSION_TONE[o.tone] || "muted")),
    h("div", { class: "advice-save" }, good ? h("span", { "aria-label": `besparing ${savingText(d)}` }, `− ${eur.format(d.saving_eur)}`) : null),
    h("div", { class: "advice-card-body" },
      h("dl", { class: "kv" }, ...rows.flatMap(([k, v]) => [h("dt", {}, k), h("dd", {}, v)])),
      h("div", { class: "row advice-acts" }, ...acts, d?.best && pa.status === "ok" && o.kind !== "stale" ? feedbackRow(pa, d, say) : null),
      status));
}

function variableCard(a, types) {
  const per = a.summary && isNum(a.summary.kwh_per_day) ? ` Wel bekend: ${summaryLine(a)}.` : "";
  return h("section", { class: "card advice-card advice-variable" },
    iconSpan(typeInfo(types, a.type).icon, "appl-icon"),
    h("div", { class: "advice-card-name" }, h("b", {}, a.name), " ", chip("Geen verschuifadvies")),
    h("div", { class: "advice-save" }),
    h("div", { class: "advice-card-body" },
      h("p", { class: "sub" }, `Eerder of later verwarmen of koelen adviseren we niet: daarvoor ontbreken comfortgrenzen en het warmteverlies van de woning.${per}`),
      h("div", { class: "row advice-acts" }, h("a", { class: "btn", href: `${APPLIANCES}/${encodeURIComponent(a.id)}` }, "Details"))));
}

function heatingCard(res, tz, today) {
  const t = heatingText(res, tz, today);
  if (!t.ok) {
    return h("section", { class: "card" }, h("h3", {}, "Verwarming: gas of warmtepomp"),
      h("p", { class: "secondary" }, t.text), h("p", { class: "hint" }, `Periode: ${t.period}.`));
  }
  return h("section", { class: "card advice-heating" },
    h("h3", {}, "Verwarming: gas of warmtepomp"),
    h("p", {}, h("strong", {}, t.verdict), " ", t.text),
    h("dl", { class: "kv" },
      h("dt", {}, "Gas"), h("dd", {}, t.gas),
      h("dt", {}, "Warmtepomp"), h("dd", {}, t.pump),
      h("dt", {}, "Omslagpunt stroomprijs"), h("dd", {}, t.breakevenElec),
      h("dt", {}, "Omslagpunt COP"), h("dd", {}, t.breakevenCOP)),
    h("p", { class: "hint" }, t.assumptions),
    ...t.notes.map((n) => h("p", { class: "hint" }, n)),
    h("p", { class: "hint" }, "Een rekenvergelijking, geen belofte over comfort: een warmtepomp haalt in de praktijk een andere COP. Kijk naar de gevoeligheid."),
    h("details", {}, h("summary", {}, "Gevoeligheid voor de aannames"), h("ul", {}, ...t.cases.map((c) => h("li", {}, c)))));
}

/**
 * Available local days, with a fallback for older gateways: today and tomorrow
 * when the advice covers it (#191: also before its prices are known; each
 * appliance then says so, and dayPriceNote says how far the prices reach).
 */
export function adviceDays(res, today) {
  if (res.week?.length) return res.week.map((p) => p.day);
  const tomorrow = nextDay(today);
  const covered = (res.profiles || []).some((pa) => (pa.days || []).some((d) => d.day === tomorrow));
  return covered ? [today, tomorrow] : [today];
}

export function priceState(p) {
  if (!p?.known) return "Ontbrekend";
  const state = !p.forecast ? "Bevestigd" : p.forecast === p.known ? "Voorspeld" : "Gemengd";
  return state + (p.known < p.total ? " · deels onbekend" : "");
}

export function qualityText(q, day) {
  const coverage = q.expected ? (q.expected - q.missing_forecast) + "/" + q.expected + " uur voorspeld" : "geen meetbare uren";
  const stats = q.count ? "MAE " + eur3.format(q.mae) + "/kWh · bias " + eur3.format(q.bias) + "/kWh" + (q.count < 24 ? " · weinig gegevens" : "") : "nog geen foutmeting";
  return ["D+" + day, coverage, q.count + " vergeleken", stats, q.pending + " in afwachting",
    q.missing_forecast + " zonder voorspelling", q.missing_reference + " zonder referentie", q.excluded + " uitgesloten"].join(" · ");
}

function priceOutlook(res, p, tz, current) {
  const f = res.forecast;
  const w = p.cheapest;
  const lines = [
    h("div", { class: "appl-card-head" }, h("h3", {}, "Contractprijzen · " + dayLabel(p.day, tz)), h("span", { class: "appl-spacer" }),
      chip(current ? priceState(p) : "Verouderd", !current || p.forecast || !p.known ? "warn" : "ok")),
    h("p", {}, isNum(p.average) ? "Gemiddeld " + eur3.format(p.average) + "/kWh · " + p.known + " van " + p.total + " resterende kwartieren" : "Geen stroomtarief beschikbaar. Controleer je contract en de prijsdekking."),
    h("p", { class: "sub" }, "Gas vanaf 06:00 · " + (isNum(p.gas) ? eur3.format(p.gas) + "/m³" : "tarief onbekend")),
  ];
  if (current && w) {
    lines.push(h("p", {}, h("b", {}, p.forecast ? "Voorlopig · " : ""), "Voordeligste beschikbare klokuur ", h("b", {}, span(w, tz, p.day)), " · " + eur3.format(w.eur) + "/kWh",
      p.band ? " (indicatieve band " + p.band.map((v) => eur3.format(v)).join(" – ") + "/kWh)" : ""));
  }
  if (p.hours?.length && current) {
    const clock = new Intl.DateTimeFormat("nl-NL", { timeZone: tz, hour: "2-digit", minute: "2-digit", timeZoneName: "short" });
    lines.push(h("details", {}, h("summary", {}, "Uurprijzen en onzekerheid"),
      table(["Start", "Per kWh", "Status", "Indicatieve band"], p.hours.map((hour) => [
        clock.format(new Date(hour.start)), isNum(hour.average) ? eur3.format(hour.average) : "–",
        priceState({ known: isNum(hour.average) ? 4 : 0, total: 4, forecast: hour.forecast }),
        hour.band ? hour.band.map((v) => eur3.format(v)).join(" – ") : "–",
      ]), "Contracttarieven per klokuur")));
  }
  if (p.heating && current) lines.push(h("p", { class: "sub" }, (p.heating.forecast ? "Voorlopig · " : "") + "Bij gelijkmatige warmtevraag · " + VERDICT[p.heating.verdict]));
  if (f) {
    lines.push(h("p", { class: "hint" }, forecastSource(f, tz)));
    if (p.forecast) lines.push(h("p", { class: "hint" }, "Voorlopig · één uurgemiddelde voor vier kwartieren. De prijs kan hoger of lager uitvallen."));
    lines.push(h("details", {}, h("summary", {}, "Kwaliteit van de voorspellingen"),
      h("p", { class: "hint" }, "Eerste generatie per dag, ontvangen vóór 12.00 uur op de dag vóór levering. Al bekende en te laat ontvangen uren zijn uitgesloten. MAE is de gemiddelde absolute fout. Positieve bias betekent te hoog voorspeld."),
      ...f.quality.map((q, i) => h("p", { class: "hint" }, qualityText(q, i + 1)))));
  }
  return h("section", { class: "card climate-card" }, ...lines);
}

/** The content of Adviezen for one day of an answer. */
export function adviceContent(res, appliances, day, ctx) {
  const { tz, today, now, current, types } = ctx;
  const byId = new Map((appliances?.appliances || []).map((a) => [a.id, a]));
  const out = [h("p", { class: "sub" }, `${freshnessText(res, tz, today)} ${assumptionText(res)}`)];
  const selected = res.week?.find((p) => p.day === day);
  if (selected) out.push(priceOutlook(res, selected, tz, current));
  // the price basis is the meter's, so the same for every appliance: said once
  const prices = [...new Set((res.profiles || []).filter((pa) => pa.status === "ok" && pa.price).map(({ price }) =>
    selected ? "Contracten in de adviesperiode · " + (price.contracts?.join(", ") || "onbekend") + ". Kosten per run inclusief eventuele saldering, zonder vaste kosten."
      : priceText(price, tz, today)))];
  for (const p of prices) out.push(h("p", { class: "hint" }, p));
  if (!current) out.push(h("p", { class: "form-error" }, "Dit advies is verlopen of kon niet worden ververst: de vensters hieronder zijn niet meer uitvoerbaar."));
  const note = dayPriceNote(res, day);
  if (note && !selected?.forecast) out.push(h("p", { class: "advice-note" }, note));
  const cards = [];
  const shown = new Set();
  for (const pa of res.profiles || []) {
    const id = pa.profile?.id || pa.appliance?.id;
    const a = byId.get(id);
    if (a?.usage === "variable") continue; // no shift advice for heating and cooling
    shown.add(id);
    cards.push(adviceCard(pa, (pa.days || []).find((d) => d.day === day), a, ctx));
  }
  const list = appliances?.appliances || [];
  for (const a of list) if (a.usage === "variable") cards.push(variableCard(a, types));
  const building = list.filter((a) => !shown.has(a.id) && a.usage !== "variable");
  if (building.length) {
    cards.push(h("section", { class: "card" }, h("h3", {}, "Nog geen advies"),
      h("ul", { class: "advice-plain" }, ...building.map((a) => h("li", {}, h("a", { href: `${APPLIANCES}/${encodeURIComponent(a.id)}` }, a.name), ": ",
        a.status === "learning" && progressText(a.progress, a) ? progressText(a.progress, a) : (STATUS[a.status] || STATUS.manual).text.toLowerCase())))));
  }
  if (!cards.length) {
    cards.push(h("section", { class: "card" }, h("p", {}, h("b", {}, "Nog geen persoonlijk energieadvies")),
      h("p", { class: "sub" }, "Voeg onder Apparaten en profielen een apparaat toe, bijvoorbeeld een wasmachine, om het goedkoopste moment te zien."),
      h("a", { class: "btn primary", href: `${APPLIANCES}/nieuw` }, "Apparaat toevoegen")));
  }
  out.push(h("div", { class: "advice-cards" }, ...cards));
  if (day === today || !res.forecast) out.push(heatingCard(res, tz, today));
  out.push(h("section", { class: "card" }, h("h3", {}, "Batterij"),
    h("p", { class: "secondary" }, "Niet beschikbaar: er is nog geen onderbouwd model. Er ontbreekt:"),
    h("ul", {}, ...(res.battery?.missing || []).map((m) => h("li", {}, m)))));
  out.push(h("p", { class: "hint" }, "Dit advies stuurt niets aan: Home Energy Watch voert geen apparaat of regel uit. Het gebruikt alleen de prijzen die je contract oplevert."));
  return out;
}

function adviceSection(body, ctx) {
  const feed = sharedAdviceFeed(api);
  const title = h("h2", { class: "vk-title" }, "Adviezen");
  const seg = h("div", { class: "segmented", role: "group", "aria-label": "Dag" });
  const notice = h("p", { class: "form-error", role: "alert", hidden: true });
  const content = h("div", { class: "advice" }, h("p", { class: "secondary" }, "Laden…"));
  body.append(h("div", { class: "vk-head" }, title, h("span", { class: "appl-spacer" }), seg), notice, content);
  ctx.titleFocus?.(title);
  let day = null;
  let last = null;

  const draw = () => {
    const st = last;
    if (!st) return;
    const res = st.result;
    notice.textContent = refreshNotice(st, res?.timezone || DEFAULT_TZ);
    notice.hidden = !st.error;
    if (!res) return;
    const tz = res.timezone || DEFAULT_TZ;
    const today = dayKey(res.now, tz);
    const now = Date.now();
    const current = isCurrent(res, now, st.error);
    const days = adviceDays(res, today);
    if (!days.includes(day)) {
      const firm = days.find((x) => (res.profiles || []).some((pa) => (pa.days || []).some((d) => d.day === x && dayLine(d, tz, today, { now, current }).tone === "good")));
      day = firm || days[0];
    }
    seg.replaceChildren(...days.map((x, i) => {
      const price = res.week?.[i];
      return h("button", { type: "button", "aria-pressed": String(x === day), onclick: () => { day = x; draw(); } },
      dayButton(x, today, tz),
      res.week?.length > 2 ? h("small", {}, current && isNum(price.average) ? eur3.format(price.average) : "Onbekend") : null,
      res.week?.length > 2 ? h("small", {}, current ? priceState(price) : "Verouderd") : null);
    }));
    seg.classList.toggle("advice-week", days.length > 2);
    const focus = content.contains(document.activeElement);
    content.replaceChildren(...adviceContent(res, st.appliances, day, { tz, today, now, current, importOnly: !!res?.import_only, types: st.appliances?.types || [], devices: ctx.devices() }));
    if (focus) title.focus();
  };
  const off = feed.subscribe((st) => { last = st; draw(); });
  const onVisible = () => { if (document.visibilityState === "visible") { feed.refresh(); draw(); } };
  document.addEventListener("visibilitychange", onVisible);
  return () => { off(); document.removeEventListener("visibilitychange", onVisible); };
}

// ---------- Instellingen ----------

/** A labelled form field with an optional hint. */
function field(label, input, hint) {
  return h("label", { class: "field" }, h("span", {}, label), input, hint ? h("span", { class: "hint" }, hint) : null);
}

/** The heating assumptions form. Clearing the comparison removes the assumptions. */
function heatingForm(commit) {
  const kwh = h("input", { type: "number", min: "8", max: "12", step: "0.01", "aria-label": "Gasenergie-inhoud kWh per m³" });
  const eff = h("input", { type: "number", min: "0.5", max: "1.1", step: "0.01", "aria-label": "Ketelrendement" });
  const cop = h("input", { type: "number", min: "1", max: "8", step: "0.1", "aria-label": "COP warmtepomp" });
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const off = h("button", { class: "btn-ghost", type: "button" }, "Vergelijking uitzetten");
  const form = h("form", { class: "card advice-form" },
    h("h3", {}, "Verwarming: aannames"),
    h("p", { class: "hint" }, "Voor de vergelijking van gas en een warmtepomp onder Adviezen, met dezelfde aannames als voorheen."),
    field("Gasenergie-inhoud (kWh per m³)", kwh, "Staat op je gasnota, bijv. 9,77 (8 tot 12)"),
    field("Ketelrendement (0,5–1,1)", eff, "Bijv. 0,9 voor een HR-ketel"),
    field("COP warmtepomp of airco (1–8)", cop, "Het rendement bij de temperatuur die je verwacht"),
    error,
    h("div", { class: "row" }, h("button", { class: "btn primary", type: "submit" }, "Aannames opslaan"), off));
  const guard = track(form);
  const show = (hz) => {
    kwh.value = hz?.gas_kwh_per_m3 ?? "";
    eff.value = hz?.boiler_efficiency ?? "";
    cop.value = hz?.cop ?? "";
    off.hidden = !hz;
    guard.loaded();
  };
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const sent = guard.begin();
    const heating = { gas_kwh_per_m3: Number(kwh.value), boiler_efficiency: Number(eff.value), cop: Number(cop.value) };
    commit((s) => ({ ...s, heating }), error, () => guard.saved(sent));
  });
  off.addEventListener("click", () => {
    const sent = guard.begin();
    commit((s) => ({ ...s, heating: null }), error, () => { guard.saved(sent); show(null); });
  });
  show(null);
  return { node: form, show, drop: () => guard.drop() };
}

/** The meter choice: automatic (the only P1 meter) or one of several, and whether only grid power is used. */
function meterForm(commit) {
  const select = h("select", { "aria-label": "P1-meter" });
  const flow = h("input", { type: "checkbox" });
  const importOnly = h("input", { type: "checkbox", "aria-label": "Alleen stroom van het net" });
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const form = h("form", { class: "card advice-form" },
    h("h3", {}, "Meter en contract"),
    h("label", { class: "check" }, flow, "Stroomprijsverwachting van RuneFlow (NL)"),
    h("p", { class: "hint" }, "Uurprijzen tot zeven dagen vooruit voor dynamische contracten. Gratis voor privégebruik. Commercieel gebruik vereist een licentie van RuneFlow."),
    field("P1-meter voor de prijsberekening", select, "Alleen nodig bij meerdere P1-meters; anders de enige meter"),
    h("label", { class: "check" }, importOnly, "Alleen stroom van het net (geen zonnepanelen, geen batterij)"),
    h("p", { class: "hint" }, "Zonder dit vinkje is elk advies een scenario. Voorspelde bedragen blijven voorlopig. De prijzen komen uit je contracten (Kosten › Contracten)."),
    error,
    h("div", { class: "row" }, h("button", { class: "btn primary", type: "submit" }, "Opslaan")));
  const guard = track(form);
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const sent = guard.begin();
    commit((s) => ({ ...s, meter: select.value, runeflow: flow.checked, import_only: importOnly.checked }), error, () => guard.saved(sent));
  });
  const show = (meters, current, only, enabled) => {
    flow.checked = !!enabled;
    select.replaceChildren(h("option", { value: "" }, "Automatisch (de enige P1-meter)"),
      ...meters.map((m) => h("option", { value: m.id }, m.name)));
    select.value = current || "";
    importOnly.checked = !!only;
    guard.loaded();
  };
  return { node: form, show, drop: () => guard.drop() };
}

/** How long before the advised start a notice comes: "2 uur", "30 minuten". */
const MIN_PER_HOUR = 60;
const leadText = (min) => (min % MIN_PER_HOUR === 0 ? `${min / MIN_PER_HOUR} uur` : `${min} minuten`);

/** A switch that saves at once; a failed save puts it back. It stays disabled until the settings are loaded. */
function savedSwitch(label, key, commit, errorBox) {
  const sw = onOffSwitch(label, (on) => {
    sw.set(on, { disabled: true });
    commit((s) => ({ ...s, [key]: on }), errorBox, () => sw.set(on), () => sw.set(!on), { reshow: true });
  });
  sw.set(false, { disabled: true, label: "…" });
  return sw;
}

/**
 * Learning and notifications: the defaults for a new appliance (learn_new,
 * notify_default, min_saving_eur) and the choice of each appliance, which is
 * part of its configuration and changed in its editor.
 */
function learningCards(commit) {
  const learnError = h("p", { class: "form-error", role: "alert", hidden: true });
  const learnSwitch = savedSwitch("Automatisch leren voor nieuwe apparaten met een meter", "learn_new", commit, learnError);
  const learnState = h("p", { class: "hint" }, "Laden…");
  const learn = h("section", { class: "card advice-form" }, h("h3", {}, "Leren"),
    h("div", { class: "advice-switch" }, h("span", {}, h("b", {}, "Automatisch leren voor nieuwe apparaten met een meter"),
      h("small", { class: "hint" }, "Per apparaat te pauzeren. Handmatige waarden blijven altijd staan.")), learnSwitch.node),
    learnError, learnState);

  const notifyError = h("p", { class: "form-error", role: "alert", hidden: true });
  const notifySwitch = savedSwitch("Melding bij een advies", "notify_default", commit, notifyError);
  const notifyHint = h("small", { class: "hint" }, "Uit standaard; hoogstens één per apparaat per dag.");
  const minSaving = h("input", { type: "number", inputmode: "decimal", min: "0", max: String(MAX_MIN_SAVING_EUR), step: "0.01", disabled: true, "aria-label": "Minimale besparing in euro" });
  const savingSave = h("button", { class: "btn", type: "submit", disabled: true }, "Opslaan");
  const savingForm = h("form", { class: "advice-saving" },
    h("label", { class: "field" }, h("span", {}, "Minimale besparing (€)"),
      h("span", { class: "row advice-inline" }, minSaving, savingSave)),
    h("p", { class: "hint" }, `Standaard voor nieuwe apparaten; per apparaat aan te passen (0 tot ${MAX_MIN_SAVING_EUR}).`));
  const savingGuard = track(savingForm);
  savingForm.addEventListener("submit", (e) => {
    e.preventDefault();
    const v = Number(minSaving.value);
    if (minSaving.value.trim() === "" || !isNum(v) || v < 0 || v > MAX_MIN_SAVING_EUR) {
      notifyError.textContent = `Vul een bedrag van € 0 tot € ${MAX_MIN_SAVING_EUR} in.`;
      notifyError.hidden = false;
      return;
    }
    const sent = savingGuard.begin();
    commit((s) => ({ ...s, min_saving_eur: v }), notifyError, () => savingGuard.saved(sent));
  });
  const perAppliance = h("div", {}, h("p", { class: "hint" }, "Laden…"));
  const notify = h("section", { class: "card advice-form" }, h("h3", {}, "Meldingen"),
    h("div", { class: "advice-switch" }, h("span", {}, h("b", {}, "Melding bij een advies"),
      notifyHint), notifySwitch.node),
    savingForm,
    h("p", { class: "sub" }, h("b", {}, "Hoogstens: "), "1 melding per apparaat per dag"),
    notifyError,
    h("h4", {}, "Per apparaat"),
    perAppliance);

  return {
    nodes: [learn, notify],
    /** The defaults from the settings. */
    showSettings(s, limits) {
      learnSwitch.set(s?.learn_new !== false);
      notifySwitch.set(s?.notify_default === true);
      const saving = s?.min_saving_eur ?? limits?.default_min_saving_eur;
      minSaving.disabled = false;
      savingSave.disabled = false;
      const lead = limits?.notice_lead_minutes;
      notifyHint.textContent = `Uit standaard; hoogstens één per apparaat per dag${isNum(lead) && lead > 0 ? `, ${leadText(lead)} vooraf` : ""}.`;
      minSaving.value = isNum(saving) ? String(saving) : "";
      savingGuard.loaded();
    },
    /** The appliances from the feed, and the notification choice from each configuration. */
    showAppliances(st, configs) {
      const list = st?.appliances?.appliances || [];
      const metered = list.filter((a) => a.source);
      const paused = metered.filter((a) => a.learning === "paused");
      learnState.textContent = !st?.appliances ? "Laden…" : metered.length
        ? `${metered.length} ${metered.length === 1 ? "apparaat leert" : "apparaten leren"} van een meter${paused.length ? `, waarvan ${paused.length} gepauzeerd` : ""}. Pauzeren, opnieuw analyseren of de leerhistorie wissen doe je via ⋯ op het profiel.`
        : "Nog geen apparaat met een meter.";
      perAppliance.replaceChildren(list.length ? h("ul", { class: "advice-plain" }, ...list.map((a) => {
        const c = configs.get(a.id);
        const state = !c ? "…" : c.notify ? `melding aan${isNum(c.min_saving_eur) ? `, vanaf ${eur.format(c.min_saving_eur)} besparing` : ""}` : "melding uit";
        return h("li", {}, h("a", { href: `${APPLIANCES}/${encodeURIComponent(a.id)}/bewerken` }, a.name), `: ${state}`);
      })) : h("p", { class: "hint" }, "Nog geen apparaten."));
    },
    drop: () => savingGuard.drop(),
  };
}

function settingsSection(body, ctx) {
  const title = h("h2", { class: "vk-title" }, "Instellingen");
  const notice = h("p", { class: "form-error", role: "alert", hidden: true });
  const learnBox = h("div", { class: "advice-settings" });
  const forms = h("div", { class: "advice-settings" });
  body.append(h("div", { class: "vk-head" }, title), notice, learnBox, forms);
  ctx.titleFocus?.(title);
  const feed = sharedAdviceFeed(api);
  const client = createAdviceSettings({ api });
  let stopped = false;

  // onFailed(conflict) puts a control back; a switch that conflicted shows the newest settings again
  async function commit(mutate, errorBox, onSaved, onFailed, { reshow = false } = {}) {
    errorBox.hidden = true;
    if (!client.get()) {
      errorBox.textContent = "De instellingen zijn nog niet geladen.";
      errorBox.hidden = false;
      onFailed?.();
      return;
    }
    try {
      await client.save(mutate(client.get().settings));
      onSaved?.();
      feed.refresh();
    } catch (e) {
      onFailed?.();
      const conflict = e.status === 409;
      errorBox.textContent = !conflict ? sentences(e.message)
        : reshow ? sentences(e.message, "De instellingen waren intussen gewijzigd; de nieuwste stand is geladen. Zet de schakelaar zo nodig opnieuw.")
          : sentences(e.message, "Je invoer is bewaard; controleer en sla opnieuw op.");
      errorBox.hidden = false;
      if (conflict) {
        const cur = await client.load().catch(() => null);
        if (cur && reshow && !stopped) learning.showSettings(cur.settings, cur.limits);
      }
    }
  }
  const meter = meterForm(commit);
  const heating = heatingForm(commit);
  const learning = learningCards(commit);
  learnBox.append(...learning.nodes);
  // the comfort of each thermal zone (#181): its own form per zone (climate.js)
  const comfort = comfortCard(ctx);
  forms.append(meter.node, heating.node, comfort.node);
  // the notification choice is part of each appliance's configuration: read again when an appliance changed
  const configs = new Map();
  let configsFor = "";
  let last = null;
  const drawLearning = () => learning.showAppliances(last, configs);
  const off = feed.subscribe((st) => {
    last = st;
    drawLearning();
    const list = st.appliances?.appliances || [];
    const key = list.map((a) => `${a.id}:${a.revision}:${a.updated_at}`).join(",");
    if (key === configsFor) return;
    configsFor = key;
    const A = applianceApi();
    Promise.all(list.map((a) => A.get(a.id).then((r) => [a.id, r.appliance]).catch(() => null))).then((got) => {
      if (stopped || key !== configsFor) return;
      configs.clear();
      for (const g of got) if (g) configs.set(g[0], g[1]);
      drawLearning();
    });
  });
  Promise.all([client.load(), api("GET", "/api/devices").catch(() => [])])
    .then(([cfg, devices]) => {
      if (stopped) return;
      meter.show((devices || []).filter((d) => d.kind === "p1"), cfg.settings.meter, cfg.settings.import_only, cfg.settings.runeflow);
      heating.show(cfg.settings.heating);
      learning.showSettings(cfg.settings, cfg.limits);
    })
    .catch((e) => { if (!stopped) { notice.textContent = sentences(e.message); notice.hidden = false; } });
  return () => { stopped = true; off(); comfort.stop(); meter.drop(); heating.drop(); learning.drop(); };
}

// ---------- the screen ----------

const SECTIONS = [
  { key: "adviezen", title: "Adviezen", href: `${ROUTE}/adviezen` },
  { key: "klimaat", title: "Klimaatadvies", href: `${ROUTE}/klimaat` },
  { key: "apparaten", title: "Apparaten en profielen", href: APPLIANCES },
  { key: "instellingen", title: "Instellingen", href: `${ROUTE}/instellingen` },
];
// routes that belong to a section of the menu: a thermal zone (#/advies/zones/…) is part of Apparaten en profielen
const PART_OF = { zones: "apparaten" };
const NARROW = "(max-width: 640px)";
let focusBack = null; // the section whose menu link gets the focus back after "‹ Energieadvies" (phone)

/**
 * #/advies: the menu on the left and the chosen section on the right (desktop),
 * or the menu that opens one section (phone), like Instellingen. sub is the
 * section ("" is Adviezen on a desktop and the menu on a phone), rest the part
 * after it (an appliance and its editor). The router draws the view anew on
 * every change, so only the chosen section is built.
 */
/**
 * meters: the gateway's devices from the app state, wired in app.js:
 * devices() a Map by id, devicesLoaded a promise that resolves once they are
 * known (a socket then reads "Stekker" and can get a draft automation).
 */
export function renderAdvice(view, sub = "", rest = "", meters = {}) {
  if (sub === "weer" || sub === "weerdetails" || (sub === "klimaat" && rest === "weer")) { location.replace("#/weer"); return; }
  const phone = globalThis.matchMedia?.(NARROW);
  const chosen = SECTIONS.find((s) => s.key === (PART_OF[sub] || sub)) || null;
  const shownKey = () => {
    if (!chosen) return phone?.matches ? null : "adviezen";
    return PART_OF[sub] ? sub : chosen.key;
  };
  const nav = h("nav", { class: "settings-nav", "aria-label": "Energieadvies" },
    h("div", { class: "settings-group" }, h("h3", {}, "Energieadvies"),
      h("ul", {}, ...SECTIONS.map((s) => h("li", {}, h("a", { href: s.href }, s.title))))));
  const back = h("a", { class: "settings-back", href: ROUTE, hidden: !!rest }, "‹ Energieadvies");
  back.addEventListener("click", () => { focusBack = chosen?.key ?? null; });
  const body = h("div", { class: "settings-body advice-body" });
  const root = h("div", { class: "settings advice-screen", "data-open": chosen ? "true" : null }, nav, h("div", { class: "settings-content" }, back, body));
  view.append(root);

  const noDevices = new Map();
  const ctx = {
    devices: meters.devices || (() => noDevices),
    devicesLoaded: meters.devicesLoaded || Promise.resolve(),
    // the stream (app.js) for the climate screens: plugin devices, the weather summary, the time zone and its events
    plugins: meters.plugins || (() => new Map()),
    weather: meters.weather || (() => null),
    tz: meters.tz || (() => ""),
    subscribe: meters.subscribe || (() => () => {}),
    // a chosen section moves the focus to its heading (screen readers announce it)
    titleFocus: (title) => { title.tabIndex = -1; if (chosen) title.focus(); },
  };
  let cleanup = null;
  let mounted = null;
  const mount = (key) => {
    if (!key || key === mounted) return;
    cleanup?.();
    body.replaceChildren();
    mounted = key;
    if (key === "apparaten") {
      const stop = renderAppliances(body, rest, ctx);
      // the thermal zones (#181) are listed below the appliances
      const zones = rest ? null : zonesCard(ctx);
      if (zones) body.append(zones.node);
      cleanup = () => { stop?.(); zones?.stop(); };
    } else if (key === "zones") cleanup = renderZones(body, rest, ctx);
    else if (key === "klimaat") cleanup = climateSection(body, ctx);
    else if (key === "instellingen") cleanup = rest.startsWith("comfort/") ? comfortView(body, decodeURIComponent(rest.slice("comfort/".length)), ctx) : settingsSection(body, ctx);
    else cleanup = adviceSection(body, ctx);
  };
  const mark = () => {
    const key = PART_OF[shownKey()] || shownKey();
    for (const a of nav.querySelectorAll("a")) {
      const s = SECTIONS.find((x) => x.href === a.getAttribute("href"));
      if (s && s.key === key) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    }
  };
  mount(shownKey());
  mark();
  if (!chosen && focusBack) {
    root.querySelector(`a[href="${SECTIONS.find((s) => s.key === focusBack)?.href}"]`)?.focus();
    focusBack = null;
  }
  // crossing the phone width: a desktop shows Adviezen when nothing is chosen
  const onWidth = () => { mount(shownKey()); mark(); };
  phone?.addEventListener("change", onWidth);
  return () => {
    phone?.removeEventListener("change", onWidth);
    cleanup?.();
  };
}
