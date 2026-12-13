// Dashboard: the net power hero on top (fixed), and below it a board
// (dashboard.js) the user arranges: the standard tiles defined here (today's
// totals, the current tariff and peak, what today cost for energy,
// electricity, gas and water, heating from ista this season, prices, one
// card per device, sockets and kWh meters with what their usage cost today,
// and the weather)
// and the user's own Klimaat tiles (tiles.js).
import { state, subscribe, applyDevice, applyControl, controlStatus, controlBusy, controlNote, rateKey } from "./app.js";
import { sparkline } from "./charts.js";
import { createCostFeed } from "./costfeed.js";
import { priceCard } from "./prices.js";
import { dashboard } from "./dashboard.js";
import { heatingCard } from "./heating.js";
import { adviceTile } from "./advice.js";
import { weatherTile } from "./weather.js";
import { electricity, credit, gasCost, waterCost, fixedCost, partTotal, partMissing, shortMissingText, todayStatus, todayNotes, roundingGap } from "./costview.js";
import { h, power, energy, gas, liters, flow, valueUnit, val, today, statusPill, onOffSwitch, api, ago, fmt, measuresGas, eur } from "./util.js";

// short: the tile already says "Huidig tarief", and a phone has half a tile for it
const TARIFF = { 1: "Dal", 2: "Normaal", 3: "Tarief 3", 4: "Tarief 4" };

export function renderLive(view) {
  const hero = h("section", { class: "card hero", "aria-label": "Nu" });
  const empty = h("div", { class: "notice", hidden: true });
  const board = dashboard(standardTiles(), { ownAfter: "heating" });
  view.append(hero, empty, board.node);
  board.start();

  const unsubscribe = subscribe((change) => {
    if (change.type !== "plugin" && change.type !== "plugins") {
      renderHero(hero);
      renderEmpty(empty, state.devices.size);
    }
    board.update(change);
  });
  renderHero(hero);
  renderEmpty(empty, state.devices.size);
  board.update({ type: "snapshot" });
  return () => { unsubscribe(); board.stop(); };
}

// The standard tiles in their default order; the user's own tiles come
// after "heating" by default. Each makes its node only when it is shown.
function standardTiles() {
  const p1Today = (k) => { const p = p1Device(); return p ? today(p, k) : undefined; };
  // kWh counted since midnight; unknown (no value at midnight) is shown as such
  const energyToday = (k, color) => {
    const kwh = p1Today(k);
    return { value: energy(kwh), color, hint: kwh == null ? "geen meterstand van middernacht" : null };
  };
  return [
    valueTile("import", "Afname vandaag", () => p1Device() && energyToday("energy_import_kwh", "import")),
    valueTile("export", "Teruglevering vandaag", () => p1Device() && energyToday("energy_export_kwh", "export")),
    valueTile("gas", "Gas vandaag", () => {
      const p = p1Device();
      if (!p || !measuresGas(p)) return null;
      const m3 = today(p, "gas_m3");
      // unknown until the gateway has stored the meter at midnight (see costs' today block)
      if (m3 == null) return { value: gas(null), color: "gas", hint: "geen meterstand van middernacht" };
      return { value: gas(m3), color: "gas", hint: p.reading?.gas_time ? `meterstand ${ago(p.reading.gas_time)}` : null };
    }),
    valueTile("water", "Water vandaag", () => {
      const w = waterDevice();
      if (!w) return null;
      const m3 = today(w, "water_m3");
      return { value: liters(m3 == null ? null : m3 * 1000), color: "gas" };
    }),
    valueTile("tariff", "Huidig tarief", () => {
      const t = p1Device()?.reading?.tariff;
      return t ? { value: [TARIFF[t] || `Tarief ${t}`, ""] } : null;
    }),
    valueTile("peak", "Maandpiek (kwartier)", () => {
      const p = p1Device();
      const peak = p && val(p, "monthly_power_peak_w");
      if (peak == null) return null;
      const avg = val(p, "average_power_15m_w");
      return { value: power(peak), hint: avg != null ? `nu ${power(avg).join(" ")} gemiddeld` : null };
    }),
    costsTile(ENERGY_COSTS),
    costsTile(ELECTRICITY_COSTS),
    costsTile(GAS_COSTS),
    costsTile(WATER_COSTS),
    { key: "heating", label: "Verwarming dit seizoen", size: "m", make: heatingCard }, // ista: hidden without heating data
    {
      key: "prices", label: "Prijzen", size: "full",
      make() { const p = priceCard(); p.start(); return { node: p.node, stop: p.stop }; },
    },
    adviceTile({ device: (id) => state.devices.get(id) }),
    { key: "devices", label: "Apparaten", size: "full", make: devicesTile },
    // last, so a layout saved before it existed shows it at the end (visible: not in defaultHidden)
    weatherTile({ summary: () => state.weather, tz: () => state.info?.time_zone }),
  ];
}

// valueTile is a small tile with one value; read() returns {value, color,
// hint} or nothing to hide the tile (e.g. no water meter).
function valueTile(key, label, read) {
  return {
    key, label, size: "s",
    make() {
      const node = h("div", { class: "card tile" });
      const update = () => {
        const v = read();
        node.hidden = !v;
        if (v) node.replaceChildren(...tileParts(label, v.value, v.color, v.hint));
      };
      update();
      return { node, update };
    },
  };
}

function costsTile(k) {
  return {
    key: k.key, label: k.title, size: "m",
    make() {
      const card = todayCostsCard(k);
      const update = () => card.setDevice(k.device()?.id);
      update();
      return { node: card.node, update, stop: card.stop };
    },
  };
}

// devicesTile: one card per device, in the gateway's order.
function devicesTile() {
  const grid = h("section", { class: "grid", "aria-label": "Apparaten" });
  const node = h("div", { class: "devices-tile" }, h("h2", { class: "section-title" }, "Apparaten"), grid);
  const cards = new Map(); // id -> {node, update, setCost}
  const usageCosts = usageCostLoader(cards);
  const renderAll = () => {
    const devices = [...state.devices.values()];
    node.hidden = devices.length === 0;
    const ids = devices.map((d) => d.id);
    for (const [id, c] of cards) if (!ids.includes(id)) { c.node.remove(); cards.delete(id); }
    devices.forEach((d) => {
      let c = cards.get(d.id);
      if (!c) { c = deviceCard(d); cards.set(d.id, c); }
      c.update(d);
      grid.appendChild(c.node); // appendChild moves existing nodes into order
    });
    usageCosts.devices(devices.filter((d) => USAGE_KINDS.has(d.kind)).map((d) => d.id));
  };
  renderAll();
  return {
    node,
    update(change) {
      if (change.type === "device" && cards.has(change.id)) cards.get(change.id).update(state.devices.get(change.id));
      else if (["snapshot", "device", "removed"].includes(change.type)) renderAll();
    },
    stop: usageCosts.stop,
  };
}

// Devices whose usage can be priced on its own (Calculator.Usage).
const USAGE_KINDS = new Set(["socket", "kwh"]);

// usageCostLoader puts what each socket and kWh meter's import cost today
// (contract prices with tax and VAT, no fixed costs, per finished quarter) on
// its card: a subscription to the cost feed, one per device.
function usageCostLoader(cards) {
  const subs = new Map(); // device id -> unsubscribe
  return {
    devices(next) {
      for (const [id, off] of subs) if (!next.includes(id)) { off(); subs.delete(id); }
      for (const id of next) {
        if (subs.has(id)) continue;
        subs.set(id, costFeed.subscribe(`/api/costs?scope=usage&device=${encodeURIComponent(id)}`,
          (res) => cards.get(id)?.setCost(res?.result.buckets[0] || null)));
      }
    },
    stop() { for (const off of subs.values()) off(); subs.clear(); },
  };
}

// The cost cards: energy, electricity and gas (P1 meter, energy contract)
// and water (water meter), the same card with their own API, part of the
// costs (costs.js fixedCost/partTotal: null for all), rows and explanation
// without a contract.
const ENERGY_NO_CONTRACT = [
  "Er is geen energiecontract voor vandaag. ",
  ["#/verbruik?view=kosten&kind=energy", "Voeg je contract toe onder Verbruik en Kosten › Kosten › Contracten"],
  " om hier te zien wat stroom, gas en vaste kosten je vandaag tot nu toe kosten.",
];
const hasGas = (b, device) => measuresGas(device) || b.gas_m3 || b.gas_eur || b.gas_tax_eur;
const volume = (fmt, v) => fmt(v).join(" ");

// Each card: its rows (label, amount, colour key) that add up to its total,
// the volumes in one line, and the energy carriers whose processing it shows
// (costview.js todayStatus). Amounts come from the gateway as they are.
const ENERGY_COSTS = {
  key: "costs-energy", title: "Energiekosten vandaag", api: "/api/costs", device: () => p1Device(), part: null,
  noContract: ENERGY_NO_CONTRACT,
  carriers: (b, device) => (hasGas(b, device) ? ["electricity", "gas"] : ["electricity"]),
  rows: (b, device) => [
    ["Stroom (netto)", b.electricity_net_eur, "import"],
    hasGas(b, device) ? ["Gas", gasCost(b), "gas"] : null,
    ["Vaste kosten", fixedCost(b), "fixed"],
  ],
  volumes: (b, device) => [volume(energy, b.import_kwh), b.export_kwh ? `${volume(energy, b.export_kwh)} terug` : null, hasGas(b, device) ? volume(gas, b.gas_m3) : null],
};

const ELECTRICITY_COSTS = {
  key: "costs-electricity", title: "Stroomkosten vandaag", api: "/api/costs", device: () => p1Device(), part: "electricity",
  noContract: ENERGY_NO_CONTRACT,
  carriers: () => ["electricity"],
  rows: (b) => [[credit(b) ? "Verbruik (netto)" : "Verbruik", b.electricity_net_eur, "import"], ["Vaste kosten", fixedCost(b, "electricity"), "fixed"]],
  volumes: (b) => [`${volume(energy, b.import_kwh)} afname`, b.export_kwh ? `${volume(energy, b.export_kwh)} terug` : null],
};

const GAS_COSTS = {
  key: "costs-gas", title: "Gaskosten vandaag", api: "/api/costs", device: () => p1Device(), part: "gas",
  noContract: ENERGY_NO_CONTRACT,
  shown: hasGas, // a P1 meter without gas has no gas costs
  carriers: () => ["gas"],
  rows: (b) => [["Verbruik", gasCost(b), "gas"], ["Vaste kosten", fixedCost(b, "gas"), "fixed"]],
  volumes: (b) => [volume(gas, b.gas_m3)],
};

const WATER_COSTS = {
  key: "costs-water", title: "Waterkosten vandaag", api: "/api/water/costs", device: () => waterDevice(), part: null,
  noContract: [
    "Er is geen watercontract voor vandaag. ",
    ["#/verbruik?view=kosten&kind=water", "Voeg je watercontract toe onder Verbruik en Kosten › Kosten › Water › Contracten"],
    " om hier te zien wat water en vaste kosten je vandaag tot nu toe kosten.",
  ],
  carriers: () => ["water"],
  rows: (b) => [["Verbruik", waterCost(b), "gas"], ["Vaste kosten", fixedCost(b), "fixed"]],
  volumes: (b) => [liters(b.water_m3 * 1000).join(" "), b.water_tax_eur ? `waarvan ${eur(b.water_tax_eur)} belasting` : null],
};

const COSTS_REFRESH_MS = 60e3; // quarter hours are recomputed every minute

// costFeed: the dashboard's cost requests (costfeed.js).
const costFeed = createCostFeed({ api, intervalMs: COSTS_REFRESH_MS });

let detailsSeq = 0;

// todayCostsCard shows what today has cost so far according to the contract
// of kind k (ENERGY_COSTS, ELECTRICITY_COSTS, GAS_COSTS or WATER_COSTS): the
// total, its parts, one status line and, behind the information button, the
// details of the processing (costview.js). Hidden without the meter or cost
// model; an explanation without a contract for today.
function todayCostsCard(k) {
  const node = h("section", { class: "card today-costs", hidden: true, "aria-label": k.title });
  const detailsId = `today-costs-details-${++detailsSeq}`;
  let device = null;
  let unsubscribe = null;
  let open = false; // the details stay open across the minute's redraws

  const draw = (b, t) => {
    const dev = state.devices.get(device);
    if (!b || (k.shown && !k.shown(b, dev))) { node.hidden = true; return; }
    node.hidden = false;
    const head = h("div", { class: "today-costs-head" }, h("h3", {}, k.title));
    if (b.missing.contract_days) {
      node.replaceChildren(head, h("p", { class: "hint" },
        ...k.noContract.map((part) => (Array.isArray(part) ? h("a", { href: part[0] }, part[1]) : part))));
      return;
    }
    const st = todayStatus(b, t, {
      carriers: k.carriers(b, dev), part: k.part, gasTime: dev?.reading?.gas_time,
      online: dev ? dev.status === "online" : null, lastSeen: dev?.last_seen,
    });
    node.dataset.state = st.state;
    const rows = k.rows(b, dev).filter(Boolean);
    const total = partTotal(b, k.part);
    const gap = roundingGap(total, rows.map((r) => r[1]));
    if (st.badge) head.append(h("span", { class: `badge ${st.state}` }, st.badge));
    const info = h("button", {
      class: "info-btn", type: "button", "aria-expanded": String(open), "aria-controls": detailsId,
      "aria-label": "Toelichting", title: "Toelichting",
    }, "i");
    head.append(info);
    const details = h("div", { class: "today-costs-details", id: detailsId, hidden: !open },
      h("dl", { class: "info-list" }, ...st.details.flatMap(([dt, dd]) => [h("dt", {}, dt), h("dd", {}, dd)]),
        ...(credit(b) && k.part !== "gas" ? [h("dt", {}, "Stroom netto"), h("dd", {}, `${eur(electricity(b))} afname − ${eur(credit(b))} teruglevering`)] : [])),
      ...todayNotes({ fixed: fixedCost(b, k.part), asOf: t?.as_of ? new Date(t.as_of) : null, gap, missing: partMissing(b, k.part) }).map((n) => h("p", { class: "hint" }, n)));
    info.addEventListener("click", () => {
      open = !open;
      info.setAttribute("aria-expanded", String(open));
      details.hidden = !open;
    });
    node.replaceChildren(
      head,
      h("div", { class: "today-costs-body" },
        h("div", { class: "today-costs-total" },
          h("div", { class: "label secondary" }, st.totalLabel),
          h("div", { class: "value" }, eur(total)),
          h("div", { class: "hint" }, k.volumes(b, dev).filter(Boolean).join(" · "))),
        h("div", { class: "today-costs-rows compact" }, ...rows.map(([label, amount, key]) => costRow(label, eur(amount), key)))),
      h("p", { class: "today-costs-status", role: "status" }, h("span", { class: "dot", "aria-hidden": "true" }), st.line),
      details,
    );
  };

  const show = (res) => draw(res?.result.buckets[0], res?.today);
  const stop = () => { unsubscribe?.(); unsubscribe = null; device = null; };
  return {
    node,
    stop,
    setDevice(id) {
      if (id === device) return;
      stop();
      device = id || null;
      if (!device) { node.hidden = true; return; }
      unsubscribe = costFeed.subscribe(`${k.api}?device=${encodeURIComponent(device)}`, show);
    },
  };
}

function costRow(label, amount, key) {
  return h("div", { class: "today-costs-row" },
    h("span", { class: "label" }, h("span", { class: `key ${key}` }), label),
    h("span", { class: "amount" }, amount));
}

function renderEmpty(node, count) {
  if (!state.loaded && state.conn === "down") {
    node.hidden = false;
    node.replaceChildren(
      h("h2", {}, "Geen verbinding met de gateway"),
      h("p", {}, "Deze app werkt alleen binnen je eigen netwerk. Ben je thuis? Controleer dan of de gateway draait."),
    );
  } else if (state.loaded && count === 0) {
    node.hidden = false;
    node.replaceChildren(
      h("h2", {}, "Nog geen apparaten"),
      h("p", {}, "De gateway zoekt automatisch naar HomeWizard-apparaten in je netwerk. Zet in de HomeWizard Energy-app per apparaat 'Lokale API' aan, of ",
        h("a", { href: "#/apparaten" }, "voeg een apparaat toe op IP-adres"), "."),
    );
  } else {
    node.hidden = true;
  }
}

function waterDevice() {
  const all = [...state.devices.values()];
  return all.find((d) => d.kind === "water" && d.status === "online") || all.find((d) => d.kind === "water");
}

function p1Device() {
  const all = [...state.devices.values()];
  return all.find((d) => d.kind === "p1" && d.status === "online") || all.find((d) => d.kind === "p1");
}

function renderHero(hero) {
  const p1 = p1Device();
  if (!p1) {
    hero.hidden = true;
    return;
  }
  hero.hidden = false;
  const w = val(p1, "power_w");
  const exporting = w != null && w < 0;
  const label = w == null ? "Netvermogen" : exporting ? "Je levert nu terug aan het net" : "Je neemt nu af van het net";
  const spark = h("div", { class: "hero-spark" });
  const sub = p1.status === "online"
    ? `${p1.name} · bijgewerkt ${ago(p1.last_seen)}`
    : `${p1.name} · ${p1.message || "niet bereikbaar"}`;
  hero.replaceChildren(
    h("div", { class: "hero-main" },
      h("div", { class: "hero-label" }, h("span", { class: `key ${exporting ? "export" : "import"}` }), label),
      h("div", { class: "hero-value" }, ...valueUnit(power(w == null ? null : Math.abs(w)))),
      h("div", { class: "hero-sub" }, sub),
      phaseLine(p1),
    ),
    spark,
  );
  // the hero chart is signed: above zero = afname, below zero = teruglevering
  requestAnimationFrame(() => {
    const pts = state.live.get(p1.id) || [];
    const now = Date.now();
    sparkline(spark, pts, { from: now - 10 * 60e3, to: now, height: 120, zeroLine: true, color: "var(--import)" });
    spark.setAttribute("title", "Laatste 10 minuten");
  });
}

function phaseLine(d) {
  const phases = [1, 2, 3].filter((i) => val(d, `power_l${i}_w`) != null || val(d, `current_l${i}_a`) != null);
  if (phases.length < 2) return null;
  return h("div", { class: "phases", "aria-label": "Per fase" },
    ...phases.flatMap((i) => [
      h("span", {}, `L${i}`),
      h("span", {}, [val(d, `voltage_l${i}_v`) != null ? `${fmt.n0(val(d, `voltage_l${i}_v`))} V` : "", val(d, `current_l${i}_a`) != null ? `${fmt.n1(val(d, `current_l${i}_a`))} A` : ""].filter(Boolean).join(" · ")),
      h("span", { class: "num" }, val(d, `power_l${i}_w`) != null ? power(val(d, `power_l${i}_w`)).join(" ") : ""),
    ]));
}

function tileParts(label, value, key, hint) {
  return [
    h("div", { class: "label" }, key ? h("span", { class: `key ${key}` }) : null, label),
    h("div", { class: "value" }, ...valueUnit(value)),
    hint ? h("div", { class: "hint" }, hint) : null,
  ].filter(Boolean);
}

function deviceCard(initial) {
  const name = h("div", { class: "device-name" });
  const model = h("div", { class: "device-model" });
  const pill = h("span");
  const value = h("div", { class: "device-value" });
  const meta = h("div", { class: "device-meta" });
  const extra = h("div");
  const spark = h("div", { class: "spark" });
  const counters = h("dl", { class: "counters", hidden: true, "aria-label": "Meterstanden" });
  // today's usage cost (sockets and kWh meters) on a line of its own, so
  // every card looks the same; "(voorlopig)" opens the reason, also on a
  // phone where there is no tooltip
  const cost = h("div", { class: "device-cost", hidden: true });
  const costWhy = h("div", { class: "device-cost-why", hidden: true });
  let whyOpen = false;
  const msg = h("div", { class: "device-msg" });
  const sw = onOffSwitch("Aan/uit", async (on) => {
    toggle.disabled = true;
    try {
      // the gateway switches in the background, checks it and tries again
      const st = await api("PUT", `/api/devices/${encodeURIComponent(current.id)}/power`, { on });
      if (st) applyControl(st);
    } catch (e) {
      toggle.checked = !on;
      msg.textContent = e.message;
    } finally {
      toggle.disabled = false;
    }
  });
  const toggle = sw.input;
  const switchLabel = sw.node;
  switchLabel.hidden = true;
  const pairBtn = h("button", { class: "btn primary", type: "button", hidden: true }, "Koppelen");
  const node = h("article", { class: "card device" },
    h("div", { class: "device-head" }, h("div", {}, name, model), pill),
    value, meta, cost, costWhy, extra, spark, counters, msg, h("div", { class: "row" }, switchLabel, pairBtn));

  let current = initial;
  pairBtn.addEventListener("click", async () => {
    try { applyDevice(await api("POST", `/api/devices/${encodeURIComponent(current.id)}/pair`)); } catch (e) { msg.textContent = e.message; }
  });

  const update = (d) => {
    current = d;
    name.textContent = d.name;
    model.textContent = d.model || d.product_type || "";
    pill.replaceChildren(statusPill(d.status));
    const key = rateKey(d);
    const v = val(d, key);
    value.replaceChildren(...valueUnit(d.kind === "water" ? flow(v) : power(v)));
    value.hidden = v == null;
    meta.replaceChildren(...metaFor(d));
    extra.replaceChildren(...extraFor(d));
    const rows = d.show_counters ? countersFor(d) : [];
    counters.replaceChildren(...rows.flatMap(([label, text]) => [h("dt", {}, label), h("dd", {}, text)]));
    counters.hidden = !rows.length;
    // a command being sent shows its value; its progress or failure shows
    // with the device's own message
    const st = d.can_switch ? controlStatus(d.id, "power") : null;
    const note = controlNote(st);
    msg.replaceChildren(...[d.message, note && h("span", { class: note.error ? "error-text" : "" }, note.text)]
      .filter(Boolean).flatMap((x, i) => (i ? [" ", x] : [x])));
    msg.hidden = !d.message && !note;
    switchLabel.hidden = !d.can_switch;
    if (d.can_switch && document.activeElement !== toggle) {
      sw.set(controlBusy(st) ? st.value : d.reading?.power_on, {
        disabled: d.status !== "online" || !!d.reading?.switch_lock,
        label: d.reading?.switch_lock ? "Vergrendeld" : "",
      });
    }
    // only when the device cannot be read without pairing; optional pairing
    // (e.g. the P1 meter, which works fully over API v1) is under Apparaten
    pairBtn.hidden = d.status !== "needs_pairing";
    requestAnimationFrame(() => {
      const now = Date.now();
      const pts = state.live.get(d.id) || [];
      sparkline(spark, pts, { from: now - 10 * 60e3, to: now, zeroLine: key === "power_w", color: d.kind === "water" ? "var(--gas)" : "var(--import)" });
    });
  };
  // b: the usage bucket of today, or null without a cost model or contract
  const setCost = (b) => {
    const show = b && !b.missing.contract_days;
    cost.hidden = !show;
    if (!show) { costWhy.hidden = true; return; }
    const total = b.electricity_eur + b.electricity_tax_eur;
    const provisional = !b.complete;
    const parts = ["Kosten vandaag ", h("b", {}, eur(total))];
    if (provisional) {
      const why = h("button", { class: "link-btn", type: "button", "aria-expanded": String(whyOpen) }, "voorlopig");
      why.addEventListener("click", () => {
        whyOpen = !whyOpen;
        why.setAttribute("aria-expanded", String(whyOpen));
        costWhy.hidden = !whyOpen;
      });
      parts.push(" (", why, ")");
    }
    cost.replaceChildren(...parts);
    cost.title = "Afname tegen je contractprijs, met energiebelasting en btw, zonder vaste kosten; per afgerond kwartier.";
    costWhy.textContent = provisional ? `Nog niet definitief: ${shortMissingText(b.missing)}.` : "";
    costWhy.hidden = !provisional || !whyOpen;
  };
  update(initial);
  return { node, update, setCost };
}

function metaFor(d) {
  const items = [];
  const add = (label, text) => { if (text) items.push(h("span", {}, `${label} `, h("b", {}, text))); };
  const t = (k) => today(d, k);
  switch (d.kind) {
    case "p1":
      // today only; the meter readings are optional (Apparaten), below the chart
      add("Stroom vandaag", t("energy_import_kwh") != null ? energy(t("energy_import_kwh")).join(" ") : null);
      if (t("energy_export_kwh")) add("terug", energy(t("energy_export_kwh")).join(" "));
      add("Gas vandaag", t("gas_m3") != null ? gas(t("gas_m3")).join(" ") : null);
      break;
    case "water":
      add("Vandaag", t("water_m3") != null ? liters(t("water_m3") * 1000).join(" ") : null);
      break;
    case "battery":
      add("Vandaag geladen", t("energy_import_kwh") != null ? energy(t("energy_import_kwh")).join(" ") : null);
      add("ontladen", t("energy_export_kwh") != null ? energy(t("energy_export_kwh")).join(" ") : null);
      add("Cycli", val(d, "cycles") != null ? fmt.n0(val(d, "cycles")) : null);
      break;
    default:
      add("Vandaag", t("energy_import_kwh") != null ? energy(t("energy_import_kwh")).join(" ") : null);
      if (t("energy_export_kwh")) add("terug", energy(t("energy_export_kwh")).join(" "));
      if (d.kind !== "socket" && val(d, "voltage_v") != null) add("", `${fmt.n0(val(d, "voltage_v"))} V`);
  }
  if (d.status !== "online" && d.last_seen) add("Laatst gezien", ago(d.last_seen));
  return items;
}

const TARIFFS = [1, 2, 3, 4];

/** Meter readings as on the meter itself: per tariff, gas and water. */
function countersFor(d) {
  const rows = [];
  const kwh = (v) => `${fmt.n3(v)} kWh`;
  const m3 = (v) => `${fmt.n3(v)} m³`;
  const tariffs = (dir, label) => {
    const list = TARIFFS.filter((i) => val(d, `energy_${dir}_t${i}_kwh`) != null);
    // a single-tariff meter or one without tariffs: the total
    if (list.length < 2) {
      if (val(d, `energy_${dir}_kwh`) != null) rows.push([label, kwh(val(d, `energy_${dir}_kwh`))]);
      return;
    }
    for (const i of list) rows.push([`${label} T${i}`, kwh(val(d, `energy_${dir}_t${i}_kwh`))]);
  };
  if (d.kind === "water") {
    if (val(d, "water_m3") != null) rows.push(["Stand", m3(val(d, "water_m3"))]);
    return rows;
  }
  tariffs("import", "Afname");
  // feed-in only when the meter ever counted any
  if (val(d, "energy_export_kwh")) tariffs("export", "Teruglevering");
  if (val(d, "gas_m3") != null) rows.push(["Gas", m3(val(d, "gas_m3"))]);
  return rows;
}

function extraFor(d) {
  if (d.kind === "battery" && val(d, "state_of_charge_pct") != null) {
    const soc = val(d, "state_of_charge_pct");
    const bar = h("span");
    bar.style.width = `${Math.max(0, Math.min(100, soc))}%`;
    const w = val(d, "power_w");
    const dir = w == null || Math.abs(w) < 5 ? "Stand-by" : w > 0 ? "Laden" : "Ontladen";
    return [h("div", { class: "soc" },
      h("div", { class: "meter", role: "meter", "aria-valuenow": soc, "aria-valuemin": 0, "aria-valuemax": 100, "aria-label": "Laadtoestand" }, bar),
      h("span", {}, `${fmt.n0(soc)}% · ${dir}`))];
  }
  if (d.kind === "kwh" || d.kind === "p1") {
    return d.kind === "kwh" ? [phaseLine(d)].filter(Boolean) : [];
  }
  return [];
}
