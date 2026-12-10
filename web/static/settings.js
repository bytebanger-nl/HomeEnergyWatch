// Instellingen: a left menu of categories with the chosen setting on the right
// (desktop), or a searchable overview that opens one setting (phone). Every
// setting is one section below; the route is #/instellingen/<key>. The router
// (app.js) re-renders a route on each change, so only the chosen section is
// built and its cleanup runs when the user goes elsewhere. Old links keep
// working (#/instellingen/prognose).
import { state, subscribe, tabList } from "./app.js";
import { h, api } from "./util.js";
import { importCard, entsoeCard, accessCard, tailscaleServeCard, gatewayCard } from "./devices.js";
import { securityCard } from "./security.js";
import { reportsCard, mailCard } from "./reports.js";
import { renderPlugins } from "./plugins.js";
import { backupCard } from "./backup.js";
import { track, saveTracked, fieldsOf } from "./unsaved.js";
import { numberInput, field, PERCENT_LABEL, percentValue, percentSource } from "./costs.js";

const heading = (text) => h("h2", { class: "section-title" }, text);

// Line icons (24x24, stroke = currentColor, so they follow the text colour).
// Static markup only; nothing user-supplied goes in here.
const svgIcon = (body) => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${body}</svg>`;
const ICONS = {
  bolt: svgIcon('<path d="M13 2 4 14h7l-1 8 9-12h-7z"/>'),
  database: svgIcon('<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v6c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 11v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6"/>'),
  trend: svgIcon('<path d="M3 17l6-6 4 4 8-8"/><path d="M14 7h7v7"/>'),
  download: svgIcon('<path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M4 20h16"/>'),
  drive: svgIcon('<rect x="3" y="11" width="18" height="7" rx="2"/><path d="M5 11l2-6h10l2 6"/><path d="M7 15h.01"/>'),
  document: svgIcon('<path d="M6 3h8l4 4v14H6z"/><path d="M9 13h6M9 17h6"/>'),
  bars: svgIcon('<path d="M4 20V10M10 20V4M16 20v-7"/>'),
  mail: svgIcon('<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m3 7 9 6 9-6"/>'),
  shield: svgIcon('<path d="M12 3 4 6v6c0 5 3.5 8 8 9 4.5-1 8-4 8-9V6z"/>'),
  lock: svgIcon('<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>'),
  globe: svgIcon('<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3.5 3 14.5 0 18M12 3c-3 3.5-3 14.5 0 18"/>'),
  sliders: svgIcon('<path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h10M18 18h2"/><circle cx="16" cy="6" r="2"/><circle cx="10" cy="12" r="2"/><circle cx="16" cy="18" r="2"/>'),
  layout: svgIcon('<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18M9 9v11"/>'),
  puzzle: svgIcon('<path d="M4 4h6v3a2 2 0 1 1 4 0V4h6v6h-3a2 2 0 1 0 0 4h3v6h-6v-3a2 2 0 1 0-4 0v3H4z"/>'),
  network: svgIcon('<rect x="9" y="3" width="6" height="5" rx="1"/><rect x="3" y="16" width="6" height="5" rx="1"/><rect x="15" y="16" width="6" height="5" rx="1"/><path d="M12 8v4M6 16v-4h12v4"/>'),
};
// the icon for each category and each setting (by key)
const GROUP_ICON = { Energie: "bolt", Gegevens: "database", Rapportage: "document", Toegang: "shield", Applicatie: "sliders" };
const ITEM_ICON = {
  prijsbronnen: "database", prognose: "trend", historie: "download", backup: "drive", rapporten: "bars",
  email: "mail", beveiliging: "lock", afstand: "globe", tabbladen: "layout", plugins: "puzzle", gateway: "network",
};
const iconSpan = (name) => {
  const span = h("span", { class: "settings-icon" });
  span.innerHTML = ICONS[name] ?? "";
  return span;
};

// key: the route part; words: synonyms the search also matches; render(body)
// builds the section and returns its cleanup (optional).
const SECTIONS = [
  { key: "prijsbronnen", group: "Energie", title: "Prijsbronnen", words: "entso-e stroomprijs gasprijs tarieven markt",
    render: (b) => b.append(heading("Prijsbronnen"), entsoeCard()) },
  { key: "prognose", group: "Energie", title: "Prognose (geavanceerd)", words: "voorspelling percentage marge verwachting",
    render: (b) => { const f = forecastCard(); b.append(heading("Prognose (geavanceerd)"), f.node); f.open(); } },
  { key: "historie", group: "Gegevens", title: "Historie importeren", words: "import csv meter export geschiedenis",
    render: (b) => b.append(heading("Historie importeren"), importCard()) },
  { key: "backup", group: "Gegevens", title: "Back-up", words: "backup herstel map nas bewaren",
    render: (b) => b.append(heading("Back-up"), backupCard()) },
  { key: "rapporten", group: "Rapportage", title: "Rapporten", words: "pdf rapport maand verbruik",
    render: (b) => b.append(heading("Rapporten"), reportsCard().node) },
  { key: "email", group: "Rapportage", title: "E-mail", words: "mail smtp verzenden rapport",
    render: (b) => b.append(heading("E-mail"), mailCard(() => {})) },
  { key: "beveiliging", group: "Toegang", title: "Beveiliging", words: "wachtwoord login sessie token inloggen",
    render: (b) => b.append(heading("Beveiliging"), securityCard()) },
  { key: "afstand", group: "Toegang", title: "Toegang op afstand", words: "tailscale remote https lan buitenaf funnel",
    render: (b) => b.append(heading("Toegang op afstand"), accessCard(), tailscaleServeCard()) },
  { key: "tabbladen", group: "Applicatie", title: "Tabbladen", words: "volgorde menu tab rij",
    render: (b) => { const order = tabOrderCard(); b.append(heading("Tabbladen"), order.node); return order.cleanup; } },
  { key: "plugins", group: "Applicatie", title: "Plugins", words: "koppeling integratie tado homekit mhi tuya apparaten",
    render: (b) => renderPlugins(b) },
  { key: "gateway", group: "Applicatie", title: "Gateway", words: "versie info log over systeem",
    render: (b) => { const g = gatewayCard(); b.append(heading("Gateway"), g.node); return g.cleanup; } },
];
const GROUPS = ["Energie", "Gegevens", "Rapportage", "Toegang", "Applicatie"];

/** The left menu (desktop) or the overview (phone), with a search that filters it. */
// the key whose overview link gets the focus back after the back link (phone)
let focusBack = null;

function settingsNav(selected) {
  const search = h("input", { type: "search", class: "settings-search", placeholder: "Zoeken in instellingen", "aria-label": "Zoeken in instellingen" });
  const none = h("p", { class: "muted", hidden: true }, "Geen instelling gevonden.");
  const groups = GROUPS.map((group) => {
    const items = SECTIONS.filter((s) => s.group === group).map((s) => {
      const link = h("a", { href: `#/instellingen/${s.key}` }, iconSpan(ITEM_ICON[s.key]), s.title);
      if (s.key === selected) link.setAttribute("aria-current", "page");
      return { section: s, li: h("li", {}, link) };
    });
    return { group, items, box: h("div", { class: "settings-group" }, h("h3", {}, iconSpan(GROUP_ICON[group]), group), h("ul", {}, ...items.map((i) => i.li))) };
  });
  search.addEventListener("input", () => {
    const q = search.value.trim().toLowerCase();
    let any = false;
    for (const g of groups) {
      let shown = 0;
      for (const it of g.items) {
        const match = !q || `${it.section.title} ${it.section.words}`.toLowerCase().includes(q);
        it.li.hidden = !match;
        if (match) shown++;
      }
      g.box.hidden = shown === 0;
      any = any || shown > 0;
    }
    none.hidden = any;
  });
  return h("nav", { class: "settings-nav", "aria-label": "Instellingen" }, search, none, ...groups.map((g) => g.box));
}

const phone = window.matchMedia("(max-width: 640px)");

export function renderSettings(view, sub) {
  const current = SECTIONS.find((s) => s.key === sub);
  // desktop shows the first setting when none is chosen; a phone shows only the overview
  const defaultKey = () => (phone.matches ? null : SECTIONS[0].key);
  const body = h("div", { class: "settings-body" });
  const back = h("a", { class: "settings-back", href: "#/instellingen" }, "‹ Alle instellingen");
  back.addEventListener("click", () => { focusBack = current?.key ?? null; });
  const nav = settingsNav(current?.key ?? defaultKey());
  const root = h("div", { class: "settings", "data-open": current ? "true" : null },
    nav,
    h("div", { class: "settings-content" }, back, body));
  view.append(root);

  // a mounted section stays mounted when the screen is resized or rotated, so what
  // was typed in it stays and its unsaved-changes guard keeps working
  let cleanup = null;
  let mounted = null;
  const mount = (section) => {
    if (!section || section.key === mounted) return;
    if (typeof cleanup === "function") cleanup();
    body.replaceChildren();
    mounted = section.key;
    const c = section.render(body);
    cleanup = typeof c === "function" ? c : null;
    // the section's icon in front of its heading
    body.querySelector("h2.section-title")?.prepend(iconSpan(ITEM_ICON[section.key]));
  };
  const mark = () => {
    const key = current?.key ?? defaultKey();
    for (const a of nav.querySelectorAll("a[href]")) {
      if (a.getAttribute("href") === `#/instellingen/${key}`) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    }
  };
  if (current) mount(current);
  else if (!phone.matches) mount(SECTIONS[0]);
  if (current) {
    // a chosen setting moves the focus to its heading (screen readers announce it)
    const title = body.querySelector("h2");
    if (title) { title.tabIndex = -1; title.focus(); }
  } else if (focusBack) {
    const link = root.querySelector(`a[href="#/instellingen/${focusBack}"]`);
    focusBack = null;
    link?.focus();
  }
  // crossing the phone width: the overview shows no selection; the first setting
  // is drawn on a desktop when nothing is chosen (once, then it stays)
  const onWidth = () => {
    if (!current && !phone.matches) mount(SECTIONS[0]);
    mark();
  };
  phone.addEventListener("change", onWidth);
  return () => {
    phone.removeEventListener("change", onWidth);
    if (typeof cleanup === "function") cleanup();
  };
}

/** The order of the tab row: move a tab up or down; saved at once for every client. */
function tabOrderCard() {
  const list = h("div", { class: "tab-order" });
  const msg = h("div", { class: "form-error", role: "alert", hidden: true });
  const reset = h("button", { class: "btn-ghost", type: "button" }, "Standaardvolgorde");
  const summary = h("summary", {}, "Volgorde aanpassen");
  // closed by default, so the list of tabs does not fill the page
  const node = h("section", { class: "card" },
    h("p", { class: "secondary" }, "Zet de tabbladen in de volgorde die je wilt, bijvoorbeeld een eigen tabblad als ‘Verwarmen’ direct naast Dashboard. De volgorde geldt op elk apparaat waarmee je de app opent."),
    h("details", { class: "tab-order-box" }, summary, list, h("div", { class: "row" }, reset)), msg);

  let busy = false;
  async function save(order) {
    busy = true;
    msg.hidden = true;
    render();
    try {
      const res = await api("PUT", "/api/settings/tabs", { order });
      state.tabOrder = res.order; // the stream event follows; show it now
    } catch (e) {
      msg.textContent = e.message;
      msg.hidden = false;
    } finally {
      busy = false;
      render();
    }
  }

  function render() {
    const tabs = tabList();
    const keys = tabs.map((t) => t.key);
    const move = (i, by) => {
      const next = [...keys];
      [next[i], next[i + by]] = [next[i + by], next[i]];
      save(next);
    };
    list.replaceChildren(...tabs.map((t, i) => h("div", { class: "tab-order-row" },
      h("span", { class: "tab-order-name" }, t.name, t.shown ? null : h("span", { class: "muted small" }, " · nu verborgen (geen apparaten)")),
      h("button", { class: "btn-ghost", type: "button", disabled: busy || i === 0, "aria-label": `${t.name} naar links`, title: "Naar links (eerder in de rij)", onclick: () => move(i, -1) }, "↑"),
      h("button", { class: "btn-ghost", type: "button", disabled: busy || i === tabs.length - 1, "aria-label": `${t.name} naar rechts`, title: "Naar rechts (later in de rij)", onclick: () => move(i, 1) }, "↓"))));
    reset.disabled = busy || !state.tabOrder.length;
  }
  reset.addEventListener("click", () => save([]));

  render();
  const cleanup = subscribe((change) => {
    if (["snapshot", "plugins", "plugin_tabs", "tab_order"].includes(change.type) && !busy) render();
  });
  return { node, cleanup };
}

// ---------- forecast settings ----------

const longDate = new Intl.DateTimeFormat("nl-NL", { day: "numeric", month: "long", year: "numeric" });

const TIMELINE_NAME = { electricity: "stroom en gas", water: "water", heating: "verwarming" };

// the forecast settings with the percentages (forecast.Used keys) they set
const FORECAST_ROWS = [
  { key: "period_min_pct", used: "period_min", label: "Vorige periode telt mee vanaf (% van de dagen gemeten)",
    hint: "Zonder ingevuld jaarverbruik volgt de prognose de 12 maanden vóór de afrekenperiode, als die minstens zoveel gemeten zijn. Anders is er geen prognose." },
  { key: "day_min_pct", used: "day_min", label: "Een dag telt als gemeten vanaf (% van de kwartieren)",
    hint: "De ontbrekende kwartieren van zo'n dag worden aangevuld met het gemiddelde van die dag." },
  { key: "electricity_pct", used: "usage_electricity", label: "Marge op het stroomverbruik (%)",
    hint: "Als de prognose de vorige periode volgt. Automatisch: hoe de maanden van deze periode afwijken van dezelfde maanden van de vorige periode (tussen 3 en 25%); met minder dan 2 maanden om te vergelijken de standaardwaarde." },
  { key: "gas_pct", used: "usage_gas", label: "Marge op het gasverbruik (%)", hint: "Als bij stroom." },
  { key: "water_pct", used: "usage_water", label: "Marge op het waterverbruik (%)", hint: "Als bij stroom." },
  { key: "heating_pct", used: "usage_heating", label: "Marge op het verbruik voor verwarming (%)", hint: "Als bij stroom, met de standen van ista." },
  { key: "entered_pct", used: "entered", label: "Marge op een ingevuld jaarverbruik (%)", hint: "Stroom, gas en water: als je bij het contract een verwacht jaarverbruik invult." },
  { key: "heating_entered_pct", used: "entered_heating", label: "Marge op een ingevuld verbruik voor verwarming (%)", hint: "Als je bij het ista-contract een verwacht jaarverbruik invult." },
  { key: "price_pct", used: "price", label: "Marge op verwachte marktprijzen (%)",
    hint: "Dynamisch contract: alleen over het marktprijsdeel van de kwartieren waarvan de prijs nog niet bekend is, niet over opslag en energiebelasting." },
  { key: "heating_price_pct", used: "price_heating", label: "Marge op de prijs voor verwarming (%)",
    hint: "Zolang de prijs per eenheid uit de vorige afrekening komt." },
];

/** Advanced: the percentages of the forecasts, automatic or the user's own. */
function forecastCard() {
  const body = h("div", {}, h("p", { class: "secondary" }, "Laden…"));
  const msg = h("div", { class: "form-error", role: "alert", hidden: true });
  const details = h("details", { class: "tab-order-box" }, h("summary", {}, "Percentages bekijken en aanpassen"), body, msg);
  const node = h("section", { class: "card", id: "prognose" },
    h("p", { class: "secondary" }, "De prognose van je eindafrekening (stroom, gas, water en verwarming) rekent met een paar percentages: wanneer de vorige periode meetelt, en de marge rond de verwachte uitkomst. Ze worden automatisch bepaald, uit je metingen waar dat kan. Hier zie je wat er nu gebruikt wordt en kun je een eigen waarde invullen; laat een veld leeg voor automatisch."),
    details);

  const report = (text, error) => {
    msg.textContent = text;
    msg.style.color = error ? "" : "var(--success-text)";
    msg.hidden = !text;
  };

  // what the running forecasts use for one key: per timeline the automatic value
  const nowText = (data, row) => {
    const out = [];
    for (const [tl, use] of Object.entries(data.used || {})) {
      const keys = row.used === "trend" || row.used === "weather" ? Object.keys(PERCENT_LABEL).filter((k) => k.startsWith(`${row.used}_`)) : [row.used];
      for (const u of use.percentages || []) {
        if (!keys.includes(u.key)) continue;
        const own = u.source === "setting";
        const value = own ? u.auto ?? u.pct : u.pct;
        const source = own ? u.auto_source || "default" : u.source;
        const label = row.used === "trend" || row.used === "weather" ? `${PERCENT_LABEL[u.key]} ${TIMELINE_NAME[tl] === "stroom en gas" ? "" : `(${TIMELINE_NAME[tl]}) `}` : `${TIMELINE_NAME[tl]} `;
        out.push(`${label}${percentValue(u.key, value)} (${percentSource(source, u.months)})`);
      }
    }
    return out;
  };

  function render(data) {
    const set = data.settings || {}, def = data.defaults || {};
    const inputs = {};
    const rows = FORECAST_ROWS.map((row) => {
      const input = numberInput(set[row.key], { min: 0, max: 100, placeholder: `automatisch (${def[row.key]})`, "aria-label": row.label });
      inputs[row.key] = input;
      const now = nowText(data, row);
      const auto = now.length ? `Automatisch nu: ${now.join(", ")}.` : `Automatisch: ${percentValue(row.used, def[row.key])} (standaard).`;
      const reset = h("button", { class: "btn-ghost", type: "button", onclick: () => { input.value = ""; guard.changed(); } }, "Automatisch");
      return h("div", { class: "forecast-row" }, field(row.label, h("div", { class: "row" }, input, reset), `${row.hint} ${auto}`));
    });
    const trend = h("select", { "aria-label": "Trend" },
      h("option", { value: "" }, "Automatisch (aan)"), h("option", { value: "off" }, "Uit"));
    trend.value = set.trend === false ? "off" : "";
    const trendNow = nowText(data, { used: "trend" });
    rows.splice(2, 0, h("div", { class: "forecast-row" }, field("Trend van deze periode", trend,
      "Gebruik je tot nu toe stelselmatig meer of minder dan in dezelfde maanden van de vorige periode (na minstens 2 maanden; bij gas minstens een maand in het stookseizoen), dan volgt de rest van de periode die trend. Bij gas is het weer daar al uit gehaald als de weercorrectie aan staat." +
      (trendNow.length ? ` Nu berekend: ${trendNow.join(", ")}.` : " Nu nog niet berekend."))));

    // the weather correction of gas and the air conditioner, and its KNMI station
    const weatherSel = h("select", { "aria-label": "Weercorrectie" },
      h("option", { value: "" }, "Automatisch (aan)"), h("option", { value: "off" }, "Uit"));
    weatherSel.value = set.weather === false ? "off" : "";
    const station = h("select", { "aria-label": "Weerstation" },
      ...(data.stations || []).map((s) => h("option", { value: String(s.id) }, `${s.name}${s.id === def.weather_station ? " (standaard)" : ""}`)));
    station.value = String(set.weather_station ?? def.weather_station);
    const weatherNow = nowText(data, { used: "weather" });
    const ws = data.weather;
    const status = !ws ? "" : ws.ready
      ? ` Weergegevens van ${ws.station_name} tot en met ${ws.last ? longDate.format(new Date(ws.last)) : "?"}.`
      : ` De weergegevens van ${ws.station_name} worden nog opgehaald bij het KNMI (${ws.days} dagen binnen); tot die er zijn rekent de prognose zonder weercorrectie.`;
    rows.splice(3, 0, h("div", { class: "forecast-row" }, field("Weercorrectie gas en airco", h("div", { class: "row" }, weatherSel, station),
      "Gas voor verwarming en de stroom van een airco (de meter die je eraan koppelde) hangen af van het weer. Met de weercorrectie rekent de prognose voor de rest van de periode met normaal weer (het gemiddelde van de laatste 20 jaar, in graaddagen en, voor koelen, koelgraaddagen van het KNMI-station dat je kiest) in plaats van met het weer van vorig jaar, en haalt het weer uit de trend. De buitensensor van de airco wordt niet gebruikt. Kies het station dat het dichtst bij je huis ligt." +
      (weatherNow.length ? ` Nu berekend: ${weatherNow.join(", ")}.` : " Nu nog niet berekend.") + status)));

    const errors = Object.entries(data.used || {}).filter(([, u]) => u.error).map(([tl, u]) => h("p", { class: "hint" }, `${TIMELINE_NAME[tl][0].toUpperCase()}${TIMELINE_NAME[tl].slice(1)}: ${u.error}`));
    const save = h("button", { class: "btn primary", type: "submit" }, "Opslaan");
    const all = h("button", { class: "btn", type: "button" }, "Alles automatisch");
    const form = h("form", {}, ...errors, ...rows, h("div", { class: "row form-actions" }, save, all));
    const guard = track(form);
    // the stored values as the form shows them, one per field in fieldsOf order
    const valuesOf = (res) => {
      const set = res.settings || {}, def = res.defaults || {};
      const byEl = new Map([
        [trend, set.trend === false ? "off" : ""],
        [weatherSel, set.weather === false ? "off" : ""],
        [station, String(set.weather_station ?? def.weather_station)],
      ]);
      for (const [key, input] of Object.entries(inputs)) byEl.set(input, set[key] == null ? "" : String(set[key]));
      return fieldsOf(form).map((el) => (byEl.has(el) ? byEl.get(el) : ""));
    };
    // one action at a time: a save or a reset disables both buttons until it ends
    // run returns a note when the result needs one (kept input); otherwise done shows
    const act = async (run, done) => {
      save.disabled = all.disabled = true;
      report("", false);
      try {
        report((await run()) || done, false);
      } catch (e) {
        report(e.message, true);
      } finally {
        save.disabled = all.disabled = false;
      }
    };
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      const body = {};
      for (const [key, input] of Object.entries(inputs)) {
        if (input.value.trim() !== "") body[key] = Number(input.value);
      }
      if (trend.value === "off") body.trend = false;
      if (weatherSel.value === "off") body.weather = false;
      if (Number(station.value) !== def.weather_station) body.weather_station = Number(station.value);
      act(async () => {
        const { kept } = await saveTracked(guard, () => api("PUT", "/api/settings/forecast", body), render);
        return kept ? "Opgeslagen. Je hebt intussen nieuwe wijzigingen die nog niet zijn opgeslagen." : undefined;
      }, "Opgeslagen. De prognose rekent hier vanaf nu mee.");
    });
    // "Alles automatisch": the stored values come from the response, not from assumptions;
    // only input typed during the request stays
    all.addEventListener("click", () => {
      const sent = guard.begin();
      act(async () => {
        const res = await api("PUT", "/api/settings/forecast", {});
        guard.reset(valuesOf(res), sent);
        if (guard.dirty()) return "Alles staat weer op automatisch. Je hebt intussen nieuwe wijzigingen die nog niet zijn opgeslagen.";
        render(res);
        return undefined;
      }, "Alles staat weer op automatisch.");
    });
    body.replaceChildren(form);
    guard.loaded(); // the values shown now are the saved ones
  }

  api("GET", "/api/settings/forecast").then(render).catch((e) => body.replaceChildren(h("p", { class: "form-error" }, e.message)));
  return { node, open: () => { details.open = true; node.scrollIntoView(); } };
}
