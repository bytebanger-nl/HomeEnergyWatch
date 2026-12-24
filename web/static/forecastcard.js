// forecastcard.js: the settings card of a price forecast (RuneFlow for
// electricity, EEX for gas): a switch that is saved at once and the status of
// its source. The texts belong to the forecast's own module.
import { h, api as defaultApi } from "./util.js";

/**
 * ctx: api (requests), subscribe (the app's state changes: the card loads
 * again on "prices"), tz() (the gateway's time zone). o: path (GET/PUT
 * {enabled} there), name (in messages), label (of the switch), about (the
 * text below it), status(setting, tz), and optionally extra ({node,
 * show(setting)}; show(null) when the setting is unknown).
 * Returns {node, cleanup}.
 */
export function forecastCard(ctx, o) {
  const api = ctx.api || defaultApi;
  const tz = () => ctx.tz?.() || undefined;
  const toggle = h("input", { type: "checkbox", role: "switch", "aria-label": o.label, "data-autosave": "", disabled: true });
  const status = h("p", { class: "hint", role: "status" }, "Laden…");
  const message = h("div", { class: "form-error", role: "alert", hidden: true });
  const node = h("form", { class: "card" },
    h("label", { class: "switch" }, toggle, h("span", {}, o.label)),
    h("p", { class: "secondary" }, o.about),
    status, ...(o.extra ? [o.extra.node] : []), message);

  const report = (text, error) => {
    message.textContent = text;
    message.style.color = error ? "" : "var(--success-text)";
    message.hidden = !text;
  };
  const show = (st) => {
    toggle.indeterminate = false;
    toggle.checked = !!st.enabled;
    toggle.disabled = false;
    status.textContent = o.status(st, tz());
    o.extra?.show(st);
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
      const st = await api("GET", o.path);
      if (id === request) show(st);
    } catch {
      // unknown, not off: the switch stays usable, so saving it again repairs
      // an unreadable setting
      if (id === request) {
        status.textContent = "Instelling niet leesbaar; onbekend of " + o.name + " aan of uit staat. Zet de schakelaar aan of uit om haar opnieuw op te slaan.";
        toggle.indeterminate = true;
        toggle.checked = false;
        toggle.disabled = false;
        o.extra?.show(null);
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
      const st = await api("PUT", o.path, { enabled });
      if (id === request) { show(st); report(o.name[0].toUpperCase() + o.name.slice(1) + (enabled ? " staat aan." : " staat uit."), false); }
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
