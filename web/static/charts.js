// Small SVG chart helpers: sparkline, time line chart with crosshair, and a
// column chart with import above and export below one zero baseline.
// Labels are always inserted with textContent.

const SVG = "http://www.w3.org/2000/svg";

function el(name, attrs = {}, parent) {
  const node = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
  if (parent) parent.appendChild(node);
  return node;
}

function text(parent, x, y, value, anchor = "middle", baseline = "auto") {
  const t = el("text", { x, y, "text-anchor": anchor, "dominant-baseline": baseline }, parent);
  t.textContent = value;
  return t;
}

/** Nice round tick values covering [min, max]. */
export function niceTicks(min, max, count = 4) {
  if (min === max) { max = min + 1; }
  const span = max - min;
  const raw = span / count;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => span / s <= count) || 10 * mag;
  const lo = Math.floor(min / step) * step;
  const hi = Math.ceil(max / step) * step;
  const ticks = [];
  for (let v = lo; v <= hi + step / 2; v += step) ticks.push(Math.abs(v) < step / 1e6 ? 0 : v);
  return ticks;
}

// ---------- tooltip ----------
const tip = () => document.getElementById("tooltip");

export function showTooltip(clientX, clientY, title, rows) {
  const t = tip();
  if (!t) return;
  t.replaceChildren();
  const h = document.createElement("div");
  h.className = "tt-title";
  h.textContent = title;
  t.appendChild(h);
  for (const r of rows) {
    const row = document.createElement("div");
    row.className = "tt-row";
    const key = document.createElement("i");
    key.className = "line";
    key.style.background = r.color;
    const b = document.createElement("b");
    b.textContent = r.value;
    const s = document.createElement("span");
    s.textContent = r.label;
    row.append(key, b, s);
    t.appendChild(row);
  }
  t.hidden = false;
  const pad = 14;
  const w = t.offsetWidth, hgt = t.offsetHeight;
  let x = clientX + pad, y = clientY - hgt - pad;
  if (x + w > window.innerWidth - 8) x = clientX - w - pad;
  if (y < 8) y = clientY + pad;
  t.style.left = `${Math.max(8, x)}px`;
  t.style.top = `${y}px`;
}

export function hideTooltip() {
  const t = tip();
  if (t) t.hidden = true;
}

// keep charts responsive: re-render when the container width changes
const observers = new WeakMap();
function observe(container, render) {
  let last = container.clientWidth;
  const prev = observers.get(container);
  if (prev) prev.disconnect();
  const ro = new ResizeObserver(() => {
    if (Math.abs(container.clientWidth - last) > 2) {
      last = container.clientWidth;
      render();
    }
  });
  ro.observe(container);
  observers.set(container, ro);
}

// ---------- sparkline ----------
/**
 * points: [{t: ms, v: number}], opts: {from, to, color, height, zeroLine}
 */
export function sparkline(container, points, opts = {}) {
  const width = container.clientWidth;
  if (!width) return; // not laid out yet; the next update draws it
  const height = opts.height || 44;
  const svg = el("svg", { viewBox: `0 0 ${width} ${height}`, width, height, "aria-hidden": "true" });
  container.replaceChildren(svg);
  if (points.length < 2) return;
  const from = opts.from ?? points[0].t;
  const to = opts.to ?? points[points.length - 1].t;
  let min = Math.min(...points.map((p) => p.v));
  let max = Math.max(...points.map((p) => p.v));
  if (opts.zeroLine) { min = Math.min(min, 0); max = Math.max(max, 0); }
  if (max - min < 1e-9) { max += 1; min -= 1; }
  const pad = 4;
  const x = (t) => ((t - from) / (to - from || 1)) * (width - pad * 2) + pad;
  const y = (v) => height - pad - ((v - min) / (max - min)) * (height - pad * 2);
  if (opts.zeroLine && min < 0 && max > 0) {
    el("line", { x1: 0, x2: width, y1: y(0), y2: y(0), stroke: "var(--axis)", "stroke-width": 1 }, svg);
  }
  const d = points.map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join("");
  const base = opts.zeroLine && min < 0 ? y(0) : height - pad;
  el("path", {
    d: `${d}L${x(points[points.length - 1].t).toFixed(1)},${base}L${x(points[0].t).toFixed(1)},${base}Z`,
    fill: opts.color || "var(--accent)", "fill-opacity": 0.1, stroke: "none",
  }, svg);
  el("path", { d, fill: "none", stroke: opts.color || "var(--accent)", "stroke-width": 2, "stroke-linejoin": "round", "stroke-linecap": "round" }, svg);
  const last = points[points.length - 1];
  el("circle", { cx: x(last.t), cy: y(last.v), r: 4, fill: opts.color || "var(--accent)", stroke: "var(--surface)", "stroke-width": 2 }, svg);
}

// ---------- time axis ----------
const DAY = 86400000;
function timeTicks(from, to, width) {
  const span = to - from;
  const maxTicks = Math.max(2, Math.floor(width / 60));
  const steps = [15 * 60e3, 30 * 60e3, 3600e3, 2 * 3600e3, 3 * 3600e3, 4 * 3600e3, 6 * 3600e3, 12 * 3600e3, DAY, 2 * DAY, 3 * DAY, 7 * DAY, 14 * DAY];
  const step = steps.find((s) => span / s <= maxTicks) || 30 * DAY;
  const ticks = [];
  const start = new Date(from);
  if (step >= DAY) {
    start.setHours(0, 0, 0, 0);
  } else {
    start.setMinutes(0, 0, 0);
  }
  for (let t = start.getTime(); t <= to; t += step) {
    // re-align to local midnight across DST changes
    const d = new Date(t);
    if (step >= DAY && d.getHours() !== 0) { d.setHours(d.getHours() < 12 ? 0 : 24, 0, 0, 0); t = d.getTime(); }
    if (t >= from) ticks.push(t);
  }
  const fmt = step >= DAY
    ? new Intl.DateTimeFormat("nl-NL", { weekday: span <= 8 * DAY ? "short" : undefined, day: "numeric", month: span > 8 * DAY ? "short" : undefined })
    : new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit" });
  return ticks.map((t) => ({ t, label: fmt.format(t) }));
}

// ---------- line chart ----------
/**
 * opts: {series: [{name, color, points: [{t, v}], dash}], from, to, format(v) -> string,
 *        axisFormat(v), title(t) -> string, height, area: bool,
 *        spans: [{from, to, color}] (shaded time ranges behind the lines)}
 * A series with dash (an SVG dash array, e.g. "4 4") is drawn dashed,
 * without area and never broken at gaps (a target or a limit).
 */
export function lineChart(container, opts) {
  const render = () => drawLine(container, opts);
  render();
  observe(container, render);
}

function drawLine(container, opts) {
  const width = Math.max(container.clientWidth, 200);
  const height = opts.height || 220;
  const m = { top: 10, right: 12, bottom: 26, left: 48 };
  const svg = el("svg", { viewBox: `0 0 ${width} ${height}`, role: "img", "aria-label": opts.label || "grafiek" });
  container.replaceChildren(svg);
  const all = opts.series.flatMap((s) => s.points);
  if (all.length === 0) {
    container.replaceChildren(Object.assign(document.createElement("div"), { className: "chart-empty", textContent: "Nog geen gegevens in deze periode." }));
    return;
  }
  // zero: false scales to the data only (voltage sits around 230 V)
  const floor = opts.zero === false ? [] : [0];
  let min = Math.min(...floor, ...all.map((p) => p.v));
  let max = Math.max(...floor, ...all.map((p) => p.v));
  const ticks = niceTicks(min, max, 4);
  min = ticks[0]; max = ticks[ticks.length - 1];
  const pw = width - m.left - m.right, ph = height - m.top - m.bottom;
  const x = (t) => m.left + ((t - opts.from) / (opts.to - opts.from)) * pw;
  const y = (v) => m.top + ph - ((v - min) / (max - min || 1)) * ph;

  for (const v of ticks) {
    el("line", { x1: m.left, x2: width - m.right, y1: y(v), y2: y(v), class: v === 0 ? "baseline" : "gridline" }, svg);
    text(svg, m.left - 8, y(v), (opts.axisFormat || opts.format)(v), "end", "middle");
  }
  for (const tk of timeTicks(opts.from, opts.to, pw)) {
    text(svg, x(tk.t), height - 6, tk.label);
  }
  for (const sp of opts.spans || []) {
    const a = x(Math.max(sp.from, opts.from)), b = x(Math.min(sp.to, opts.to));
    if (b > a) el("rect", { x: a, y: m.top, width: b - a, height: ph, fill: sp.color, "fill-opacity": 0.12 }, svg);
  }

  const gapLimit = opts.gapMs || Infinity;
  for (const s of opts.series) {
    if (!s.points.length) continue;
    let d = "";
    let segStart = null, prev = null;
    let area = "";
    const closeArea = () => {
      if (segStart !== null && prev !== null) area += `L${x(prev.t).toFixed(1)},${y(0).toFixed(1)}L${x(segStart.t).toFixed(1)},${y(0).toFixed(1)}Z`;
    };
    for (const p of s.points) {
      const gap = prev && !s.dash && p.t - prev.t > gapLimit;
      if (!prev || gap) {
        if (gap) closeArea();
        d += `M${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`;
        area += `M${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`;
        segStart = p;
      } else {
        d += `L${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`;
        area += `L${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`;
      }
      prev = p;
    }
    closeArea();
    if (opts.area !== false && !s.dash) el("path", { d: area, fill: s.color, "fill-opacity": 0.1 }, svg);
    el("path", { d, fill: "none", stroke: s.color, "stroke-width": s.dash ? 1.5 : 2, "stroke-linejoin": "round", "stroke-linecap": "round", ...(s.dash ? { "stroke-dasharray": s.dash } : {}) }, svg);
  }

  // crosshair + tooltip
  const cross = el("line", { y1: m.top, y2: m.top + ph, class: "crosshair", visibility: "hidden" }, svg);
  const dots = opts.series.map((s) => el("circle", { r: 4, fill: s.color, stroke: "var(--surface)", "stroke-width": 2, visibility: "hidden" }, svg));
  const hit = el("rect", { x: m.left, y: m.top, width: pw, height: ph, fill: "transparent", tabindex: 0 }, svg);
  const nearest = (pts, t) => {
    let lo = 0, hi = pts.length - 1;
    while (lo < hi) { const mid = (lo + hi) >> 1; if (pts[mid].t < t) lo = mid + 1; else hi = mid; }
    if (lo > 0 && Math.abs(pts[lo - 1].t - t) < Math.abs(pts[lo].t - t)) lo--;
    return pts[lo];
  };
  const ref = opts.series.reduce((a, s) => (s.points.length > a.points.length ? s : a), opts.series[0]);
  const move = (clientX, clientY) => {
    const box = svg.getBoundingClientRect();
    const px = ((clientX - box.left) / box.width) * width;
    const t = opts.from + ((px - m.left) / pw) * (opts.to - opts.from);
    const p = nearest(ref.points, t);
    if (!p) return;
    cross.setAttribute("x1", x(p.t)); cross.setAttribute("x2", x(p.t));
    cross.setAttribute("visibility", "visible");
    const rows = [];
    opts.series.forEach((s, i) => {
      const q = s.points.length ? nearest(s.points, p.t) : null;
      if (q && Math.abs(q.t - p.t) <= (opts.stepMs || 60e3)) {
        dots[i].setAttribute("cx", x(q.t)); dots[i].setAttribute("cy", y(q.v)); dots[i].setAttribute("visibility", "visible");
        rows.push({ color: s.color, value: opts.format(q.v, q), label: s.name });
      } else {
        dots[i].setAttribute("visibility", "hidden");
      }
    });
    showTooltip(clientX, clientY, opts.title(p.t), rows);
  };
  const leave = () => {
    cross.setAttribute("visibility", "hidden");
    dots.forEach((d) => d.setAttribute("visibility", "hidden"));
    hideTooltip();
  };
  hit.addEventListener("pointermove", (e) => move(e.clientX, e.clientY));
  hit.addEventListener("pointerdown", (e) => move(e.clientX, e.clientY));
  hit.addEventListener("pointerleave", leave);
  hit.addEventListener("blur", leave);
  hit.addEventListener("focus", () => {
    const last = ref.points[ref.points.length - 1];
    const box = svg.getBoundingClientRect();
    move(box.left + (x(last.t) / width) * box.width, box.top + 20);
  });
}

// ---------- column chart ----------
/**
 * opts: {buckets: [{start, values: {key: number|null}}], series: [{key, name, color, sign: 1|-1}],
 *        format(v), axisFormat(v), title(bucket), tickLabel(bucket, i, n) -> string|null, height}
 * Series with sign -1 are drawn below the baseline (e.g. teruglevering).
 * markIncomplete dims the bars of buckets with complete: false and puts a
 * ring on the baseline, so an incomplete bucket differs from a real zero.
 * A series with total: true is drawn in its own lane to the right of the
 * others, with its signed value (a negative total goes below the baseline).
 * Optional markerIndex draws a line at that bucket (with markerLabel above
 * it) and, with markerColor, draws that bucket's bars in that colour;
 * dimBeforeMarker fades the bars before it (e.g. quarter hours that passed).
 * stacked: true stacks the up series in one lane (the parts of one total,
 * e.g. gas for heating and for hot water), with square ends.
 */
export function columnChart(container, opts) {
  const render = () => drawColumns(container, opts);
  render();
  observe(container, render);
}

let patternId = 0;
function drawColumns(container, opts) {
  const width = Math.max(container.clientWidth, 200);
  const height = opts.height || 220;
  const m = { top: 10, right: 12, bottom: 26, left: 48 };
  const n = opts.buckets.length;
  if (n === 0) {
    container.replaceChildren(Object.assign(document.createElement("div"), { className: "chart-empty", textContent: "Nog geen gegevens in deze periode." }));
    return;
  }
  const svg = el("svg", { viewBox: `0 0 ${width} ${height}`, role: "img", "aria-label": opts.label || "grafiek" });
  container.replaceChildren(svg);
  let max = 0, min = 0;
  for (const b of opts.buckets) {
    if (opts.stacked) {
      max = Math.max(max, opts.series.reduce((a, s) => a + (s.sign >= 0 ? b.values[s.key] || 0 : 0), 0));
      continue;
    }
    for (const s of opts.series) {
      const v = b.values[s.key];
      if (v == null) continue;
      if (s.sign < 0 && !s.total) min = Math.min(min, -v); else { max = Math.max(max, v); min = Math.min(min, v); }
    }
  }
  if (max === 0 && min === 0) max = 1;
  const ticks = niceTicks(min, max, 4);
  min = ticks[0]; max = ticks[ticks.length - 1];
  const pw = width - m.left - m.right, ph = height - m.top - m.bottom;
  const y = (v) => m.top + ph - ((v - min) / (max - min || 1)) * ph;
  for (const v of ticks) {
    el("line", { x1: m.left, x2: width - m.right, y1: y(v), y2: y(v), class: v === 0 ? "baseline" : "gridline" }, svg);
    text(svg, m.left - 8, y(v), (opts.axisFormat || opts.format)(opts.signedAxis ? v : Math.abs(v)), "end", "middle");
  }
  const band = pw / n;
  // optional marker, e.g. the current quarter hour
  if (opts.markerIndex != null && opts.markerIndex >= 0 && opts.markerIndex < n) {
    const mx = m.left + band * opts.markerIndex + band / 2;
    el("line", { x1: mx, x2: mx, y1: m.top, y2: m.top + ph, class: "crosshair" }, svg);
    if (opts.markerLabel) text(svg, mx, m.top - 1, opts.markerLabel);
  }
  let hatch;
  if (opts.buckets.some((b) => b.hatched)) {
    const id = "hatch-" + ++patternId;
    const pattern = el("pattern", { id, width: 6, height: 6, patternUnits: "userSpaceOnUse" }, el("defs", {}, svg));
    el("rect", { width: 6, height: 6, fill: "#91d4ff" }, pattern);
    el("path", { d: "M-1 1L1 -1M0 6L6 0M5 7L7 5", stroke: "#397fae", "stroke-width": 1.5 }, pattern);
    hatch = "url(#" + id + ")";
  }
  const up = opts.series.filter((s) => s.sign >= 0 && !s.total);
  const down = opts.series.filter((s) => s.sign < 0 && !s.total);
  const totals = opts.series.filter((s) => s.total);
  const base = opts.stacked ? 1 : Math.max(up.length, down.length, 1);
  const lanes = base + totals.length;
  const barW = Math.max(1, Math.min(24, (band - 2) / lanes - (band > 6 ? 2 : 0.5)));
  const r = opts.stacked ? 0 : Math.min(4, barW / 2);
  // column with rounded data end, square at the baseline (or at from, the
  // top of the part below it when stacked)
  const column = (cx, v, color, from = 0) => {
    const y0 = y(from), y1 = y(from + v);
    const h = Math.abs(y0 - y1);
    if (h < 0.5) return null;
    const rr = Math.min(r, h);
    const x0 = cx - barW / 2, x1 = cx + barW / 2;
    const d = v >= 0
      ? `M${x0},${y0}V${y1 + rr}Q${x0},${y1} ${x0 + rr},${y1}H${x1 - rr}Q${x1},${y1} ${x1},${y1 + rr}V${y0}Z`
      : `M${x0},${y0}V${y1 - rr}Q${x0},${y1} ${x0 + rr},${y1}H${x1 - rr}Q${x1},${y1} ${x1},${y1 - rr}V${y0}Z`;
    return el("path", { d, fill: color, class: "bar" }, svg);
  };
  const labelEvery = opts.labelEvery || Math.max(1, Math.ceil(n / Math.max(2, Math.floor(pw / 46))));
  opts.buckets.forEach((b, i) => {
    const center = m.left + band * i + band / 2;
    const marks = [];
    // lane slots: the up and down series centred in the first base slots,
    // the totals after them
    const place = (list, sign, first) => {
      list.forEach((s, j) => {
        const v = b.values[s.key];
        if (v == null) return;
        const offset = (first + j - (lanes - 1) / 2) * (barW + 2);
        const current = i === opts.markerIndex && opts.markerColor;
        const mark = column(center + offset, sign * v, current ? opts.markerColor : b.hatched ? hatch : s.color);
        if (mark) {
          if (s.total) mark.classList.add("total");
          if (opts.markIncomplete && b.complete === false) mark.classList.add("incomplete");
          if (current) mark.classList.add("current");
          else if (opts.dimBeforeMarker && i < opts.markerIndex) mark.classList.add("past");
          marks.push(mark);
        }
      });
    };
    if (opts.stacked) {
      let acc = 0;
      for (const s of up) {
        const v = b.values[s.key];
        if (!v) continue;
        const mark = column(center, v, s.color, acc);
        acc += v;
        if (mark) marks.push(mark);
      }
    } else place(up, 1, (base - up.length) / 2);
    place(down, -1, (base - down.length) / 2);
    place(totals, 1, base);
    if (opts.markIncomplete && b.complete === false) el("circle", { cx: center, cy: y(0) - 5, r: 3, class: "incomplete-mark" }, svg);
    const label = opts.tickLabel ? opts.tickLabel(b, i, n) : null;
    if (label && i % labelEvery === 0) text(svg, center, height - 6, label);
    const hit = el("rect", { x: m.left + band * i, y: m.top, width: band, height: ph, fill: "transparent", tabindex: 0 }, svg);
    const rows = opts.series.filter((s) => b.values[s.key] != null).map((s) => ({ color: b.hatched ? "#91d4ff" : s.color, value: opts.format(b.values[s.key]), label: b.label || s.name }));
    const show = (cx, cy) => { marks.forEach((mk) => mk.classList.add("hover")); showTooltip(cx, cy, opts.title(b), rows); };
    const hide = () => { marks.forEach((mk) => mk.classList.remove("hover")); hideTooltip(); };
    hit.addEventListener("pointermove", (e) => show(e.clientX, e.clientY));
    hit.addEventListener("pointerdown", (e) => show(e.clientX, e.clientY));
    hit.addEventListener("pointerleave", hide);
    hit.addEventListener("focus", () => { const bx = hit.getBoundingClientRect(); show(bx.left + bx.width / 2, bx.top + 20); });
    hit.addEventListener("blur", hide);
  });
}

// ---------- heat grid ----------

const HEAT_LEGEND = [
  { kind: "zero", text: "gemeten, geen gebruik" },
  { kind: "low", text: "soms" },
  { kind: "high", text: "vaak" },
  { kind: "none", text: "onbekend (niet gemeten)" },
];
// the legend entry of a marked cell: a start the user registered, not measured
const HEAT_MARK_LEGEND = { kind: "mark", text: "geregistreerde start" };

function html(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) if (v != null) node.setAttribute(k, v);
  for (const c of children) if (c != null) node.append(c);
  return node;
}

/**
 * heatGrid(cells, opts) draws rows × columns of values as shaded cells, for a
 * pattern such as weekday × hour. cells[r][c] is a number (0: measured, not
 * used) or null (nothing measured there: hatched, "geen metingen"). A shade is
 * its value against the largest value of the grid. It is a table, so a screen
 * reader reads it cell by cell: every cell has its text (labels.cell), and
 * every row takes the keyboard focus and says its summary (labels.row).
 * opts: rows (row labels), cols (column labels, "" for none), caption (what
 * the grid shows), labels { cell(r, from, to, v, max), row(r, values) } (from
 * and to are column indexes, to exclusive; max is the largest value shown), legend (true for the default, or
 * [{kind: "zero"|"low"|"high"|"none", text}]), compact (n: sum each n columns
 * into one block, for a narrow screen; a block is null only when all its cells are),
 * marks (optional, the same shape as cells: a count per cell, such as starts
 * the user registered; a cell with a count gets a dot, the cell text gets the
 * count as its sixth argument, and the default legend explains the dot).
 * Returns the node.
 */
export function heatGrid(cells, opts = {}) {
  const block = Math.max(1, Math.floor(opts.compact || 1));
  const width = cells[0]?.length || 0;
  const starts = [];
  for (let c = 0; c < width; c += block) starts.push(c);
  const grid = cells.map((row) => starts.map((c0) => {
    const part = row.slice(c0, c0 + block).filter((v) => v != null);
    return part.length ? part.reduce((a, b) => a + b, 0) : null;
  }));
  const max = Math.max(0, ...grid.flat().filter((v) => v != null));
  const markGrid = (opts.marks || []).map((row) => starts.map((c0) => (row || []).slice(c0, c0 + block).reduce((a, b) => a + (b > 0 ? b : 0), 0)));
  const anyMark = markGrid.some((row) => row.some((m) => m > 0));
  const cellText = opts.labels?.cell || ((r, from, to, v) => (v == null ? "geen metingen" : String(v)));
  const rowText = opts.labels?.row || null;

  const head = html("tr", {}, html("th", { scope: "col" }),
    ...starts.map((c0) => html("th", { scope: "col" }, opts.cols?.[c0] ?? "")));
  const body = grid.map((row, r) => {
    const tr = html("tr", { tabindex: "0" },
      html("th", { scope: "row" }, opts.rows?.[r] ?? ""),
      ...row.map((v, i) => {
        const from = starts[i];
        const mark = markGrid[r]?.[i] || 0;
        const text = cellText(r, from, Math.min(from + block, width), v, max, mark);
        const span = html("span", { class: v == null ? "hm none" : "hm", role: "img", "aria-label": text, title: text },
          mark > 0 ? html("i", { class: "hm-dot", "aria-hidden": "true" }) : null);
        if (v != null) span.style.setProperty("--v", max > 0 ? (v / max).toFixed(3) : "0");
        return html("td", {}, span);
      }));
    if (rowText) tr.setAttribute("aria-label", rowText(r, cells[r]));
    return tr;
  });
  const table = html("table", { class: `heatgrid${block > 1 ? " compact" : ""}` },
    opts.caption ? html("caption", { class: "sr-only" }, opts.caption) : null,
    html("thead", {}, head), html("tbody", {}, ...body));
  table.style.setProperty("--cols", String(starts.length));
  const legend = opts.legend === true ? (anyMark ? [...HEAT_LEGEND, HEAT_MARK_LEGEND] : HEAT_LEGEND) : opts.legend;
  if (!legend) return table;
  return html("div", { class: "heatgrid-wrap" }, table,
    html("div", { class: "legend heatgrid-legend" }, ...legend.map((l) => html("span", {}, html("i", { class: `hm-key ${l.kind}`, "aria-hidden": "true" }), l.text))));
}

// ---------- time chart with layers ----------
const HOUR = 3600e3;
const tzHour = (t, tz) => Number(new Intl.DateTimeFormat("en-GB", { hour: "2-digit", hourCycle: "h23", timeZone: tz }).format(t));

/** The margins of a timeChart: the room of its axis labels (windRow lines up with them). */
export function timeChartMargins(opts) {
  return { top: opts.marks?.length ? 16 : 8, right: opts.right ? 36 : 10, bottom: opts.xLabels === false ? 6 : 22, left: 34 };
}

/**
 * timeChart(container, opts) draws layers over one time axis (weather
 * forecast; the stacked panels of the climate advice share it). opts: {from,
 * to (ms), tz, height, label (what it shows, for screen readers),
 * left: {format(v), zero (include 0, default false), min, max},
 * right: {min, max, format(v)} (optional second axis, e.g. 0–100 %),
 * marks: [{t, label}] (vertical lines, e.g. the start of a day),
 * layers: [{kind: "line"|"bars"|"band", name, color, axis: "left"|"right",
 * dash, points: [{t, v}] or, for a band, [{t, lo, hi}]}],
 * bars: {max} (bars without an axis have their own scale from 0, drawn in
 * the lower part; max: the value of a full bar, default the largest bar; a
 * bar layer with axis "left" is drawn on the left axis instead, e.g. a price
 * in €; bars are signed: a negative value goes down from the zero line, a 0
 * is a hairline on it; step: the time a bar covers in ms, default an hour),
 * xLabels (false: no hour labels, for an upper panel of a stack that shares
 * the time axis of the one below), xStep (ms: labels at every multiple of
 * it, e.g. half hours on a 2-hour chart, instead of whole hours),
 * shade: [{from, to, label}] (time ranges greyed out behind the layers, e.g.
 * where the values are unknown; the label is written in when it fits),
 * title(t) (tooltip title),
 * format(layer, point) (tooltip value)}.
 * A point with v (or lo/hi) null is unknown: a line breaks there and no
 * bar is drawn, so unknown is never shown as 0. Redraws on resize.
 * The container takes the keyboard focus (outside the svg, which is one
 * image for screen readers): the arrow keys step through the times and a
 * live text says the values. Returns the margins (timeChartMargins).
 */
export function timeChart(container, opts) {
  const render = () => drawTime(container, opts);
  container.setAttribute("tabindex", "0");
  container.setAttribute("role", "group");
  container.setAttribute("aria-label", `${opts.label || "grafiek"} (pijltjestoetsen: per tijdstip)`);
  render();
  observe(container, render);
  return timeChartMargins(opts);
}

function drawTime(container, opts) {
  const width = Math.max(container.clientWidth, 200);
  const height = opts.height || 190;
  const m = timeChartMargins(opts);
  const svg = el("svg", { viewBox: `0 0 ${width} ${height}`, role: "img", "aria-label": opts.label || "grafiek" });
  container.replaceChildren(svg);
  const pw = width - m.left - m.right, ph = height - m.top - m.bottom;
  const x = (t) => m.left + ((t - opts.from) / (opts.to - opts.from || 1)) * pw;
  const known = (v) => typeof v === "number" && Number.isFinite(v);

  // left axis: the lines and bands on it, and bars that are drawn on it (from 0)
  const onLeft = (l) => (l.kind === "bars" ? l.axis === "left" : (l.axis || "left") === "left");
  const leftBars = opts.layers.some((l) => l.kind === "bars" && l.axis === "left");
  const leftVals = opts.layers.filter(onLeft)
    .flatMap((l) => l.points.flatMap((p) => (l.kind === "band" ? [p.lo, p.hi] : [p.v]))).filter(known);
  const zero = opts.left?.zero || leftBars;
  let lo = opts.left?.min ?? Math.min(...leftVals, ...(zero ? [0] : []));
  let hi = opts.left?.max ?? Math.max(...leftVals, ...(zero ? [0] : []));
  if (!leftVals.length && opts.left?.min == null) { lo = 0; hi = 1; }
  const ticks = niceTicks(lo, hi, Math.max(2, Math.min(4, Math.floor(ph / 40))));
  lo = ticks[0]; hi = ticks[ticks.length - 1];
  const yl = (v) => m.top + ph - ((v - lo) / (hi - lo || 1)) * ph;
  const fmtL = opts.left?.format || String;
  for (const v of ticks) {
    el("line", { x1: m.left, x2: width - m.right, y1: yl(v), y2: yl(v), class: "gridline" }, svg);
    text(svg, m.left - 5, yl(v), fmtL(v), "end", "middle");
  }
  const r = opts.right;
  const yr = r ? (v) => m.top + ph - ((v - r.min) / (r.max - r.min || 1)) * ph : null;
  if (r) for (const v of [r.min, (r.min + r.max) / 2, r.max]) text(svg, width - m.right + 5, yr(v), (r.format || String)(v), "start", "middle");

  // hour labels at a step that fits, in the gateway's zone
  const hours = Math.round((opts.to - opts.from) / HOUR);
  const step = [1, 2, 3, 4, 6, 12].find((s) => (pw / hours) * s >= 44) || 24;
  const hourFmt = new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit", timeZone: opts.tz });
  if (opts.xLabels !== false && opts.xStep) {
    for (let t = Math.ceil(opts.from / opts.xStep) * opts.xStep; t <= opts.to; t += opts.xStep) text(svg, x(t), height - 6, hourFmt.format(t));
  } else if (opts.xLabels !== false) {
    for (let t = Math.ceil(opts.from / HOUR) * HOUR; t <= opts.to; t += HOUR) {
      if (tzHour(t, opts.tz) % step === 0) text(svg, x(t), height - 6, hourFmt.format(t));
    }
  }
  for (const s of opts.shade || []) {
    const x1 = x(Math.max(s.from, opts.from)), x2 = x(Math.min(s.to, opts.to));
    if (!(x2 > x1)) continue;
    el("rect", { x: x1, y: m.top, width: x2 - x1, height: ph, class: "shade" }, svg);
    if (s.label && x2 - x1 >= s.label.length * 6 + 8) text(svg, (x1 + x2) / 2, m.top + ph / 2, s.label, "middle", "middle").setAttribute("class", "shade-label");
  }
  for (const mk of opts.marks || []) {
    if (mk.t <= opts.from || mk.t >= opts.to) continue;
    el("line", { x1: x(mk.t), x2: x(mk.t), y1: m.top - 12, y2: m.top + ph, class: "daymark" }, svg);
    text(svg, x(mk.t) + 3, m.top - 4, mk.label, "start");
  }

  // bars, signed: on the left axis, or on their own scale in the lower 60 % of the plot
  const ownBars = opts.layers.filter((l) => l.kind === "bars" && l.axis !== "left");
  const ownVals = ownBars.flatMap((l) => l.points.map((p) => p.v)).filter(known);
  const ownMax = opts.bars?.max ?? Math.max(0, ...ownVals);
  const ownMin = Math.min(0, ...ownVals);
  const ownY = (v) => m.top + ph - ((Math.min(v, ownMax) - ownMin) / (ownMax - ownMin || 1)) * ph * 0.6;
  let baseline = null;
  for (const l of opts.layers.filter((q) => q.kind === "bars")) {
    const yb = l.axis === "left" ? yl : ownY;
    const y0 = yb(0);
    const w = Math.max(1, ((l.step || HOUR) / (opts.to - opts.from || 1)) * pw * 0.6);
    for (const p of l.points) {
      if (!known(p.v)) continue; // unknown: nothing, never a 0
      if (l.axis !== "left" && ownMax <= 0 && ownMin >= 0) continue;
      const y1 = yb(p.v);
      el("rect", { x: x(p.t) - w / 2, y: Math.min(y0, y1), width: w, height: Math.max(0.5, Math.abs(y1 - y0)), fill: l.color, class: p.v < 0 ? "bar neg" : "bar", "fill-opacity": 0.75 }, svg);
      if (p.v < 0) baseline = y0;
    }
  }
  if (baseline != null) el("line", { x1: m.left, x2: width - m.right, y1: baseline, y2: baseline, class: "baseline" }, svg);
  // bands and lines
  for (const l of opts.layers) {
    const y = l.axis === "right" && yr ? yr : yl;
    if (l.kind === "band") {
      let seg = [];
      const flush = () => {
        if (seg.length > 1) {
          const top = seg.map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.hi).toFixed(1)}`).join("");
          const bottom = [...seg].reverse().map((p) => `L${x(p.t).toFixed(1)},${y(p.lo).toFixed(1)}`).join("");
          el("path", { d: `${top}${bottom}Z`, fill: l.color, "fill-opacity": 0.18, stroke: "none", class: "band" }, svg);
        }
        seg = [];
      };
      for (const p of l.points) { if (known(p.lo) && known(p.hi)) seg.push(p); else flush(); }
      flush();
    } else if (l.kind === "line") {
      let d = "", pen = false;
      for (const p of l.points) {
        if (!known(p.v)) { pen = false; continue; }
        d += `${pen ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`;
        pen = true;
      }
      if (d) el("path", { d, fill: "none", stroke: l.color, "stroke-width": l.dash ? 1.4 : 2, "stroke-linejoin": "round", "stroke-linecap": "round", ...(l.dash ? { "stroke-dasharray": l.dash } : {}) }, svg);
    }
  }

  // crosshair and tooltip per hour; the live text says the values to a screen reader
  const cross = el("line", { y1: m.top, y2: m.top + ph, class: "crosshair", visibility: "hidden" }, svg);
  const hit = el("rect", { x: m.left, y: m.top, width: pw, height: ph, fill: "transparent" }, svg);
  const live = document.createElement("span");
  live.className = "sr-only";
  live.setAttribute("aria-live", "polite");
  container.appendChild(live);
  const times = [...new Set(opts.layers.flatMap((l) => l.points.map((p) => p.t)))].sort((a, b) => a - b);
  let focusAt = 0;
  const show = (t, clientX, clientY) => {
    cross.setAttribute("x1", x(t)); cross.setAttribute("x2", x(t)); cross.setAttribute("visibility", "visible");
    const rows = opts.layers.map((l) => {
      const p = l.points.find((q) => q.t === t);
      return p ? { color: l.color, value: opts.format ? opts.format(l, p) : String(p.v), label: l.name } : null;
    }).filter(Boolean);
    const title = opts.title ? opts.title(t) : new Date(t).toISOString();
    showTooltip(clientX, clientY, title, rows);
    live.textContent = [title, ...rows.map((r) => `${r.label}: ${r.value}`)].join(", ");
  };
  const nearestT = (t) => times.reduce((a, b) => (Math.abs(b - t) < Math.abs(a - t) ? b : a), times[0]);
  const move = (e) => {
    if (!times.length) return;
    const box = svg.getBoundingClientRect();
    const px = ((e.clientX - box.left) / box.width) * width;
    show(nearestT(opts.from + ((px - m.left) / pw) * (opts.to - opts.from)), e.clientX, e.clientY);
  };
  const leave = () => { cross.setAttribute("visibility", "hidden"); hideTooltip(); };
  hit.addEventListener("pointermove", move);
  hit.addEventListener("pointerdown", move);
  hit.addEventListener("pointerleave", leave);
  container.onblur = leave;
  // the keyboard steps through the hours
  const showAt = (i) => {
    if (!times.length) return;
    focusAt = Math.max(0, Math.min(times.length - 1, i));
    const box = svg.getBoundingClientRect();
    const t = times[focusAt];
    show(t, box.left + (x(t) / width) * box.width, box.top + 20);
  };
  // on the container (redrawn on resize: one handler each, not one per draw)
  container.onfocus = () => showAt(focusAt);
  container.onkeydown = (e) => {
    if (e.key === "ArrowRight") { e.preventDefault(); showAt(focusAt + 1); }
    else if (e.key === "ArrowLeft") { e.preventDefault(); showAt(focusAt - 1); }
  };
}

/**
 * windRow(items, opts) is a row under a timeChart with the wind per time:
 * an arrow along which it blows, the speed and, small, the gusts. items:
 * [{t, dir (degrees it comes from, or null), speed, gust, label}] with speed
 * and gust as text ("onbekend" stays readable as "–"). opts: {from, to,
 * margins} (the chart's timeChartMargins), so the arrows sit under their
 * hours at any width. Returns the node.
 */
export function windRow(items, { from, to, margins }) {
  const row = document.createElement("div");
  row.className = "wind-row";
  row.style.marginLeft = `${margins.left}px`;
  row.style.marginRight = `${margins.right}px`;
  for (const it of items) {
    const cell = document.createElement("span");
    cell.className = "wind-cell";
    cell.style.left = `${(((it.t - from) / (to - from || 1)) * 100).toFixed(2)}%`;
    // one image with the whole wind as its name: a screen reader says it, not the bare numbers
    if (it.label) { cell.setAttribute("title", it.label); cell.setAttribute("role", "img"); cell.setAttribute("aria-label", it.label); }
    const arrow = el("svg", { viewBox: "0 0 16 16", class: "wa", "aria-hidden": "true" });
    el("path", { d: "M8 2v11M4.5 9.5L8 13l3.5-3.5" }, arrow);
    if (it.dir == null) arrow.setAttribute("visibility", "hidden");
    else arrow.style.transform = `rotate(${Math.round(it.dir)}deg)`;
    const b = document.createElement("b");
    b.textContent = it.speed;
    const em = document.createElement("em");
    em.textContent = it.gust;
    cell.append(arrow, b, em);
    row.appendChild(cell);
  }
  return row;
}
