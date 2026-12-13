// "Verbruik en Kosten": usage, costs and grid quality of the home. On a
// desktop a menu of destinations on the left (Verbruik, Kosten and Overig,
// each with Energie, Stroom, Gas, Water and Verwarming where the home has
// them) and the chosen one on the right; on a phone the menu, which opens one
// destination, like Instellingen and Automatisering. A destination is a route:
// #/verbruik/<soort>, #/kosten/<soort> and #/verbruik/netkwaliteit
// (usageview.js); the old links (#/kosten, #/kosten/water, #/historie,
// #/verbruik?view=kosten&kind=water&device=<id>&period=year) keep working.
// The device (for heating the room) and the period are chosen on the right
// and remembered (hw.usage), with the destination. Kosten has the tabs
// Overzicht, Voorschot, Contracten and Scenario's where they apply.
// The panels are history.js (Verbruik, Netkwaliteit), costs.js (Kosten) and
// heating.js (Verwarming, from ista); this module only chooses what they
// show. For heating a contract period is an ista settlement period and today
// is not offered. A contract period is a contract from its start to its end,
// with contracts that continue one another (a tariff change at the same
// supplier) taken together; ‹ and › go to the previous or next one.
// Under Gas, Verbruik shows for the last days the CV-ketel panel too
// (boiler.js): the gas per 5 minutes next to tado's heating demand.
// Vergelijk (compare.js) sets the running contract period, up to
// yesterday, next to the same dates of every earlier year, per month.
import { state, subscribe } from "./app.js";
import { historyPanel } from "./history.js";
import { costsPanel } from "./costs.js";
import { heatingPanel, hasHeating, heatingRange } from "./heating.js";
import { h, api, dates, measuresGas } from "./util.js";
import { downloadReport } from "./reports.js";
import { comparePanel } from "./compare.js";
import { boilerPanel, hasBoiler } from "./boiler.js";
import { iconSpan } from "./icons.js";
import { KINDS, PERIODS, VIEWS, COST_TABS, routeOf, devicesFor, destinations, costTabs, contractPeriods, routeChoice, roomChoice, roomChoices } from "./usageview.js";

// the periods with minute data, for the CV-ketel panel
const BOILER_PERIODS = new Set(["today", "yesterday", "week"]);
const HEATING_PERIODS = new Set(["yesterday", "week", "month", "year", "contract", "all", "compare"]);

const prefs = {
  get() { try { return JSON.parse(localStorage.getItem("hw.usage") || "{}"); } catch { return {}; } },
  set(v) { try { localStorage.setItem("hw.usage", JSON.stringify({ ...this.get(), ...v })); } catch { /* private mode */ } },
};

const phone = window.matchMedia("(max-width: 640px)");
// the routes of this screen: going from one destination to another keeps what
// the old single view kept (the period offset within a kind, the tab of Kosten)
const SCREEN = /^#\/(verbruik|kosten|historie)(?=[/?]|$)/;
let carry = null;     // {kind, offset, tab} of the destination just left for another one
let focusBack = null; // the destination whose menu link gets the focus after "‹ Verbruik en Kosten" (phone)

const longDate = new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "long", year: "numeric" });
const startOfDay = (d) => { const x = new Date(d); x.setHours(0, 0, 0, 0); return x; };
const addDays = (d, n) => { const x = new Date(d); x.setDate(x.getDate() + n); return x; };
const parseDate = (s) => { const [y, m, d] = s.split("-").map(Number); return new Date(y, m - 1, d); };
const gasMeter = (d) => d.kind === "p1" && measuresGas(d);

/**
 * The period of a range id, `offset` periods back. bucket is what the usage
 * charts use (quarter hours for a day), costBucket what the costs use (hours
 * for a day); rate: the power line by the minute; yearly: months folded into
 * years.
 */
function period(id, offset, periods, firstYear) {
  const now = new Date();
  const today0 = startOfDay(now);
  const day = (from) => ({ from, to: addDays(from, 1), bucket: "quarter", costBucket: "hour", rate: true, label: dates.day(from) });
  switch (id) {
    case "yesterday": return day(addDays(today0, -1 - offset));
    case "week": {
      const to = addDays(today0, 1 - 7 * offset);
      const from = addDays(to, -7);
      return { from, to, bucket: "day", costBucket: "day", rate: true, label: `${dates.day(from)} – ${dates.day(addDays(to, -1))}` };
    }
    case "month": {
      const from = new Date(now.getFullYear(), now.getMonth() - offset, 1);
      return { from, to: new Date(from.getFullYear(), from.getMonth() + 1, 1), bucket: "day", costBucket: "day", label: dates.month(from) };
    }
    case "year": {
      const from = new Date(now.getFullYear() - offset, 0, 1);
      return { from, to: new Date(from.getFullYear() + 1, 0, 1), bucket: "month", costBucket: "month", label: String(from.getFullYear()) };
    }
    case "contract": {
      const c = periods[offset];
      if (!c) return null;
      const from = parseDate(c.start);
      const to = c.end ? addDays(parseDate(c.end), 1) : addDays(today0, 1);
      const short = to - from <= 62 * 86400e3; // a short contract per day
      return { from, to, bucket: short ? "day" : "month", costBucket: short ? "day" : "month",
        label: `Contract ${periods.length - offset} van ${periods.length}`, contract: c };
    }
    case "all": {
      const from = new Date(Math.min(firstYear, now.getFullYear()), 0, 1);
      return { from, to: new Date(now.getFullYear() + 1, 0, 1), bucket: "month", yearly: true, costBucket: "year",
        label: `${from.getFullYear()} – ${now.getFullYear()}` };
    }
    default: return day(addDays(today0, -offset));
  }
}

const GROUPS = [
  { view: "verbruik", title: "Verbruik", icon: "bars", kinds: Object.keys(KINDS) },
  { view: "kosten", title: "Kosten", icon: "document", kinds: Object.keys(KINDS) },
  { view: "net", title: "Overig", icon: "network", kinds: ["energy"] },
];
const destKey = (view, kind) => (view === "net" ? "net" : `${view}:${kind}`);

/** The menu of destinations; update() shows what the home has and marks the one on screen. */
function usageNav() {
  const links = new Map(); // destKey -> {li, a}
  const boxes = GROUPS.map((g) => {
    const items = g.kinds.map((kind) => {
      const key = destKey(g.view, kind);
      const text = g.view === "net" ? "Netkwaliteit" : KINDS[kind].label;
      const a = h("a", { href: routeOf(g.view, kind), "aria-label": g.view === "net" ? text : `${g.title}: ${text}` }, text);
      a.addEventListener("click", () => { focusBack = null; });
      const li = h("li", {}, a);
      links.set(key, { li, a, view: g.view, kind });
      return li;
    });
    return { g, box: h("div", { class: "settings-group" }, h("h3", {}, iconSpan(g.icon), g.title), h("ul", {}, ...items)) };
  });
  const node = h("nav", { class: "settings-nav vk-nav", "aria-label": "Verbruik en Kosten" }, ...boxes.map((b) => b.box));
  return {
    node,
    link: (key) => links.get(key)?.a,
    update(dests, current) {
      for (const [key, l] of links) {
        l.li.hidden = l.view === "net" ? !dests.net : !dests[l.view][l.kind];
        if (key === current) l.a.setAttribute("aria-current", "page");
        else l.a.removeAttribute("aria-current");
      }
      for (const b of boxes) b.box.hidden = [...b.box.querySelectorAll("li")].every((li) => li.hidden);
    },
  };
}

/**
 * The screen. opts (from the router: usageview.routeChoice) is the
 * destination the route asks for ({view, kind}); the query of an old link
 * (?view=, kind=, device=, period=) goes first, the saved choice last.
 */
export function renderUsage(view, opts = {}) {
  const saved = prefs.get();
  const query = new URLSearchParams(location.hash.split("?")[1] || "");
  const pick = (key, ok) => [query.get(key), opts[key], saved[key]].find((v) => v != null && ok(v));
  const ui = {
    kind: pick("kind", (v) => Object.hasOwn(KINDS, v)) || "energy",
    device: pick("device", (v) => typeof v === "string" && v !== "") || "",
    period: pick("period", (v) => PERIODS.some((p) => p.id === v)) || "today",
    view: pick("view", (v) => VIEWS.includes(v)) || "verbruik",
    offset: 0,
    tab: "overzicht",
  };
  // the menu's Netkwaliteit is the electricity of the connection: under Energie
  // (or Stroom); a saved or linked Net of another kind shows its Verbruik, as before
  if (opts.view === "net" && !["energy", "electricity"].includes(ui.kind)) ui.kind = "energy";
  // from another destination of this screen: a new kind starts with its first
  // device at the latest period, as the old kind choice did; the tab stays
  const from = carry;
  carry = null;
  // a destination chosen in this screen (menu, back and forward), not a link from elsewhere or the saved choice
  let chosen = !!from;
  if (from) {
    ui.tab = from.tab;
    if (from.kind === ui.kind) ui.offset = from.offset;
    else if (!query.get("device")) ui.device = "";
    // the usage of a day picked under "Wat ontbreekt er?"
    if (from.day != null) {
      ui.period = "today";
      ui.offset = from.day;
      prefs.set({ kind: ui.kind, device: ui.device, period: ui.period, view: ui.view });
    }
  }
  // a link to a destination (or an old link to the costs of a meter) is remembered
  if (query.get("device") || opts.view) prefs.set({ device: ui.device, view: ui.view, kind: ui.kind });
  // a phone shows the menu until a destination is chosen
  const open = !!opts.view || [...query.keys()].length > 0;

  const segmented = (label, items, onPick) => {
    const g = h("div", { class: "segmented", role: "group", "aria-label": label });
    for (const [id, text] of items) g.append(h("button", { type: "button", "data-id": id, onclick: () => onPick(id) }, text));
    return g;
  };
  const nav = usageNav();
  const title = h("h2", { class: "vk-title", tabindex: "-1" });
  const deviceSelect = h("select", { class: "select", "aria-label": "Apparaat", onchange: () => { ui.device = deviceSelect.value; save(); draw(); } });
  const periodGroup = segmented("Periode", PERIODS.map((p) => [p.id, p.label]), (id) => setPeriod(id));
  periodGroup.classList.add("period-buttons");
  const periodSelect = h("select", { class: "select period-select", "aria-label": "Periode", onchange: () => setPeriod(periodSelect.value) },
    ...PERIODS.map((p) => h("option", { value: p.id }, p.label)));
  const prev = h("button", { class: "btn", type: "button" }, "‹");
  const next = h("button", { class: "btn", type: "button" }, "›");
  const label = h("span", { class: "period-label" });
  const viewHint = h("p", { class: "secondary view-hint", "data-cost-tab": "overzicht" });
  // a PDF report over the period shown (energy, a part of it, or water; not heating)
  const pdf = h("button", { class: "btn-ghost pdf-button", type: "button", title: "Rapport over deze periode als PDF", "data-cost-tab": "overzicht" }, "PDF");
  let pdfRange = null;
  pdf.addEventListener("click", async () => {
    if (!pdfRange) return;
    pdf.disabled = true;
    pdf.textContent = "Maken…";
    try {
      await downloadReport(pdfRange);
    } catch (e) {
      if (!gone) {
        notice.hidden = false;
        notice.replaceChildren(h("p", {}, e.message));
      }
    } finally {
      pdf.disabled = false;
      pdf.textContent = "PDF";
    }
  });
  const contractInfo = h("div", { class: "contract-info", hidden: true });
  const notice = h("div", { class: "notice", hidden: true, "data-cost-tab": "overzicht" });
  // the advance follows the contract's settlement period, not the period chosen for the overview
  const advanceNote = h("p", { class: "secondary vk-tab-note", hidden: true, "data-cost-tab": "voorschot" },
    "Het voorschot hoort bij de afrekenperiode van je contract, niet bij de periode die je bij Overzicht kiest.");

  // the tabs of Kosten (only those that apply are shown)
  const tabRow = h("div", { class: "segmented vk-tabs", role: "tablist", "aria-label": "Kosten", hidden: true });
  const tabBtn = {};
  for (const [id, text] of COST_TABS) {
    tabBtn[id] = h("button", { type: "button", role: "tab", "aria-selected": "false", tabindex: "-1", "data-id": id }, text);
    tabBtn[id].addEventListener("click", () => { ui.tab = id; showTabs(tabsNow); });
    tabRow.append(tabBtn[id]);
  }
  tabRow.addEventListener("keydown", (e) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
    const shown = tabsNow;
    const i = shown.indexOf(detail.dataset.tab);
    const to = e.key === "Home" ? 0 : e.key === "End" ? shown.length - 1 : (i + (e.key === "ArrowRight" ? 1 : -1) + shown.length) % shown.length;
    e.preventDefault();
    ui.tab = shown[to];
    showTabs(tabsNow);
    tabBtn[ui.tab].focus();
  });
  let tabsNow = [];

  const history = historyPanel();
  const compare = comparePanel();
  compare.node.dataset.costTab = "overzicht";
  const boiler = boilerPanel();
  const heating = heatingPanel(() => { if (ui.kind === "heating") draw(); });
  // stored ista data counts too: the account may have no devices added
  let istaData = false, istaChecked = false;
  api("GET", "/api/ista").then((r) => { istaData = (r.addresses || []).length > 0; })
    .catch(() => {}).finally(() => { istaChecked = true; draw(); });
  const costs = { energy: costsPanel("energy"), water: costsPanel("water") };
  const contracts = { energy: [], water: [] };
  for (const [kind, panel] of Object.entries(costs)) {
    // from the details of what is missing: the usage of that day
    panel.onDay((d) => {
      // applied by the next view only when the move is not cancelled (unsaved edits)
      const to = routeOf("verbruik", ui.kind);
      dayJump = { hash: to, offset: Math.max(0, Math.round((startOfDay(new Date()) - startOfDay(d)) / 86400e3)) };
      location.hash = to;
      setTimeout(() => { dayJump = null; }); // a cancelled move leaves nothing behind
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
    panel.onContracts((list) => {
      contracts[kind] = contractPeriods(list);
      if (kind === KINDS[ui.kind].base) draw();
    });
    // whether there is an advance decides the tab Voorschot
    panel.onAdvance(() => { if (kind === KINDS[ui.kind].base && shownView === "kosten" && ui.period !== "compare") showTabs(costTabs({ base: kind, whole: wholeNow, advance: panel.hasAdvance() })); });
  }

  const back = h("a", { class: "settings-back", href: "#/verbruik" }, "‹ Verbruik en Kosten");
  back.addEventListener("click", () => { focusBack = destKey(shownView, ui.kind); });
  const periodBar = h("div", { class: "vk-period", "data-cost-tab": "overzicht" },
    h("div", { class: "row" }, periodGroup, periodSelect, h("div", { class: "row period-nav" }, prev, label, next)),
    contractInfo);
  const detail = h("div", { class: "settings-content vk-detail" },
    back,
    h("div", { class: "vk-head" }, title, deviceSelect, pdf),
    tabRow, periodBar, viewHint, advanceNote,
    notice, history.node, boiler.node, costs.energy.node, costs.water.node, heating.node, compare.node);
  const root = h("div", { class: "settings vk", "data-open": open ? "true" : null }, nav.node, detail);
  // the menu link of the route on screen (shown as Verbruik for an old link): no route change, so choose it here
  nav.node.addEventListener("click", (ev) => {
    const a = ev.target.closest("a");
    if (!a || a.getAttribute("href") !== location.hash) return;
    ev.preventDefault();
    const [name, sub = ""] = a.getAttribute("href").slice(2).split("/");
    const c = routeChoice(name, sub);
    ui.view = c.view;
    if (c.kind) ui.kind = c.kind;
    if (c.view === "net" && !["energy", "electricity"].includes(ui.kind)) ui.kind = "energy";
    chosen = true;
    save();
    draw();
  });
  view.append(root);

  // the unsaved edits of a contract or scenario mark their tab
  const markDirty = () => {
    for (const [id] of COST_TABS) {
      tabBtn[id].classList.toggle("dirty", !!detail.querySelector(`[data-cost-tab="${id}"] form[data-dirty="true"]`));
    }
  };
  for (const type of ["input", "change", "click", "hw:form"]) detail.addEventListener(type, markDirty);

  const save = () => prefs.set({ kind: ui.kind, device: ui.device, period: ui.period, view: ui.view });
  function setPeriod(id) { ui.period = id; ui.offset = 0; save(); draw(); }
  prev.addEventListener("click", () => { ui.offset++; draw(); });
  next.addEventListener("click", () => { if (ui.offset > 0) { ui.offset--; draw(); } });

  const press = (group, id) => { for (const b of group.querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset.id === id)); };
  const hasWater = () => [...state.devices.values()].some((d) => d.kind === "water");
  const hasGas = () => [...state.devices.values()].some(gasMeter);
  const hasIsta = () => istaData || hasHeating();

  /** Shows the tabs that apply (none outside Kosten); a chosen tab that does not apply shows Overzicht and stays chosen. */
  function showTabs(tabs) {
    tabsNow = tabs;
    const shown = tabs.includes(ui.tab) ? ui.tab : "overzicht";
    tabRow.hidden = !tabs.length;
    for (const [id] of COST_TABS) {
      tabBtn[id].hidden = !tabs.includes(id);
      tabBtn[id].setAttribute("aria-selected", String(id === shown));
      tabBtn[id].tabIndex = id === shown ? 0 : -1;
    }
    if (tabs.length) detail.dataset.tab = shown;
    else delete detail.dataset.tab;
    advanceNote.hidden = !tabs.length;
    markDirty();
  }

  let gone = false;    // the screen was left: late answers draw nothing
  let dayJump = null;  // {hash, offset}: a day picked under "Wat ontbreekt er?", on its way to Verbruik
  let shownView = "";  // the view on screen (the chosen one, or Verbruik where it does not apply)
  let wholeNow = true; // whether the costs shown are those of the whole connection
  let navNow = null;   // {dests, key}: what the menu shows and the destination on screen
  // the menu marks the destination where it is shown beside it (not on the phone's menu alone)
  const markNav = () => { if (navNow) nav.update(navNow.dests, open || !phone.matches ? navNow.key : ""); };

  function draw() {
    if (gone) return;
    boiler.hide();
    if (ui.kind === "water" && !hasWater() && state.loaded) ui.kind = "energy";
    if (ui.kind === "gas" && !hasGas() && state.loaded) ui.kind = "energy";
    if (ui.kind === "heating" && !hasIsta() && state.loaded && istaChecked) ui.kind = "energy";
    const all = [...state.devices.values()];
    const { base, part } = KINDS[ui.kind];
    const heat = base === "heating";
    // the view: Netkwaliteit only for the electricity of a P1 or kWh meter,
    // Kosten only with a device that has costs; else Verbruik, as before
    let v = VIEWS.includes(ui.view) ? ui.view : "verbruik";
    if (v === "net" && (heat || part === "gas")) v = "verbruik";
    let list = [];
    if (!heat) {
      if (chosen) {
        // a destination chosen in the menu: a device that has it
        if (v !== "verbruik" && !devicesFor(all, v, ui.kind, gasMeter).length) v = "verbruik";
      } else {
        // an old link or the saved choice keeps its device; where that device
        // has no costs or grid quality, Verbruik, as before
        const own = devicesFor(all, "verbruik", ui.kind, gasMeter);
        const device = own.find((d) => d.id === ui.device) || own[0];
        if (v !== "verbruik" && !(device && devicesFor(all, v, ui.kind, gasMeter).some((d) => d.id === device.id))) v = "verbruik";
      }
      // grid quality is not compared: a chosen Netkwaliteit shows today, an old choice Verbruik, as before
      if (v === "net" && ui.period === "compare") {
        if (chosen) { ui.period = "today"; ui.offset = 0; save(); } else v = "verbruik";
      }
      list = devicesFor(all, v, ui.kind, gasMeter);
    }
    const comparing = ui.period === "compare";
    shownView = v;
    navNow = { dests: destinations(all, { gasMeter, ista: hasIsta(), current: ui.kind }), key: destKey(v, ui.kind) };
    markNav();
    title.textContent = v === "net" ? "Netkwaliteit" : `${v === "kosten" ? "Kosten" : "Verbruik"} · ${KINDS[ui.kind].label}`;
    heating.node.hidden = !heat || comparing;
    compare.node.hidden = !comparing || v === "net";
    pdf.hidden = heat || comparing;
    if (heat) {
      drawHeating(v);
      return;
    }
    heating.hide();
    for (const b of periodGroup.querySelectorAll("button")) b.hidden = false;
    for (const o of periodSelect.options) o.hidden = false;
    if (!list.length) {
      deviceSelect.replaceChildren();
      deviceSelect.hidden = true;
      showTabs([]);
      for (const n of [history.node, costs.energy.node, costs.water.node, compare.node]) n.hidden = true;
      notice.hidden = false;
      notice.replaceChildren(h("h2", {}, state.loaded ? "Nog geen apparaten" : "Laden…"), h("p", {}, state.loaded ? "Voeg eerst een apparaat toe onder Apparaten." : ""));
      return;
    }
    deviceSelect.hidden = false;
    const device = list.find((d) => d.id === ui.device) || list[0];
    ui.device = device.id;
    deviceSelect.setAttribute("aria-label", "Apparaat");
    deviceSelect.replaceChildren(...list.map((d) => h("option", { value: d.id, selected: d.id === device.id },
      d.kind === "p1" ? `Hele aansluiting (${d.name})` : d.name)));
    const whole = base === "water" || device.kind === "p1";
    wholeNow = whole;
    // while comparing, only the comparison, as before; the chosen tab comes back after it
    showTabs(v === "kosten" ? (comparing ? ["overzicht"] : costTabs({ base, whole, advance: costs[base].hasAdvance() })) : []);

    viewHint.textContent = {
      verbruik: device.kind === "p1" ? { electricity: "Wat je huis aan stroom gebruikte.", gas: "Wat je huis aan gas gebruikte." }[part] || "Wat je huis gebruikte: stroom en gas."
        : base === "water" ? "Wat er door de watermeter ging." : "Wat dit apparaat gebruikte.",
      kosten: base === "water" ? "Volgens je watercontract, inclusief btw."
        : device.kind === "p1" ? { electricity: "Het stroomdeel van je energiecontract, inclusief btw.", gas: "Het gasdeel van je energiecontract, inclusief btw." }[part] || "Volgens je energiecontract, inclusief btw."
        : "Afname van dit apparaat tegen je contractprijs, zonder vaste kosten.",
      net: "Kwaliteit van de aansluiting: spanning, stroomsterkte en vermogen per fase.",
    }[v];

    // the period; a contract period only with contracts of this kind; grid quality is not compared
    const periods = contracts[base];
    const offered = (id) => !(id === "contract" && !periods.length) && !(id === "compare" && v === "net");
    for (const b of periodGroup.querySelectorAll("button")) b.hidden = !offered(b.dataset.id);
    for (const o of periodSelect.options) o.hidden = !offered(o.value);
    if (ui.period === "contract" && !periods.length) ui.period = "today";
    if (ui.period === "contract") ui.offset = Math.min(ui.offset, periods.length - 1);
    press(periodGroup, ui.period);
    periodSelect.value = ui.period;
    history.node.hidden = v === "kosten" || comparing;
    costs.energy.node.hidden = comparing || !(v === "kosten" && base === "energy");
    costs.water.node.hidden = comparing || !(v === "kosten" && base === "water");
    notice.hidden = true;
    if (v === "kosten") {
      costs[base].setExtras(whole);
      if (!whole && !comparing) {
        notice.hidden = false;
        notice.replaceChildren(h("p", {}, "Contracten, voorschot en vergelijken horen bij de hele aansluiting: kies bij Apparaat de P1-meter."));
      }
    }
    if (comparing) {
      label.textContent = "Tot en met gisteren";
      prev.hidden = next.hidden = true;
      drawContract(null);
      compare.load({ kind: base, part, view: v, device: device.id });
      return;
    }
    const firstYears = [...contracts.energy, ...contracts.water].map((c) => Number(c.start.slice(0, 4)));
    const firstYear = firstYears.length ? Math.min(...firstYears) : new Date().getFullYear() - 4;
    const p = period(ui.period, ui.offset, periods, firstYear);
    label.textContent = p.label;
    prev.hidden = next.hidden = ui.period === "all";
    next.disabled = ui.offset === 0;
    prev.disabled = ui.period === "contract" && ui.offset >= periods.length - 1;
    prev.setAttribute("aria-label", ui.period === "contract" ? "Vorig contract" : "Vorige periode");
    next.setAttribute("aria-label", ui.period === "contract" ? "Volgend contract" : "Volgende periode");
    drawContract(p.contract);
    // the report: whole days up to today; water, Stroom and Gas report on their own part only
    const today1 = addDays(startOfDay(new Date()), 1);
    pdfRange = { from: p.from, to: p.to > today1 ? today1 : p.to,
      sections: base === "water" ? ["summary", "water"] : part ? ["summary", part] : [] };
    if (p.from >= pdfRange.to) pdfRange = null;
    pdf.hidden = !pdfRange;

    if (v === "kosten") {
      costs[base].load(whole ? "" : device.id, p, part);
    } else {
      history.load(device, p, v, view.clientWidth, part);
      if (part === "gas" && BOILER_PERIODS.has(ui.period) && hasBoiler()) boiler.load(p.from, p.to);
    }
  }

  /** Heating: the room in the place of the device, the periods ista has days for, and the views Verbruik and Kosten. */
  function drawHeating(v) {
    contractInfo.hidden = true;
    notice.hidden = true;
    deviceSelect.hidden = false;
    for (const n of [history.node, costs.energy.node, costs.water.node]) n.hidden = true;
    const comparing = ui.period === "compare";
    heating.show(); // also for Vergelijk: the rooms and the address come from it
    const addr = heating.address();
    deviceSelect.setAttribute("aria-label", "Kamer");
    // one option per room, its value the room's radiator ids, then each
    // radiator of a room with more; an unknown saved value is the whole address
    const rooms = roomChoices(addr);
    const chosen = addr ? roomChoice(addr, ui.device) : null;
    if (ui.device && addr) ui.device = chosen?.value || "";
    deviceSelect.replaceChildren(h("option", { value: "" }, "Hele aansluiting (alle kamers)"),
      ...rooms.map((r) => h("option", { value: r.value, selected: r.value === ui.device }, r.label)));
    deviceSelect.value = ui.device;
    // one room is like a single meter: contracts and advance belong to the whole address
    const whole = !ui.device;
    wholeNow = whole;
    // while comparing, the heating panel (with its advance and contracts) is not shown, as before
    showTabs(v === "kosten" ? (comparing ? ["overzicht"] : costTabs({ base: "heating", whole })) : []);
    if (v === "kosten" && !whole && !comparing) {
      notice.hidden = false;
      notice.replaceChildren(h("p", {}, "Contracten, voorschot en vaste kosten horen bij de hele aansluiting: kies bij Kamer Hele aansluiting."));
    }

    const periods = addr?.periods || [];
    for (const b of periodGroup.querySelectorAll("button")) b.hidden = !HEATING_PERIODS.has(b.dataset.id) || (b.dataset.id === "contract" && !periods.length);
    for (const o of periodSelect.options) o.hidden = !HEATING_PERIODS.has(o.value);
    if (!HEATING_PERIODS.has(ui.period)) { ui.period = "month"; ui.offset = 0; }
    if (ui.period === "contract") ui.offset = Math.min(ui.offset, Math.max(0, periods.length - 1));
    press(periodGroup, ui.period);
    periodSelect.value = ui.period;
    const range = addr && !comparing ? heatingRange(ui.period, ui.offset, addr) : null;
    label.textContent = comparing ? "Afrekenperiode t/m laatst gemeten dag" : range?.label || "";
    prev.hidden = next.hidden = ui.period === "all" || comparing;
    next.disabled = ui.offset === 0;
    prev.disabled = !range || (ui.period === "contract" ? ui.offset >= periods.length - 1 : range.from <= range.first);
    prev.setAttribute("aria-label", ui.period === "contract" ? "Vorige afrekenperiode" : "Vorige periode");
    next.setAttribute("aria-label", ui.period === "contract" ? "Volgende afrekenperiode" : "Volgende periode");
    if (range?.period) {
      contractInfo.hidden = false;
      contractInfo.replaceChildren(h("div", {}, h("strong", {}, "ista"), ` · afrekenperiode ${longDate.format(parseDate(range.period.start))} – ${longDate.format(parseDate(range.period.end))}`
        + (range.period.from !== range.period.start ? ` · bewoond vanaf ${longDate.format(parseDate(range.period.from))}` : "")));
    }

    viewHint.textContent = {
      verbruik: ui.period === "yesterday" ? "Verbruik per kamer van die dag, volgens ista." : ui.device ? (chosen?.ids.length > 1 ? "Wat de meters op de radiatoren van deze kamer telden, elk één keer." : "Wat de meter op deze radiator telde.") : "Wat je verwarming gebruikte, per kamer, volgens ista.",
      kosten: ui.device ? "Eenheden van deze kamer tegen de prijs per eenheid van je verwarmingscontract, zonder vaste kosten." : "Volgens je verwarmingscontract en de afrekening van ista.",
    }[v];
    if (comparing) {
      compare.load({ kind: "heating", view: v, device: ui.device, cuid: addr?.cuid || "" });
      return;
    }
    if (!heating.ready()) return; // drawn again once the addresses are in
    heating.load({ room: ui.device, view: v, range });
  }

  function drawContract(c) {
    contractInfo.hidden = !c;
    if (!c) return;
    const until = c.end ? longDate.format(parseDate(c.end)) : "heden";
    const head = h("div", {}, h("strong", {}, c.parts[0].name), ` · ${longDate.format(parseDate(c.start))} – ${until}`);
    if (c.parts.length > 1) head.append(h("span", { class: "secondary" }, ` · ${c.parts.length} aaneengesloten contracten, getoond als één periode`));
    contractInfo.replaceChildren(head,
      ...(c.parts.length > 1 ? c.parts.map((x, i) => h("div", { class: "contract-part" },
        `${longDate.format(parseDate(x.start))}: ${x.name}${i ? " (tariefwijziging)" : ""}`)) : []));
  }

  // devices may arrive after the tab: redraw when the list changes, not on readings
  let key = "";
  // with whether a P1 meter has gas: its first reading may come after the list
  const devicesKey = () => [...state.devices.values()].map((d) => `${d.id}:${d.kind}:${d.name}:${gasMeter(d)}`).join(",");
  const unsubscribe = subscribe((change) => {
    if (change.type === "device" && devicesKey() === key) return;
    if (change.type === "live" || change.type === "conn") return;
    const k = devicesKey();
    if (k === key && change.type !== "snapshot") return;
    key = k;
    draw();
  });
  key = devicesKey();
  draw();

  // a chosen destination moves the focus to its title; back on the menu, to the link it came from
  if (open) {
    title.focus({ preventScroll: true });
  } else if (focusBack) {
    nav.link(focusBack)?.focus();
    focusBack = null;
  }
  // crossing the phone width changes nothing on screen but the mark in the menu
  phone.addEventListener("change", markNav);
  return () => {
    gone = true;
    phone.removeEventListener("change", markNav);
    unsubscribe();
    heating.dispose();
    for (const panel of Object.values(costs)) panel.dispose();
    // to another destination of this screen: hand over what the old view kept
    carry = SCREEN.test(location.hash)
      ? { kind: ui.kind, offset: ui.offset, tab: ui.tab, day: dayJump?.hash === location.hash ? dayJump.offset : null }
      : null;
  };
}
