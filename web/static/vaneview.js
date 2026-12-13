// The vane view (#189): the vanes of an air conditioner as drawings instead
// of text, one shared component for the Klimaat card and the dashboard tiles.
// The vertical vane (metric swing_ud) is drawn from the side, the horizontal
// one (swing_lr) from above, with the air it blows; a swinging vane moves
// between its outer positions (only the range is shown when the user asked
// for reduced motion). 3D auto (entrust) is shown above them; while it is
// on the unit steers the air itself, so the drawing shades the whole range
// as "auto" instead of a fixed vane, with the last reported position apart.
// Offline or without a reading the view says the state is the last known
// one (with its age) or unknown.
//
// The view is driven by the metric keys, not by a plugin: a value is the
// option value of the control on it (Metric.choice, else the option whose
// label the metric shows). By convention 0 is swinging and 1.. are fixed
// positions, top to bottom and left to right; with 7 positions sideways, 6
// is wide and 7 narrow. A value that is missing or not one of these is
// "onbekend", never a position.
//
// Sideways the unit has two louver groups, a left and a right one, and one
// value sets both (LOUVERS): the MHI SRK manual (flap and louver control,
// the remote's left/right cycle) draws 1 both left, 2 left and centre, 3
// both centre, 4 centre and right, 5 both right, 6 wide (outwards) and 7
// spot (both inwards). Left and right are as seen standing in front of the
// unit, facing it: the manual draws the unit from the front, and its "right
// end installation" (the unit at the right end of the wall) aims the air to
// the left, into the room. The top view keeps that: the wall is at the top,
// the viewer stands below it, so left on screen is left for the user. The
// angles are indicative, not measured.
//
// When the device carries the control (control allowed), the up/down
// positions in the drawing can be chosen with the mouse or keyboard (arrows
// move, Enter or space chooses), swinging is a button below it; sideways
// every choice is a pictogram button that shows both groups and their air
// (one value per choice: the groups are never set apart). A choice
// goes the same way as every other control (deps.send): while the gateway
// sends it, the drawing shows the chosen position dashed beside the solid
// reported one ("gevraagd: …") with the command's state below; only the
// device's next reading moves the solid vane. With 3D auto on every position
// can be chosen (also the one last reported: choosing it ends 3D auto);
// otherwise the position held is not sent again. Without the control, or
// with opts.readOnly, it only shows what the device reported, never a
// requested value.
import { h, ago, onOffSwitch, toneChip } from "./util.js";

export const UD = "swing_ud";
export const LR = "swing_lr";
export const AUTO = "entrust";
export const VANE_KEYS = [UD, LR];
/** Whether control (or metric) c is one the vane view shows: a vane or 3D auto. */
export const isVaneControl = (c) => [...VANE_KEYS, AUTO].includes(c.metric || c.key);
const SVG = "http://www.w3.org/2000/svg";
// the fixed positions without options to count (control not allowed)
const DEFAULT_COUNT = { [UD]: 4, [LR]: 7 };
const DEFAULT_LABEL = { [UD]: "Flap boven/onder", [LR]: "Flap links/rechts", [AUTO]: "3D auto" };
export const UNKNOWN = "onbekend";

const metricOf = (d, key) => (d?.reading?.metrics || []).find((m) => m.key === key);
const controlOf = (d, key) => (d?.controls || []).find((c) => !c.hidden && (c.metric || c.key) === key);

/** Whether device view d has vanes to draw: a vane metric or a vane control. */
export function hasVanes(d) {
  return VANE_KEYS.some((k) => metricOf(d, k) || controlOf(d, k));
}

/** The option value a vane metric shows (Metric.choice, else by its options), or null when unknown. */
export function vaneCode(m, options = []) {
  if (!m || m.value == null) return null;
  if (m.choice != null && m.choice !== "") return String(m.choice);
  const o = options.find((x) => String(x.value) === String(m.value) || x.label === m.value);
  return o ? String(o.value) : null;
}

// the indicative angle of a louver group per direction, sideways from straight into the room (negative: left)
const GROUP_ANGLE = { left: -45, center: 0, right: 45 };
const INWARD = 25;
/** The two louver groups (left, right) per fixed sideways position of 7: direction of each. */
export const LOUVERS = {
  1: ["left", "left"], 2: ["left", "center"], 3: ["center", "center"], 4: ["center", "right"],
  5: ["right", "right"], 6: ["left", "right"], 7: ["in", "in"],
};
const group = (dir, i) => ({ dir, angle: dir === "in" ? (i === 0 ? INWARD : -INWARD) : GROUP_ANGLE[dir] });
const dirOf = (angle) => (angle < 0 ? "left" : angle > 0 ? "right" : "center");

const spread = (i, n, a, b) => (n <= 1 ? (a + b) / 2 : a + ((i - 1) * (b - a)) / (n - 1));

/**
 * What position pos of vane key looks like, of count fixed positions:
 * {kind: "swing", from, to}; up/down {kind: "angle", angle}; sideways
 * {kind: "louvers", groups: [left, right]}, each group {dir, angle} with dir
 * "left", "center", "right" or "in" (narrow: towards the other group), and
 * name "wide" or "narrow" for 6 and 7 of 7; or null for a position that
 * does not exist. Angles in degrees: up/down below the horizontal (10 high
 * to 75 low), sideways from straight into the room (negative to the left,
 * as seen facing the unit). Sideways with another count than 7 the fixed
 * positions turn both groups alike, left to right.
 */
export function vaneShape(key, pos, count = DEFAULT_COUNT[key]) {
  if (!Number.isInteger(pos) || pos < 0 || pos > count) return null;
  const sideways = key === LR;
  const [a, b] = sideways ? [-50, 50] : [10, 75];
  if (pos === 0) return { kind: "swing", from: a, to: b };
  if (!sideways) return { kind: "angle", angle: spread(pos, count, a, b) };
  if (count === 7) {
    const name = pos === 6 ? "wide" : pos === 7 ? "narrow" : undefined;
    return { kind: "louvers", groups: LOUVERS[pos].map(group), ...(name ? { name } : {}) };
  }
  const angle = spread(pos, count, -GROUP_ANGLE.right, GROUP_ANGLE.right);
  return { kind: "louvers", groups: [0, 1].map(() => ({ dir: dirOf(angle), angle })) };
}

const DIR_TEXT = { left: "links", center: "recht vooruit", right: "rechts", in: "naar het midden" };
/** What the two louver groups of shape sh do, in words ("linkergroep recht vooruit, rechtergroep rechts"), or "" for another shape. */
export function louverText(sh) {
  if (sh?.kind !== "louvers") return "";
  const [l, r] = sh.groups.map((g) => DIR_TEXT[g.dir]);
  return l === r ? `beide groepen ${l}` : `linkergroep ${l}, rechtergroep ${r}`;
}

/**
 * The vanes of device view d as the view draws them. Every vane has what the
 * device last reported (code, shape, text: the confirmed state) and, apart
 * from it, what was asked and is still being sent (requested: {code, shape,
 * text}, or null), so the two are never mixed up. status(control) gives a
 * control's command status and busy(st) whether it is still being sent; a
 * read-only view passes none, so it shows only what the device reported.
 * With 3D auto on (as reported) a vane is auto: the unit chooses the airflow
 * itself, and its reported position is only the last one it gave (text).
 * Returns {vanes: [{key, label, control, options, count, code, shape, text,
 * requested, auto}], auto: {label, control, on (null: unknown), requested
 * (null or the value being sent)} or null}.
 */
export function vaneModel(d, { status = () => null, busy = () => false } = {}) {
  const sending = (c) => {
    const st = c ? status(c) : null;
    return st && busy(st) && st.value != null ? st : null;
  };
  const am = metricOf(d, AUTO);
  const ac = controlOf(d, AUTO) || null;
  const autoOn = typeof am?.value === "boolean" ? am.value : null;
  const vanes = VANE_KEYS.filter((k) => metricOf(d, k) || controlOf(d, k)).map((key) => {
    const m = metricOf(d, key);
    const control = controlOf(d, key) || null;
    const options = control?.options || [];
    const count = options.length > 1 ? options.length - 1 : DEFAULT_COUNT[key];
    const place = (code) => (code != null && /^\d+$/.test(code) ? vaneShape(key, Number(code), count) : null);
    const labelOf = (code) => options.find((o) => String(o.value) === code)?.label;
    const code = vaneCode(m, options);
    const shape = place(code);
    // the option's label, else what the device reports; never a guess
    const text = !shape ? UNKNOWN : labelOf(code) || String(m.value);
    const st = sending(control);
    const rc = st ? String(st.value) : null;
    const requested = st ? { code: rc, shape: place(rc), text: labelOf(rc) || rc } : null;
    return { key, label: m?.label || control?.label || DEFAULT_LABEL[key], control, options, count, code: shape ? code : null, shape, text, requested, auto: autoOn === true };
  });
  let auto = null;
  if (vanes.length && (am || ac)) {
    const st = sending(ac);
    auto = { label: am?.label || ac?.label || DEFAULT_LABEL[AUTO], control: ac, on: autoOn, requested: st ? !!st.value : null };
  }
  return { vanes, auto };
}

/**
 * Whether position code of vane v can be chosen: not the one it holds
 * already, unless 3D auto steers it and code is a fixed position (choosing
 * one ends 3D auto; swinging does not, so it follows the normal rule).
 */
export function selectable(v, code) {
  return (v.auto && String(code) !== "0") || String(code) !== v.code;
}

/**
 * How current the drawing is: null while the device is online, else a text
 * that says the state shown is the last known one and how old it is (a
 * reading that stopped is offline: the gateway marks it so), or that there
 * is no reading yet.
 */
export function vaneFreshness(d) {
  if (!d?.reading) return "Nog geen meting: de flapstand is onbekend.";
  if (d.reading.online) return null;
  return `Offline: laatst bekende flapstand${d.last_seen ? `, bijgewerkt ${ago(d.last_seen)}` : ""}.`;
}

/** The text a screen reader hears for a vane: "Flap boven/onder: Hoog", "…: automatisch (3D auto), laatst gemeld Hoog", "…: Hoog, gevraagd Laag"; sideways with what each louver group does. */
export function vaneSpeech(v, stale = false) {
  const groups = louverText(v.shape);
  const now = v.auto ? `automatisch (3D auto)${v.shape ? `, laatst gemeld ${v.text}` : ""}` : `${v.text}${groups ? ` (${groups})` : ""}`;
  return `${v.label}: ${now}${stale ? " (laatst bekend)" : ""}${v.requested ? `, gevraagd ${v.requested.text}` : ""}`;
}

// ---------- drawing ----------

function s(tag, attrs = {}, ...children) {
  const node = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(attrs)) if (v != null && v !== false) node.setAttribute(k, String(v));
  for (const c of children.flat()) if (c) node.appendChild(c);
  return node;
}
const rad = (deg) => (deg * Math.PI) / 180;
const r1 = (n) => Math.round(n * 10) / 10;

// side view: wall on the left, the unit against it, the vane at its outlet
const SIDE = { w: 160, h: 112, px: 74, py: 42, vane: 28, air: 68, dot: 46 };
const sidePoint = (deg, len) => [r1(SIDE.px + len * Math.cos(rad(deg))), r1(SIDE.py + len * Math.sin(rad(deg)))];
// top view: wall at the top, the unit below it, the left and right louver
// group at its front (left on screen is left for someone facing the unit);
// ICON is the same view as a pictogram on a choice button
const TOP = { w: 160, h: 108, cx: 80, py: 30, pivots: [62, 98], vane: 22, air: 70, narrowAir: 44 };
const ICON = { w: 44, h: 34, cx: 22, py: 9, pivots: [15, 29], vane: 7, air: 21, narrowAir: 14 };
const topPoint = (G, x, deg, len) => [r1(x + len * Math.sin(rad(deg))), r1(G.py + len * Math.cos(rad(deg)))];

const line = ([x1, y1], [x2, y2], cls) => s("line", { x1, y1, x2, y2, class: cls });
// the range a vane covers, from angle a to b; clockwise: the arc's direction on screen
const wedge = (o, a, b, len, point, clockwise, cls = "vane-range") => {
  const [x1, y1] = point(a, len);
  const [x2, y2] = point(b, len);
  return s("path", { class: cls, d: `M${o[0]} ${o[1]} L${x1} ${y1} A${len} ${len} 0 0 ${clockwise ? 1 : 0} ${x2} ${y2} Z` });
};
// a moving vane: CSS turns it between the two angles (app.css .vane-sweep)
const sweep = (origin, a, b, child, sign = 1) => {
  const g = s("g", { class: "vane-sweep" }, child);
  g.style.setProperty("--vane-from", `${sign * a}deg`);
  g.style.setProperty("--vane-to", `${sign * b}deg`);
  g.style.setProperty("transform-origin", `${origin[0]}px ${origin[1]}px`);
  return g;
};

/**
 * The parts that draw shape sh of a vane (side or top view) in class cls;
 * air: with the airflow. Top view in geometry G (TOP, or ICON for a
 * pictogram: still, so a swinging pictogram does not move).
 */
function shapeParts(side, sh, cls, air, G = TOP, still = false) {
  if (!sh) return [];
  if (side) {
    const o = [SIDE.px, SIDE.py];
    if (sh.kind === "angle") return [air ? line(o, sidePoint(sh.angle, SIDE.air), "vane-air") : null, line(o, sidePoint(sh.angle, SIDE.vane), cls)];
    // drawn along 0° and turned by the animation (from/to below the horizontal)
    if (sh.kind === "swing") return [air ? wedge(o, sh.from, sh.to, SIDE.air, sidePoint, true) : null, sweep(o, sh.from, sh.to, line(o, [SIDE.px + SIDE.vane, SIDE.py], cls))];
    return [];
  }
  const blade = (x, deg) => line([x, G.py], topPoint(G, x, deg, G.vane), cls);
  const flow = (x, deg, len) => (air ? line([x, G.py], topPoint(G, x, deg, len), "vane-air") : null);
  // each louver group with its own blade and its own air (narrow: the two streams meet in front of the unit)
  if (sh.kind === "louvers") {
    const len = sh.name === "narrow" ? G.narrowAir : G.air;
    return sh.groups.flatMap((g, i) => [flow(G.pivots[i], g.angle, len), blade(G.pivots[i], g.angle)]);
  }
  if (sh.kind !== "swing") return [];
  // sideways the angle turns the other way round: negative is to the left
  const range = air ? wedge([G.cx, G.py], sh.from, sh.to, G.air, (deg, len) => topPoint(G, G.cx, deg, len), false) : null;
  if (still) return [range, ...G.pivots.map((x) => blade(x, 0))];
  return [range, ...G.pivots.map((x) => sweep([x, G.py], sh.from, sh.to, line([x, G.py], [x, G.py + G.vane], cls), -1))];
}

/** The pictogram of sideways shape sh: the unit from above with both louver groups and their air (decorative: the button says it). */
function louverIcon(sh) {
  return s("svg", { viewBox: `0 0 ${ICON.w} ${ICON.h}`, class: "vane-icon", focusable: "false", "aria-hidden": "true" },
    s("rect", { x: 4, y: 1, width: 36, height: ICON.py - 1, rx: 2.5, class: "vane-unit" }),
    ...shapeParts(false, sh, "vane-blade", true, ICON, true).filter(Boolean));
}

/**
 * The drawing of vane v: the unit, the vane(s) as last reported with their
 * air, a requested position dashed beside it, and the targets: the fixed
 * positions to choose ([{code, label, at, checked}]). With 3D auto the unit
 * steers the air itself: its whole range is shaded with "auto" and no fixed
 * vane is drawn as the airflow.
 */
function drawing(v, targets) {
  const side = v.key !== LR;
  const parts = side
    ? [line([6, 0], [6, SIDE.h], "vane-wall"), s("rect", { x: 6, y: 8, width: 72, height: 34, rx: 8, class: "vane-unit" })]
    : [line([0, 6], [TOP.w, 6], "vane-wall"), s("rect", { x: 30, y: 6, width: 100, height: 24, rx: 6, class: "vane-unit" })];
  const full = vaneShape(v.key, 0, v.count);
  const label = (text, cls, at) => {
    const [x, y] = at || (side ? [SIDE.px + 18, SIDE.py + 26] : [TOP.cx, TOP.py + 36]);
    return s("text", { x, y, class: cls, "text-anchor": "middle" }, document.createTextNode(text));
  };
  if (v.auto) {
    parts.push(side ? wedge([SIDE.px, SIDE.py], full.from, full.to, SIDE.air, sidePoint, true, "vane-range vane-auto-range")
      : wedge([TOP.cx, TOP.py], full.from, full.to, TOP.air, (deg, len) => topPoint(TOP, TOP.cx, deg, len), false, "vane-range vane-auto-range"),
    // beside the wall below the unit (side), clear of the targets
    label("auto", "vane-auto-text", side ? [42, SIDE.h - 12] : null));
  } else if (v.shape) {
    parts.push(...shapeParts(side, v.shape, "vane-blade", true));
  } else {
    parts.push(label("?", "vane-unknown"));
  }
  // with 3D auto the reported position is not drawn, so a request for it is
  if (v.requested?.shape && (v.auto || v.requested.code !== v.code)) parts.push(...shapeParts(side, v.requested.shape, "vane-blade pending", false));
  for (const t of targets) {
    const [x, y] = t.at;
    parts.push(s("g", { class: "vane-target", role: "radio", "aria-checked": String(t.checked), "aria-label": t.label, tabindex: t.tab ? "0" : "-1", "data-ctl": `${v.key}:${t.code}`, "aria-disabled": t.disabled ? "true" : null },
      s("circle", { cx: x, cy: y, r: 13, class: "vane-hit" }),
      s("circle", { cx: x, cy: y, r: 5.5, class: `vane-dot${t.requested ? " requested" : ""}` })));
  }
  return s("svg", { viewBox: `0 0 ${side ? SIDE.w : TOP.w} ${side ? SIDE.h : TOP.h}`, class: "vane-svg", focusable: "false" }, ...parts.filter(Boolean));
}

/** Where the target of an up/down position sits in its drawing. */
const targetAt = (angle) => sidePoint(angle, SIDE.dot);

/**
 * createVaneView returns vaneView(opts), built on the command state of
 * app.js (deps: controlStatus, controlBusy, controlNote) and send(deviceId,
 * key, value), the shared way a control is sent, so a test can give its
 * own. vaneView(opts) returns {node, draw(d)}; node is hidden while the
 * device has no vanes. opts.readOnly: never choose, and show only what the
 * device reported (no commands: a status tile). opts.freshness false: leave
 * out the offline/no-reading notice (the Klimaat card says it already). A redraw that would change
 * nothing is skipped, and the focus stays on the position it was on.
 *
 * Sideways the choices are pictogram buttons (louverIcon, drawn by the
 * same shapeParts as the drawing), so a pictogram always shows the groups
 * the drawing will show for it.
 *
 * A command being sent for a vane or 3D auto blocks all of them, one
 * command per unit at a time (a requested position is shown dashed with its
 * state below; only the device's next reading moves the solid vane), as
 * does an offline device; blocked controls stay
 * focusable (aria-disabled) and ignore clicks.
 */
export function createVaneView({ controlStatus, controlBusy, controlNote, send }) {
  return function vaneView(opts = {}) {
    const node = h("div", { class: "vane-view", hidden: true });
    const notes = h("div", { class: "plugin-control-notes", "aria-live": "polite" });
    let d = null;
    let busy = false; // a choice is being handed to the gateway
    let msg = "";
    let drawn = "";

    const status = (c) => controlStatus(`plugin:${d.id}`, c.key);
    function draw(next) {
      if (next) d = next;
      const model = vaneModel(d, opts.readOnly ? {} : { status, busy: controlBusy });
      const online = !!d?.reading?.online;
      const fresh = vaneFreshness(d);
      const can = (c) => !!c && !opts.readOnly;
      const off = busy || !online;
      const noteOf = (c) => (c && !opts.readOnly ? controlNote(status(c)) : null);
      const key = JSON.stringify([model, online, fresh, busy, msg, opts.readOnly,
        [...model.vanes.map((v) => v.control), model.auto?.control].map(noteOf)]);
      if (key === drawn) return;
      drawn = key;
      node.hidden = !model.vanes.length;
      const active = globalThis.document?.activeElement;
      const focusKey = active && node.contains(active) ? active.dataset?.ctl || active.getAttribute?.("data-ctl") : null;
      const out = [];
      if (fresh && opts.freshness !== false) out.push(h("p", { class: "vane-fresh", role: "status" }, fresh));
      // one command per unit at a time: a vane or 3D auto being sent blocks all of them
      const sending = model.vanes.some((v) => v.requested) || model.auto?.requested != null;

      if (model.auto) {
        const a = model.auto;
        const blocked = off || sending;
        if (can(a.control)) {
          // the same switch as every other on/off control; unknown is "–", never "Uit".
          // Blocked: aria-disabled, not disabled, so a focused switch keeps its focus.
          const sw = onOffSwitch(a.label, (on) => { if (blocked) { sw.input.checked = a.on === true; return; } choose(a.control, on); });
          sw.set(a.on === true, { disabled: a.on == null, label: a.on == null ? "–" : undefined });
          if (blocked) sw.input.setAttribute("aria-disabled", "true");
          sw.input.dataset.ctl = `${AUTO}:switch`;
          out.push(h("div", { class: "vane-auto" }, h("span", { class: "vane-auto-label" }, a.label), sw.node));
        } else {
          out.push(h("div", { class: "vane-auto" }, toneChip(`${a.label} · ${a.on == null ? UNKNOWN : a.on ? "aan" : "uit"}`, a.on == null ? "" : a.on ? "on" : "off")));
        }
        if (a.on) out.push(h("p", { class: "vane-hint muted small" }, can(a.control) ? "De airco richt de luchtstroom nu zelf; een vaste stand kiezen zet 3D auto uit." : "De airco richt de luchtstroom nu zelf."));
      }

      const figures = model.vanes.map((v) => {
        const choosing = can(v.control);
        const blocked = off || sending;
        const shapes = choosing ? v.options.map((o) => ({ o, sh: /^\d+$/.test(String(o.value)) ? vaneShape(v.key, Number(o.value), v.count) : null })) : [];
        // up/down: the angles are targets in the drawing; sideways every choice is a pictogram
        const angled = shapes.filter((x) => x.sh?.kind === "angle");
        // with 3D auto nothing is held: every position can be chosen (and ends 3D auto)
        const checkedAt = v.auto ? -1 : angled.findIndex((x) => String(x.o.value) === v.code);
        const targets = angled.map((x, i) => ({
          code: String(x.o.value), label: x.o.label, at: targetAt(x.sh.angle), checked: i === checkedAt,
          tab: checkedAt < 0 ? i === 0 : i === checkedAt, disabled: blocked, requested: v.requested?.code === String(x.o.value),
        }));
        const svg = drawing(v, targets);
        if (choosing && targets.length) {
          svg.setAttribute("role", "radiogroup");
          svg.setAttribute("aria-label", `${vaneSpeech(v, !online)}. Kies een stand`);
          if (blocked) svg.setAttribute("aria-disabled", "true");
          wire(svg, v);
        } else {
          svg.setAttribute("role", "img");
          svg.setAttribute("aria-label", vaneSpeech(v, !online));
        }
        const pressed = (o) => String(!v.auto && String(o.value) === v.code);
        const onPick = (o) => () => { if (!blocked && selectable(v, o.value)) choose(v.control, String(o.value)); };
        const specials = shapes.filter((x) => x.sh?.kind === "swing");
        const picks = shapes.filter((x) => x.sh?.kind === "louvers");
        let buttons = null;
        if (picks.length) {
          // the fixed positions in the remote's order (left to right, wide, narrow), swinging last
          buttons = h("div", { class: "vane-picks", role: "group", "aria-label": `${v.label}: kies een stand` },
            ...[...picks, ...specials].map(({ o, sh }) => {
              const groups = louverText(sh);
              return h("button", { type: "button", class: `vane-pick${v.requested?.code === String(o.value) ? " requested" : ""}`, "data-ctl": `${v.key}:${o.value}`,
                "aria-pressed": pressed(o), "aria-disabled": blocked ? "true" : null, "aria-label": groups ? `${o.label}: ${groups}` : o.label, title: o.label, onclick: onPick(o) },
              louverIcon(sh), h("span", { class: "vane-pick-label" }, String(o.label).replace(/\s*\(.*\)$/, "")));
            }));
        } else if (specials.length) {
          buttons = h("div", { class: "segmented vane-modes", role: "group", "aria-label": v.label },
            ...specials.map(({ o }) => h("button", { type: "button", "data-ctl": `${v.key}:${o.value}`, "aria-pressed": pressed(o), "aria-disabled": blocked ? "true" : null, onclick: onPick(o) }, o.label)));
        }
        // the caption: what the device reported (with 3D auto: automatic, the last fixed position apart), and what was asked
        const value = v.auto ? "Automatisch" : v.text;
        return h("figure", { class: `vane${v.shape || v.auto ? "" : " unknown"}${v.auto ? " auto" : ""}`, "data-vane": v.key },
          h("figcaption", { class: "vane-caption" }, h("span", { class: "vane-name" }, v.label),
            h("span", { class: "vane-value" }, value)),
          v.auto && v.shape ? h("div", { class: "vane-last muted small" }, `laatst gemeld: ${v.text}`) : null,
          v.requested ? h("div", { class: "vane-requested small" }, `gevraagd: ${v.requested.text}`) : null,
          svg,
          v.key === LR ? h("div", { class: "vane-hint muted small" }, "Van bovenaf; links en rechts zoals je voor de airco staat.") : null,
          buttons);
      });
      out.push(h("div", { class: "vane-figures" }, ...figures));

      const lines = [...model.vanes.map((v) => [v.label, noteOf(v.control)]), [model.auto?.label, noteOf(model.auto?.control)]]
        .filter(([, n]) => n).map(([label, n]) => h("div", { class: "small " + (n.error ? "error-text" : "muted") }, `${label}: ${n.text}`));
      if (msg) lines.push(h("div", { class: "small error-text" }, msg));
      notes.replaceChildren(...lines);
      out.push(notes);
      node.replaceChildren(...out);
      node.dataset.online = String(online);
      if (focusKey) node.querySelector(`[data-ctl="${focusKey.replace(/["\\]/g, "\\$&")}"]`)?.focus();
    }

    // keyboard on the targets of one drawing: arrows move, Enter or space chooses
    function wire(svg, v) {
      const targets = () => [...svg.querySelectorAll(".vane-target")];
      const pick = (t) => {
        const code = t.dataset.ctl.slice(v.key.length + 1);
        if (t.getAttribute("aria-disabled") === "true" || !selectable(v, code)) return;
        choose(v.control, code);
      };
      svg.addEventListener("click", (e) => { const t = e.target.closest?.(".vane-target"); if (t) pick(t); });
      svg.addEventListener("keydown", (e) => {
        const list = targets();
        const i = list.indexOf(e.target.closest?.(".vane-target"));
        if (i < 0) return;
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); pick(list[i]); return; }
        const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
        if (!step) return;
        e.preventDefault();
        const next = list[(i + step + list.length) % list.length];
        for (const t of list) t.setAttribute("tabindex", t === next ? "0" : "-1");
        next.focus();
      });
    }

    async function choose(c, value) {
      if (busy || !c) return;
      busy = true;
      msg = "";
      draw();
      try {
        await send(d.id, c.key, value);
      } catch (e) {
        msg = e.message;
      } finally {
        busy = false;
        draw();
      }
    }

    return { node, draw };
  };
}

/**
 * What a dashboard item shows of the vanes (show_vanes, an addition to the
 * item, off by default): vanes: whether to draw them; readOnly: a status
 * item only shows them; omit(c): the vane controls the drawing shows, left
 * out of the item's own controls so they are never there twice. Its own
 * status or control stays (an item without one shows only the vanes).
 */
export function tileVanes(it) {
  const vanes = !!it?.show_vanes && !it.rule && (it.type === "status" || it.type === "control");
  const omit = (c) => vanes && isVaneControl(c);
  return {
    vanes,
    readOnly: it?.type === "status",
    omit,
    /** The controls of device d the editor offers for the item: not hidden, not left to the drawing. */
    controls: (d) => (d?.controls || []).filter((c) => !c.hidden && !omit(c)),
    /**
     * Whether a control item says that control is off (or gone) on device
     * d: its own control is missing, or it draws the vanes and d carries no
     * vane control (control not allowed: the drawing only shows).
     */
    controlOff: (d) => {
      if (it?.type !== "control" || it.rule || !d) return false;
      const cs = (d.controls || []).filter((c) => !c.hidden);
      const own = !!it.control && !omit({ key: it.control });
      return (own && !cs.some((c) => c.key === it.control)) || (vanes && !cs.some(isVaneControl));
    },
  };
}

// the vane control an item had when the user turned its vanes on, per item
// (one edit session: the editor's draft), so turning them off again brings it back
const vaneControlBefore = new WeakMap();

/**
 * Turn the vanes of tile item it on or off (the editor's checkbox). On: a
 * vane control chosen for a control item is left to the drawing (and
 * remembered); off again: that control comes back, so nothing is lost.
 */
export function setTileVanes(it, on) {
  it.show_vanes = !!on;
  if (on && it.type === "control" && tileVanes(it).omit({ key: it.control })) {
    vaneControlBefore.set(it, it.control);
    it.control = "";
  } else if (!on && vaneControlBefore.has(it)) {
    if (!it.control) it.control = vaneControlBefore.get(it);
    vaneControlBefore.delete(it);
  }
  return it;
}

/**
 * The user chose another device (id, its view d) or a manual action (rule)
 * for tile item it: what was chosen for the old one goes, and so do the
 * vanes when the new choice has none, so the item needs its status or
 * control again. Only on a deliberate choice: an item that is loaded keeps
 * its vanes while its air conditioner is offline or has no readings yet.
 */
export function retargetTileItem(it, { id = "", d = null, rule = null } = {}) {
  vaneControlBefore.delete(it);
  if (rule != null) {
    it.rule = rule;
    it.device = "";
  } else {
    delete it.rule;
    it.device = id;
  }
  if (it.type === "control") it.control = "";
  if (it.type === "status") { it.metric = ""; it.metric2 = ""; }
  if (rule != null || !hasVanes(d)) delete it.show_vanes;
  return it;
}

/** Whether tile item it shows nothing yet: a status without metric or a control without control or action, both without the vanes. */
export function tileItemEmpty(it) {
  const vanes = tileVanes(it).vanes;
  if (it.type === "status") return !it.metric && !vanes;
  if (it.type === "control") return !it.rule && !it.control && !vanes;
  return false;
}
