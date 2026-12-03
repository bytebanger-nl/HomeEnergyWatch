// CV-ketel: the gas meter's gas per 5 minutes next to the heating demand of
// the central heating zones (tado), from /api/boiler (internal/boiler, which
// also splits heating from hot water and estimates the burns). One view,
// drawn by boilerView, used in two places: the panel under Verbruik en
// Kosten → Gas (boilerPanel, usage.js) and the dashboard tile item "CV-ketel"
// (tiles.js). It only draws what the gateway computed, including the euros
// (the gas priced through the cost rules; fixed costs are not split).
import { state } from "./app.js";
import { columnChart, lineChart } from "./charts.js";
import { h, api, dates, measuresGas, legendItem } from "./util.js";

const nf0 = new Intl.NumberFormat("nl-NL", { maximumFractionDigits: 0 });
const nf1 = new Intl.NumberFormat("nl-NL", { maximumFractionDigits: 1 });
const nf2 = new Intl.NumberFormat("nl-NL", { maximumFractionDigits: 2 });
const dayTime = new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

// the parts of the gas, stacked in this order
const PARTS = [
  { key: "heating_l", name: "Verwarming", color: "var(--gas)", sign: 1 },
  { key: "water_l", name: "Warm water", color: "var(--l2)", sign: 1 },
  { key: "unknown_l", name: "Onbekend", color: "var(--muted)", sign: 1 },
];
const DEMAND_COLOR = "var(--accent)";

/** The P1 meter that measures gas, or undefined. */
export const gasMeter = () => [...state.devices.values()].find((d) => d.kind === "p1" && measuresGas(d));

/** Whether there is something to show: a gas meter and a zone with heating demand (tado). */
export const hasBoiler = () => !!gasMeter() && [...state.plugins.values()].some((d) => d.heat_demand && d.enabled !== false);

const litres = (l) => (l >= 1000 ? `${nf2.format(l / 1000)} m³` : `${nf0.format(l)} L`);
const eurFmt = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR" });
// the litres of a part with its approximate costs when the gateway priced them
const withEur = (l, eur) => (eur != null ? `${litres(l)} · ±${eurFmt.format(eur)}` : litres(l));

/**
 * Draws the boiler view of [from, to) into node: the gas per step (heating,
 * hot water, unknown stacked), the demand below it on the same time axis,
 * and a line with the derived figures. opts.compact (a tile) draws smaller
 * charts and a shorter line; opts.current, when given, says whether this
 * request is still wanted when its answer arrives (a later one may be).
 */
export async function boilerView(node, from, to, opts = {}) {
  const meter = gasMeter();
  if (!meter) {
    node.replaceChildren(h("div", { class: "chart-empty" }, "Geen P1-meter met gas."));
    return;
  }
  const q = new URLSearchParams({ device: meter.id, from: from.toISOString(), to: to.toISOString() });
  let res;
  try {
    res = await api("GET", `/api/boiler?${q}`);
  } catch {
    if (!opts.current || opts.current()) node.replaceChildren(h("div", { class: "chart-empty" }, "Historie niet beschikbaar."));
    return;
  }
  if (opts.current && !opts.current()) return;
  if (!res.points.some((p) => p.heating_l != null || p.demand_pct != null)) {
    node.replaceChildren(h("div", { class: "chart-empty" }, "Voor deze periode zijn er (nog) geen gegevens per minuut."));
    return;
  }
  const step = res.step_s * 1000;
  const start = new Date(res.from).getTime(), end = new Date(res.to).getTime();
  const byT = new Map(res.points.map((p) => [new Date(p.t).getTime(), p]));
  // a bucket for every step of the period, so the columns line up with the
  // time axis of the demand chart below them
  const buckets = [];
  for (let t = start; t < end; t += step) {
    const p = byT.get(t);
    buckets.push({ start: new Date(t), values: Object.fromEntries(PARTS.map((s) => [s.key, p ? p[s.key] : null])) });
  }
  const demand = res.points.filter((p) => p.demand_pct != null).map((p) => ({ t: new Date(p.t).getTime(), v: p.demand_pct }));
  const usedUnknown = res.points.some((p) => p.unknown_l);
  const series = PARTS.filter((s) => s.key !== "unknown_l" || usedUnknown);
  const perStep = res.step_s >= 3600 ? "per uur" : "per 5 minuten";

  const gasChart = h("div", { class: "chart" });
  const demandChart = h("div", { class: "chart" });
  const legend = h("div", { class: "legend" },
    ...series.map((s) => legendItem(s.color, s.name)),
    legendItem(DEMAND_COLOR, res.zones.length > 1 ? "Vraag (hoogste zone)" : "Vraag"));
  const coarse = res.coarse ? h("p", { class: "notice" }, "Je gasmeter meldt gas maar eens per uur (DSMR 4). Dan is niet te zien wanneer de ketel brandde: alleen het totaal per stap.") : null;
  node.replaceChildren(...[coarse, legend, gasChart, demandChart, summaryLine(res, opts.compact)].filter(Boolean));

  columnChart(gasChart, {
    buckets, series, stacked: true, height: opts.compact ? 110 : 170,
    label: `Gas ${perStep}`,
    format: (v) => `${nf1.format(v)} L`, axisFormat: (v) => `${(v < 10 ? nf1 : nf0).format(v)} L`,
    title: (b) => {
      const eur = byT.get(b.start.getTime())?.eur;
      return `${dayTime.format(b.start)}–${dates.short(new Date(b.start.getTime() + step))}${eur ? ` · ±${eurFmt.format(eur)}` : ""}`;
    },
    tickLabel: () => null,
  });
  if (!res.zones.length) {
    demandChart.replaceChildren(h("div", { class: "chart-empty" }, "Geen zone met warmtevraag (tado)."));
    return;
  }
  lineChart(demandChart, {
    series: [{ name: "Vraag", color: DEMAND_COLOR, points: demand }],
    from: start, to: end, height: opts.compact ? 90 : 120, gapMs: 25 * 60e3, stepMs: step,
    label: "Warmtevraag", format: (v) => `${nf0.format(v)} %`, axisFormat: (v) => `${nf0.format(v)} %`,
    title: (t) => dayTime.format(new Date(t)),
  });
}

/** The figures under the charts, from the summary the gateway computed. */
function summaryLine(res, compact) {
  const s = res.summary;
  const parts = [];
  if (s.burn_pct != null) parts.push(`brandt ±${nf0.format(s.burn_pct)} % van de tijd`);
  if (s.burns) {
    const len = s.burn_min != null ? ` van ±${nf1.format(s.burn_min)} min` : "";
    const most = !compact && s.burn_span_min != null ? ` (hoogstens ${nf0.format(s.burn_span_min)} min)` : "";
    parts.push(`${s.burns} ${s.burns === 1 ? "brandbeurt" : "brandbeurten"}${len}${most}`);
  }
  parts.push(`verwarming ${withEur(s.heating_l, s.heating_eur)}`, `warm water ${withEur(s.water_l, s.water_eur)}`);
  if (s.unknown_l) parts.push(`zonder vraag bekend ${withEur(s.unknown_l, s.unknown_eur)}`);
  if (!compact) {
    if (s.demand_pct != null) parts.push(`gemiddelde vraag ${nf0.format(s.demand_pct)} %`);
    if (s.full_l_per_h != null) parts.push(`vol vermogen ±${nf2.format(s.full_l_per_h / 1000)} m³/u`);
  }
  const text = parts.join(" · ");
  return h("p", { class: "secondary boiler-summary" }, text.charAt(0).toUpperCase() + text.slice(1));
}

/**
 * The panel under Verbruik en Kosten → Gas → Verbruik: a card with the
 * boiler view of the chosen period (usage.js offers it for the last days;
 * the gateway keeps minute data HWLOCAL_RETENTION_DAYS, so further back it
 * says there is nothing).
 */
export function boilerPanel() {
  const body = h("div", {});
  const node = h("section", { class: "card", hidden: true, "aria-label": "CV-ketel" },
    h("h2", {}, "CV-ketel"),
    h("p", { class: "secondary" }, "Gas per 5 minuten naast de warmtevraag van tado. Gas zonder vraag telt als warm water; de brandtijd is geschat met het vol vermogen dat de ketel deze week haalde. De bedragen zijn bij benadering: alleen het gas zelf, zonder vaste kosten."),
    body);
  let seq = 0;
  return {
    node,
    hide() { node.hidden = true; seq++; },
    load(from, to) {
      node.hidden = false;
      const n = ++seq;
      body.classList.add("loading");
      boilerView(body, from, to, { current: () => n === seq }).finally(() => { if (n === seq) body.classList.remove("loading"); });
    },
  };
}
