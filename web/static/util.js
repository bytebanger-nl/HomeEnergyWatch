// Shared helpers: DOM building, formatting and the API client.

/** h("div", {class: "x", onclick: fn}, child, "text") */
export function h(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === "class") node.className = v;
    else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2), v);
    else if (k === "text") node.textContent = v;
    else if (v === true) node.setAttribute(k, "");
    else node.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c == null || c === false) continue;
    node.appendChild(typeof c === "string" || typeof c === "number" ? document.createTextNode(String(c)) : c);
  }
  return node;
}

const nf = (min, max) => new Intl.NumberFormat("nl-NL", { minimumFractionDigits: min, maximumFractionDigits: max });
const nf0 = nf(0, 0), nf1 = nf(1, 1), nf2 = nf(2, 2), nf3 = nf(3, 3);

/** Number plus unit, split so the unit can be styled smaller. */
export function power(w) {
  if (w == null || Number.isNaN(w)) return ["–", "W"];
  if (Math.abs(w) >= 10000) return [nf1.format(w / 1000), "kW"];
  return [nf0.format(w), "W"];
}
export function energy(kwh) {
  if (kwh == null) return ["–", "kWh"];
  const a = Math.abs(kwh);
  return [a < 10 ? nf2.format(kwh) : a < 1000 ? nf1.format(kwh) : nf0.format(kwh), "kWh"];
}
export function gas(m3) {
  if (m3 == null) return ["–", "m³"];
  return [Math.abs(m3) < 100 ? nf3.format(m3) : nf1.format(m3), "m³"];
}
export function liters(l) {
  if (l == null) return ["–", "L"];
  return [Math.abs(l) < 100 ? nf1.format(l) : nf0.format(l), "L"];
}
export function flow(lpm) {
  if (lpm == null) return ["–", "L/min"];
  return [nf1.format(lpm), "L/min"];
}
export const fmt = {
  n0: (v) => nf0.format(v), n1: (v) => nf1.format(v), n2: (v) => nf2.format(v), n3: (v) => nf3.format(v),
};
export const join = ([v, u]) => `${v} ${u}`;

const eurFmt = new Intl.NumberFormat("nl-NL", { style: "currency", currency: "EUR" });
/** A euro amount ("€ 1,95"); "–" for an unknown amount. */
export const eur = (v) => (v == null ? "–" : eurFmt.format(v));
const nfUpTo1 = nf(0, 1);
/**
 * A plugin metric's number and unit, split like power(): euros as
 * "€ 1.537,60" (the sign in front, no unit after), temperatures always with
 * one decimal, anything else with at most one ("261 eenheden", "55,5 %").
 */
export function metricParts(v, unit) {
  if (unit === "€") return [eurFmt.format(v), ""];
  return [(unit === "°C" ? nf1 : nfUpTo1).format(v), unit || ""];
}
/** metricParts as one text: "€ 1.537,60", "21,5 °C". */
export function metricText(v, unit) {
  const [n, u] = metricParts(v, unit);
  return u ? `${n} ${u}` : n;
}

/** <span>value<small>unit</small></span> */
export function valueUnit([v, u]) {
  return [document.createTextNode(v), h("small", {}, u)];
}

const timeFmt = new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const timeShort = new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit" });
const dayFmt = new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short" });
const monthFmt = new Intl.DateTimeFormat("nl-NL", { month: "long", year: "numeric" });
export const dates = {
  time: (d) => timeFmt.format(d),
  short: (d) => timeShort.format(d),
  day: (d) => dayFmt.format(d),
  month: (d) => monthFmt.format(d),
  dayTime: (d) => `${dayFmt.format(d)} ${timeShort.format(d)}`,
};

export function ago(iso) {
  if (!iso) return "nooit";
  const s = Math.round((Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 5) return "zojuist";
  if (s < 60) return `${s} s geleden`;
  if (s < 3600) return `${Math.round(s / 60)} min geleden`;
  if (s < 86400) return `${Math.round(s / 3600)} uur geleden`;
  return dates.dayTime(new Date(iso));
}

export const STATUS_LABEL = {
  connecting: "Verbinden",
  online: "Online",
  offline: "Offline",
  disabled: "Uitgeschakeld",
  needs_pairing: "Koppelen nodig",
  pairing: "Koppelen…",
  api_disabled: "API uit",
};

export function statusPill(status) {
  return h("span", { class: "status", "data-status": status }, STATUS_LABEL[status] || status);
}

/**
 * The on/off switch of a socket on the dashboard, also used for every on/off
 * control of a plugin device, so they look and work the same. onchange gets
 * the new state; set() redraws it (text: "Aan"/"Uit" unless given).
 */
export function onOffSwitch(ariaLabel, onchange) {
  const input = h("input", { type: "checkbox", role: "switch", "aria-label": ariaLabel || "Aan/uit" });
  const text = h("span", { class: "switch-text" }, "Uit");
  const node = h("label", { class: "switch" }, input, text);
  input.addEventListener("change", () => onchange(input.checked));
  return {
    node,
    input,
    set(on, { disabled = false, label } = {}) {
      input.checked = !!on;
      input.disabled = disabled;
      text.textContent = label || (on ? "Aan" : "Uit");
    },
  };
}

/**
 * The tone of a plugin metric shown as a state, the same on the dashboard
 * and on Klimaat: on/off (bool), heating/cooling/off (a mode), and tado's
 * heat demand (key "heating", %): idle at 0, warm above. "" for no tone.
 */
export function metricTone(m) {
  if (!m) return "";
  if (m.kind === "bool") return m.value ? "on" : "off";
  if (m.kind === "number") {
    if (m.key === "heating" && m.unit === "%" && typeof m.value === "number") return m.value > 0 ? "warm" : "idle";
    return "";
  }
  const v = String(m.value).toLowerCase().trim();
  // a mode, not e.g. a fan speed that can also be "Automatisch"
  const isMode = m.key === "mode" || /^(modus|mode)$/i.test(m.label || "");
  // a radiator heating by its timer or programme, and an air conditioner on
  // auto, look like heating
  if (/verwarm|heat|^hot$|timer|programma|program/.test(v)) return "warm";
  if (isMode && /^(automatisch|auto)$/.test(v)) return "warm";
  if (/koel|cool|ontvocht|^dry$/.test(v)) return "cool";
  // eco and fan only: orange
  if (/^(eco|ventileren|fan)$/.test(v)) return "eco";
  // tado's schedule and manual setting are both "on", like "Aan"
  if (/^(aan|on|schema|handmatig|manual)$/.test(v)) return "on";
  if (/^(uit|off)$/.test(v)) return "off";
  return "";
}

/** A state chip in its tone (metricTone); class tone-chip. */
export function toneChip(text, tone) {
  return h("span", { class: `tone-chip${tone ? " " + tone : ""}` }, text);
}

export async function api(method, path, body) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  if (res.status === 204) return null;
  let data = null;
  try { data = await res.json(); } catch { /* not JSON */ }
  // the session ended (logged out elsewhere, new password): app.js shows the login
  if (res.status === 401 && data && data.login) window.dispatchEvent(new Event("hw:login"));
  if (!res.ok) {
    const err = new Error((data && data.error) || `Fout ${res.status}`);
    err.status = res.status; // callers can tell a conflict (409) from other failures
    err.data = data; // the whole answer, e.g. the existing event of a refused overlap
    throw err;
  }
  return data;
}

/** A legend entry: a coloured key and its text (shared by the chart views). */
export function legendItem(color, text) {
  const key = h("span", { class: "key" });
  key.style.background = color;
  return h("span", {}, key, text);
}

// ---------- times in the gateway's time zone ----------
// The gateway buckets days and hours in its own zone (HWLOCAL_TZ); the screens
// show and read times in that zone, not in the browser's.

/** The UTC offset of zone tz at instant t, as "GMT+01:00" ("GMT" at UTC). */
export function offsetAt(t, tz) {
  return new Intl.DateTimeFormat("en-US", { timeZone: tz, timeZoneName: "longOffset" })
    .formatToParts(t).find((p) => p.type === "timeZoneName").value;
}

const MS_PER_MINUTE = 60000;
/** The offset of zone tz at instant t in minutes east of UTC. */
function offsetMinutes(t, tz) {
  const m = /GMT([+-])(\d{2}):(\d{2})/.exec(offsetAt(t, tz));
  return m ? (m[1] === "-" ? -1 : 1) * (Number(m[2]) * 60 + Number(m[3])) : 0;
}

/** The calendar day (YYYY-MM-DD) of an instant in zone tz. */
export function dayKey(iso, tz) {
  return new Intl.DateTimeFormat("sv-SE", { year: "numeric", month: "2-digit", day: "2-digit", timeZone: tz }).format(new Date(iso));
}

/** The clock time (HH:MM) of an instant in zone tz. */
export function clockOf(iso, tz) {
  return new Intl.DateTimeFormat("nl-NL", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(new Date(iso));
}

/**
 * The instant (ISO) of a wall-clock date ("2026-12-11") and time ("14:00") in
 * zone tz. In the hour that occurs twice when DST ends the first one is meant;
 * a time skipped when DST starts is moved forward by the gap.
 */
export function zonedISO(date, time, tz) {
  const [y, mo, d] = date.split("-").map(Number);
  const [hh, mm] = time.split(":").map(Number);
  const wall = Date.UTC(y, mo - 1, d, hh, mm);
  // the offsets half a day before and after cover both sides of a DST change
  const halfDay = 12 * 60 * MS_PER_MINUTE;
  const offsets = [offsetMinutes(wall - halfDay, tz), offsetMinutes(wall + halfDay, tz)];
  const fits = offsets.map((o) => wall - o * MS_PER_MINUTE).filter((t) => offsetMinutes(t, tz) === (wall - t) / MS_PER_MINUTE);
  return new Date(fits.length ? Math.min(...fits) : wall - offsets[0] * MS_PER_MINUTE).toISOString();
}

/**
 * A time in zone tz. The date is added when it is not today ("za 12 dec 00:15").
 * The UTC offset is added when the zone's offset changes within an hour of the
 * time, because the same clock time then occurs twice (a DST change).
 */
export function clockText(iso, tz, today) {
  const d = new Date(iso);
  const time = clockOf(d, tz);
  const text = dayKey(d, tz) === today
    ? time
    : `${new Intl.DateTimeFormat("nl-NL", { weekday: "short", day: "numeric", month: "short", timeZone: tz }).format(d)} ${time}`;
  const hour = 60 * MS_PER_MINUTE;
  const ambiguous = offsetAt(new Date(d.getTime() - hour), tz) !== offsetAt(new Date(d.getTime() + hour), tz);
  return ambiguous ? `${text} (${offsetAt(d, tz)})` : text;
}

/**
 * Joins sentences into one text: each part ends with a full stop unless it
 * already ends with punctuation, so a message from the gateway and the advice
 * after it never run together. Empty parts are left out.
 */
export function sentences(...parts) {
  return parts.map((p) => String(p ?? "").trim()).filter(Boolean)
    .map((t) => (/[.!?…:]$/.test(t) ? t : `${t}.`)).join(" ");
}

export const val = (device, key) => device?.reading?.values?.[key];
/** Whether a device measures gas (a P1 meter with a gas meter behind it). */
export const measuresGas = (d) => val(d, "gas_m3") != null;

/**
 * orderKeys puts keys (in their default sequence) in the stored order, for
 * the tab row and the dashboard. Stored keys that are not in keys (deleted)
 * are skipped. A key missing from the order (new) follows the key before it
 * in the default sequence, passing over keys with ownPrefix that were not
 * just added: a new own tab or tile goes to the default spot of own ones,
 * after other new ones, not after an own one the user moved elsewhere.
 * Keys in atEnd that are missing from the order go to the end instead (a
 * new standard tile that is shown at the end of an existing layout).
 */
export function orderKeys(keys, order, ownPrefix, atEnd = []) {
  if (!order || !order.length) return [...keys];
  const out = order.filter((k) => keys.includes(k));
  const added = new Set();
  const last = keys.filter((k) => atEnd.includes(k) && !out.includes(k));
  keys.forEach((k, i) => {
    if (out.includes(k) || last.includes(k)) return;
    let at = 0;
    for (let j = i - 1; j >= 0; j--) {
      if (keys[j].startsWith(ownPrefix) && !added.has(keys[j])) continue;
      at = out.indexOf(keys[j]) + 1;
      break;
    }
    out.splice(at, 0, k);
    added.add(k);
  });
  return [...out, ...last];
}
export const today = (device, key) => device?.today?.[key];

/**
 * patchSettings returns stored settings with patch applied: a key with a
 * value is set, a key with undefined (or null) is removed (back to its
 * default). For settings that are saved whole (PUT) from more than one form.
 */
export function patchSettings(stored, patch) {
  const out = { ...(stored || {}) };
  for (const [k, v] of Object.entries(patch || {})) {
    if (v === undefined || v === null) delete out[k];
    else out[k] = v;
  }
  return out;
}

// ---------- live redraws ----------

/** Every element below root, depth first (children only, as in the DOM). */
function descendants(root) {
  const out = [];
  const walk = (n) => { for (const c of n.children || []) { out.push(c); walk(c); } };
  walk(root);
  return out;
}

/**
 * The key of an element across redraws: its data-key (or the element a
 * toggle controls, aria-controls), else its kind with what it says (a
 * <details> by its summary, a control by its label or text) and, among equal
 * keys, its place. A toggle whose text changes when opened ("Als tabel" →
 * "Tabel verbergen") needs a data-key or aria-controls.
 */
function uiKeys(root) {
  const seen = new Map();
  return descendants(root).map((el) => {
    let k = el.dataset?.key || el.getAttribute?.("data-key") || (el.getAttribute?.("aria-controls") ? "controls|" + el.getAttribute("aria-controls") : "");
    if (!k) {
      const summary = el.tagName === "DETAILS" ? [...(el.children || [])].find((c) => c.tagName === "SUMMARY") : null;
      const said = summary ? summary.textContent : el.getAttribute?.("aria-label") || (el.textContent || "").slice(0, 80);
      k = el.tagName + "|" + said;
    }
    const n = seen.get(k) || 0;
    seen.set(k, n + 1);
    return [el, k + "#" + n];
  });
}

/**
 * keepUi(root, redraw) redraws root with what the user opened and where the
 * focus was kept: open <details>, a toggle with aria-expanded="true" (clicked
 * open again) and the focused element. Live data (the stream) redraws a
 * screen often; this keeps a reader where they were.
 */
export function keepUi(root, redraw) {
  const before = uiKeys(root);
  const open = new Set(before.filter(([el]) => (el.tagName === "DETAILS" && el.open) || el.getAttribute?.("aria-expanded") === "true").map(([, k]) => k));
  const active = globalThis.document?.activeElement;
  const focused = before.find(([el]) => el === active)?.[1] || null;
  redraw();
  for (const [el, k] of uiKeys(root)) {
    if (open.has(k)) {
      if (el.tagName === "DETAILS") el.open = true;
      else if (el.getAttribute?.("aria-expanded") === "false") el.click?.();
    }
    if (k === focused) el.focus?.();
  }
}
