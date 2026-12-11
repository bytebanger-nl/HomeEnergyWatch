// costview.js: reading a cost bucket (costs.Bucket from /api/costs) for the
// pages, without DOM. Every amount is computed by the gateway; this module
// only picks the one a page shows and puts the status of today's costs into
// words (todayStatus), so the dashboard's cost cards and the costs panel
// say the same. No financial arithmetic here: roundingGap only compares the
// amounts as they are shown.
import { energy, gas, liters, dates, eur } from "./util.js";

export const electricity = (b) => b.electricity_gross_eur;
export const gasCost = (b) => b.gas_gross_eur;
export const credit = (b) => b.credit_eur;
export const waterCost = (b) => b.water_gross_eur;

/** The fixed costs of a cost bucket for part "electricity" or "gas"; null: all of them. */
export function fixedCost(b, part = null) {
  if (part === "gas") return b.fixed_gas_eur;
  if (part === "electricity") return b.fixed_electricity_eur;
  return b.fixed_eur;
}

/** The total of a cost bucket for part "electricity" (net of export credits) or "gas", each with its own fixed costs; null: total_eur. */
export function partTotal(b, part = null) {
  if (part === "electricity") return b.electricity_part_eur;
  if (part === "gas") return b.gas_part_eur;
  return b.total_eur;
}

/** What is missing for part: without the market prices of the other part (server-side). */
export function partMissing(b, part) {
  if (part === "electricity") return b.missing_electricity;
  if (part === "gas") return b.missing_gas;
  return b.missing;
}

/** Whether a bucket is complete for part (server-side). */
export function partComplete(b, part) {
  if (part === "electricity") return b.complete_electricity;
  if (part === "gas") return b.complete_gas;
  return b.complete;
}

const count = (n, one, many) => `${n} ${n === 1 ? one : many}`;

/** What is missing in short, for the dashboard's cost cards. */
export function shortMissingText(m) {
  const parts = [];
  if (m.quarters) parts.push(`${count(m.quarters, "kwartier", "kwartieren")} nog zonder meting`);
  if (m.partial) parts.push(`${count(m.partial, "kwartier", "kwartieren")} geschat`);
  if (m.anomalous) parts.push(`${count(m.anomalous, "kwartier", "kwartieren")} met een meterafwijking`);
  if (m.prices) parts.push(`${count(m.prices, "kwartier", "kwartieren")} zonder stroomprijs`);
  if (m.gas_prices) parts.push(`${count(m.gas_prices, "kwartier", "kwartieren")} zonder gasprijs`);
  return parts.join(", ");
}

// cents as a euro amount is shown (half away from zero, like Intl)
const cents = (v) => Math.sign(v) * Math.round(Math.abs(v) * 100);

/**
 * The difference in cents between the shown total and the sum of the shown
 * parts: each amount is rounded on its own, so they can differ by a cent or
 * two while the gateway's amounts add up exactly. 0 when they agree.
 */
export function roundingGap(total, parts) {
  return cents(total) - parts.reduce((s, p) => s + cents(p), 0);
}

// The energy carriers of a card: their name, watermark, behind flag and
// live-minus-processed difference.
const CARRIERS = {
  electricity: { name: "Stroom", to: (b) => b.processed_to, behind: (t) => t.behind, diff: (t) => t.difference?.import_kwh, unit: energy },
  gas: { name: "Gas", to: (b) => b.gas_processed_to, behind: (t) => t.gas_behind, diff: (t) => t.difference?.gas_m3, unit: gas },
  water: { name: "Water", to: (b) => b.processed_to, behind: (t) => t.behind, diff: (t) => t.difference?.water_m3, unit: (m3) => liters(m3 == null ? null : m3 * 1000) },
};
const COST_WORD = { electricity: "stroomkosten", gas: "gaskosten", water: "waterkosten" };

/** "+0,10 kWh", "−0,02 kWh", "0,000 m³": signed, a tiny difference is zero. */
function signed(v, unit) {
  const [n, u] = unit(Math.abs(v));
  const zero = Number(n.replace(/\./g, "").replace(",", ".")) === 0;
  return `${zero ? "" : v > 0 ? "+" : "−"}${n} ${u}`;
}

/**
 * todayStatus puts the state of today's costs into words, from the day
 * bucket b and the live block t (the "today" of /api/costs, may be null).
 * carriers: the energy carriers the card shows ("electricity", "gas",
 * "water"); part: the part of the costs ("electricity", "gas" or null).
 * gasTime: when the gas meter last reported (the P1 reading), optional.
 * online: the meter's status from the gateway (true online, false not
 * reachable, null unknown) and lastSeen its last reading: how current the
 * live block is, without a clock of its own here.
 *
 * Returns {state, badge, totalLabel, line, details}:
 *   state "complete" | "estimated" (only estimated quarter hours) |
 *   "incomplete" (quarter hours or prices missing, or the costs behind) |
 *   "unverified" (measured as far as known, but there is no current live
 *   reading to tell whether the costs are up to date);
 *   line: one compact status line; details: [term, text] rows for the
 *   information panel.
 */
export function todayStatus(b, t, { carriers, part = null, gasTime = null, online = null, lastSeen = null }) {
  const missing = partMissing(b, part);
  const start = new Date(b.start).getTime();
  const marks = carriers.map((key) => {
    const c = CARRIERS[key];
    const to = c.to(b) ? new Date(c.to(b)) : null;
    return { key, c, to: to && to.getTime() > start ? to : null, behind: !!(t && c.behind(t)) };
  });
  const behind = marks.filter((m) => m.behind);
  const incomplete = behind.length > 0 || !!(missing.quarters || missing.anomalous || missing.prices || missing.gas_prices);
  // how current the live reading is: measurement quality is a separate matter
  const fresh = !t?.as_of || online == null ? "unknown" : online ? "live" : "stale";
  const state = incomplete ? "incomplete" : fresh !== "live" ? "unverified" : missing.partial ? "estimated" : "complete";
  const seen = lastSeen || t?.as_of;

  // how far the costs reach: one time when every carrier is as far
  const when = (m) => (m.to ? dates.short(m.to) : null);
  const same = marks.every((m) => when(m) === when(marks[0]));
  let reach;
  if (same) {
    reach = when(marks[0]) ? `Verbruik verwerkt tot ${when(marks[0])}` : "Nog geen verbruik van vandaag verwerkt";
  } else {
    reach = marks.map((m, i) => `${i ? m.c.name.toLowerCase() : m.c.name} ${when(m) ? `verwerkt tot ${when(m)}` : "nog niet verwerkt"}`).join(", ");
  }
  const quality = shortMissingText(missing);
  let line;
  if (behind.length) {
    const what = behind.length === marks.length ? "verbruikskosten" : behind.map((m) => COST_WORD[m.key]).join(" en ");
    line = `${reach}. De meest recente ${what} ontbreken nog.${quality ? ` Verder: ${quality}.` : ""}`;
  } else {
    line = [reach, quality].filter(Boolean).join(" · ");
  }
  if (fresh === "unknown") line += " · geen live meting, actualiteit onbekend";
  if (fresh === "stale") line += ` · meter niet bereikbaar${seen ? ` sinds ${dates.short(new Date(seen))}` : ""}, actualiteit onbekend`;

  const details = [];
  details.push(["Meterstand", fresh === "live" ? `live, ${dates.time(new Date(t.as_of))}`
    : fresh === "stale" ? `laatste meting ${seen ? dates.time(new Date(seen)) : "onbekend"}; de meter is nu niet bereikbaar`
      : "geen live meting"]);
  for (const m of marks) {
    let text = m.to ? `${dates.short(m.to)} (laatste afgeronde kwartier)` : "nog geen kwartier van vandaag";
    if (m.key === "gas" && gasTime) text += `; de gasmeter meldde zijn stand om ${dates.short(new Date(gasTime))}`;
    if (m.behind) text += "; loopt achter op de meterstand";
    details.push([`${m.c.name} verwerkt tot`, text]);
  }
  details.push(["Kwartieren", quality || "geen ontbrekende of geschatte kwartieren gemeld; die van het laatste uur kunnen nog worden aangevuld"]);
  const diffs = marks.map((m) => {
    const d = t ? m.c.diff(t) : undefined;
    return `${m.c.name.toLowerCase()} ${d == null ? "onbekend" : signed(d, m.c.unit)}`;
  });
  details.push(["Meterstand − verwerkt", diffs.join(" · ") + (fresh === "stale" ? " (tegen de laatste meting)" : "")]);
  return {
    state,
    badge: { incomplete: "Onvolledig", unverified: "Niet actueel", estimated: "Geschat" }[state] || null,
    totalLabel: state === "incomplete" || state === "unverified" ? "Berekende kosten" : "Totaal tot nu toe",
    line,
    details,
  };
}

/** The explanation under the details of a today card: what the parts mean. */
export function todayNotes({ fixed, asOf, gap, missing = {} }) {
  const notes = [
    "Verbruikskosten tellen per afgerond kwartier, met de prijs van dat kwartier.",
    "Meterstand − verwerkt is het verschil tussen wat de meter sinds middernacht telde en het verbruik dat de kosten tellen. Vaak is dat het lopende kwartier, dat nog niet verwerkt is, maar het kan ook komen door geschatte kwartieren, een datagat of een meterafwijking. Negatief betekent dat de kosten meer verbruik tellen dan de meterstand laat zien. Onbekend betekent dat er geen betrouwbare dagstand van de meter is, bijvoorbeeld zonder meterstand van middernacht of zonder actuele meting.",
    `Vaste kosten lopen mee met de klok${asOf ? ` tot ${dates.short(asOf)}` : ""}: je maandbedragen naar rato van de dag, los van het verwerkte verbruik.${fixed < 0 ? " Ze zijn negatief doordat een korting, zoals de vermindering energiebelasting, groter is dan de vaste kosten." : ""}`,
  ];
  if (missing.partial) notes.push("Geschatte kwartieren hebben een meterstand op de kwartiergrens die ontbrak (bijvoorbeeld bij een herstart); hun verbruik komt uit de standen eromheen.");
  if (missing.quarters) notes.push("Kwartieren zonder meting tellen niet mee: daarover is geen verbruik bekend, dus ook geen kosten.");
  if (missing.anomalous) notes.push("Bij een meterafwijking liep een teller terug (bijvoorbeeld na een reset of vervanging van de meter); dat kwartier telt zonder verbruik.");
  if (gap) notes.push(`De bedragen zijn elk op centen afgerond; daardoor wijkt hun som ${eur(Math.abs(gap) / 100)} af van het totaal, dat exact is berekend.`);
  return notes;
}
