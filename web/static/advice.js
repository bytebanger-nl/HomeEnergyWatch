// Energieadvies: when to run a device at the cheapest price, and whether gas or
// a heat pump costs less. The gateway computes everything (GET /api/advice,
// internal/advice); this module shows it and edits the profiles and the
// heating assumptions. It prices nothing itself. The text the user reads is
// built by the pure functions below, so the tests check exactly that text.
import { h, api } from "./util.js";
import { createAdviceFeed, createAdviceSettings } from "./advicefeed.js";
import { track } from "./unsaved.js";

const DEFAULT_TZ = "Europe/Amsterdam"; // until the first answer names the gateway's zone
const eur = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const eur3 = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 3, maximumFractionDigits: 3 });
const num = new Intl.NumberFormat("nl-NL", { minimumFractionDigits: 0, maximumFractionDigits: 2 });
const pct = (v) => `${Math.round(v * 100)}%`;

const VERDICT = { warmtepomp: "Warmtepomp is goedkoper", gas: "Gas is goedkoper", gelijk: "Gas en warmtepomp kosten evenveel" };
const REASON = {
  no_feasible: "Geen run past op deze dag binnen de beschikbaarheid, stille uren en deadline.",
  not_decided: "Nog geen zekere prijs voor een run op deze dag.",
};
const HEATING_WHY = {
  no_assumptions: "Vul hieronder je aannames in (gasenergie-inhoud, ketelrendement, COP) om gas en een warmtepomp te vergelijken.",
  no_prices: "Niet voor elk kwartier van de gasdag zijn gas- en stroomprijzen bekend, dus geen vergelijking.",
};

/** The UTC offset of zone tz at instant t, as "GMT+01:00". */
export function offsetAt(t, tz) {
  return new Intl.DateTimeFormat("en-US", { timeZone: tz, timeZoneName: "longOffset" })
    .formatToParts(t).find((p) => p.type === "timeZoneName").value;
}

/** The calendar day (YYYY-MM-DD) of an instant in zone tz. */
export function dayKey(iso, tz) {
  return new Intl.DateTimeFormat("sv-SE", { year: "numeric", month: "2-digit", day: "2-digit", timeZone: tz }).format(new Date(iso));
}

/**
 * A time in zone tz. The date is added when it is not today ("za 12 dec 00:15").
 * The UTC offset is added when the zone's offset changes within an hour of the
 * time, because the same clock time then occurs twice (a DST change).
 */
export function clockText(iso, tz, today) {
  const d = new Date(iso);
  const time = new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(d);
  const text = dayKey(d, tz) === today
    ? time
    : `${new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz }).format(d)} ${time}`;
  const ambiguous = offsetAt(new Date(d.getTime() - 3600000), tz) !== offsetAt(new Date(d.getTime() + 3600000), tz);
  return ambiguous ? `${text} (${offsetAt(d, tz)})` : text;
}

/** A window as text: "13:00–14:00". */
export function span(w, tz, today) {
  return `${clockText(w.start, tz, today)}–${clockText(w.end, tz, today)}`;
}

/** The label of a day: "Vandaag", or the date. */
export function dayLabel(day, tz) {
  const d = new Date(`${day}T12:00:00Z`);
  return day === dayKey(Date.now(), tz)
    ? "Vandaag"
    : new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz }).format(d);
}

/**
 * Whether the advice may be acted on now: it was answered, it is not stale
 * (its validity runs to the next quarter hour), and the last refresh succeeded.
 */
export function isCurrent(res, now, refreshError) {
  return !refreshError && !!res && now < Date.parse(res.valid_until);
}

/**
 * One line of advice for one day of one profile. tone: good (a shift is advised,
 * final), provisional (not final yet), conditional (rests on export not known),
 * stale (the advice is out of date), muted. A window that already started is not
 * offered.
 */
export function dayLine(d, tz, today, ctx = { now: Date.now(), current: true }) {
  const label = dayLabel(d.day, tz);
  if (!ctx.current) return { label, tone: "stale", text: "Verouderd advies: ververs het advies voordat je een venster gebruikt." };
  if (!d.best) return { label, tone: "muted", text: REASON[d.reason] || "Geen haalbaar venster." };
  if (Date.parse(d.best.start) <= ctx.now) return { label, tone: "muted", text: `Het venster ${span(d.best, tz, today)} is al begonnen of voorbij.` };
  const netted = d.best.netted ? " Een deel van de energie wordt gesaldeerd." : "";
  if (d.conditional) {
    const cmp = d.reference
      ? ` Tegenover ${eur.format(d.reference.eur)} voor direct starten (om ${clockText(d.reference.start, tz, today)}): ${eur.format(d.saving_eur)} verschil.`
      : "";
    return {
      label, tone: "conditional",
      text: `Scenario, geen zeker advies: goedkoopste venster ${span(d.best, tz, today)} (${eur.format(d.best.eur)} voor de run).${cmp} De kosten hangen af van teruglevering die nog niet bekend is, dus geen verschuiving.${netted}`,
    };
  }
  if (d.provisional) {
    return {
      label, tone: "provisional",
      text: `Voorlopig: goedkoopste venster ${span(d.best, tz, today)} (${eur.format(d.best.eur)} voor de run). Nog niet alle prijzen voor andere runs van deze dag zijn bekend; het advies kan nog veranderen.${netted}`,
    };
  }
  if (!d.shift_advised) {
    return { label, tone: "muted", text: `Goedkoopste venster ${span(d.best, tz, today)} bespaart te weinig om te verschuiven.${netted}` };
  }
  return {
    label, tone: "good",
    text: `Start om ${clockText(d.best.start, tz, today)}: ${eur.format(d.best.eur)} voor de run, ${eur.format(d.saving_eur)} minder dan direct starten (om ${clockText(d.reference.start, tz, today)}).${netted}`,
  };
}

/** Where the energy of a profile comes from: the measurements, or the value entered. */
export function energyText(pa, tz, today) {
  const e = pa.energy;
  if (pa.status !== "ok") {
    return `${pa.reason || "Geen advies."}`;
  }
  if (e.kind === "measured") {
    const est = e.estimate;
    return `${num.format(e.kwh_per_run)} kWh per run, de mediaan van ${est.runs} gemeten runs van ${e.device_name} (${est.run_minutes} min, ${pct(est.coverage)} van de kwartieren gemeten, ${clockText(est.measured_from, tz, today)} tot ${clockText(est.measured_to, tz, today)}). Een schatting uit het verleden, geen belofte.`;
  }
  return `${num.format(e.kwh_per_run)} kWh per run (ingevoerd).`;
}

/** The price source of a profile: contracts, market, coverage, basis. */
export function priceText(price, tz, today) {
  const contracts = price.contracts.length ? price.contracts.join(", ") : "geen contract";
  const coverage = `${price.known_quarters} van ${price.total_quarters} kwartieren bekend`;
  const until = price.known_quarters < price.total_quarters ? `, tot ${clockText(price.known_to, tz, today)}` : "";
  return `Prijzen: ${contracts}; markt ${price.market}; ${coverage}${until}. Basis: ${price.basis}, zonder vaste kosten.`;
}

/** When the advice is from, until when it is valid, and until when the prices are known. */
export function freshnessText(res, tz, today) {
  const at = new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(new Date(res.now));
  const known = res.prices_known_to
    ? `Prijzen zijn bekend tot ${clockText(res.prices_known_to, tz, today)}; runs die later eindigen worden niet vergeleken.`
    : "Alle prijzen tot de horizon zijn bekend.";
  return `Advies van ${at}, geldig tot ${clockText(res.valid_until, tz, today)}. ${known}`;
}

/** Gas versus heat pump: the text lines, or the reason there is no comparison. */
export function heatingText(res, tz, today) {
  const period = `gasdag ${clockText(res.heating_from, tz, today)} tot ${clockText(res.heating_to, tz, today)}`;
  if (res.heating_status !== "ok" || !res.heating) {
    return { ok: false, text: HEATING_WHY[res.heating_status] || "Geen vergelijking beschikbaar.", period };
  }
  const hz = res.heating;
  return {
    ok: true,
    verdict: `${VERDICT[hz.verdict]}.`,
    text: `Een scenario bij een gelijkmatige warmtevraag over de ${period}, geen actueel advies: het hangt af van hoeveel warmte je werkelijk nodig hebt en wanneer.`,
    gas: eur3.format(hz.gas_eur_per_useful_kwh),
    pump: eur3.format(hz.pump_eur_per_useful_kwh),
    breakevenElec: `${eur3.format(hz.breakeven_elec_eur)} per kWh`,
    breakevenCOP: hz.breakeven_cop == null ? "n.v.t. bij deze prijzen" : num.format(hz.breakeven_cop),
    assumptions: `Aannames: ${num.format(hz.assumptions.gas_kwh_per_m3)} kWh/m³, ketelrendement ${pct(hz.assumptions.boiler_efficiency)}, COP ${num.format(hz.assumptions.cop)}. Gasprijs ${eur.format(hz.prices.gas_eur_per_m3)}/m³, stroom gemiddeld ${eur3.format(hz.prices.elec_eur_per_kwh)}/kWh over dezelfde periode.`,
    cases: hz.cases.map((c) => `${c.label} (COP ${num.format(c.cop)}, ketel ${pct(c.boiler_efficiency)}): ${VERDICT[c.verdict]}`),
    notes: [
      ...(hz.contract_switch ? ["Er is een contractwissel in de gasdag: gas en stroom zijn over die hele dag gemiddeld."] : []),
      "Het gebruik van de stroom van de warmtepomp valt ook onder de saldering van dit jaar; dat is hier niet meegerekend.",
    ],
  };
}

/** The tile lines: per profile the first day that has a best run, provisional or final. */
export function tileLines(res, tz, today, ctx) {
  return res.profiles.map((pa) => {
    const d = pa.days.find((x) => x.best) || pa.days[0];
    const line = d ? dayLine(d, tz, today, ctx) : { label: "", tone: "muted", text: pa.reason || "Geen advies." };
    return { name: pa.profile.name, label: line.label, tone: line.tone, text: line.text };
  });
}

/**
 * The payload of a profile from the form values. Empty optional fields are
 * left out; numbers are numbers. The id keeps the profile identity.
 */
export function profilePayload(v) {
  const p = {
    id: v.id || "",
    name: (v.name || "").trim(),
    device_id: v.device_id || "",
    duration_min: Number(v.duration_min),
    notify: !!v.notify,
  };
  if (p.device_id === "") {
    if (v.power_kw) p.power_kw = Number(v.power_kw);
    if (v.energy_kwh) p.energy_kwh = Number(v.energy_kwh);
  }
  for (const [key, val] of [["from", v.from], ["until", v.until], ["quiet_from", v.quiet_from], ["quiet_until", v.quiet_until], ["deadline", v.deadline]]) {
    if (val) p[key] = val;
  }
  if (v.min_saving_eur) p.min_saving_eur = Number(v.min_saving_eur);
  return p;
}

/** The assumption the costs rest on, in words. */
export function assumptionText(res) {
  return res.import_only
    ? "Aanname: de meter neemt alleen stroom van het net af (geen eigen opwek of opslag)."
    : "Aanname: niet ingevuld. Zonder die aanname is elke kostprijs een scenario, ook als er geen teruglevering is.";
}

/** A labelled form field with an optional hint. */
function field(label, input, hint) {
  return h("label", { class: "field" }, h("span", {}, label), input, hint ? h("span", { class: "hint" }, hint) : null);
}

/**
 * The profile editor. Profiles are edited by id, so a list that changed meanwhile
 * never sends the change to the wrong profile, and the typed values stay when
 * the list is refreshed (a conflict or a change of another form).
 */
function profileEditor(commit) {
  const name = h("input", { type: "text", maxlength: "60", "aria-label": "Naam", placeholder: "bijv. Wasmachine" });
  const device = h("select", { "aria-label": "Gekoppeld apparaat" });
  const duration = h("input", { type: "number", min: "15", max: "1440", step: "15", "aria-label": "Looptijd in minuten" });
  const power = h("input", { type: "number", min: "0", step: "0.1", "aria-label": "Vermogen in kW" });
  const energy = h("input", { type: "number", min: "0", step: "0.1", "aria-label": "Energie in kWh" });
  const from = h("input", { type: "time", step: "900", "aria-label": "Beschikbaar vanaf" });
  const until = h("input", { type: "time", step: "900", "aria-label": "Beschikbaar tot" });
  const quietFrom = h("input", { type: "time", step: "900", "aria-label": "Stille uren vanaf" });
  const quietUntil = h("input", { type: "time", step: "900", "aria-label": "Stille uren tot" });
  const deadline = h("input", { type: "time", step: "900", "aria-label": "Klaar om" });
  const minSaving = h("input", { type: "number", min: "0", step: "0.01", "aria-label": "Minimale besparing in euro" });
  const notify = h("input", { type: "checkbox", "aria-label": "Melding sturen" });
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const heading = h("h3", {}, "Profiel toevoegen");
  const submit = h("button", { class: "btn primary", type: "submit" }, "Profiel opslaan");
  const cancel = h("button", { class: "btn-ghost", type: "button", hidden: true }, "Annuleren");
  const form = h("form", { class: "card advice-form" },
    heading,
    field("Naam", name),
    field("Gekoppeld apparaat", device, "Kies een stopcontact of kWh-meter: de energie komt dan uit de meting van dat apparaat"),
    field("Looptijd (minuten)", duration, "Veelvoud van 15"),
    field("Vermogen (kW)", power, "Leeg bij een gekoppeld apparaat of als je de energie invult"),
    field("Energie (kWh)", energy, "Alleen als vermogen leeg is en er geen apparaat is gekozen"),
    field("Beschikbaar vanaf", from), field("Beschikbaar tot", until, "Leeg: altijd (mag over middernacht)"),
    field("Stille uren vanaf", quietFrom), field("Stille uren tot", quietUntil),
    field("Klaar om", deadline, "De run die op een dag start, moet op die dag klaar zijn op dit tijdstip"),
    field("Minimale besparing (€)", minSaving, "Standaard 0,05"),
    h("label", { class: "field" }, notify, h("span", {}, "Melding sturen als de goedkoopste start nadert (één per dag)")),
    error,
    h("div", { class: "row" }, submit, cancel));

  let profiles = [];
  let editingId = "";
  const guard = track(form);
  const list = h("div", {});

  const setDevices = (list) => {
    const current = device.value;
    device.replaceChildren(h("option", { value: "" }, "Geen: energie invullen"),
      ...list.map((d) => h("option", { value: d.id }, d.name)));
    if (current && !list.some((d) => d.id === current)) {
      device.append(h("option", { value: current }, "(apparaat niet meer beschikbaar)"));
    }
    device.value = current;
  };
  const fill = (p) => {
    name.value = p?.name || "";
    // a link to a device that is gone stays visible, so saving does not drop it silently
    if (p?.device_id && ![...device.options].some((o) => o.value === p.device_id)) {
      device.append(h("option", { value: p.device_id }, "(apparaat niet meer beschikbaar)"));
    }
    device.value = p?.device_id || "";
    duration.value = p?.duration_min || "";
    power.value = p?.power_kw || "";
    energy.value = p?.energy_kwh || "";
    from.value = p?.from || ""; until.value = p?.until || "";
    quietFrom.value = p?.quiet_from || ""; quietUntil.value = p?.quiet_until || "";
    deadline.value = p?.deadline || "";
    minSaving.value = p?.min_saving_eur || "";
    notify.checked = !!p?.notify;
    error.hidden = true;
  };
  const edit = (id) => {
    const p = profiles.find((x) => x.id === id);
    editingId = p ? id : "";
    heading.textContent = p ? `Profiel wijzigen: ${p.name}` : "Profiel toevoegen";
    submit.textContent = p ? "Wijziging opslaan" : "Profiel opslaan";
    cancel.hidden = !p;
    fill(p);
    guard.loaded();
  };
  /** Shows the list of profiles as the gateway holds them. The form keeps its values. */
  const setProfiles = (next) => {
    profiles = next;
    list.replaceChildren(profiles.length
      ? h("ul", { class: "advice-profiles-list" }, ...profiles.map((p) => h("li", {},
          h("span", {}, `${p.name} (${p.device_id ? "gekoppeld apparaat" : `${p.duration_min} min`})`),
          h("span", { class: "row" },
            h("button", { class: "btn-ghost", type: "button", onclick: () => edit(p.id) }, "Wijzigen"),
            h("button", { class: "btn-ghost", type: "button", onclick: () => commit((s) => ({ ...s, profiles: s.profiles.filter((x) => x.id !== p.id) }), error, () => { if (editingId === p.id) edit(""); }) }, "Verwijderen")))))
      : h("p", { class: "secondary" }, "Nog geen profielen."));
  };
  cancel.addEventListener("click", () => edit(""));
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const payload = profilePayload({
      id: editingId, name: name.value, device_id: device.value, duration_min: duration.value,
      power_kw: power.value, energy_kwh: energy.value, from: from.value, until: until.value,
      quiet_from: quietFrom.value, quiet_until: quietUntil.value, deadline: deadline.value,
      min_saving_eur: minSaving.value, notify: notify.checked,
    });
    const sent = guard.begin();
    commit((s) => {
      const list = s.profiles || [];
      if (editingId && !list.some((x) => x.id === editingId)) throw new Error("Dit profiel bestaat niet meer; voeg het opnieuw toe.");
      return { ...s, profiles: editingId ? list.map((x) => (x.id === editingId ? { ...payload, id: editingId } : x)) : [...list, payload] };
    }, error, () => { guard.saved(sent); edit(""); });
  });
  edit("");
  return { node: h("section", { class: "card" }, h("h3", {}, "Profielen"), list, form), setProfiles, setDevices };
}

/** The heating assumptions form. Clearing the comparison removes the assumptions. */
function heatingForm(commit) {
  const kwh = h("input", { type: "number", min: "8", max: "12", step: "0.01", "aria-label": "Gasenergie-inhoud kWh per m³" });
  const eff = h("input", { type: "number", min: "0.5", max: "1.1", step: "0.01", "aria-label": "Ketelrendement" });
  const cop = h("input", { type: "number", min: "1", max: "8", step: "0.1", "aria-label": "COP warmtepomp" });
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const off = h("button", { class: "btn-ghost", type: "button" }, "Vergelijking uitzetten");
  const form = h("form", { class: "card advice-form" },
    h("h3", {}, "Aannames verwarming"),
    field("Gasenergie-inhoud (kWh per m³)", kwh, "Staat op je gasnota, bijv. 9,77 (8 tot 12)"),
    field("Ketelrendement (0,5–1,1)", eff, "Bijv. 0,9 voor een HR-ketel"),
    field("COP warmtepomp of airco (1–8)", cop, "Het rendement bij de temperatuur die je verwacht"),
    error,
    h("div", { class: "row" }, h("button", { class: "btn primary", type: "submit" }, "Aannames opslaan"), off));
  const guard = track(form);
  const show = (hz) => {
    kwh.value = hz?.gas_kwh_per_m3 ?? "";
    eff.value = hz?.boiler_efficiency ?? "";
    cop.value = hz?.cop ?? "";
    off.hidden = !hz;
    guard.loaded();
  };
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const sent = guard.begin();
    const heating = { gas_kwh_per_m3: Number(kwh.value), boiler_efficiency: Number(eff.value), cop: Number(cop.value) };
    commit((s) => ({ ...s, heating }), error, () => guard.saved(sent));
  });
  off.addEventListener("click", () => {
    const sent = guard.begin();
    commit((s) => ({ ...s, heating: null }), error, () => { guard.saved(sent); show(null); });
  });
  show(null);
  return { node: form, show };
}

/** The meter choice: automatic (the only P1 meter) or one of several. */
function meterForm(commit) {
  const select = h("select", { "aria-label": "P1-meter" });
  const importOnly = h("input", { type: "checkbox", "aria-label": "Alleen stroom van het net" });
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const form = h("form", { class: "card advice-form" },
    h("h3", {}, "Energiemeter en aannames"),
    field("P1-meter voor de prijsberekening", select, "Alleen nodig bij meerdere P1-meters; anders de enige meter"),
    h("label", { class: "field" }, importOnly,
      h("span", {}, "Alleen stroom van het net (geen zonnepanelen, geen batterij)"),
      h("span", { class: "hint" }, "Alleen dan is een kostprijs definitief. Zonder dit vinkje is elk advies een scenario.")),
    error,
    h("div", { class: "row" }, h("button", { class: "btn primary", type: "submit" }, "Opslaan")));
  const guard = track(form);
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const sent = guard.begin();
    commit((s) => ({ ...s, meter: select.value, import_only: importOnly.checked }), error, () => guard.saved(sent));
  });
  const show = (meters, current, only) => {
    select.replaceChildren(h("option", { value: "" }, "Automatisch (de enige P1-meter)"),
      ...meters.map((m) => h("option", { value: m.id }, m.name)));
    select.value = current || "";
    importOnly.checked = !!only;
    guard.loaded();
  };
  return { node: form, show };
}

/** The detail view: the advice, then the settings. */
export function renderAdvice(view) {
  const body = h("div", { class: "advice" });
  const notice = h("p", { class: "form-error", role: "alert", hidden: true });
  const meterBox = h("div", {});
  const profilesBox = h("div", {});
  const heatingBox = h("div", {});
  view.append(h("h2", { class: "section-title" }, "Energieadvies"), notice, body,
    h("h2", { class: "section-title" }, "Instellingen"), meterBox, profilesBox, heatingBox);
  let stopped = false;
  const client = createAdviceSettings({ api });
  const feed = createAdviceFeed({ api });
  let devices = [];
  let tz = DEFAULT_TZ;
  let last = null; // the last answer and its refresh error, for the staleness check

  const draw = (st) => {
    if (stopped) return;
    last = st;
    notice.hidden = !st.error;
    if (st.error) {
      const at = st.fetchedAt ? `, laatste update ${new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(st.fetchedAt)}` : "";
      notice.textContent = `Energieadvies niet bijgewerkt (${st.error}). Het getoonde advies kan verouderd zijn${at}.`;
    }
    if (st.result) {
      tz = st.result.timezone;
      body.replaceChildren(...adviceContent(st.result, tz, { now: Date.now(), refreshError: st.error }));
    }
  };
  const unsubscribe = feed.subscribe(draw);
  // the advice is redrawn at each refresh and when the page is shown again: a
  // window that has passed or an advice past its validity is not offered
  const onVisible = () => {
    if (document.visibilityState !== "visible") return;
    feed.refresh();
    if (last?.result) body.replaceChildren(...adviceContent(last.result, tz, { now: Date.now(), refreshError: last.error }));
  };
  document.addEventListener("visibilitychange", onVisible);

  /**
   * Saves one change to the settings (mutate gets the stored settings and gives
   * the new ones). A conflict reloads them and keeps every typed value.
   */
  async function commit(mutate, errorBox, onSaved) {
    errorBox.hidden = true;
    try {
      await client.save(mutate(client.get().settings));
      onSaved?.();
      renderLists();
      feed.refresh();
    } catch (e) {
      errorBox.textContent = e.message;
      errorBox.hidden = false;
      if (e.status === 409) {
        errorBox.textContent = `${e.message} Je invoer is bewaard; controleer en sla opnieuw op.`;
        await client.load().then(renderLists).catch(() => { /* the message stays */ });
      }
    }
  }

  const editor = profileEditor(commit);
  const heating = heatingForm(commit);
  const meter = meterForm(commit);
  profilesBox.append(editor.node);
  heatingBox.append(heating.node);
  meterBox.append(meter.node);

  // the first draw sets every form; later draws only the list, so the values
  // typed in a form are never replaced by a refresh
  let settingsReady = false;
  let devicesReady = false;
  let drawn = false;
  function renderLists() {
    if (stopped || !settingsReady) return;
    const s = client.get().settings;
    editor.setProfiles(s.profiles || []);
    editor.setDevices(devices.filter((d) => d.kind === "socket" || d.kind === "kwh"));
  }
  function maybeDrawAll() {
    if (drawn || stopped || !settingsReady || !devicesReady) return;
    drawn = true;
    const s = client.get().settings;
    renderLists();
    meter.show(devices.filter((d) => d.kind === "p1"), s.meter, s.import_only);
    heating.show(s.heating);
  }

  api("GET", "/api/devices")
    .then((list) => { devices = list || []; })
    .catch(() => { devices = []; })
    .finally(() => { devicesReady = true; maybeDrawAll(); });
  client.load()
    .then(() => { settingsReady = true; maybeDrawAll(); })
    .catch((e) => { notice.textContent = e.message; notice.hidden = false; });
  return () => {
    stopped = true;
    unsubscribe();
    document.removeEventListener("visibilitychange", onVisible);
  };
}

/** The detail content of an answer; refreshError is the last refresh's error, if any. */
export function adviceContent(res, tz, { now = Date.now(), refreshError = null } = {}) {
  const today = dayKey(res.now, tz);
  const current = isCurrent(res, now, refreshError);
  const out = [h("p", { class: "secondary" }, freshnessText(res, tz, today)), h("p", { class: "hint" }, assumptionText(res))];
  if (!current) {
    out.push(h("p", { class: "form-error" }, "Dit advies is verlopen of kon niet worden ververst: de vensters hieronder zijn niet meer uitvoerbaar."));
  }
  if (!res.profiles.length) {
    out.push(h("p", {}, "Je hebt nog geen profiel. Voeg hieronder een apparaat toe, bijvoorbeeld een wasmachine, om het goedkoopste venster te zien."));
  }
  for (const pa of res.profiles) out.push(profileCard(pa, tz, today, { now, current }));
  out.push(heatingCard(res, tz, today));
  out.push(h("section", { class: "card" }, h("h3", {}, "Batterij"),
    h("p", { class: "secondary" }, "Niet beschikbaar: er is nog geen onderbouwd model. Er ontbreekt:"),
    h("ul", {}, ...res.battery.missing.map((m) => h("li", {}, m)))));
  out.push(h("p", { class: "hint" }, "Dit advies stuurt niets aan: Home Energy Watch voert geen apparaat of regel uit. Het gebruikt alleen de prijzen die je contract oplevert."));
  return out;
}

function profileCard(pa, tz, today, ctx) {
  const p = pa.profile;
  const facts = [`${p.duration_min} min`];
  if (p.from) facts.push(`beschikbaar ${p.from}–${p.until}`);
  if (p.quiet_from) facts.push(`stil ${p.quiet_from}–${p.quiet_until}`);
  if (p.deadline) facts.push(`klaar om ${p.deadline}`);
  if (p.notify) facts.push("melding aan");
  const ok = pa.status === "ok";
  return h("section", { class: "card advice-profile" },
    h("h3", {}, p.name),
    h("p", { class: "secondary" }, facts.join(" · ")),
    h("p", { class: "hint" }, energyText(pa, tz, today)),
    ok ? h("ul", { class: "advice-lines" }, ...pa.days.map((d) => {
      const line = dayLine(d, tz, today, ctx);
      return h("li", { class: `advice-line ${line.tone}` }, h("strong", {}, line.label), " ", line.text);
    })) : null,
    ok ? h("p", { class: "hint" }, priceText(pa.price, tz, today)) : null);
}

function heatingCard(res, tz, today) {
  const t = heatingText(res, tz, today);
  if (!t.ok) {
    return h("section", { class: "card" }, h("h3", {}, "Verwarming: gas of warmtepomp"),
      h("p", { class: "secondary" }, t.text), h("p", { class: "hint" }, `Periode: ${t.period}.`));
  }
  return h("section", { class: "card advice-heating" },
    h("h3", {}, "Verwarming: gas of warmtepomp"),
    h("p", {}, h("strong", {}, t.verdict), " ", t.text),
    h("dl", { class: "kv" },
      h("dt", {}, "Gas"), h("dd", {}, t.gas),
      h("dt", {}, "Warmtepomp"), h("dd", {}, t.pump),
      h("dt", {}, "Omslagpunt stroomprijs"), h("dd", {}, t.breakevenElec),
      h("dt", {}, "Omslagpunt COP"), h("dd", {}, t.breakevenCOP)),
    h("p", { class: "hint" }, t.assumptions),
    ...t.notes.map((n) => h("p", { class: "hint" }, n)),
    h("p", { class: "hint" }, "Een rekenvergelijking, geen belofte over comfort: een warmtepomp haalt in de praktijk een andere COP. Kijk naar de gevoeligheid."),
    h("details", {}, h("summary", {}, "Gevoeligheid voor de aannames"), h("ul", {}, ...t.cases.map((c) => h("li", {}, c)))));
}

/** The dashboard tile (opt-in): one line per profile, sharing the request with the detail view. */
export function adviceTile() {
  return {
    key: "advice", label: "Energieadvies", size: "m",
    make() {
      const node = h("div", { class: "card tile advice-tile" });
      const feed = createAdviceFeed({ api });
      const unsubscribe = feed.subscribe((st) => {
        if (st.result) {
          const tz = st.result.timezone;
          const today = dayKey(st.result.now, tz);
          const now = Date.now();
          const current = isCurrent(st.result, now, st.error);
          const lines = tileLines(st.result, tz, today, { now, current }).map((l) =>
            h("li", { class: `advice-line ${l.tone}` }, h("strong", {}, l.name), ": ", l.label ? `${l.label}: ` : "", l.text));
          node.replaceChildren(
            h("div", { class: "label secondary" }, "Energieadvies"),
            st.result.profiles.length ? h("ul", { class: "advice-lines" }, ...lines) : h("p", { class: "secondary" }, "Nog geen profiel ingesteld."),
            st.error || !current ? h("p", { class: "hint" }, "Niet actueel: ververs het advies in het detailscherm.") : null,
            h("a", { href: "#/advies" }, "Details en instellingen"));
        } else if (st.error) {
          node.replaceChildren(h("p", { class: "secondary" }, `Energieadvies niet beschikbaar (${st.error}).`));
        }
      });
      return { node, stop: unsubscribe };
    },
  };
}
