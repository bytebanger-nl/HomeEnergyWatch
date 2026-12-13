// Klimaat view: the side menu of Instellingen and Automatisering (#189) with
// the plugin devices (tado, HomeKit, MHI, Tuya, ista, ...) grouped by plugin
// type, each with its state, and on the right the chosen device's card, or
// all cards by type ("Alle apparaten", a desktop's default). A phone shows
// the menu first and a device with "‹ Alle klimaatapparaten" back, like
// Instellingen. A card is in the design of Automatisering (a head with the
// name, a state pill and the on/off switch; boxes for what is measured, what
// is set and the energy). Live updates change the menu and the cards in
// place. The tab is only shown in the nav when there is at least one plugin
// device.
//
// A card draws what the device reports, by its metrics and controls, so a new
// type needs nothing here: the room temperature, the setpoint (with − and +
// when it can be set) and the humidity on top; states (on, mode, heating
// demand, compressor, window) as chips; the other values in a list. A value a
// control already shows is not shown twice.
//
// A plugin device whose type allows it (can_link_meter: an air conditioner,
// an electric radiator; not a tado room) can be linked to one socket or kWh
// meter. One meter may measure several devices, e.g. air conditioner units
// on one group; the tile then says the meter is shared. The tile shows the
// meter's live power and today's usage and costs, and the history shows that
// power next to a metric of the device such as the room temperature. Gas
// per room is not measured (the P1 meter only sees the whole house), so it
// is never shown here.
//
// When control is allowed for the plugin (Instellingen → Plugins), the
// device view carries `controls` and the tile gets buttons built from them:
// a switch (the same as a socket's on the dashboard, util.js onOffSwitch), a
// setpoint with − and +, a select, or an action button. States are shown in
// the same tones as on the dashboard (util.js metricTone).
//
// "Dashboardtegel maken" and "Op dashboard" (per device) open the editor of
// the user's own dashboard tiles (tiles.js), the only place to make the
// first one.
//
// An air conditioner's vanes (and 3D auto) are drawn by the vane view
// (vaneview.js), where they can also be chosen; they are not repeated as
// text or as controls on the card.
import { state, subscribe, controlStatus, controlBusy, controlNote, applyControl } from "./app.js";
import { lineChart } from "./charts.js";
import { eur } from "./costs.js";
import { tileEditor, tilesApi } from "./tiles.js";
import { h, ago, fmt, power, energy, join, api, dates, metricTone, toneChip } from "./util.js";
import { fmtMetric, typeRank, TYPE_ICON, cardValues, chipText, createControlPanel, deviceState, sendControl } from "./klimaatview.js";
import { createVaneView, isVaneControl } from "./vaneview.js";
import { navRow, placeRows, filterRows } from "./sidenav.js";
import { iconSpan } from "./icons.js";
import { outageLine } from "./outages.js";

const COST_REFRESH_MS = 60e3;

const phone = window.matchMedia("(max-width: 640px)");

// kept between two drawings of the route (the router draws the view anew on every hash change)
let query = "";       // the search text of the menu
let focusBack = null; // the device whose row gets the focus after "‹ Alle klimaatapparaten"

// The route is #/klimaat/<tab>/<device>: tab is the id of one of the
// user's own tabs, 0 (or nothing) for Klimaat itself, which shows the
// devices on no own tab; device is the id of the device shown, or "alle"
// for all of them. Without a device a desktop shows all of them and a
// phone only the menu.
export function renderKlimaat(view, sub, rest) {
  const tabId = Number(sub) || 0;
  const base = `#/klimaat/${tabId}`;
  const all = rest === "alle";
  const chosen = rest && !all ? decodeURIComponent(rest) : null;
  // all devices on the right: chosen, or a desktop's default
  const showAll = () => all || (!chosen && !phone.matches);

  const groupsBox = h("div", { class: "klimaat-groups" });
  const empty = h("div", { class: "notice", hidden: true },
    tabId ? "Dit tabblad heeft geen apparaten. Kies het tabblad van een apparaat onder " : "Er zijn hier geen plugin-apparaten. Voeg ze toe onder ",
    h("a", { href: "#/instellingen/plugins" }, "Instellingen → Plugins"), ".");
  const missing = h("div", { class: "notice", hidden: true }, "Dit apparaat staat niet (meer) op dit tabblad. ", h("a", { href: base }, "Naar de lijst"));
  const dashBox = h("div", { class: "dash-editor", hidden: true });
  const bar = h("div", { class: "row klimaat-bar", hidden: true },
    h("button", { class: "btn-ghost", type: "button", onclick: () => openDashboardEditor(dashBox, []) }, "Dashboardtegel maken"),
    h("span", { class: "muted small" }, "Zet meetwaarden, grafieken of bediening op het dashboard."));
  const nav = klimaatNav(base);
  const back = h("a", { class: "settings-back", href: base }, "‹ Alle klimaatapparaten");
  back.addEventListener("click", () => { focusBack = chosen; });
  const root = h("div", { class: "settings klimaat-page", "data-open": rest ? "true" : null, hidden: true },
    nav.node, h("div", { class: "settings-content" }, back, missing, groupsBox));
  view.append(bar, dashBox, empty, root);

  const tiles = new Map(); // plugin device id -> tile
  const groups = new Map(); // plugin type -> group
  let types = []; // the plugin types of the gateway, in its order: {type, name}
  let gone = false;
  let focused = false; // the chosen device's title got the focus once
  api("GET", "/api/plugins").then((res) => { if (gone) return; types = res.types || []; render(); }).catch(() => { /* the type itself as the name */ });

  const typeName = (type) => types.find((t) => t.type === type)?.name || type;
  const render = () => {
    const devices = [...state.plugins.values()].filter((d) => (d.tab_id || 0) === tabId);
    empty.hidden = !state.loaded || devices.length > 0;
    root.hidden = devices.length === 0;
    bar.hidden = state.plugins.size === 0;
    // one group per plugin type, in the gateway's order of types (unknown ones last)
    const byType = new Map();
    for (const d of devices) {
      const type = d.plugin_type || "";
      if (!byType.has(type)) byType.set(type, []);
      byType.get(type).push(d);
    }
    const rank = (type) => typeRank(type, types);
    const order = [...byType.keys()].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
    const many = showAll();
    nav.render(order.map((type) => ({ type, name: typeName(type), devices: byType.get(type) })),
      many && !chosen ? "alle" : chosen, { allCurrent: all || (!chosen && !phone.matches) });
    // on the right: all devices, the chosen one, or nothing (a phone's menu)
    const shown = many ? devices : devices.filter((d) => d.id === chosen);
    missing.hidden = !chosen || !state.loaded || shown.length > 0;
    groupsBox.dataset.single = String(!many);
    const ids = shown.map((d) => d.id);
    for (const [id, t] of tiles) if (!ids.includes(id)) { t.stop(); t.node.remove(); tiles.delete(id); }
    for (const [type, g] of groups) if (!shown.some((d) => (d.plugin_type || "") === type)) { g.node.remove(); groups.delete(type); }
    for (const type of order) {
      const list = byType.get(type).filter((d) => ids.includes(d.id));
      if (!list.length) continue;
      let g = groups.get(type);
      if (!g) { g = typeGroup(type); groups.set(type, g); }
      g.update(typeName(type), list);
      for (const d of list) {
        let t = tiles.get(d.id);
        if (!t) { t = pluginTile(d); tiles.set(d.id, t); }
        t.update(d);
      }
      // only what is out of place moves: moving a card would take its focus
      placeRows(g.grid, list.map((d) => tiles.get(d.id).node));
    }
    placeRows(groupsBox, order.filter((type) => groups.has(type)).map((type) => groups.get(type).node));
    // a chosen device: its title gets the focus (screen readers announce it); back on the menu: its row
    if (chosen && !focused && tiles.has(chosen)) { focused = true; tiles.get(chosen).focus(); }
  };
  const unsubscribe = subscribe((change) => {
    if (change.type === "plugin") {
      const d = state.plugins.get(change.id);
      const here = d && (d.tab_id || 0) === tabId;
      // a change of a device shown: in place; of another one in the menu: only its row
      if (here && tiles.has(change.id)) {
        tiles.get(change.id).update(d);
        groups.get(d.plugin_type || "")?.count();
        nav.update(d);
      } else if (here && nav.has(d.id) && !showAll()) nav.update(d);
      else render(); // moved to another tab, added or removed
    }
    else if (change.type === "device") { for (const t of tiles.values()) t.meterChanged(change.id); }
    else if (change.type === "plugins" || change.type === "snapshot" || change.type === "removed") render();
  });
  render();
  if (!rest && focusBack != null) {
    nav.rowLink(focusBack)?.focus();
    focusBack = null;
  }
  // crossing the phone width: a desktop shows all devices when none is chosen
  const onWidth = () => render();
  phone.addEventListener("change", onWidth);
  return () => { gone = true; unsubscribe(); phone.removeEventListener("change", onWidth); for (const t of tiles.values()) t.stop(); };
}

/**
 * The menu of Klimaat (the side menu of Instellingen and Automatisering):
 * "Alle apparaten", then a group per plugin type with its devices, each with
 * its state (deviceState: online, offline with when it was last seen, not
 * measured yet, switched off). Updated in place.
 */
function klimaatNav(base) {
  const search = h("input", { type: "search", class: "settings-search", placeholder: "Zoeken in klimaat", "aria-label": "Zoeken in klimaatapparaten", value: query });
  const none = h("p", { class: "muted auto-none", hidden: true }, "Geen apparaat gevonden.");
  const allLink = h("a", { href: `${base}/alle` }, iconSpan("layout"), "Alle apparaten");
  allLink.addEventListener("click", () => { focusBack = null; });
  const groupsBox = h("div", { class: "klimaat-nav-groups" });
  const node = h("nav", { class: "settings-nav auto-nav klimaat-nav", "aria-label": "Klimaatapparaten" },
    search, none, h("div", { class: "settings-group" }, h("ul", {}, h("li", {}, allLink))), groupsBox);
  const rows = new Map(); // device id -> navRow
  const groups = new Map(); // plugin type -> {box, ul, title, count}
  let current = null;

  const filter = () => { none.hidden = filterRows([...groups.values()], query) || !rows.size; };
  search.addEventListener("input", () => { query = search.value; filter(); });

  const setRow = (row, d, name) => {
    const st = deviceState(d);
    const status = st.detail ? `${st.text} · ${st.detail}` : st.text;
    row.set({ tone: st.tone, title: d.name || d.address, status, current: d.id === current,
      words: `${d.name || d.address} ${d.plugin_name || ""} ${name} ${status}` });
  };
  const countText = (list) => {
    const offline = list.filter((d) => d.reading && !d.reading.online).length;
    return offline ? `${offline} offline` : "";
  };

  /** Draws the groups [{type, name, devices}] in this order; selected: the chosen device id, or "alle". */
  const render = (list, selected, { allCurrent }) => {
    current = selected;
    if (allCurrent) allLink.setAttribute("aria-current", "page"); else allLink.removeAttribute("aria-current");
    const seen = new Set();
    const boxes = [];
    for (const { type, name, devices } of list) {
      let g = groups.get(type);
      if (!g) {
        const title = h("span", {});
        const count = h("span", { class: "klimaat-nav-count" });
        const ul = h("ul", {});
        g = { ul, title, count, devices: [], box: h("div", { class: "settings-group" }, h("h3", {}, iconSpan(TYPE_ICON[type] || "puzzle"), title, count), ul) };
        groups.set(type, g);
      }
      g.name = name;
      g.devices = devices;
      if (g.title.textContent !== name) g.title.textContent = name;
      g.count.textContent = countText(devices);
      const lis = devices.map((d) => {
        seen.add(d.id);
        let row = rows.get(d.id);
        if (!row) {
          row = navRow(`${base}/${encodeURIComponent(d.id)}`);
          row.a.addEventListener("click", () => { focusBack = null; });
          rows.set(d.id, row);
        }
        setRow(row, d, name);
        return row.li;
      });
      placeRows(g.ul, lis);
      boxes.push(g.box);
    }
    for (const [id, row] of rows) if (!seen.has(id)) { row.li.remove(); rows.delete(id); }
    for (const [type, g] of groups) if (!list.some((x) => x.type === type)) { g.box.remove(); groups.delete(type); }
    placeRows(groupsBox, boxes);
    filter();
  };
  /** One device changed: its row and its group's count. */
  const update = (d) => {
    const row = rows.get(d.id);
    const g = groups.get(d.plugin_type || "");
    if (!row || !g) return;
    g.devices = g.devices.map((x) => (x.id === d.id ? d : x));
    g.count.textContent = countText(g.devices);
    setRow(row, d, g.name);
    filter();
  };
  return { node, render, update, has: (id) => rows.has(id), rowLink: (id) => rows.get(id)?.a };
}

/** A group of the cards of one plugin type: its name, how many devices and how many are offline. */
function typeGroup(type) {
  const id = `klimaat-type-${type.replace(/[^a-z0-9_-]/gi, "") || "overig"}`;
  const title = h("span", {});
  const counts = h("span", { class: "klimaat-group-count" });
  const grid = h("div", { class: "klimaat-grid" });
  const node = h("section", { class: "klimaat-group", "aria-labelledby": id },
    h("h2", { class: "klimaat-group-title", id }, iconSpan(TYPE_ICON[type] || "puzzle"), title, counts), grid);
  let devices = [];
  const count = () => {
    const ids = devices.map((d) => d.id);
    const offline = ids.filter((x) => { const r = state.plugins.get(x)?.reading; return r && !r.online; }).length;
    counts.textContent = `${ids.length} ${ids.length === 1 ? "apparaat" : "apparaten"}${offline ? ` · ${offline} offline` : ""}`;
  };
  return {
    node, grid, count,
    update(name, list) { title.textContent = name; devices = list; count(); },
  };
}

/**
 * Opens the dashboard tile editor in box: a new tile or one of the existing
 * ones (chosen in the editor), with the preset items added.
 */
async function openDashboardEditor(box, preset) {
  const close = () => { box.hidden = true; box.replaceChildren(); };
  let list;
  try {
    list = (await tilesApi.list()).tiles || [];
  } catch (e) {
    box.replaceChildren(h("div", { class: "small error-text" }, e.message));
    box.hidden = false;
    return;
  }
  box.replaceChildren(tileEditor(null, {
    choose: list, preset, onCancel: close,
    onDone: (t) => box.replaceChildren(h("div", { class: "notice" },
      t ? `Tegel "${t.name}" staat op het ` : "De tegel is verwijderd. ",
      t ? h("a", { href: "#/dashboard" }, "dashboard") : null, t ? ". " : null,
      h("button", { class: "btn-link", type: "button", onclick: close }, "Sluiten"))),
  }));
  box.hidden = false;
}

/** The item "Op dashboard" starts with: the device's temperature, else its first metric, else a control. */
function dashboardPreset(d) {
  const metrics = d.reading?.metrics || [];
  const m = metrics.find((x) => x.kind === "number" && x.unit === "°C") || metrics[0];
  if (m) return [{ type: "value", device: d.id, metric: m.key }];
  const c = (d.controls || []).find((x) => !x.hidden);
  if (c) return [{ type: "control", device: d.id, control: c.key }];
  return [{ type: "value", device: d.id, metric: "" }];
}

/** Plugin devices that measure a room themselves (tado): the external sensors an air conditioner or radiator can use. */
function sensorCandidates(self) {
  return [...state.plugins.values()].filter((p) => p.is_room_sensor && p.id !== self);
}

/** Sockets and kWh meters: the HomeWizard devices that can measure a plugin device. */
function meterCandidates() {
  return [...state.devices.values()].filter((d) => d.kind === "socket" || d.kind === "kwh");
}

/** A figure on top of a card: a small label and a large value. */
function stat(label) {
  const name = h("span", { class: "klimaat-stat-label" }, label);
  const value = h("span", { class: "klimaat-stat-value" });
  const node = h("div", { class: "klimaat-stat", hidden: true }, name, value);
  return {
    node, value,
    set(text, { label: l, hideValue = false } = {}) {
      node.hidden = text == null && !hideValue;
      if (l) name.textContent = l;
      value.hidden = hideValue;
      value.textContent = text ?? "";
    },
  };
}

function pluginTile(initial) {
  let d = initial;
  // the head, as on Automatisering: name, state and the on/off switch
  const title = h("h3", { class: "klimaat-card-title", tabindex: "-1" });
  const sub = h("div", { class: "muted small" });
  const dot = h("span", { class: "auto-dot" });
  const pillText = h("span", {});
  const pill = h("span", { class: "auto-pill klimaat-pill" }, dot, pillText);
  const headSwitch = h("div", { class: "klimaat-card-switch" });
  const head = h("header", { class: "klimaat-card-head" }, h("div", { class: "klimaat-card-name" }, title, sub), pill, headSwitch);
  // on top: what is measured and what is set (with − and + when it can be set)
  const roomStat = stat("Kamer");
  const setStat = stat("Ingesteld");
  const humStat = stat("Luchtvochtigheid");
  const setSlot = h("div", { class: "klimaat-set-control" });
  setStat.node.append(setSlot);
  const hero = h("div", { class: "klimaat-hero" }, roomStat.node, setStat.node, humStat.node);
  const chips = h("div", { class: "klimaat-chips", "aria-label": "Status" });
  const details = h("dl", { class: "klimaat-details" });
  const usage = h("div", { class: "plugin-usage klimaat-energy", hidden: true });
  const seen = h("div", { class: "muted small" });
  const editor = h("div", { class: "plugin-meter-editor", hidden: true });
  const historyBox = h("div", { class: "plugin-history", hidden: true });
  const meterBtn = h("button", { class: "btn-link", type: "button", onclick: () => toggleEditor() }, "Meter koppelen");
  const sensorBtn = h("button", { class: "btn-link", type: "button", onclick: () => toggleSensorEditor() }, "Temperatuursensor koppelen");
  const historyBtn = h("button", { class: "btn-link", type: "button", onclick: () => toggleHistory() }, "Historie");
  const dashBox = h("div", { class: "dash-editor plugin-dash", hidden: true });
  const dashBtn = h("button", { class: "btn-link", type: "button",
    onclick: () => { if (dashBox.hidden) openDashboardEditor(dashBox, dashboardPreset(d)); else { dashBox.hidden = true; dashBox.replaceChildren(); } } }, "Op dashboard");
  const actions = h("div", { class: "plugin-tile-actions" }, meterBtn, sensorBtn, historyBtn, dashBtn);
  // the on/off switch in the head and the setpoint on top; the other controls below the states
  // the vanes as drawings (vaneview.js); their controls are chosen in it
  // the card's pill already says offline and since when
  const vanes = vaneView({ freshness: false });
  let hasVaneView = false;
  const controls = controlPanel(null, {
    segmented: true,
    omit: (c) => hasVaneView && isVaneControl(c),
    slots: { head: headSwitch, hero: setSlot },
    slotOf: (c) => (c.kind === "switch" && c.key === onKey ? "head" : c.kind === "setpoint" && c.key === setKey ? "hero" : ""),
  });
  let onKey = "", setKey = "";
  // how often it did not respond (shared with Apparaten); loaded again when it goes offline or comes back
  const outages = outageLine(initial.id);
  let wasOnline = !!(initial.reading && initial.reading.online);
  const node = h("article", { class: "card plugin-tile klimaat-card" }, head, hero, chips, controls.node, vanes.node, details, usage,
    h("div", { class: "klimaat-card-foot" }, seen, outages.node), actions, editor, historyBox, dashBox);

  let meterKey = "";
  let today = null; // {kwh, eur, complete} of the linked meters, null while unknown
  let costTimer = null;
  let costSeq = 0;

  // the linked meter as a list (empty or one), for the usage and history code
  const meters = () => (d.meter && state.devices.has(d.meter) ? [d.meter] : []);

  function update(next) {
    d = next;
    const online = !!(d.reading && d.reading.online);
    if (online !== wasOnline) { wasOnline = online; outages.refresh(); }
    title.textContent = d.name || d.address;
    sub.textContent = d.plugin_name || "";
    // reachable, not reachable, or not measured yet; never a state it did not report
    const st = deviceState(d);
    dot.dataset.tone = st.tone;
    pillText.textContent = st.text;
    node.dataset.online = String(online);
    drawValues();
    controls.draw(d);
    vanes.draw(d);
    sensorBtn.textContent = d.sensor ? "Temperatuursensor wijzigen" : "Temperatuursensor koppelen";
    sensorBtn.hidden = !d.can_link_sensor || (sensorCandidates(d.id).length === 0 && !d.sensor);
    seen.textContent = d.last_seen ? "bijgewerkt " + ago(d.last_seen) : "";
    const key = d.meter || "";
    if (key !== meterKey) {
      meterKey = key;
      today = null;
      loadCosts();
      if (!historyBox.hidden) drawHistory();
    }
    drawUsage();
  }

  // the measured and set values: on top, as chips, or in the list; a value a
  // control shows (the switch, the setpoint, a mode) is not repeated
  function drawValues() {
    const r = d.reading;
    const v = cardValues(d);
    onKey = v.onKey;
    setKey = v.setKey;
    hasVaneView = v.vanes;
    roomStat.set(v.roomM ? fmtMetric(v.roomM) : null, { label: v.roomLabel });
    setStat.set(v.setM ? fmtMetric(v.setM) : null, { hideValue: !!v.setKey });
    humStat.set(v.humM ? fmtMetric(v.humM) : null);
    hero.hidden = roomStat.node.hidden && setStat.node.hidden && humStat.node.hidden;
    chips.replaceChildren(...v.chips.map((m) => toneChip(chipText(m), metricTone(m))));
    chips.hidden = !v.chips.length;
    const rows = v.rows.flatMap((m) => [h("dt", {}, m.label), h("dd", {}, fmtMetric(m))]);
    if (r?.error) rows.push(h("dt", {}, "Melding"), h("dd", { class: "error-text" }, r.error));
    details.replaceChildren(...rows);
    details.hidden = !rows.length;
  }

  function meterChanged(id) {
    if (d.meter === id) drawUsage();
  }

  // live power of the linked meters, and today's usage and costs
  function drawUsage() {
    const ids = meters();
    usage.hidden = ids.length === 0;
    meterBtn.textContent = ids.length ? "Meter wijzigen" : "Meter koppelen";
    meterBtn.hidden = !d.can_link_meter || (meterCandidates().length === 0 && ids.length === 0);
    if (!ids.length) { usage.replaceChildren(); return; }
    let w = 0, known = false;
    for (const id of ids) {
      const v = state.devices.get(id)?.reading?.values?.power_w;
      if (v != null) { w += v; known = true; }
    }
    const names = ids.map((id) => state.devices.get(id)?.name || id).join(" + ");
    // other plugin devices on the same meter: its power is theirs together
    const sharing = [...state.plugins.values()].filter((p) => p.id !== d.id && p.meter && p.meter === d.meter).map((p) => p.name || p.address);
    // filtered: replaceChildren would print a null as text
    usage.replaceChildren(...[
      h("div", { class: "plugin-tile-row" }, h("span", { class: "muted" }, "Vermogen nu"), h("span", {}, known ? join(power(w)) : "–")),
      h("div", { class: "plugin-tile-row" }, h("span", { class: "muted" }, "Vandaag"),
        h("span", {}, today ? `${join(energy(today.kwh))} · ${eur(today.eur)}${today.complete ? "" : " (onvolledig)"}` : "–")),
      h("div", { class: "muted small" }, "gemeten door ", names, " · ",
        h("a", { href: `#/verbruik?view=kosten&kind=energy&device=${encodeURIComponent(ids[0])}` }, "kosten")),
      sharing.length ? h("div", { class: "muted small" }, `Deze meter meet ook ${sharing.join(", ")}: vermogen en kosten zijn van allemaal samen.`) : null,
    ].filter(Boolean));
  }

  // today's usage costs of each linked meter (Calculator.Usage), summed
  async function loadCosts() {
    clearTimeout(costTimer);
    const n = ++costSeq;
    const ids = meters();
    if (!ids.length) return;
    const now = new Date();
    const to = new Date(now.getTime() + 24 * 3600e3);
    try {
      const results = await Promise.all(ids.map((id) =>
        api("GET", `/api/costs?device=${encodeURIComponent(id)}&scope=usage&from=${now.toISOString()}&to=${to.toISOString()}&bucket=day`)
          .then((res) => res.result.buckets[0] || res.result.total)
          .catch(() => null)));
      if (n !== costSeq) return;
      const ok = results.filter(Boolean);
      today = ok.length ? {
        kwh: ok.reduce((s, b) => s + (b.import_kwh || 0), 0),
        eur: ok.reduce((s, b) => s + (b.total_eur || 0), 0),
        complete: ok.length === results.length && ok.every((b) => b.complete),
      } : null;
      drawUsage();
    } finally {
      if (n === costSeq) costTimer = setTimeout(loadCosts, COST_REFRESH_MS);
    }
  }

  // choose the external room sensor (a tado room); without one the device's own sensor counts
  function toggleSensorEditor() {
    if (!editor.hidden) { editor.hidden = true; return; }
    const candidates = sensorCandidates(d.id);
    const sel = h("select", { class: "select", "aria-label": "Temperatuursensor" },
      h("option", { value: "" }, "Geen (eigen sensor van het apparaat)"),
      ...candidates.map((p) => h("option", { value: p.id }, `${p.name || p.address} (${p.plugin_name})`)));
    sel.value = d.sensor && candidates.some((p) => p.id === d.sensor) ? d.sensor : "";
    const msg = h("div", { class: "muted small" });
    const save = h("button", { class: "btn", type: "button" }, "Opslaan");
    save.addEventListener("click", async () => {
      save.disabled = true;
      try {
        await api("PUT", `/api/plugins/devices/${encodeURIComponent(d.id)}/sensor`, { sensor: sel.value });
        editor.hidden = true; // the "plugins" event brings the new link
      } catch (e) {
        msg.textContent = e.message;
      } finally {
        save.disabled = false;
      }
    });
    editor.replaceChildren(
      h("div", { class: "muted small" }, "Welke sensor meet de kamer van dit apparaat? Een airco meet zijn eigen lucht en is daardoor niet betrouwbaar. De gekoppelde sensor geeft de waarde Kamer, die rapporten, automatiseringen en het dashboard gebruiken; zonder sensor (of als hij een half uur niets meldt) is dat de eigen sensor van het apparaat."),
      sel,
      h("div", { class: "row" }, save, h("button", { class: "btn-ghost", type: "button", onclick: () => { editor.hidden = true; } }, "Annuleren")),
      msg);
    editor.hidden = false;
  }

  // choose the meter (one per device; one meter may measure several devices)
  function toggleEditor() {
    if (!editor.hidden) { editor.hidden = true; return; }
    const candidates = meterCandidates();
    const sel = h("select", { class: "select", "aria-label": "Meter" },
      h("option", { value: "" }, "Geen meter"),
      ...candidates.map((m) => h("option", { value: m.id }, m.name || m.id)));
    sel.value = d.meter && candidates.some((m) => m.id === d.meter) ? d.meter : "";
    const msg = h("div", { class: "muted small" });
    const save = h("button", { class: "btn", type: "button" }, "Opslaan");
    save.addEventListener("click", async () => {
      save.disabled = true;
      try {
        await api("PUT", `/api/plugins/devices/${encodeURIComponent(d.id)}/meter`, { meter: sel.value });
        editor.hidden = true; // the "plugins" event brings the new links
      } catch (e) {
        msg.textContent = e.message;
      } finally {
        save.disabled = false;
      }
    });
    editor.replaceChildren(
      h("div", { class: "muted small" }, "Welke tussenstekker of kWh-meter meet dit apparaat? Zitten meerdere apparaten op één groep, kies dan bij elk dezelfde meter."),
      candidates.length ? sel : h("div", { class: "muted small" }, "Er zijn geen tussenstekkers of kWh-meters."),
      h("div", { class: "row" }, save, h("button", { class: "btn-ghost", type: "button", onclick: () => { editor.hidden = true; } }, "Annuleren")),
      msg);
    editor.hidden = false;
  }

  // history: a numeric metric of the device (e.g. room temperature) and the
  // power of the linked meters, over the last 24 hours
  let metric = "";
  function toggleHistory() {
    historyBox.hidden = !historyBox.hidden;
    if (!historyBox.hidden) drawHistory();
  }

  async function drawHistory() {
    const numeric = (d.reading?.metrics || []).filter((m) => m.kind === "number");
    if (!numeric.some((m) => m.key === metric)) metric = (numeric.find((m) => m.unit === "°C") || numeric[0])?.key || "";
    const select = h("select", { class: "select", "aria-label": "Meting" },
      ...numeric.map((m) => h("option", { value: m.key, selected: m.key === metric }, m.label)));
    select.addEventListener("change", () => { metric = select.value; drawHistory(); });
    const metricChart = h("div", { class: "chart" });
    const powerChart = h("div", { class: "chart" });
    const ids = meters();
    historyBox.replaceChildren(...[
      numeric.length ? select : h("div", { class: "muted small" }, "Dit apparaat heeft geen meetwaarden met een getal."),
      numeric.length ? metricChart : null,
      ids.length ? h("div", { class: "muted small" }, "Vermogen van de gekoppelde meter") : null,
      ids.length ? powerChart : null].filter(Boolean));

    const to = new Date();
    const from = new Date(to.getTime() - 24 * 3600e3);
    const range = `from=${from.toISOString()}&to=${to.toISOString()}&points=288`;
    const m = numeric.find((x) => x.key === metric);
    if (m) {
      try {
        const res = await api("GET", `/api/plugins/devices/${encodeURIComponent(d.id)}/history?metric=${encodeURIComponent(m.key)}&${range}`);
        const stepMs = res.step_s * 1000;
        const f = (v) => (m.unit ? `${fmt.n1(v)} ${m.unit}` : fmt.n1(v));
        lineChart(metricChart, {
          label: m.label, height: 160, zero: false, area: false,
          series: [{ name: m.label, color: "var(--export)", points: res.points.map((p) => ({ t: new Date(p.t).getTime() + stepMs / 2, v: p.avg, min: p.min, max: p.max })) }],
          from: from.getTime(), to: to.getTime(), format: f, axisFormat: (v) => fmt.n1(v),
          title: (t) => dates.dayTime(new Date(t - stepMs / 2)), stepMs, gapMs: Math.max(stepMs * 3, 15 * 60e3),
        });
      } catch (e) {
        metricChart.replaceChildren(h("div", { class: "muted small" }, e.message));
      }
    }
    if (ids.length) {
      try {
        const all = await Promise.all(ids.map((id) => api("GET", `/api/history/rate?device=${encodeURIComponent(id)}&${range}`)));
        const stepMs = all[0].step_s * 1000;
        lineChart(powerChart, {
          label: "Vermogen", height: 160,
          series: all.map((res, i) => ({
            name: state.devices.get(ids[i])?.name || ids[i],
            color: ["var(--import)", "var(--gas)", "var(--accent)"][i % 3],
            points: res.points.map((p) => ({ t: new Date(p.t).getTime() + stepMs / 2, v: p.avg, min: p.min, max: p.max })),
          })),
          from: from.getTime(), to: to.getTime(), format: (v) => join(power(v)),
          axisFormat: (v) => (Math.abs(v) >= 10000 ? `${fmt.n0(v / 1000)}k` : fmt.n0(v)),
          title: (t) => dates.dayTime(new Date(t - stepMs / 2)), stepMs, gapMs: Math.max(stepMs * 3, 5 * 60e3),
        });
      } catch (e) {
        powerChart.replaceChildren(h("div", { class: "muted small" }, e.message));
      }
    }
  }

  function stop() { clearTimeout(costTimer); costSeq++; }

  update(d);
  return { node, update, meterChanged, stop, focus: () => title.focus() };
}

/** The controls of a plugin device (klimaatview.js), on the command state of app.js; also used by the dashboard tiles. */
export const controlPanel = createControlPanel({ controlStatus, controlBusy, controlNote, applyControl });
/** The vanes of a plugin device as drawings (vaneview.js), on the same command state; also used by the dashboard tiles. */
export const vaneView = createVaneView({ controlStatus, controlBusy, controlNote, send: (id, key, value) => sendControl(id, key, value, applyControl) });
export { fmtMetric };
