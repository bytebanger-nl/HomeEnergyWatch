// Automatisering: the automations as a list on the left (search, automatic
// rules and manual actions, each with its state) and the chosen one on the
// right (desktop), or the list that opens one automation (phone), like
// Instellingen. The route is #/automatisering/<id>, or /nieuw for a new one
// (empty, an example or a copy). The chosen automation has three tabs:
// Overzicht (what it does, its state, target and margin), Bewerken (the
// editor, autoform.js) and Grafiek (the last 24 hours of a regulating rule).
// The list is loaded every 10 seconds; everything on screen is updated in
// place, so a poll never takes away typed input, the focus, an open tab or
// the scroll position.
import { state, subscribe } from "./app.js";
import { h, api, ago, onOffSwitch } from "./util.js";
import { iconSpan } from "./icons.js";
import { actionControl } from "./actions.js";
import { ruleState, copyOf, ruleKey } from "./ruleview.js";
import {
  AUTOMATION_TEMPLATES, loadRules, ruleStatusText, regulateOf, chartAvailable, regulateChart, tuneRow, runStatus,
  describeCondition, describeDuration, describeAction, formatValue, currentValue, pluginMetric,
} from "./rules.js";
import { automationForm, actionIcon, bandView } from "./autoform.js";
import { confirmLeave } from "./unsaved.js";

const ROUTE = "#/automatisering";
const POLL_MS = 10e3;
const phone = window.matchMedia("(max-width: 640px)");

// kept between two drawings of the route (the router draws the view anew on every hash change)
let cache = null;     // {rules, regulated} of the last load
let query = "";       // the search text
let draft = null;     // {rule, from} for #/automatisering/nieuw: a copy (from = id of the original)
let focusBack = null; // the automation whose row gets the focus after "‹ Alle automatiseringen"

const capital = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);
const mine = (rules) => rules.filter((r) => r.kind === "automation");
const withoutState = (r) => { const { state: _s, ...rule } = r; return rule; };
const blank = () => ({
  kind: "automation", name: "", enabled: true, match: "all", for_s: 60,
  conditions: [{ device: "", metric: "power_w", op: "<", value: 0 }], actions: [], else_actions: [],
});

/** The measured value of a regulate action: from the running regulation, else from the device now. */
function sensorValue(r, reg) {
  const run = r.state?.run;
  if (run?.type === "regulate" && run.sensor != null) return run.sensor;
  return reg?.sensor ? currentValue(reg.sensor.device, reg.sensor.metric) : null;
}

/** The state of a list row: the short state and, while regulating, the measured value. */
function rowStatus(r) {
  const st = ruleState(r);
  const reg = regulateOf(r);
  const run = r.state?.run;
  if (r.enabled && reg && run?.type === "regulate" && run.sensor != null) {
    return { ...st, text: `${st.text} · ${formatValue(reg.sensor.device, reg.sensor.metric, run.sensor)}` };
  }
  return st;
}

// ---------- the list ----------

function automationNav() {
  const newLink = h("a", { class: "btn primary auto-new", href: `${ROUTE}/nieuw` }, iconSpan("plus"), "Nieuwe automatisering");
  const search = h("input", { type: "search", class: "settings-search", placeholder: "Zoeken in automatiseringen", "aria-label": "Zoeken in automatiseringen", value: query });
  const none = h("p", { class: "muted auto-none", hidden: true }, "Geen automatisering gevonden.");
  const status = h("p", { class: "secondary auto-list-status", role: "status" });
  const stale = h("p", { class: "auto-stale", role: "status", hidden: true });
  const group = (icon, title) => {
    const ul = h("ul", {});
    return { ul, box: h("div", { class: "settings-group" }, h("h3", {}, iconSpan(icon), title), ul) };
  };
  const auto = group("bolt", "Automatische regels");
  const manual = group("hand", "Handmatige acties");
  const node = h("nav", { class: "settings-nav auto-nav", "aria-label": "Automatiseringen" }, newLink, search, stale, status, none, auto.box, manual.box);
  const rows = new Map(); // id -> {li, a, dot, name, text, words}

  const filter = () => {
    const q = query.trim().toLowerCase();
    let any = false;
    for (const g of [auto, manual]) {
      let shown = 0;
      for (const li of g.ul.children) {
        const match = !q || li.dataset.words.includes(q);
        li.hidden = !match;
        if (match) shown++;
      }
      g.box.hidden = shown === 0;
      any ||= shown > 0;
    }
    none.hidden = any || !rows.size;
  };
  search.addEventListener("input", () => { query = search.value; filter(); });

  /** Draws the rows of list (in place: a row that stays keeps its element and focus). */
  const render = (list, selected) => {
    const seen = new Set();
    const order = { auto: [], manual: [] };
    for (const r of list) {
      seen.add(r.id);
      let row = rows.get(r.id);
      if (!row) {
        const dot = h("span", { class: "auto-dot" });
        const name = h("span", { class: "auto-row-name" });
        const text = h("small", { class: "auto-row-status" });
        const a = h("a", { href: `${ROUTE}/${r.id}` }, dot, h("span", { class: "auto-row-text" }, name, text));
        a.addEventListener("click", () => { focusBack = null; });
        row = { li: h("li", {}, a), a, dot, name, text };
        rows.set(r.id, row);
      }
      const st = rowStatus(r);
      row.dot.dataset.tone = st.tone;
      if (row.name.textContent !== r.name) row.name.textContent = r.name;
      if (row.text.textContent !== st.text) row.text.textContent = st.text;
      row.li.dataset.words = `${r.name} ${st.text}`.toLowerCase();
      if (r.id === selected) row.a.setAttribute("aria-current", "page");
      else row.a.removeAttribute("aria-current");
      (r.manual ? order.manual : order.auto).push(row.li);
    }
    for (const [id, row] of rows) if (!seen.has(id)) { row.li.remove(); rows.delete(id); }
    for (const [g, lis] of [[auto, order.auto], [manual, order.manual]]) {
      // only move what is out of place: moving a focused row would take its focus
      lis.forEach((li, i) => { if (g.ul.children[i] !== li) g.ul.insertBefore(li, g.ul.children[i] || null); });
    }
    status.textContent = list.length ? "" : "Nog geen automatiseringen. Begin met een voorbeeld of maak een nieuwe automatisering.";
    filter();
  };
  const setStatus = (text) => { status.textContent = text; };
  /** A load failed while older data is shown (text), or the data is current again (null). Only load() sets it. */
  const setStale = (text) => { stale.textContent = text || ""; stale.hidden = !text; };
  const rowLink = (id) => rows.get(id)?.a;
  return { node, render, setStatus, setStale, rowLink };
}

// ---------- the chosen automation ----------

function automationDetail(first, ctx) {
  let r = first; // the latest stored version
  let gone = false; // cleaned up (another automation, or the view was left): late callbacks do nothing
  const title = h("h2", { class: "auto-title", tabindex: "-1" });
  const pillDot = h("span", { class: "auto-dot" });
  const pillText = h("span", {});
  const pill = h("span", { class: "auto-pill" }, pillDot, pillText);
  const statusLine = h("p", { class: "auto-status secondary" });
  const meta = h("p", { class: "auto-meta muted" });
  const error = h("div", { class: "form-error", role: "alert", hidden: true });
  const fail = (msg) => { error.textContent = msg; error.hidden = false; };

  // every write goes through ctx.write: while one runs, the controls here are
  // locked and loads that started before it are not shown
  let busy = false;
  const enable = onOffSwitch("Automatisering ingeschakeld", async (on) => {
    error.hidden = true;
    try {
      await ctx.write(() => api("PUT", `/api/rules/${r.id}`, { ...withoutState(r), enabled: on }));
    } catch (e) { fail(e.message); }
  });
  enable.node.classList.add("auto-enable");

  // the menu with copying and deleting
  const menuList = h("div", { class: "auto-menu-list", role: "menu" },
    h("button", { class: "auto-menu-item", type: "button", role: "menuitem", onclick: () => ctx.copy(r) }, iconSpan("copy"), "Kopiëren"),
    h("button", { class: "auto-menu-item danger", type: "button", role: "menuitem", onclick: async () => {
      menu.open = false;
      if (!confirm(`'${r.name}' verwijderen?`)) return;
      error.hidden = true;
      try {
        await ctx.write(async () => {
          await api("DELETE", `/api/rules/${r.id}`);
          editor?.guard.drop();
          // to the list at once, not first "does not exist"; not when the user went elsewhere meanwhile
          if (!gone) ctx.removed(r.id);
        });
      } catch (e) { fail(e.message); }
    } }, iconSpan("trash"), "Verwijderen"));
  const menu = h("details", { class: "auto-menu" },
    h("summary", { class: "btn-icon", "aria-label": "Meer acties", title: "Meer acties" }, iconSpan("more", "icon")), menuList);
  const closeMenu = (e) => { if (menu.open && !menu.contains(e.target)) menu.open = false; };
  document.addEventListener("click", closeMenu);
  menu.addEventListener("keydown", (e) => { if (e.key === "Escape") { menu.open = false; menu.querySelector("summary").focus(); } });

  // starting and stopping a manual action: apart from switching it on or off
  const runSlot = h("span", { class: "auto-run-control" });
  const runBox = h("div", { class: "auto-run" }, h("span", { class: "auto-run-label" }, iconSpan("play"), "Handmatig uitvoeren"), runSlot);
  let runKey = null;

  // tabs
  const TABS = [["overzicht", "Overzicht"], ["bewerken", "Bewerken"], ["grafiek", "Grafiek"]];
  const tabs = {};
  const panels = {};
  const tabRow = h("div", { class: "segmented auto-tabs", role: "tablist", "aria-label": "Weergave" });
  for (const [key, label] of TABS) {
    const id = `auto-${first.id}-${key}`;
    tabs[key] = h("button", { type: "button", role: "tab", id: `${id}-tab`, "aria-controls": id, "aria-selected": "false", tabindex: "-1" }, label);
    panels[key] = h("div", { class: "auto-panel", role: "tabpanel", id, "aria-labelledby": `${id}-tab`, hidden: true });
    tabs[key].addEventListener("click", () => select(key));
    tabRow.append(tabs[key]);
  }
  tabRow.addEventListener("keydown", (e) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    const shown = TABS.map(([k]) => k).filter((k) => !tabs[k].hidden);
    const i = shown.indexOf(current);
    const next = shown[(i + (e.key === "ArrowRight" ? 1 : shown.length - 1)) % shown.length];
    select(next);
    tabs[next].focus();
  });
  let current = null;
  let editor = null;
  let editorKey = null;  // ruleKey of the stored version the editor opened
  let editorStale = false; // the stored rule changed elsewhere while the editor had edits
  const markDirty = () => {
    const dirty = !!editor?.guard.dirty();
    tabs.bewerken.classList.toggle("dirty", dirty);
    // target and margin change the stored rule: not while the editor holds other edits of it
    tuneSlot.inert = dirty || busy;
    tuneNote.hidden = !dirty;
  };
  const select = (key) => {
    if (key === "grafiek" && tabs.grafiek.hidden) key = "overzicht";
    current = key;
    for (const [k] of TABS) {
      tabs[k].setAttribute("aria-selected", String(k === key));
      tabs[k].tabIndex = k === key ? 0 : -1;
      panels[k].hidden = k !== key;
    }
    if (key === "bewerken" && !editor) openEditor();
    if (key === "grafiek") chart?.show();
    markDirty();
  };
  const openEditor = () => {
    editor?.guard.drop();
    editorKey = ruleKey(r);
    editorStale = false;
    editor = automationForm(structuredClone(withoutState(r)), {
      enabled: () => r.enabled,
      write: ctx.write,
      stale: () => editorStale,
      onDirty: markDirty,
      onCancel: () => { closeEditor(); select("overzicht"); },
      onSaved: () => { if (!gone) { closeEditor(); select("overzicht"); } },
    });
    panels.bewerken.replaceChildren(editor.node);
    markDirty();
  };
  const closeEditor = () => { editor?.guard.drop(); editor = null; editorKey = null; panels.bewerken.replaceChildren(); markDirty(); };
  /** A newer stored version: an editor without edits opens it, one with edits is told on saving. */
  const syncEditor = () => {
    if (!editor || editor.saving() || ruleKey(r) === editorKey) return;
    if (editor.guard.dirty()) { editorStale = true; return; }
    openEditor();
  };

  // Overzicht: temperature regulation, Als, Dan, afterwards, push text
  const tuneSlot = h("div");
  const tuneNote = h("p", { class: "secondary auto-tune-note", hidden: true }, "Sla eerst je wijzigingen bij Bewerken op of annuleer ze; daarna pas je doel en marge hier aan.");
  const band = bandView();
  const regNow = h("p", { class: "secondary auto-reg-now" });
  const regBox = h("section", { class: "auto-box auto-reg" },
    h("h3", { class: "auto-box-title" }, iconSpan("thermometer"), "Temperatuurregeling"), tuneSlot, tuneNote, band.node, regNow);
  const textSlot = h("div", { class: "auto-boxes" });
  panels.overzicht.append(regBox, textSlot);
  let textKey = null;
  let tuneKey = null;
  let tapped = 0;
  tuneSlot.addEventListener("click", () => { tapped = Date.now(); });
  const tune = async (target, band) => {
    error.hidden = true;
    try { await ctx.write(() => api("PATCH", `/api/rules/${r.id}/regulate`, { target, band })); } catch (e) { fail(e.message); }
  };

  const box = (icon, heading, ...children) => h("section", { class: "auto-box" }, h("h3", { class: "auto-box-title" }, iconSpan(icon), heading), ...children);
  const drawText = () => {
    const conds = r.conditions.map((c) => capital(describeCondition(c)));
    const acts = r.actions.map((a) => [actionIcon(a), capital(describeAction(a))]);
    const elses = (r.else_actions || []).map((a) => [actionIcon(a), capital(describeAction(a))]);
    const key = JSON.stringify([r.manual, r.match, r.for_s, conds, acts, elses, r.message]);
    if (key === textKey) return;
    textKey = key;
    const steps = (list, numbered) => h(numbered ? "ol" : "ul", { class: "auto-lines" + (numbered ? " numbered" : "") },
      list.map(([icon, text]) => h("li", {}, iconSpan(icon), h("span", {}, text))));
    textSlot.replaceChildren(
      r.manual
        ? box("hand", "Starten", h("p", {}, "Handmatig: je zet hem aan en uit op een dashboardtegel of hierboven."))
        : box("branch", r.match === "any" ? "Als één van deze voorwaarden geldt" : "Als al deze voorwaarden gelden",
          conds.length ? h("ul", { class: "auto-lines" }, conds.map((c) => h("li", {}, h("span", {}, c)))) : h("p", { class: "secondary" }, "Geen voorwaarden."),
          h("p", { class: "auto-duration-line" }, h("span", { class: "secondary" }, "Gedurende: "), r.for_s ? describeDuration(r.for_s) : "meteen (zodra ze gelden)")),
      box("play", "Dan, in deze volgorde", acts.length ? steps(acts, true) : h("p", { class: "secondary" }, "Geen acties.")),
      box("undo", r.manual ? "Bij uitzetten" : "Als de voorwaarden niet meer gelden", elses.length ? steps(elses, false) : h("p", { class: "secondary" }, "Niets.")),
      ...(r.message ? [box("bell", "Tekst van de pushmelding", h("p", {}, `“${r.message}”`))] : []));
  };

  let chart = null;
  const head = h("section", { class: "card auto-head" },
    h("div", { class: "auto-head-top" }, title, menu),
    h("div", { class: "auto-head-state" }, pill, enable.node),
    statusLine, runBox, meta, error);
  const node = h("div", { class: "auto-detail" }, head, tabRow, h("div", { class: "card auto-panels" }, panels.overzicht, panels.bewerken, panels.grafiek));

  const update = (next, regulatedAt) => {
    r = next;
    const s = r.state || {};
    if (title.textContent !== r.name) title.textContent = r.name;
    const st = ruleState(r);
    pillDot.dataset.tone = st.tone;
    pillText.textContent = st.text;
    const full = ruleStatusText(r);
    // a running regulation is told in its own box below (Overzicht)
    statusLine.textContent = full === st.text || (s.run?.type === "regulate" && regulateOf(r)) ? "" : full;
    statusLine.hidden = !statusLine.textContent;
    meta.textContent = [s.last_fired ? `Laatst afgegaan ${ago(s.last_fired)}` : "", s.last_result || ""].filter(Boolean).join(" · ");
    meta.hidden = !meta.textContent;
    if (!busy) enable.set(r.enabled, { label: r.enabled ? "Ingeschakeld" : "Uitgeschakeld" });

    runBox.hidden = !r.manual;
    const key = r.manual ? JSON.stringify([r.enabled, !!s.active, !!s.momentary, r.name]) : null;
    if (key !== runKey) {
      runKey = key;
      const had = runSlot.contains(document.activeElement);
      runSlot.replaceChildren(!r.manual ? "" : r.enabled
        ? actionControl(r, { onDone: () => { ctx.load(); setTimeout(ctx.load, 3000); }, onError: fail })
        : h("small", { class: "secondary" }, "Schakel de actie in om hem te kunnen starten."));
      if (had) runSlot.querySelector("input, button")?.focus();
    }

    const reg = regulateOf(r);
    regBox.hidden = !reg;
    if (reg) {
      const tk = JSON.stringify([reg.device, reg.key, reg.target, reg.band]);
      if (tk !== tuneKey && Date.now() - tapped > 3000) {
        tuneKey = tk;
        tuneSlot.replaceChildren(tuneRow(reg, tune));
      }
      const unit = pluginMetric(reg.sensor?.device, reg.sensor?.metric)?.unit || "";
      band.set(reg.target, reg.band, sensorValue(r, reg), unit);
      const run = s.run;
      const v = sensorValue(r, reg);
      regNow.textContent = r.enabled && run?.type === "regulate" ? runStatus(r, run)
        : v != null ? `Regelt nu niet. Nu gemeten: ${formatValue(reg.sensor.device, reg.sensor.metric, v)}.` : "Regelt nu niet.";
    }
    drawText();

    const withChart = chartAvailable(r, regulatedAt);
    tabs.grafiek.hidden = !withChart;
    if (withChart) {
      const entry = regulateChart(r.id, reg);
      if (entry !== chart) { chart = entry; panels.grafiek.replaceChildren(entry.node); }
      if (current === "grafiek") chart.show();
    } else if (current === "grafiek") select("overzicht");
    syncEditor();
    editor?.refresh();
  };
  /** A write runs (on) or all are done: lock what would write the rule again. */
  const setBusy = (on) => {
    busy = on;
    enable.input.disabled = on;
    // after a failed write the switch shows what is stored again
    if (!on) enable.set(r.enabled, { label: r.enabled ? "Ingeschakeld" : "Uitgeschakeld" });
    runSlot.inert = on;
    for (const b of menuList.querySelectorAll("button")) b.disabled = on;
    markDirty();
  };
  update(first, ctx.regulatedAt(first.id));
  select("overzicht");
  return {
    node, update, title, setBusy,
    refresh: () => update(r, ctx.regulatedAt(r.id)),
    edit: () => select("bewerken"),
    cleanup: () => { gone = true; document.removeEventListener("click", closeMenu); editor?.guard.drop(); },
  };
}

// ---------- a new automation: empty, an example or a copy ----------

function newAutomation(ctx) {
  let gone = false; // cleaned up: a save that ends later does not navigate
  const node = h("div", { class: "auto-detail" });
  const chooser = h("section", { class: "card auto-new-pane" });
  const editorSlot = h("div");
  node.append(h("section", { class: "card auto-head" },
    h("div", { class: "auto-head-top" }, h("h2", { class: "auto-title", tabindex: "-1" }, "Nieuwe automatisering"))), chooser, editorSlot);
  let editor = null;
  const open = (rule, from) => {
    editor = automationForm(rule, {
      write: ctx.write,
      onCancel: () => {
        editor = null;
        editorSlot.replaceChildren();
        if (from) location.hash = `${ROUTE}/${from}`;
        else { chooser.hidden = false; chooser.querySelector("button")?.focus(); }
      },
      onSaved: (saved) => { editor = null; if (!gone) location.hash = `${ROUTE}/${saved.id}`; },
    });
    chooser.hidden = true;
    editorSlot.replaceChildren(h("div", { class: "card auto-panels" }, editor.node));
    editor.node.querySelector("input")?.focus();
  };
  const drawChooser = () => {
    if (chooser.contains(document.activeElement)) return; // not while the user is on it
    const cards = [];
    for (const t of AUTOMATION_TEMPLATES) {
      if (t.available && !t.available()) continue;
      cards.push(h("li", { class: "auto-template" },
        h("strong", {}, t.label), h("small", { class: "secondary" }, t.hint),
        h("button", { class: "btn", type: "button", onclick: () => {
          const dev = [...state.devices.values()].find((d) => !t.kind || d.kind === t.kind);
          open({ ...blank(), ...t.rule(dev), hint: t.hint });
        } }, "Gebruiken")));
    }
    chooser.replaceChildren(
      h("p", { class: "secondary" }, "Een automatisering schakelt sockets en bedient apparaten (airco, tado, Tuya) als zijn voorwaarden een tijd lang gelden, en kan iets anders doen zodra ze niet meer gelden. Of je start hem zelf, als handmatige actie."),
      h("div", { class: "row" }, h("button", { class: "btn primary", type: "button", onclick: () => open(blank()) }, iconSpan("plus"), "Leeg beginnen")),
      h("h3", { class: "auto-box-title" }, iconSpan("document"), "Voorbeelden"),
      cards.length ? h("ul", { class: "auto-templates" }, cards)
        : h("p", { class: "secondary" }, "Voorbeelden verschijnen zodra er een socket is die geschakeld kan worden of een plugin-apparaat met bediening aan."));
  };
  if (draft) {
    const { rule, from } = draft;
    draft = null;
    drawChooser();
    open(rule, from);
  } else drawChooser();
  return {
    node, refresh: () => { if (!editor) drawChooser(); else editor.refresh(); }, title: node.querySelector("h2"),
    cleanup: () => { gone = true; editor?.guard.drop(); },
  };
}

// ---------- the view ----------

/**
 * Opens the editor with a draft that is not saved (from Energieadvies: start an
 * appliance at an advised time). Unsaved input on the current screen is asked
 * about first, so a declined question leaves no draft waiting.
 */
export function openDraft(rule) {
  if (!confirmLeave()) return;
  draft = { rule: { ...blank(), ...rule }, from: null };
  if (location.hash === `${ROUTE}/nieuw`) window.dispatchEvent(new HashChangeEvent("hashchange"));
  else location.hash = `${ROUTE}/nieuw`;
}

export function renderAutomations(view, sub) {
  const isNew = sub === "nieuw";
  const chosen = sub && !isNew ? Number(sub) : null;
  const nav = automationNav();
  const body = h("div", { class: "auto-body" });
  const back = h("a", { class: "settings-back", href: ROUTE }, "‹ Alle automatiseringen");
  back.addEventListener("click", () => { focusBack = chosen; });
  // a failed load while older data is shown: said above the list and above the detail (phone shows one of them)
  const stale = h("p", { class: "auto-stale", role: "status", hidden: true });
  const root = h("div", { class: "settings automations", "data-open": sub ? "true" : null }, nav.node, h("div", { class: "settings-content" }, back, stale, body));
  view.append(root);

  let detail = null; // the automation or the new one on the right
  let shownId = null;
  let loaded = false;
  let failed = null;
  let alive = true;  // false once the view is left: late answers are dropped
  let latest = 0;    // the newest load; an older answer is dropped
  let writes = 0;    // writes running now
  let written = 0;   // writes done; a load that started before one is dropped
  let lastOk = null; // when the shown data was loaded

  const setStale = (text) => {
    nav.setStale(text);
    stale.textContent = text || "";
    stale.hidden = !text;
  };
  const ctx = {
    load: () => load(),
    regulatedAt: (id) => cache?.regulated?.[id],
    /** Runs a write (request returns a promise), then shows the stored result; loads meanwhile are not shown. */
    write: async (request) => {
      writes++;
      detail?.setBusy?.(true);
      try {
        return await request();
      } finally {
        written++;
        await load(true);
        writes--;
        if (alive && !writes) detail?.setBusy?.(false);
      }
    },
    copy: (r) => {
      // ask about unsaved input first, so a declined question leaves no copy waiting
      if (!confirmLeave()) return;
      draft = { rule: copyOf(r), from: r.id };
      location.hash = `${ROUTE}/nieuw`;
    },
    removed: (id) => {
      if (cache) cache.rules = cache.rules.filter((x) => x.id !== id);
      location.hash = ROUTE;
    },
  };
  // the automation to show: the chosen one, or on a desktop the first (none on a phone)
  const target = (list) => (chosen != null ? list.find((r) => r.id === chosen) || null : phone.matches || isNew ? null : list[0] || null);
  /** Replaces what is on the right: the old one is cleaned up first, then the new one is made. */
  const show = (id, make) => {
    detail?.cleanup?.();
    detail = null;
    shownId = id;
    const made = make();
    if (made?.node) { detail = made; body.replaceChildren(made.node); } else body.replaceChildren(made);
    if (writes) detail?.setBusy?.(true);
    return detail;
  };
  // the row marked as chosen: none for a new one or on a phone's list
  const selectedRow = (list) => (isNew ? null : chosen ?? (phone.matches ? null : list[0]?.id ?? null));

  const draw = (focus) => {
    const list = cache ? mine(cache.rules) : [];
    if (cache) nav.render(list, selectedRow(list));
    else nav.setStatus(failed ? `Automatiseringen niet geladen: ${failed}` : "Laden…");
    if (isNew) return;
    if (!cache) {
      if (!detail) body.replaceChildren(h("p", { class: "secondary" }, failed ? `Automatiseringen niet geladen: ${failed}` : "Laden…"));
      return;
    }
    const r = target(list);
    if (r) {
      if (shownId !== r.id) {
        show(r.id, () => automationDetail(r, ctx));
        if (focus && chosen != null) detail.title.focus();
      } else detail.update(r, ctx.regulatedAt(r.id));
    } else if (chosen != null) {
      if (shownId !== "missing") show("missing", () => h("div", { class: "notice" }, "Deze automatisering bestaat niet (meer). ", h("a", { href: ROUTE }, "Naar de lijst")));
    } else if (!phone.matches && !list.length && shownId !== "new") {
      // nothing yet: the examples on the right
      show("new", () => newAutomation(ctx));
    }
  };

  /** Loads the list. afterWrite: the load a write ends with; other loads are not shown while a write runs. */
  async function load(afterWrite = false) {
    if (!alive || (writes && !afterWrite)) return;
    const seq = ++latest;
    const before = written;
    let next = null;
    let error = null;
    try { next = await loadRules(); } catch (e) { error = e.message; }
    if (!alive || seq !== latest || (!afterWrite && (writes || written !== before))) return;
    if (next) {
      cache = next;
      failed = null;
      lastOk = new Date();
      setStale(null);
    } else {
      failed = error;
      const since = lastOk ? ` sinds ${lastOk.toLocaleTimeString("nl-NL", { hour: "2-digit", minute: "2-digit" })}` : "";
      if (cache) setStale(`Niet bijgewerkt${since}: ${failed}. Wat je ziet kan verouderd zijn.`);
    }
    const first = !loaded;
    loaded = true;
    draw(first);
  }

  if (isNew) {
    show("new", () => newAutomation(ctx));
    detail.title.focus();
  }
  draw(true);
  if (!sub && focusBack != null) {
    nav.rowLink(focusBack)?.focus();
    focusBack = null;
  }
  load();
  const timer = setInterval(load, POLL_MS);
  // device names and values may arrive after the rules
  const unsubscribe = subscribe((change) => {
    if (change.type !== "snapshot" && change.type !== "plugins") return;
    if (cache) nav.render(mine(cache.rules), selectedRow(mine(cache.rules)));
    detail?.refresh?.();
  });
  // crossing the phone width: a desktop shows the first automation when none is chosen
  const onWidth = () => draw(false);
  phone.addEventListener("change", onWidth);
  return () => {
    alive = false;
    clearInterval(timer);
    unsubscribe();
    phone.removeEventListener("change", onWidth);
    detail?.cleanup?.();
    detail = null;
  };
}
