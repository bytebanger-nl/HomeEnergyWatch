// runeflow.js: the RuneFlow price forecast (NL) in the PWA. The gateway
// fetches the hourly day-ahead forecast and prices it through the contracts;
// this module only shows it. It owns the texts about the forecast (its source
// and freshness, the quality of earlier forecasts) and the card of
// Instellingen › RuneFlow, which turns the forecast on or off (GET/PUT
// /api/settings/runeflow). The dashboard's price card draws the forecast
// prices themselves (prices.js).
import { h, api as defaultApi } from "./util.js";

const eur3 = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR", minimumFractionDigits: 3, maximumFractionDigits: 3 });

/** Where the forecast comes from and how fresh it is, in one line. */
export function forecastSource(f, tz) {
  const stamp = (v) => new Date(v).toLocaleString("nl-NL", { timeZone: tz, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
  const parts = ["RuneFlow NL"];
  if (f.generated_at) {
    parts.push("model " + f.model, "gemaakt " + stamp(f.generated_at), "ontvangen " + stamp(f.fetched_at));
    if (f.expires_at) parts.push("bruikbaar tot " + stamp(f.expires_at) + " (voorlopige grens)");
    parts.push("bron tot " + stamp(f.until));
  } else parts.push("nog geen gegevens");
  if (f.checked_at) parts.push("laatste controle " + stamp(f.checked_at));
  if (f.failed) parts.push("ophalen mislukt");
  if (f.stale) parts.push("verouderd, buiten gebruik");
  return parts.join(" · ");
}

/** The quality of the forecasts for D+day: coverage, compared hours, MAE and bias. */
export function qualityText(q, day) {
  const coverage = q.expected ? (q.expected - q.missing_forecast) + "/" + q.expected + " uur voorspeld" : "geen meetbare uren";
  const stats = q.count ? "MAE " + eur3.format(q.mae) + "/kWh · bias " + eur3.format(q.bias) + "/kWh" + (q.count < 24 ? " · weinig gegevens" : "") : "nog geen foutmeting";
  return ["D+" + day, coverage, q.count + " vergeleken", stats, q.pending + " in afwachting",
    q.missing_forecast + " zonder voorspelling", q.missing_reference + " zonder referentie", q.excluded + " uitgesloten"].join(" · ");
}

export const LABEL = "Stroomprijsverwachting van RuneFlow (NL)";
const LICENCE = "Uurprijzen tot zeven dagen vooruit voor dynamische contracten. Gratis voor privégebruik. Commercieel gebruik vereist een licentie van RuneFlow.";
const QUALITY_HELP = "Eerste generatie per dag, ontvangen vóór 12.00 uur op de dag vóór levering. Al bekende en te laat ontvangen uren zijn uitgesloten. MAE is de gemiddelde absolute fout. Positieve bias betekent te hoog voorspeld.";

/** The status line of the card for a settings answer ({enabled, forecast}). */
export function statusText(st, tz) {
  if (!st?.enabled) return "Staat uit. Het dashboard toont alleen bekende prijzen.";
  return st.forecast ? forecastSource(st.forecast, tz) : "Staat aan. Nog geen gegevens.";
}

/**
 * The card of Instellingen › RuneFlow: the switch (saved at once), the status
 * of the forecast and the quality of earlier forecasts. ctx: api (requests),
 * subscribe (the app's state changes: the card loads again on "prices"), tz()
 * (the gateway's time zone). Returns {node, cleanup}.
 */
export function runeflowCard(ctx = {}) {
  const api = ctx.api || defaultApi;
  const tz = () => ctx.tz?.() || undefined;
  const toggle = h("input", { type: "checkbox", role: "switch", "aria-label": LABEL, "data-autosave": "", disabled: true });
  const status = h("p", { class: "hint", role: "status" }, "Laden…");
  const qualityList = h("div", {});
  const quality = h("details", { hidden: true }, h("summary", {}, "Kwaliteit van de voorspellingen"),
    h("p", { class: "hint" }, QUALITY_HELP), qualityList);
  const message = h("div", { class: "form-error", role: "alert", hidden: true });
  const node = h("form", { class: "card" },
    h("label", { class: "switch" }, toggle, h("span", {}, LABEL)),
    h("p", { class: "secondary" }, LICENCE),
    status, quality, message);

  const report = (text, error) => {
    message.textContent = text;
    message.style.color = error ? "" : "var(--success-text)";
    message.hidden = !text;
  };
  const show = (st) => {
    toggle.indeterminate = false;
    toggle.checked = !!st.enabled;
    toggle.disabled = false;
    status.textContent = statusText(st, tz());
    const q = st.enabled ? st.forecast?.quality || [] : [];
    quality.hidden = !q.length;
    qualityList.replaceChildren(...q.map((x, i) => h("p", { class: "hint" }, qualityText(x, i + 1))));
  };
  // only the newest answer is shown; a save makes every load before it stale,
  // and a load asked for during a save runs after it
  let request = 0;
  let saving = false;
  let again = false;
  const load = async () => {
    if (saving) { again = true; return; }
    const id = ++request;
    try {
      const st = await api("GET", "/api/settings/runeflow");
      if (id === request) show(st);
    } catch {
      // unknown, not off: the switch stays usable, so saving it again repairs
      // an unreadable setting
      if (id === request) {
        status.textContent = "Instelling niet leesbaar; onbekend of RuneFlow aan of uit staat. Zet de schakelaar aan of uit om haar opnieuw op te slaan.";
        toggle.indeterminate = true;
        toggle.checked = false;
        toggle.disabled = false;
        quality.hidden = true;
      }
    }
  };
  toggle.addEventListener("change", async () => {
    const enabled = toggle.checked;
    const id = ++request;
    saving = true;
    toggle.disabled = true;
    report("", false);
    try {
      const st = await api("PUT", "/api/settings/runeflow", { enabled });
      if (id === request) { show(st); report(enabled ? "RuneFlow staat aan." : "RuneFlow staat uit.", false); }
    } catch (err) {
      if (id === request) { toggle.checked = !enabled; toggle.disabled = false; report(err.message, true); }
    } finally {
      saving = false;
      if (again && id === request) { again = false; load(); }
    }
  });
  node.addEventListener("submit", (e) => e.preventDefault());
  load();
  let pending;
  const off = ctx.subscribe?.(({ type }) => {
    if (type !== "prices") return;
    clearTimeout(pending);
    pending = setTimeout(load, 300); // a burst of price events gives one load
  });
  const cleanup = () => { request++; again = false; clearTimeout(pending); off?.(); };
  return { node, cleanup };
}

/** Instellingen › RuneFlow: the heading and the card; returns the cleanup. */
export function renderRuneFlowSettings(body, ctx = {}) {
  const card = runeflowCard(ctx);
  body.append(h("h2", { class: "section-title" }, "RuneFlow"), card.node);
  return card.cleanup;
}
