// Dashboard tariffs from the gateway's quarter calculation (contracts), with the
// RuneFlow forecast (runeflow.js) and the gas forecast (gasforecast.js) as
// hatched bars when they are turned on.
import { columnChart } from "./charts.js";
import { h, api, dates } from "./util.js";

const ct = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 1, maximumFractionDigits: 1 });
const ctText = (v) => `${ct.format(v)} ct/kWh`;
const m3 = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 3, maximumFractionDigits: 3 });
const gasEur = (v) => `${m3.format(v)}/m³`;
const eur2 = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 2, maximumFractionDigits: 2 });

/** Price of a quarter in ct/kWh: what you pay when known. */
const priceCt = (p) => p.all_in_ct ?? null;
const gasPrice = (p) => p.all_in_eur_m3 ?? null;

const isNow = (p, t) => new Date(p.start).getTime() <= t && new Date(p.end).getTime() > t;

/** The contract type ("dynamic", "fixed", or "" without contract) of now, else of the first period. */
function typeNow(rows, t) {
  return (rows.find((p) => isNow(p, t)) || rows[0])?.contract || "";
}

/** The cheapest consecutive hour (4 quarters) that has not ended yet. */
export function cheapestHour(prices, now) {
  const q = prices.filter((p) => new Date(p.end).getTime() > now);
  let best = null;
  for (let i = 0; i + 3 < q.length; i++) {
    const win = q.slice(i, i + 4);
    // only consecutive quarter hours
    if (win.some((p, j) => priceCt(p) == null || j && new Date(p.start).getTime() !== new Date(win[j - 1].end).getTime())) continue;
    const avg = win.reduce((s, p) => s + priceCt(p), 0) / 4;
    if (!best || avg < best.avg) best = { start: win[0].start, end: win[3].end, forecast: win.some((p) => p.forecast), avg };
  }
  return best;
}

/**
 * Clock hours from quarters: the average of the four all-in prices (key; the
 * default is electricity). An hour that is not complete is left out.
 */
export function hours(qs, key = "all_in_ct", bandKey = "band_ct") {
  const out = [];
  for (let i = 0; i < qs.length; i++) {
    const s = new Date(qs[i].start);
    if (s.getMinutes() !== 0) continue;
    const win = qs.slice(i, i + 4);
    const end = s.getTime() + 3600e3;
    if (win.length < 4 || new Date(win[3].end).getTime() !== end) continue;
    const avg = (f) => win.reduce((sum, p) => sum + f(p), 0) / 4;
    const allIn = win.every((p) => p[key] != null);
    const forecast = allIn && win.some((p) => p.forecast);
    const band = forecast && win.every((p) => p[bandKey]) ? win[0][bandKey] : null;
    out.push({ ...win[0], forecast, [bandKey]: band, end: new Date(end).toISOString(), [key]: allIn ? avg((p) => p[key]) : undefined });
  }
  return out;
}

const ui = {
  get() { try { return JSON.parse(localStorage.getItem("hw.prices") || "{}"); } catch { return {}; } },
  set(v) { try { localStorage.setItem("hw.prices", JSON.stringify(v)); } catch { /* private mode */ } },
};

const shortDay = (d) => dates.day(d).split(" ").slice(0, 2).join(" ");

// Only trim the empty tail. Preserve gaps and the position of missing hours.
export function pricedRows(rows, value = priceCt) {
  return rows.slice(0, rows.findLastIndex((p) => value(p) != null) + 1);
}

export function forecastLabel(p) {
  if (!p.forecast) return "";
  return p.band_ct ? "Voorspeld · band " + p.band_ct.map((v) => ct.format(v)).join("–") + " ct/kWh"
    : "Voorspeld · band onbekend";
}

// the forecast hatch of gas: the light and dark shade of its colour, as electricity has of blue
const GAS_HATCH = { fill: "#93e0c3", line: "#17805a" };

export function gasForecastLabel(p) {
  if (!p.forecast) return "";
  if (!p.estimate) return "Voorlopige EEX-prijs · band onbekend";
  return "Schatting: laatst bekende prijs" + (p.band_eur_m3 ? " · band " + p.band_eur_m3.map((v) => m3.format(v)).join("–") + "/m³" : " · band onbekend");
}

export function priceCard() {
  const selector = h("div", { class: "segmented price-days", role: "group", "aria-label": "Prijsperiode" });
  const legend = h("div", { class: "hint price-legend" });
  let selected = "";
  let forecast = null;
  // why an asked-for forecast is missing (e.g. an unreadable RuneFlow setting);
  // the known tariffs are shown as usual
  let forecastError = "";
  let gasForecast = null; // the source of the gas forecast while it is on
  let gasForecastError = "";
  let days = []; // the calendar days to choose from: electricity
  let gasDays = []; // and gas
  let all = [];
  const now = h("div", { class: "value price-now" });
  const nowHint = h("div", { class: "hint" });
  const powerTile = h("div", {}, h("div", { class: "label secondary" }, "Stroom nu"), now, nowHint);
  const cheap = h("div", { class: "value" });
  const cheapHint = h("div", { class: "hint" });
  const cheapTile = h("div", {}, h("div", { class: "label secondary" }, "Goedkoopste uur"), cheap, cheapHint);
  const gasNow = h("div", { class: "value price-now" });
  const gasHint = h("div", { class: "hint" });
  const gasTile = h("div", {}, h("div", { class: "label secondary" }, "Gas nu"), gasNow, gasHint);
  const chart = h("div", { class: "chart" });
  const sub = h("div", { class: "chart-sub" });
  let mode = ui.get().mode === "gas" ? "gas" : "power";
  // "quarter" or "hour"; unset follows the contract (per hour or per quarter)
  let interval = ["quarter", "hour"].includes(ui.get().interval) ? ui.get().interval : null;
  const save = () => ui.set({ mode, ...(interval ? { interval } : {}) });
  const modeBtn = (m, label) => h("button", { type: "button", "data-mode": m, onclick: () => { mode = m; save(); draw(); } }, label);
  const modes = h("div", { class: "segmented", role: "group", "aria-label": "Grafiek", hidden: true },
    modeBtn("power", "Stroom"), modeBtn("gas", "Gas"));
  const intervalBtn = (v, label) => h("button", { type: "button", "data-interval": v, onclick: () => { interval = v; save(); draw(); } }, label);
  const intervals = h("div", { class: "segmented", role: "group", "aria-label": "Stroomprijs per", hidden: true },
    intervalBtn("quarter", "15 min"), intervalBtn("hour", "Uur"));
  const node = h("section", { class: "card chart-card price-card", hidden: true },
    // title and toggle on one row, the explanation (longer for gas) below,
    // so the toggle stays in the same place for both
    h("div", { class: "chart-head price-head" }, h("h3", {}, "Energieprijzen"), h("div", { class: "price-switches" }, modes, intervals)),
    selector, sub,
    h("div", { class: "price-tiles" }, powerTile, gasTile, cheapTile),
    chart, legend);

  let timer = null;
  let data = []; // electricity quarters of the selected period
  let rows = []; // what is shown: data, or its clock hours
  let gasRows = []; // the gas quarters or hours of the selected period
  let perHour = false;
  let gas = []; // gas quarters of today and tomorrow, or up to D+7 with the forecast

  const drawPowerTiles = (t, current) => {
    now.textContent = current?.all_in_ct != null ? ctText(priceCt(current)) : "–";
    const when = current ? `${dates.short(new Date(current.start))}–${dates.short(new Date(current.end))}` : "geen prijs voor nu";
    nowHint.textContent = current?.all_in_ct != null ? when + (current.forecast ? " · voorspeld" : "") : "Contracttarief onbekend";
    // per hour: the cheapest clock hour, else any four quarters in a row
    const best = perHour
      ? rows.filter((p) => priceCt(p) != null && new Date(p.end).getTime() > t).reduce((b, p) => (!b || priceCt(p) < b.avg ? { start: p.start, end: p.end, forecast: p.forecast, avg: priceCt(p) } : b), null)
      : cheapestHour(data, t);
    cheap.textContent = best ? ctText(best.avg) : "–";
    cheapHint.textContent = best ? `${dates.day(new Date(best.start))} ${dates.short(new Date(best.start))}–${dates.short(new Date(best.end))}` + (best.forecast ? " · voorspeld" : "") : "";
  };

  const drawGasTile = (t) => {
    const cur = gas.find((p) => isNow(p, t));
    gasNow.textContent = cur?.all_in_eur_m3 != null ? gasEur(gasPrice(cur)) : "–";
    gasHint.textContent = cur?.all_in_eur_m3 != null ? "Volgens je contract" : "Contracttarief onbekend";
  };

  /** One column per row, a quarter or clock hour; the same for both parts. */
  const drawChart = (rows, current, o) => {
    const idx = current ? rows.indexOf(current) : -1;
    columnChart(chart, {
      label: o.label,
      buckets: rows.map((p, i) => ({ start: p.start, now: i === idx, hatched: p.forecast, estimate: p.estimate, label: (o.rowLabel || forecastLabel)(p), values: { price: o.value(p) } })),
      series: [{ key: "price", name: "Jouw prijs", color: o.color, sign: 1 }],
      format: (v) => v == null ? "onbekend" : o.format(v),
      axisFormat: o.axisFormat,
      signedAxis: true,
      title: (b) => `${dates.day(new Date(b.start))} ${dates.short(new Date(b.start))}${b.now ? " (nu)" : ""}`,
      tickLabel: (b) => {
        const d = new Date(b.start);
        const step = chart.clientWidth < 440 && rows.length > (perHour ? 25 : 100) ? 12 : 6;
        return d.getMinutes() === 0 && d.getHours() % step === 0 ? (d.getHours() === 0 ? shortDay(d) : `${String(d.getHours()).padStart(2, "0")}:00`) : null;
      },
      labelEvery: 1,
      hatch: o.hatch,
      markerIndex: idx,
      markerColor: "var(--export)",
      markerLabel: "nu",
      dimBeforeMarker: true,
      height: 180,
    });
  };

  const drawPowerChart = (current, contractHourly) => {
    const unit = perHour ? "uur" : "kwartier";
    sub.textContent = "Stroom per " + unit + " inclusief btw, opslag en belasting volgens je contract." +
      (contractHourly ? " Je contract rekent per uur af." : "") +
      (!rows.length || rows.some((p) => priceCt(p) == null) ? " Lege perioden hebben geen bekend tarief." : "");
    drawChart(rows, current, { label: `Stroomprijs per ${unit}`, value: priceCt, color: "var(--accent)", format: ctText, axisFormat: (v) => ct.format(v) });
  };

  const drawGasChart = (current) => {
    sub.textContent = "Gas per " + (perHour ? "uur" : "kwartier") + " inclusief btw, opslag en belasting volgens je contract. Een gasdag loopt van 06:00 tot 06:00 en heeft één prijs." +
      (gas.some((p) => gasPrice(p) == null) ? " Lege perioden hebben geen bekend tarief." : "");
    drawChart(gasRows, current, { label: `Gasprijs per ${perHour ? "uur" : "kwartier"}`, value: gasPrice, color: "var(--gas)", hatch: GAS_HATCH, format: gasEur, axisFormat: (v) => eur2.format(v), rowLabel: gasForecastLabel });
  };

  const powerNotes = () => {
    const notes = [];
    if (rows.some((p) => p.forecast)) notes.push("Gearceerd · RuneFlow-uurprijs, voorlopig" + (perHour ? "" : " (dezelfde voorspelling per kwartier)"));
    if (forecast?.stale) notes.push("Voorspelling verlopen");
    else if (forecast && !forecast.generated_at) notes.push("Nog geen voorspelling beschikbaar");
    if (forecast?.failed) notes.push("Ophalen van voorspellingen mislukt");
    if (forecastError) notes.push(forecastError);
    return notes;
  };

  const gasNotes = () => {
    const notes = [];
    if (gasRows.some((p) => p.forecast && !p.estimate)) notes.push("Gearceerd: voorlopige TTF-prijs van EEX");
    if (gasRows.some((p) => p.estimate)) notes.push("Licht gearceerd: schatting op de laatst bekende prijs");
    if (gasForecast?.stale) notes.push("EEX-prijs verlopen");
    else if (gasForecast && !gasForecast.generated_at) notes.push("Nog geen prijs van EEX");
    if (gasForecast?.failed) notes.push("Ophalen bij EEX mislukt");
    if (gasForecastError) notes.push(gasForecastError);
    return notes;
  };

  /** The buttons for the days with a price, when the forecast adds any. */
  const drawSelector = (list) => {
    selector.hidden = !list.length;
    if (!list.includes(selected)) selected = "";
    selector.replaceChildren(...(list.length ? ["", ...list] : []).map((day, i) =>
      h("button", { type: "button", "data-day": day, "aria-pressed": String(day === selected), onclick: () => { selected = day; draw(); selector.querySelector(`[data-day="${day}"]`)?.focus(); } },
        ["Vandaag + morgen", "Vandaag", "Morgen"][i] || shortDay(new Date(day + "T12:00Z")))));
  };

  /** The quarters of the selected day, else of today and tomorrow. */
  const ofPeriod = (qs, list, day) => !list.length ? qs : qs.filter((p) => day ? p.day === day : list.slice(0, 2).includes(p.day));

  const draw = () => {
    const t = Date.now();
    const power = mode === "power" || !gas.length;
    drawSelector(power ? days : gasDays);
    data = ofPeriod(all, days, power ? selected : "");
    const powerType = typeNow(data, t);
    const shown = { power: data.length > 0, gas: gas.length > 0 };
    node.hidden = !shown.power && !shown.gas;
    if (node.hidden) return;
    powerTile.hidden = !shown.power;
    gasTile.hidden = !shown.gas;
    // the cheapest hour only matters when what you pay follows the market
    cheapTile.hidden = !(shown.power && powerType === "dynamic");
    modes.hidden = !(shown.power && shown.gas);
    const m = shown[mode] ? mode : (shown.power ? "power" : "gas");
    for (const b of modes.querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset.mode === m));
    // per quarter or per clock hour, the same choice for both
    const contractHourly = !!(data.find((p) => isNow(p, t)) || data[0])?.hourly;
    perHour = (interval || (contractHourly ? "hour" : "quarter")) === "hour";
    intervals.hidden = false;
    for (const b of intervals.querySelectorAll("button")) b.setAttribute("aria-pressed", String((b.dataset.interval === "hour") === perHour));
    rows = perHour ? hours(data) : data;
    rows = pricedRows(rows);
    const current = rows.find((p) => isNow(p, t));
    let actual = current;
    gasRows = ofPeriod(gas, gasDays, power ? "" : selected);
    gasRows = pricedRows(perHour ? hours(gasRows, "all_in_eur_m3", "band_eur_m3") : gasRows, gasPrice);
    if (!current && selected) {
      const today = all.filter((p) => p.day === days[0]);
      actual = (perHour ? hours(today) : today).find((p) => isNow(p, t));
    }
    const notes = m === "power" ? powerNotes() : gasNotes();
    legend.hidden = !notes.length;
    legend.textContent = notes.join(" · ");
    if (shown.power) drawPowerTiles(t, actual);
    if (shown.gas) drawGasTile(t);
    if (m === "power") drawPowerChart(current, contractHourly); else drawGasChart(gasRows.find((p) => isNow(p, t)));
  };

  let request = 0;
  let expiry;
  const load = async () => {
    const id = ++request;
    try {
      // calendar quarters including any gas-day and contract boundary
      const res = await api("GET", "/api/prices?tariffs=1&forecast=1");
      if (id !== request) return;
      clearTimeout(expiry);
      forecast = res.forecast;
      forecastError = res.forecast_error || "";
      gasForecast = res.gas_forecast || null;
      gasForecastError = res.gas_forecast_error || "";
      const left = [forecast, gasForecast].map((f) => Date.parse(f?.expires_at) - Date.now()).filter((v) => v > 0);
      if (left.length) expiry = setTimeout(load, Math.min(...left) + 100);
      all = res.prices || [];
      gas = res.gas || [];
      const daysOf = (qs, value) => {
        const list = [...new Set(pricedRows(qs, value).map((p) => p.day))];
        return list.length < 2 ? [] : list;
      };
      days = forecast ? daysOf(all, priceCt) : [];
      gasDays = gasForecast ? daysOf(gas, gasPrice) : [];
      draw();
    } catch {
      if (id !== request) return;
      selector.hidden = legend.hidden = true;
      sub.textContent = "Tarieven niet actueel. Ophalen mislukt.";
      now.textContent = gasNow.textContent = cheap.textContent = "–";
      nowHint.textContent = gasHint.textContent = cheapHint.textContent = "";
      all = data = gas = rows = gasRows = [];
      forecast = gasForecast = null; forecastError = gasForecastError = ""; days = gasDays = [];
      chart.replaceChildren();
    }
  };

  const start = () => {
    load();
    // reload (and so redraw the current quarter) at every quarter hour
    const tick = () => {
      const ms = 15 * 60e3 - (Date.now() % (15 * 60e3)) + 1000;
      timer = setTimeout(() => { load(); tick(); }, ms);
    };
    tick();
  };
  let pending;
  const update = ({ type }) => {
    if (type !== "prices") return; // new prices or a new forecast
    clearTimeout(pending);
    pending = setTimeout(load, 300);
  };
  const stop = () => {
    request++;
    clearTimeout(timer);
    clearTimeout(expiry);
    clearTimeout(pending);
  };
  return { node, start, stop, update };
}
