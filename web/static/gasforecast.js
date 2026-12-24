// gasforecast.js: the gas price forecast in the PWA. The gateway fetches EEX's
// provisional TTF prices, carries the last price on for the days after them
// and prices both through the contract; this module owns the texts about it
// and the card of Instellingen › Gasprijsverwachting. The dashboard's price
// card draws the prices themselves (prices.js).
import { forecastCard } from "./forecastcard.js";
import { h } from "./util.js";

export const LABEL = "Gasprijsverwachting (EEX en schatting)";
const ABOUT = "Voor dynamische gascontracten. Morgen en overmorgen volgen de voorlopige TTF-gasprijs van EEX, zodra er voor die dag is gehandeld. " +
  "Daarna, tot en met zeven dagen vooruit, blijft de laatst bekende prijs staan als schatting. " +
  "Voor eigen gebruik: EEX beperkt het opnieuw publiceren van zijn gegevens.";

/** The status line of the card for a settings answer ({enabled, forecast}). */
export function statusText(st, tz) {
  if (!st?.enabled) return "Staat uit. Het dashboard toont alleen bekende gasprijzen.";
  const f = st.forecast;
  if (!f?.checked_at) return "Staat aan. Nog geen gegevens van EEX.";
  const stamp = (v) => new Date(v).toLocaleString("nl-NL", { timeZone: tz, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
  const parts = ["EEX TTF Neutral Gas Price"];
  parts.push(f.generated_at ? "stand van " + stamp(f.generated_at) : "nog geen gegevens");
  parts.push("laatste controle " + stamp(f.checked_at));
  if (f.failed) parts.push("ophalen mislukt");
  if (f.stale) parts.push("verouderd, buiten gebruik");
  return parts.join(" · ");
}

/** Instellingen › Gasprijsverwachting: the heading and the card; returns the cleanup. */
export function renderGasForecastSettings(body, ctx = {}) {
  const card = forecastCard(ctx, { path: "/api/settings/gas-forecast", name: "de gasprijsverwachting", label: LABEL, about: ABOUT, status: statusText });
  body.append(h("h2", { class: "section-title" }, "Gasprijsverwachting"), card.node);
  return card.cleanup;
}
