// What a Klimaat card shows, decided without the page itself: which metric
// is the room temperature, the setpoint and the humidity, what becomes a
// state chip and what a row, the order and icons of the plugin types, and
// the control panel (built on injected command state, so it can be tested
// without app.js). klimaat.js and the dashboard tiles draw from these;
// web/tests/klimaat.test.mjs tests them.
//
// The gateway gives each metric its role (role: on, setpoint, room, demand,
// mode); the page uses that and only guesses by key or label for a metric
// without a role (a type that does not set one).
import { h, fmt, api, ago, onOffSwitch, metricText, metricTone } from "./util.js";
import { hasVanes, VANE_KEYS, AUTO } from "./vaneview.js";

/** A metric's value as text, with its unit. */
export function fmtMetric(m) {
  if (m.kind === "number" && typeof m.value === "number") return metricText(m.value, m.unit);
  const v = m.kind === "bool" ? (m.value ? "ja" : "nee") : m.value;
  return m.unit ? `${v} ${m.unit}` : `${v}`;
}

// ---------- plugin types ----------

/** The order of the known plugin types on the page (what is controlled first); other types follow in the gateway's order, ista (only readings) last. */
export const TYPE_ORDER = ["tado", "homekit", "mhi", "tuya", "homewizard_battery"];
export const TYPE_LAST = "ista";
/** The icon of a plugin type's group (the shared set of icons.js). */
export const TYPE_ICON = { tado: "thermometer", homekit: "thermometer", mhi: "airco", tuya: "power", ista: "bars", homewizard_battery: "bolt" };

/** The rank of a plugin type on the page; types: the gateway's [{type, name}], in its order. */
export function typeRank(type, types = []) {
  const i = TYPE_ORDER.indexOf(type);
  if (i >= 0) return i;
  if (type === TYPE_LAST) return Number.MAX_SAFE_INTEGER;
  const j = types.findIndex((t) => t.type === type);
  return TYPE_ORDER.length + (j < 0 ? types.length : j);
}

// ---------- the state of a device ----------

/**
 * A device's state for the pill on its card and its row in the menu:
 * {tone, text, detail}. tone is the dot (ready, offline, off); never a
 * state the device did not report. detail: the room temperature while
 * online, else when it was last seen (a reading that stopped is offline
 * with the time, so an old state is never shown as current).
 */
export function deviceState(d) {
  const r = d?.reading;
  if (!d?.enabled) return { tone: "off", text: "Uitgeschakeld", detail: "" };
  if (!r) return { tone: "off", text: "Nog geen meting", detail: "" };
  if (r.online) {
    const room = roomMetric(r.metrics || []);
    return { tone: "ready", text: "Online", detail: room && typeof room.value === "number" ? fmtMetric(room) : "" };
  }
  return { tone: "offline", text: "Offline", detail: d.last_seen ? `bijgewerkt ${ago(d.last_seen)}` : "" };
}

// ---------- which metric is what ----------

/** The room temperature the gateway chose for a device (the linked sensor, else its own: plugin.RoomMetric). */
export const ROOM_KEY = "room";
const celsius = (m) => m.kind === "number" && m.unit === "°C";
/** The temperature set. */
export const isSetpointMetric = (m) => (m.role ? m.role === "setpoint" : celsius(m) && (m.key === "target" || m.key === "preset" || /^ingesteld$/i.test(m.label)));
/** The device's own room temperature; never an outdoor one. */
export const isOwnRoomMetric = (m) => (m.role ? m.role === "room" : celsius(m) && !isOutdoor(m) && (m.key === "temp" || m.key === "indoor" || /temperatuur|binnen|kamer/i.test(m.label)));
/** Switched on. */
export const isOnMetric = (m) => (m.role ? m.role === "on" : m.kind === "bool" && /^aan$/i.test(m.label));
/** The relative humidity (no role for it). */
export const isHumidity = (m) => m.kind === "number" && m.unit === "%" && (m.key === "humidity" || /vochtig/i.test(m.label));
/** An outdoor temperature (never a room). */
export const isOutdoor = (m) => /buiten|outdoor/i.test(`${m.key} ${m.label}`);

/** The room temperature: the gateway's choice (key room), else the device's own measurement. */
export function roomMetric(metrics) {
  return metrics.find((m) => m.key === ROOM_KEY && typeof m.value === "number")
    || metrics.find((m) => m.key !== ROOM_KEY && isOwnRoomMetric(m) && !isSetpointMetric(m) && !isOutdoor(m));
}

/** A state as a chip: "Verwarmen", "Aan/uit · Uit", "Compressor · nee", "Verwarming 40 %". */
export function chipText(m) {
  if (isOnMetric(m)) return `Aan/uit · ${m.value ? "Aan" : "Uit"}`;
  if (m.kind === "bool") return `${m.label} · ${m.value ? "ja" : "nee"}`;
  if (m.kind === "number") return `${m.label} ${fmtMetric(m)}`;
  return m.role === "mode" || /^(modus|mode|stand)$/i.test(m.label) ? fmtMetric(m) : `${m.label} · ${fmtMetric(m)}`;
}

/**
 * What a card shows of device view d: the on/off control for its head
 * (onKey) and the setpoint control for its top (setKey); on top the room
 * temperature (roomM, with roomLabel), the setpoint when it cannot be set
 * (setM) and the humidity (humM); the other metrics as chips (states, with
 * a tone) or rows. A value a control shows is not repeated, nor the
 * device's own temperature when it is the room temperature under the name
 * "eigen sensor".
 */
export function cardValues(d) {
  const r = d?.reading;
  const metrics = r?.metrics || [];
  const byKey = new Map(metrics.map((m) => [m.key, m]));
  const list = (d?.controls || []).filter((c) => !c.hidden);
  const onCtl = list.find((c) => c.kind === "switch" && byKey.has(c.metric) && isOnMetric(byKey.get(c.metric)))
    || list.find((c) => c.kind === "switch" && (c.metric === "power" || c.key === "power"));
  const setCtl = list.find((c) => c.kind === "setpoint");
  const used = new Set(list.map((c) => c.metric).filter(Boolean));
  const setM = setCtl ? byKey.get(setCtl.metric) : metrics.find(isSetpointMetric);
  const roomM = roomMetric(metrics);
  const humM = metrics.find(isHumidity);
  for (const m of [setM, roomM, humM]) if (m) used.add(m.key);
  // the vanes and 3D auto are drawn (vaneview.js), not repeated as text
  const vanes = hasVanes(d);
  if (vanes) for (const k of [...VANE_KEYS, AUTO]) used.add(k);
  // the own sensor is the device's measurement under another name: once
  if (roomM?.key === ROOM_KEY) {
    const own = roomMetric(metrics.filter((m) => m.key !== ROOM_KEY));
    if (own && /eigen sensor/i.test(roomM.label)) used.add(own.key);
  }
  const rest = metrics.filter((m) => !used.has(m.key));
  return {
    onKey: onCtl?.key || "",
    setKey: setCtl?.key || "",
    setM: setCtl ? null : setM || null,
    roomM: roomM || null,
    roomLabel: roomM?.key === ROOM_KEY ? roomM.label : "Kamer",
    humM: humM || null,
    vanes,
    chips: rest.filter((m) => metricTone(m)),
    rows: rest.filter((m) => !metricTone(m)),
  };
}

// ---------- controls ----------

/**
 * createControlPanel returns controlPanel(only, opts), built on the command
 * state of app.js (deps: controlStatus, controlBusy, controlNote,
 * applyControl), so a test can give its own.
 *
 * The panel draws the `controls` of a plugin device: a switch, a setpoint
 * with − and +, a select or an action button. only limits it to the control
 * with that key (a dashboard tile); opts.label(c) may give that control
 * another name. draw(d) redraws with the device's latest view. A Klimaat
 * card places some controls elsewhere: opts.slotOf(c) names a slot of
 * opts.slots ("head", "hero") or "" for the panel; with opts.segmented a
 * choice of a few short options is a row of buttons.
 *
 * Nothing is invented: an unknown setpoint shows "–" and cannot be stepped,
 * an unknown choice shows "–" (a list) or nothing pressed (buttons). An
 * offline device's controls are disabled. A redraw that would change
 * nothing is skipped, and the focus stays on the control it was on.
 * opts.omit(c): a control drawn elsewhere (the vanes on a Klimaat card).
 */
export function createControlPanel({ controlStatus, controlBusy, controlNote, applyControl }) {
  return function controlPanel(only, opts = {}) {
    const node = h("div", { class: "plugin-controls", hidden: true });
    // the state of the commands, read out when it changes
    const notesBox = h("div", { class: "plugin-control-notes", "aria-live": "polite" });
    const slots = opts.slots || {};
    const pending = new Map(); // control key -> setpoint being adjusted, not sent yet
    let busy = false;
    let controlMsg = "";
    let d = null;
    let drawn = ""; // what the last drawing showed

    function draw(next) {
      if (next) d = next;
      const list = (d?.controls || []).filter((c) => !c.hidden && (!only || c.key === only) && !opts.omit?.(c));
      // while a command is being sent, its control shows the value it sends
      const status = (c) => controlStatus(`plugin:${d.id}`, c.key);
      const current = (c) => {
        const st = status(c);
        if (controlBusy(st) && st.value != null) return st.value;
        return (d.reading?.metrics || []).find((m) => m.key === c.metric)?.value;
      };
      const slotOf = (c) => (opts.slotOf && slots[opts.slotOf(c)] ? opts.slotOf(c) : "");
      const online = !!d?.reading?.online;
      const key = JSON.stringify([list.map((c) => [c.key, c.label, c.kind, c.options, c.min, c.max, slotOf(c), current(c), controlNote(status(c))]),
        [...pending], busy, controlMsg, online]);
      if (key === drawn) return;
      drawn = key;
      const owners = [node, ...Object.values(slots)];
      const active = globalThis.document?.activeElement;
      const focusKey = active && owners.some((o) => o.contains(active)) ? active.dataset?.ctl : null;
      const placed = {}; // slot -> rows
      const notes = [];
      for (const control of list) {
        const c = { ...control, label: opts.label?.(control) || control.label };
        const note = controlNote(status(c));
        if (note) notes.push(h("div", { class: "small " + (note.error ? "error-text" : "muted") }, list.length > 1 ? `${c.label}: ${note.text}` : note.text));
        const slot = slotOf(c);
        (placed[slot] ||= []).push(row(c, current(c), !!slot, !online));
      }
      if (controlMsg) notes.push(h("div", { class: "small error-text" }, controlMsg));
      for (const [name, el] of Object.entries(slots)) el.replaceChildren(...(placed[name] || []));
      const own = placed[""] || [];
      notesBox.replaceChildren(...notes);
      node.hidden = !own.length && !notes.length;
      node.replaceChildren(...own, notesBox);
      if (focusKey) owners.map((o) => o.querySelector(`[data-ctl="${focusKey.replace(/["\\]/g, "\\$&")}"]`)).find(Boolean)?.focus();
    }

    /** One control; bare (without its label) when it has a place of its own on the card; off: the device is offline. */
    function row(c, cur, bare, off) {
      const label = h("span", { class: "muted" }, c.label);
      const wrap = (...children) => (bare ? h("div", { class: "plugin-control bare" }, ...children) : h("div", { class: "plugin-control" }, label, ...children));
      const disabled = busy || off;
      if (c.kind === "switch") {
        // the same switch as a socket on the dashboard; a state the device
        // did not report is "–", never "Uit", and cannot be switched
        const known = typeof cur === "boolean";
        const sw = onOffSwitch(c.label, (on) => send(c, on));
        sw.set(cur === true, { disabled: disabled || !known, label: known ? undefined : "–" });
        sw.input.dataset.ctl = `${c.key}:switch`;
        return wrap(sw.node);
      }
      if (c.kind === "setpoint") {
        // the value set, or the one being chosen; never one the device did not report
        const v = pending.has(c.key) ? pending.get(c.key) : typeof cur === "number" ? cur : null;
        const step = (dir) => {
          const next = Math.min(c.max, Math.max(c.min, Math.round((v + dir * c.step) / c.step) * c.step));
          pending.set(c.key, next);
          draw();
        };
        const changed = v != null && pending.has(c.key) && pending.get(c.key) !== cur;
        return wrap(h("span", { class: "plugin-setpoint" },
          h("button", { class: "btn-ghost", type: "button", "data-ctl": `${c.key}:down`, "aria-label": c.label + " lager", disabled: disabled || v == null || v <= c.min, onclick: () => step(-1) }, "−"),
          h("span", { class: "plugin-setpoint-value" }, v == null ? "–" : `${fmt.n1(v)}${c.unit ? " " + c.unit : ""}`),
          h("button", { class: "btn-ghost", type: "button", "data-ctl": `${c.key}:up`, "aria-label": c.label + " hoger", disabled: disabled || v == null || v >= c.max, onclick: () => step(1) }, "+"),
          changed ? h("button", { class: "btn", type: "button", "data-ctl": `${c.key}:set`, disabled, onclick: () => send(c, v) }, "Instellen") : null));
      }
      if (c.kind === "select") {
        const options = c.options || [];
        const chosen = (o) => cur != null && (o.value === cur || o.label === cur);
        const known = options.some(chosen);
        // a few short options: buttons, the chosen one pressed (none when unknown)
        if (opts.segmented && options.length > 1 && options.length <= 4 && options.reduce((n, o) => n + o.label.length, 0) <= 36) {
          return wrap(h("div", { class: "segmented", role: "group", "aria-label": c.label },
            ...options.map((o) => h("button", { type: "button", "data-ctl": `${c.key}:${o.value}`, "aria-pressed": String(chosen(o)), disabled,
              onclick: () => { if (!chosen(o)) send(c, o.value); } }, o.label))));
        }
        const sel = h("select", { class: "select", "aria-label": c.label, "data-ctl": `${c.key}:select`, disabled },
          ...(known ? [] : [h("option", { value: "", selected: true, disabled: true }, "–")]),
          ...options.map((o) => h("option", { value: o.value, selected: chosen(o) }, o.label)));
        sel.addEventListener("change", () => { if (sel.value) send(c, sel.value); });
        return wrap(sel);
      }
      return h("div", { class: "plugin-control" }, h("span"),
        h("button", { class: "btn-ghost", type: "button", "data-ctl": `${c.key}:action`, disabled,
          onclick: () => { if (!c.confirm || confirm(c.confirm)) send(c, null); } }, c.label));
    }

    async function send(c, value) {
      busy = true;
      controlMsg = "";
      draw();
      try {
        await sendControl(d.id, c.key, value, applyControl);
        pending.delete(c.key);
      } catch (e) {
        controlMsg = e.message;
      } finally {
        busy = false;
        draw();
      }
    }

    return { node, draw };
  };
}

/**
 * Sends a value to a plugin device's control, the one way every control
 * (panel, vane view) goes: the gateway sends it in the background, checks
 * that the device took it and tries again; its first status is applied at
 * once (applyControl), the rest arrive as "control" events.
 */
export async function sendControl(id, key, value, applyControl) {
  const st = await api("POST", `/api/plugins/devices/${encodeURIComponent(id)}/control`, { key, value });
  if (st) applyControl(st);
}
