// "Vergelijk" in Verbruik en Kosten: the running contract period (or ista
// settlement period) up to yesterday, per month, next to the same dates of
// every earlier year. The comparison itself comes from /api/history/compare
// (package compare, shared with the PDF report); this panel only draws it:
// a column chart of one series (this year, last year and the average of
// the years before, older years switched on in the legend) and a table of
// every year with the change against last year. Stroom and Gas ask for
// energy and show only the series of their part.
import { columnChart } from "./charts.js";
import { h, api, fmt } from "./util.js";

const monthShort = new Intl.DateTimeFormat("nl-NL", { month: "short" });
const monthLong = new Intl.DateTimeFormat("nl-NL", { month: "long" });
const dayLong = new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "long" });
const eur = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR" });
const parseDate = (s) => { const [y, m, d] = s.split("-").map(Number); return new Date(y, m - 1, d); };
const monthName = (m, fmtr) => fmtr.format(new Date(2000, m - 1, 1)).replace(".", "");

// running year, previous year, average, then the older years (repeating)
const COLORS = ["var(--accent)", "var(--fixed)", "var(--total)"];
const OLDER = ["var(--gas)", "var(--export)", "var(--warning)", "var(--critical)", "var(--muted)"];
// the series of each part; the costs of a socket or kWh meter (only the
// total) are all electricity
const PART_KEYS = {
  electricity: ["import_kwh", "export_kwh", "electricity_eur"],
  gas: ["gas_m3", "gas_eur"],
};
const BASIS = { contract: "vanaf het begin van je contract(jaar)", year: "vanaf 1 januari (geen lopend contract)", ista: "de afrekenperiode van ista, t/m de laatst gemeten dag" };

/** A value with its unit: euros as € 12,34, energy and m³ like the rest of the app. */
export function formatValue(v, unit) {
  if (v == null) return "–";
  if (unit === "EUR") return eur.format(v);
  const a = Math.abs(v);
  const n = unit === "m³" ? (a < 100 ? fmt.n2(v) : fmt.n1(v)) : a < 10 ? fmt.n2(v) : a < 1000 ? fmt.n1(v) : fmt.n0(v);
  return `${n} ${unit}`;
}

function pct(v) {
  if (v == null) return "–";
  return `${v > 0 ? "+" : ""}${fmt.n1(v)} %`;
}

/**
 * The panel. load(q) fetches and draws the comparison of
 * q = {kind: "energy"|"water"|"heating", part: null|"electricity"|"gas", view: "verbruik"|"kosten", device, cuid, room}.
 */
export function comparePanel() {
  const title = h("h3", {}, "Vergelijking met eerdere jaren");
  const sub = h("div", { class: "chart-sub" });
  const seriesRow = h("div", { class: "segmented years-series", role: "group", "aria-label": "Wat vergelijken" });
  const legend = h("div", { class: "legend years-legend", role: "group", "aria-label": "Jaren in de grafiek" });
  const chart = h("div", { class: "chart" });
  const note = h("p", { class: "secondary years-note" });
  const tableWrap = h("div", { class: "table-wrap" });
  const node = h("section", { class: "card chart-card years-card" },
    h("div", { class: "chart-head" }, h("div", {}, title, sub)), seriesRow, legend, chart, note, tableWrap);

  let seq = 0, res = null, series = 0, part = null;
  let lastKey = "", lastAt = 0; // the query shown (or being loaded) and when
  const shown = new Set(); // keys of the years in the chart: "y0", "y1", …, "avg"
  const clear = () => { for (const n of [seriesRow, legend, chart, note, tableWrap]) n.replaceChildren(); };

  /** Loads the comparison; the same query again within a minute keeps what is shown (the tab redraws often). */
  async function load(q) {
    const p = new URLSearchParams({ kind: q.kind, view: q.view });
    if (q.device) p.set(q.kind === "heating" ? "room" : "device", q.device);
    if (q.cuid) p.set("cuid", q.cuid);
    const key = `${p}&part=${q.part || ""}`;
    if (key === lastKey && Date.now() - lastAt < 60e3) return;
    part = q.part || null;
    if (key !== lastKey) { res = null; clear(); } // another device or view: never the old figures under the new choice
    lastKey = key;
    lastAt = Date.now();
    const my = ++seq;
    sub.textContent = "Laden…";
    try {
      const r = await api("GET", `/api/history/compare?${p}`);
      if (my !== seq) return;
      const sameShape = res && res.years.length === r.years.length && res.series.map((s) => s.key).join() === r.series.map((s) => s.key).join();
      res = r;
      if (!sameShape) {
        series = 0;
        shown.clear();
        shown.add("y0");
        if (r.years.length > 1) shown.add("y1");
        if (r.average) shown.add("avg");
      }
      draw();
    } catch (e) {
      if (my !== seq) return;
      res = null;
      lastAt = 0; // try again on the next draw
      sub.textContent = e.message;
      clear();
    }
  }

  /** The rows of the comparison: every year, and the average after the previous year. */
  function rows() {
    const out = res.years.map((y, i) => ({ key: `y${i}`, year: y, color: i < 2 ? COLORS[i] : OLDER[(i - 2) % OLDER.length] }));
    if (res.average) out.splice(Math.min(2, out.length), 0, { key: "avg", year: res.average, color: COLORS[2], average: true });
    return out;
  }

  /** The indexes of the series shown: those of the part, or all. */
  function partSeries() {
    const all = res.series.map((_, i) => i);
    if (!part) return all;
    if (part === "electricity" && res.series.every((x) => x.key === "total_eur")) return all;
    return all.filter((i) => PART_KEYS[part].includes(res.series[i].key));
  }

  function draw() {
    if (res.empty || !res.years.length) {
      sub.textContent = "Er is nog geen afgeronde dag in deze periode.";
      clear();
      return;
    }
    const idx = partSeries();
    if (!idx.length) {
      sub.textContent = `Geen ${part === "gas" ? "gas" : "stroom"} in deze periode.`;
      clear();
      return;
    }
    if (!idx.includes(series)) series = idx[0];
    const s = res.series[series];
    const from = parseDate(res.from), to = parseDate(res.to);
    sub.textContent = `${dayLong.format(from)} ${from.getFullYear()} t/m ${dayLong.format(to)} ${to.getFullYear()}`
      + (BASIS[res.basis] ? ` (${BASIS[res.basis]})` : "") + ", elk jaar dezelfde dagen";
    // a month that occurs twice (a period of 13 months) gets its year
    const twice = (m) => res.months.filter((x) => x.month === m.month).length > 1;
    const mName = (m, f) => monthName(m.month, f) + (twice(m) ? ` ${f === monthShort ? "'" + String(m.year).slice(2) : m.year}` : "");

    seriesRow.hidden = idx.length < 2;
    seriesRow.replaceChildren(...idx.map((i) => h("button", { type: "button", "aria-pressed": String(res.series[i] === s),
      onclick: () => { series = i; draw(); } }, res.series[i].label)));

    const all = rows();
    legend.replaceChildren(...all.map((r) => {
      const key = h("span", { class: "key" });
      key.style.background = r.color;
      return h("button", { type: "button", class: "legend-toggle", "aria-pressed": String(shown.has(r.key)),
        title: shown.has(r.key) ? "Verberg in de grafiek" : "Toon in de grafiek",
        onclick: () => { if (shown.has(r.key)) shown.delete(r.key); else shown.add(r.key); draw(); } }, key, r.year.label);
    }));

    const si = res.series.indexOf(s);
    const visible = all.filter((r) => shown.has(r.key));
    const buckets = res.months.map((m, i) => {
      const values = {};
      for (const r of visible) values[r.key] = r.year.cells[i].values[si];
      return { month: m, index: i, values, complete: visible.every((r) => r.year.cells[i].complete || r.year.cells[i].values[si] == null) };
    });
    columnChart(chart, {
      buckets,
      series: visible.map((r) => ({ key: r.key, name: r.year.label, color: r.color, sign: 1 })),
      format: (v) => formatValue(v, s.unit),
      axisFormat: (v) => (s.unit === "EUR" ? `€ ${fmt.n0(v)}` : fmt.n0(v)),
      title: (b) => mName(b.month, monthLong) + (b.month.partial ? " (deel)" : ""),
      tickLabel: (b) => mName(b.month, monthShort),
      signedAxis: true,
      markIncomplete: true,
      label: `${s.label} per maand, per jaar`,
    });

    const partial = res.months.filter((m) => m.partial).map((m) => mName(m, monthLong));
    const parts = [];
    if (partial.length) parts.push(`${partial.join(" en ")} ${partial.length > 1 ? "tellen" : "telt"} alleen de dagen in de periode, in elk jaar dezelfde.`);
    if (res.average) parts.push(`Gemiddeld: de jaren voor ${res.years[1].label}, alleen volledige maanden.`);
    parts.push("* = niet volledig gemeten of berekend.");
    note.textContent = parts.join(" ");

    // the table: months as rows, every year as a column, change against last year
    const cell = (c, v) => h("td", { class: c && !c.complete && v != null ? "incomplete" : "" },
      v == null ? "–" : formatValue(v, s.unit) + (c && !c.complete ? " *" : ""));
    const head = ["Maand", ...all.map((r) => r.year.label), ...(res.years.length > 1 ? ["t.o.v. vorig jaar"] : [])];
    const body = res.months.map((m, i) => h("tr", {},
      h("th", { scope: "row" }, mName(m, monthLong) + (m.partial ? " (deel)" : "")),
      ...all.map((r) => cell(r.year.cells[i], r.year.cells[i].values[si])),
      ...(res.years.length > 1 ? [h("td", { class: changeClass(res.change[i][si]) }, pct(res.change[i][si]))] : [])));
    const total = h("tr", { class: "total" },
      h("th", { scope: "row" }, "Tot nu toe"),
      ...all.map((r) => cell(r.year, r.year.total[si])),
      ...(res.years.length > 1 ? [h("td", { class: changeClass(res.change_total[si]) }, pct(res.change_total[si]))] : []));
    tableWrap.replaceChildren(h("table", { class: "data years-table" },
      h("thead", {}, h("tr", {}, ...head.map((t) => h("th", { scope: "col" }, t)))),
      h("tbody", {}, ...body, total)));
  }

  // higher usage or costs than last year is the warning colour, lower the good one
  const changeClass = (v) => (v == null || v === 0 ? "" : v > 0 ? "change-up" : "change-down");

  return { node, load };
}
