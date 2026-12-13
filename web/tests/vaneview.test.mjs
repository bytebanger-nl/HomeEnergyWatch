// Tests for the vane view (#189): how a vane value is read (its choice, else
// by its options), what each position looks like, that an unknown value is
// "onbekend" and never a position, that a choice is sent through the shared
// control path and shown pending until the device confirms it, and that a
// card does not repeat the vanes as text. Also the state of a device in the
// Klimaat menu and the shared side-menu rows.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const V = await import("../static/vaneview.js");
const K = await import("../static/klimaatview.js");
const N = await import("../static/sidenav.js");

const opts = (...labels) => labels.map((label, i) => ({ value: String(i), label }));
const UD_OPTS = opts("Zwaaien", "Hoogst", "Hoog", "Laag", "Laagst");
const LR_OPTS = opts("Zwaaien", "Links", "Links-midden", "Midden", "Rechts-midden", "Rechts", "Breed (links en rechts)", "Smal (naar het midden)");
const text = (key, label, value, choice) => ({ key, label, kind: "text", value, ...(choice != null ? { choice } : {}) });
const aircon = ({ ud = text("swing_ud", "Flap boven/onder", "Hoog", "2"), lr = text("swing_lr", "Flap links/rechts", "Zwaaien", "0"), entrust = false, controls = true, online = true } = {}) => ({
  id: "d1", enabled: true, plugin_type: "mhi",
  reading: { online, metrics: [
    { key: "power", label: "Aan", kind: "bool", value: true, role: "on" },
    { key: "fan", label: "Ventilator", kind: "text", value: "Stil" },
    ...(ud ? [ud] : []), ...(lr ? [lr] : []),
    ...(entrust == null ? [] : [{ key: "entrust", label: "3D auto", kind: "bool", value: entrust }]),
    { key: "compressor", label: "Compressor", kind: "bool", value: false }] },
  controls: controls ? [
    { key: "power", label: "Aan", kind: "switch", metric: "power" },
    { key: "swing_ud", label: "Flap boven/onder", kind: "select", metric: "swing_ud", options: UD_OPTS },
    { key: "swing_lr", label: "Flap links/rechts", kind: "select", metric: "swing_lr", options: LR_OPTS },
    { key: "entrust", label: "3D auto", kind: "switch", metric: "entrust" }] : undefined,
});

test("a vane value: its choice first, else the option it shows; unknown is null", () => {
  assert.equal(V.vaneCode(text("swing_ud", "", "Hoog", "2"), []), "2");
  assert.equal(V.vaneCode(text("swing_ud", "", "Laag"), UD_OPTS), "3");
  assert.equal(V.vaneCode(text("swing_ud", "", "7"), UD_OPTS), null); // not one of the options
  assert.equal(V.vaneCode(text("swing_ud", "", "Laag"), []), null); // no choice and no options to place it
  assert.equal(V.vaneCode(undefined, UD_OPTS), null);
});

test("positions: swinging, angles top to bottom and left to right, wide and narrow; others do not exist", () => {
  assert.equal(V.vaneShape("swing_ud", 0).kind, "swing");
  const ud = [1, 2, 3, 4].map((p) => V.vaneShape("swing_ud", p).angle);
  assert.deepEqual([...ud].sort((a, b) => a - b), ud); // higher first
  assert.ok(ud[0] < 30 && ud[3] > 60);
  assert.equal(V.vaneShape("swing_ud", 5), null);
  assert.equal(V.vaneShape("swing_ud", -1), null);
  assert.equal(V.vaneShape("swing_ud", 1.5), null);
  assert.equal(V.vaneShape("swing_lr", 0).kind, "swing");
  assert.equal(V.vaneShape("swing_lr", 8), null);
});

// the two louver groups per sideways position (MHI SRK manual, "Flap and louver control"), as seen facing the unit
const GROUPS = {
  1: ["Links", "left", "left"], 2: ["Links-midden", "left", "center"], 3: ["Midden", "center", "center"],
  4: ["Rechts-midden", "center", "right"], 5: ["Rechts", "right", "right"],
  6: ["Breed (links en rechts)", "left", "right"], 7: ["Smal (naar het midden)", "in", "in"],
};
const sign = (n) => Math.sign(n) + 0; // -0 is 0

test("sideways: each position sets the left and the right louver group, each with its own direction", () => {
  for (const [pos, [label, l, r]] of Object.entries(GROUPS)) {
    const sh = V.vaneShape("swing_lr", Number(pos));
    assert.equal(sh.kind, "louvers", label);
    assert.deepEqual(sh.groups.map((g) => g.dir), [l, r], label);
    assert.equal(LR_OPTS[pos].label, label); // the label the adapter gives this value
  }
  const angles = (p) => V.vaneShape("swing_lr", p).groups.map((g) => sign(g.angle));
  assert.deepEqual(angles(1), [-1, -1]); // both to the left
  assert.deepEqual(angles(2), [-1, 0]); // left group left, right group straight ahead: two directions
  assert.deepEqual(angles(3), [0, 0]); // both straight ahead
  assert.deepEqual(angles(4), [0, 1]); // left group straight ahead, right group right: two directions
  assert.deepEqual(angles(5), [1, 1]);
  assert.deepEqual(angles(6), [-1, 1]); // wide: outwards
  assert.deepEqual(angles(7), [1, -1]); // narrow: towards each other
  assert.equal(V.vaneShape("swing_lr", 6).name, "wide");
  assert.equal(V.vaneShape("swing_lr", 7).name, "narrow");
  // the groups of one outer direction share their angle (indicative), so left-centre is not a half angle for both
  assert.equal(V.vaneShape("swing_lr", 2).groups[0].angle, V.vaneShape("swing_lr", 1).groups[0].angle);
  assert.equal(V.vaneShape("swing_lr", 4).groups[1].angle, V.vaneShape("swing_lr", 5).groups[1].angle);
  // in words, for the screen reader
  assert.equal(V.louverText(V.vaneShape("swing_lr", 4)), "linkergroep recht vooruit, rechtergroep rechts");
  assert.equal(V.louverText(V.vaneShape("swing_lr", 3)), "beide groepen recht vooruit");
  assert.equal(V.louverText(V.vaneShape("swing_lr", 7)), "beide groepen naar het midden");
  assert.equal(V.louverText(V.vaneShape("swing_ud", 2)), "");
  // another count than 7 (another plugin): both groups alike, left to right, no wide or narrow
  const five = [1, 2, 3, 4, 5].map((p) => V.vaneShape("swing_lr", p, 5));
  assert.deepEqual(five.map((sh) => sh.groups.map((g) => g.dir)), [["left", "left"], ["left", "left"], ["center", "center"], ["right", "right"], ["right", "right"]]);
  assert.ok(five.every((sh) => sh.groups[0].angle === sh.groups[1].angle && !sh.name));
});

// the blades a louver drawing draws, left to right: the sign of their direction on screen (x2 - x1)
const blades = (svg, cls = "vane-blade") => svg.querySelectorAll(".vane-blade")
  .filter((l) => l.getAttribute("class") === cls)
  .sort((a, b) => Number(a.getAttribute("x1")) - Number(b.getAttribute("x1")))
  .map((l) => sign(Math.round(Number(l.getAttribute("x2")) - Number(l.getAttribute("x1")))));
const airs = (svg) => svg.querySelectorAll(".vane-air").length;

test("the drawing and the pictograms show both groups per position, and a pictogram sends the one combined value", async () => {
  for (const [pos, [label]] of Object.entries(GROUPS)) {
    const want = V.vaneShape("swing_lr", Number(pos)).groups.map((g) => sign(g.angle));
    const { v, sent } = view({}, aircon({ lr: text("swing_lr", "Flap links/rechts", label, pos) }));
    const svg = svgOf(v, "swing_lr");
    assert.deepEqual(blades(svg), want, `drawing ${label}`);
    assert.equal(airs(svg), 2, `two streams of air ${label}`); // each group its own air
    assert.equal(svg.getAttribute("role"), "img");
    assert.match(svg.getAttribute("aria-label"), new RegExp(`^Flap links/rechts: ${label.replace(/[()]/g, "\\$&")} \\(`));
    const btn = v.node.querySelector(`[data-ctl="swing_lr:${pos}"]`);
    assert.equal(btn.tagName, "BUTTON");
    assert.equal(btn.getAttribute("aria-pressed"), "true", label);
    assert.equal(btn.getAttribute("aria-label"), `${label}: ${V.louverText(V.vaneShape("swing_lr", Number(pos)))}`);
    assert.deepEqual(blades(btn.querySelectorAll(".vane-icon")[0]), want, `pictogram ${label}`);
    // every other pictogram shows its own combination and is not pressed
    for (const [p2] of Object.entries(GROUPS).filter(([p]) => p !== pos)) {
      const other = v.node.querySelector(`[data-ctl="swing_lr:${p2}"]`);
      assert.equal(other.getAttribute("aria-pressed"), "false");
      assert.deepEqual(blades(other.querySelectorAll(".vane-icon")[0]), V.vaneShape("swing_lr", Number(p2)).groups.map((g) => sign(g.angle)));
    }
    const next = pos === "4" ? "2" : "4";
    fire(v.node.querySelector(`[data-ctl="swing_lr:${next}"]`));
    await new Promise((r) => setTimeout(r));
    assert.deepEqual(sent, [["d1", "swing_lr", next]], label); // one command, the existing combined value
  }
  // the pictograms in the remote's order, swinging last; no separate control per group
  const { v } = view();
  const codes = v.node.all().filter((e) => e.tagName === "BUTTON" && e.dataset.ctl?.startsWith("swing_lr:")).map((e) => e.dataset.ctl.slice(9));
  assert.deepEqual(codes, ["1", "2", "3", "4", "5", "6", "7", "0"]);
  assert.equal(v.node.querySelector('[data-ctl="swing_lr:0"]').getAttribute("aria-label"), "Zwaaien");
  assert.match(v.node.textContent, /links en rechts zoals je voor de airco staat/);
});

test("sideways pending: the requested combination dashed per group, its pictogram marked, the reported one still pressed", () => {
  const { v, statuses, d } = view({}, aircon({ lr: text("swing_lr", "Flap links/rechts", "Links-midden", "2") }));
  statuses.set("swing_lr", { state: "busy", value: "4" });
  v.draw(d);
  const svg = svgOf(v, "swing_lr");
  assert.deepEqual(blades(svg), [-1, 0]); // reported: Links-midden
  assert.deepEqual(blades(svg, "vane-blade pending"), [0, 1]); // requested: Rechts-midden
  assert.match(v.node.textContent, /gevraagd: Rechts-midden/);
  assert.equal(v.node.querySelector('[data-ctl="swing_lr:4"]').className, "vane-pick requested");
  assert.equal(v.node.querySelector('[data-ctl="swing_lr:2"]').className, "vane-pick");
  assert.equal(v.node.querySelector('[data-ctl="swing_lr:2"]').getAttribute("aria-pressed"), "true");
  assert.equal(v.node.querySelector('[data-ctl="swing_lr:4"]').getAttribute("aria-disabled"), "true");
  // read only: the drawing with both groups, no pictograms
  const ro = view({ readOnly: true }, aircon({ lr: text("swing_lr", "Flap links/rechts", "Rechts-midden", "4") })).v;
  assert.deepEqual(blades(svgOf(ro, "swing_lr")), [0, 1]);
  assert.equal(ro.node.querySelector('[data-ctl="swing_lr:4"]'), null);
  assert.ok(ro.node.querySelector('[aria-label="Flap links/rechts: Rechts-midden (linkergroep recht vooruit, rechtergroep rechts)"]'));
});

test("the model: values with their labels, 3D auto, and onbekend for what is not known", () => {
  const m = V.vaneModel(aircon({ entrust: true }));
  assert.deepEqual(m.vanes.map((v) => [v.key, v.code, v.text, v.shape.kind]), [["swing_ud", "2", "Hoog", "angle"], ["swing_lr", "0", "Zwaaien", "swing"]]);
  assert.equal(m.auto.on, true);
  // a vane the unit did not report (no metric) but that can be set: onbekend, not a position
  const u = V.vaneModel(aircon({ ud: null })).vanes[0];
  assert.equal(u.key, "swing_ud");
  assert.equal(u.text, V.UNKNOWN);
  assert.equal(u.shape, null);
  assert.equal(u.code, null);
  // a value that is no position
  assert.equal(V.vaneModel(aircon({ ud: text("swing_ud", "Flap boven/onder", "9", "9") })).vanes[0].text, V.UNKNOWN);
  // 3D auto not reported: unknown when it can be set, else not shown
  assert.equal(V.vaneModel(aircon({ entrust: null })).auto.on, null);
  assert.equal(V.vaneModel(aircon({ entrust: null, controls: false })).auto, null);
  // without the controls (control not allowed): placed by the choice, labelled by the device
  const ro = V.vaneModel(aircon({ controls: false }));
  assert.deepEqual(ro.vanes.map((v) => [v.code, v.text, v.control]), [["2", "Hoog", null], ["0", "Zwaaien", null]]);
  assert.equal(V.vaneSpeech(ro.vanes[0]), "Flap boven/onder: Hoog");
  // no vanes at all: nothing to draw
  assert.equal(V.hasVanes({ reading: { metrics: [{ key: "power", kind: "bool", value: true }] } }), false);
  assert.deepEqual(V.vaneModel({ reading: { metrics: [{ key: "entrust", kind: "bool", value: true }] } }), { vanes: [], auto: null });
});

test("while a choice is sent it is requested, apart from what the device reported; the device's value only after that", () => {
  const d = aircon();
  const st = { device: "plugin:d1", key: "swing_ud", state: "busy", value: "4" };
  const status = (c) => (c.key === "swing_ud" ? st : null);
  const busy = (s) => s.state === "busy" || s.state === "retry";
  const v = V.vaneModel(d, { status, busy }).vanes[0];
  assert.deepEqual([v.code, v.text], ["2", "Hoog"]); // still what the device reported
  assert.deepEqual([v.requested.code, v.requested.text], ["4", "Laagst"]);
  assert.equal(V.vaneSpeech(v), "Flap boven/onder: Hoog, gevraagd Laagst");
  st.state = "failed"; // no fake confirmation: nothing requested any more, the device's value
  const after = V.vaneModel(d, { status, busy }).vanes[0];
  assert.deepEqual([after.code, after.text, after.requested], ["2", "Hoog", null]);
});

test("a card draws the vanes and does not repeat them as chips, rows or controls", () => {
  const v = K.cardValues(aircon({ entrust: true }));
  assert.equal(v.vanes, true);
  const shown = [...v.chips, ...v.rows].map((m) => m.key);
  for (const k of ["swing_ud", "swing_lr", "entrust"]) assert.ok(!shown.includes(k), k);
  assert.ok(shown.includes("compressor"));
  // without vanes 3D auto stays a chip
  const plain = aircon({ ud: null, lr: null, controls: false });
  assert.equal(K.cardValues(plain).vanes, false);
  assert.ok(K.cardValues(plain).chips.some((m) => m.key === "entrust"));
  // the panel leaves the vane controls to the vane view
  const panel = K.createControlPanel({ controlStatus: () => null, controlBusy: () => false, controlNote: () => null, applyControl: () => {} })(null,
    { omit: (c) => ["swing_ud", "swing_lr", "entrust"].includes(c.key) });
  panel.draw(aircon());
  assert.equal(panel.node.querySelector('[data-ctl="swing_ud:select"]'), null);
  assert.ok(panel.node.querySelector('[data-ctl="power:switch"]'));
});

function view(opts, d = aircon()) {
  const sent = [];
  const statuses = new Map();
  const make = V.createVaneView({
    controlStatus: (_, key) => statuses.get(key) || null,
    controlBusy: (s) => !!s && (s.state === "busy" || s.state === "retry"),
    controlNote: (s) => (s?.state === "busy" ? { text: "Bezig…" } : s?.state === "failed" ? { text: "Niet gelukt: weg", error: true } : null),
    send: async (id, key, value) => { sent.push([id, key, value]); },
  });
  const v = make(opts);
  v.draw(d);
  return { v, sent, statuses, d };
}
const fire = (el, type = "click") => el.listeners[type][0]({ target: el, preventDefault() {} });

test("with control: up/down positions in the drawing, swinging as a button, sideways every choice a pictogram button; a choice goes through send", async () => {
  const { v, sent } = view();
  assert.equal(v.node.hidden, false);
  const target = v.node.querySelector('[data-ctl="swing_ud:3"]');
  assert.equal(target.getAttribute("role"), "radio");
  assert.equal(target.getAttribute("aria-label"), "Laag");
  assert.equal(v.node.querySelector('[data-ctl="swing_ud:2"]').getAttribute("aria-checked"), "true");
  assert.equal(v.node.querySelector('[data-ctl="swing_ud:2"]').getAttribute("tabindex"), "0");
  assert.equal(target.getAttribute("tabindex"), "-1");
  // swinging, wide and narrow are buttons; the one shown is pressed
  assert.equal(v.node.querySelector('[data-ctl="swing_lr:0"]').getAttribute("aria-pressed"), "true");
  const wide = v.node.querySelector('[data-ctl="swing_lr:6"]');
  assert.equal(wide.tagName, "BUTTON");
  fire(wide);
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(sent, [["d1", "swing_lr", "6"]]);
  // 3D auto is the shared switch
  assert.ok(v.node.querySelector('[data-ctl="entrust:switch"]'));
});

test("the command's state shows below the drawing; offline disables choosing", () => {
  const { v, statuses, d } = view();
  statuses.set("swing_ud", { state: "busy", value: "1" });
  v.draw(d);
  assert.match(v.node.textContent, /Flap boven\/onder: Bezig…/);
  assert.match(v.node.textContent, /Hoogst/);
  statuses.set("swing_ud", { state: "failed" });
  v.draw(d);
  assert.match(v.node.textContent, /Niet gelukt: weg/);
  assert.match(v.node.textContent, /Hoog/); // the device's own value again
  const off = view({}, aircon({ online: false })).v;
  assert.equal(off.node.querySelector('[data-ctl="swing_lr:6"]').getAttribute("aria-disabled"), "true");
  assert.equal(off.node.querySelector('[data-ctl="swing_ud:3"]').getAttribute("aria-disabled"), "true");
});

test("read only (no control, or a status tile): a picture with its text, nothing to choose", () => {
  for (const { v } of [view({}, aircon({ controls: false })), view({ readOnly: true })]) {
    assert.equal(v.node.querySelector('[data-ctl="swing_ud:3"]'), null);
    assert.equal(v.node.querySelector('[data-ctl="swing_lr:6"]'), null);
    assert.ok(v.node.querySelector('[aria-label="Flap boven/onder: Hoog"]'));
    assert.match(v.node.textContent, /3D auto · uit/);
  }
  const unknown = view({ readOnly: true }, aircon({ ud: text("swing_ud", "Flap boven/onder", "?") , controls: false })).v;
  assert.ok(unknown.node.querySelector('[aria-label="Flap boven/onder: onbekend"]'));
});

test("a redraw that changes nothing keeps the drawing; no vanes hides the view", () => {
  const { v, d } = view();
  const first = v.node.childNodes[0];
  v.draw(d);
  assert.equal(v.node.childNodes[0], first);
  v.draw({ id: "x", reading: { online: true, metrics: [] } });
  assert.equal(v.node.hidden, true);
});

test("the state of a device in the menu and on its card", () => {
  assert.deepEqual(K.deviceState({ enabled: false }), { tone: "off", text: "Uitgeschakeld", detail: "" });
  assert.deepEqual(K.deviceState({ enabled: true }), { tone: "off", text: "Nog geen meting", detail: "" });
  const on = K.deviceState({ enabled: true, reading: { online: true, metrics: [{ key: "indoor", label: "Binnen", kind: "number", value: 21.5, unit: "°C", role: "room" }] } });
  assert.equal(on.tone, "ready");
  assert.match(on.detail, /21,5/);
  // a reading that stopped: offline with when it was last seen, never the old state
  const stale = K.deviceState({ enabled: true, last_seen: new Date(Date.now() - 3 * 3600e3).toISOString(), reading: { online: false, error: "geen meting sinds" } });
  assert.equal(stale.tone, "offline");
  assert.match(stale.detail, /^bijgewerkt /);
});

test("side-menu rows: updated in place, moved only when out of place, filtered by their words", () => {
  const ul = document.createElement("ul");
  const box = document.createElement("div");
  const a = N.navRow("#/x/a"), b = N.navRow("#/x/b");
  a.set({ tone: "ready", title: "Woonkamer", status: "Online", current: true });
  b.set({ tone: "offline", title: "Slaapkamer", status: "Offline", words: "slaapkamer airco offline" });
  N.placeRows(ul, [a.li, b.li]);
  assert.deepEqual(ul.children, [a.li, b.li]);
  assert.equal(a.a.getAttribute("aria-current"), "page");
  const name = a.li.all().find((e) => e.className === "auto-row-name");
  const textNode = name.childNodes[0];
  a.set({ tone: "ready", title: "Woonkamer", status: "Online", current: false });
  assert.equal(name.childNodes[0], textNode); // unchanged text is not rewritten
  assert.equal(a.a.getAttribute("aria-current"), null);
  N.placeRows(ul, [b.li, a.li]);
  assert.deepEqual(ul.children, [b.li, a.li]);
  assert.equal(N.filterRows([{ box, ul }], "airco"), true);
  assert.deepEqual([a.li.hidden, b.li.hidden], [true, false]);
  assert.equal(N.filterRows([{ box, ul }], "zolder"), false);
  assert.equal(box.hidden, true);
});

test("while a choice is sent the buttons and 3D auto stay focusable (aria-disabled) and a click does nothing", async () => {
  const { v, sent, statuses, d } = view();
  v.node.querySelector('[data-ctl="swing_lr:6"]').focus();
  fire(v.node.querySelector('[data-ctl="swing_lr:6"]')); // busy until send resolves
  const during = v.node.querySelector('[data-ctl="swing_lr:6"]');
  assert.equal(during.hasAttribute("disabled"), false);
  assert.equal(during.getAttribute("aria-disabled"), "true");
  assert.equal(document.activeElement, during); // the redraw put the focus back on it
  const sw = v.node.querySelector('[data-ctl="entrust:switch"]');
  assert.equal(sw.hasAttribute("disabled"), false);
  assert.equal(sw.getAttribute("aria-disabled"), "true");
  fire(v.node.querySelector('[data-ctl="swing_lr:7"]'));
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(sent, [["d1", "swing_lr", "6"]]); // the second click was ignored
  // offline: the same, nothing is sent
  const off = view({}, aircon({ online: false }));
  fire(off.v.node.querySelector('[data-ctl="swing_lr:6"]'));
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(off.sent, []);
  void statuses; void d;
});

const pressEnter = (svg, target) => svg.listeners.keydown[0]({ key: "Enter", target, preventDefault() {} });
const svgOf = (v, key) => v.node.all().find((e) => e.tagName === "SVG" && e.parentNode?.dataset?.vane === key);

test("R1: with 3D auto on the unit steers the air: no fixed vane as the airflow, the last reported position apart", () => {
  const d = aircon({ entrust: true });
  const m = V.vaneModel(d);
  assert.ok(m.vanes.every((v) => v.auto));
  assert.equal(V.vaneSpeech(m.vanes[0]), "Flap boven/onder: automatisch (3D auto), laatst gemeld Hoog");
  const { v } = view({}, d);
  const ud = svgOf(v, "swing_ud");
  assert.equal(ud.querySelector('[class="vane-blade"]'), null);
  assert.ok(ud.querySelector('[class="vane-range vane-auto-range"]'));
  assert.match(v.node.textContent, /Automatisch/);
  assert.match(v.node.textContent, /laatst gemeld: Hoog/);
  // without 3D auto the reported vane is drawn
  assert.ok(svgOf(view().v, "swing_ud").querySelector('[class="vane-blade"]'));
});

test("R2: with 3D auto on the reported position (also wide) can be chosen again to end it; otherwise it is not sent twice", async () => {
  const lr = text("swing_lr", "Flap links/rechts", "Breed (links en rechts)", "6");
  const auto = view({}, aircon({ entrust: true, lr }));
  const ud = svgOf(auto.v, "swing_ud");
  const held = ud.querySelector('[data-ctl="swing_ud:2"]');
  assert.equal(held.getAttribute("aria-checked"), "false");
  pressEnter(ud, held);
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(auto.sent, [["d1", "swing_ud", "2"]]);
  assert.equal(V.selectable(V.vaneModel(aircon({ entrust: true, lr })).vanes[1], "6"), true);
  const auto2 = view({}, aircon({ entrust: true, lr }));
  fire(auto2.v.node.querySelector('[data-ctl="swing_lr:6"]'));
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(auto2.sent, [["d1", "swing_lr", "6"]]);
  // without 3D auto: the position held is not sent again
  const plain = view({}, aircon({ lr }));
  pressEnter(svgOf(plain.v, "swing_ud"), svgOf(plain.v, "swing_ud").querySelector('[data-ctl="swing_ud:2"]'));
  fire(plain.v.node.querySelector('[data-ctl="swing_lr:6"]'));
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(plain.sent, []);
  // a vane whose own command is still being sent, or an offline unit: nothing is sent
  const pend = view({}, aircon({ entrust: true }));
  pend.statuses.set("swing_ud", { state: "busy", value: "4" });
  pend.v.draw(pend.d);
  pressEnter(svgOf(pend.v, "swing_ud"), svgOf(pend.v, "swing_ud").querySelector('[data-ctl="swing_ud:3"]'));
  const off = view({}, aircon({ entrust: true, online: false }));
  pressEnter(svgOf(off.v, "swing_ud"), svgOf(off.v, "swing_ud").querySelector('[data-ctl="swing_ud:2"]'));
  await new Promise((r) => setTimeout(r));
  assert.deepEqual([pend.sent, off.sent], [[], []]);
});

test("R3: offline, stale and no reading are said, also read only; read-only views never show a requested value", () => {
  const stale = { ...aircon({ online: false }), last_seen: new Date(Date.now() - 2 * 3600e3).toISOString() };
  assert.match(V.vaneFreshness(stale), /^Offline: laatst bekende flapstand, bijgewerkt /);
  assert.equal(V.vaneFreshness({ ...aircon(), reading: undefined }), "Nog geen meting: de flapstand is onbekend.");
  assert.equal(V.vaneFreshness(aircon()), null);
  for (const opts of [{}, { readOnly: true }]) {
    const { v } = view(opts, stale);
    assert.match(v.node.textContent, /Offline: laatst bekende flapstand/);
    assert.ok(v.node.querySelector('[aria-label="Flap boven/onder: Hoog (laatst bekend)"]') || v.node.querySelector('[aria-label="Flap boven/onder: Hoog (laatst bekend). Kies een stand"]'));
  }
  // two views of one device while a command runs: the interactive one shows it as requested, the read-only one only what was reported
  const sent = view();
  sent.statuses.set("swing_ud", { state: "busy", value: "4" });
  sent.v.draw(sent.d);
  assert.match(sent.v.node.textContent, /gevraagd: Laagst/);
  assert.match(sent.v.node.textContent, /Hoog/);
  const ro = view({ readOnly: true });
  ro.statuses.set("swing_ud", { state: "busy", value: "4" });
  ro.v.draw({ ...ro.d });
  assert.doesNotMatch(ro.v.node.textContent, /gevraagd|Laagst|Bezig/);
});

test("R4: the vanes on a tile are an addition to a status or control item, without the vane controls twice", () => {
  const off = V.tileVanes({ type: "control", device: "d1", control: "fan" });
  assert.equal(off.vanes, false);
  assert.equal(off.omit({ key: "swing_ud", metric: "swing_ud" }), false); // option off: every control as before
  const ctl = V.tileVanes({ type: "control", device: "d1", control: "fan", show_vanes: true });
  assert.deepEqual([ctl.vanes, ctl.readOnly], [true, false]);
  for (const k of ["swing_ud", "swing_lr", "entrust"]) assert.equal(ctl.omit({ key: k, metric: k }), true, k);
  assert.equal(ctl.omit({ key: "fan", metric: "fan" }), false);
  const st = V.tileVanes({ type: "status", device: "d1", metric: "mode", show_vanes: true });
  assert.deepEqual([st.vanes, st.readOnly], [true, true]);
  assert.equal(V.tileVanes({ type: "control", rule: 3, show_vanes: true }).vanes, false); // a manual action has no vanes
  assert.equal(V.tileVanes({ type: "value", device: "d1", show_vanes: true }).vanes, false);
  // the panel of a control item leaves the vane controls to the drawing; without permission there are no controls at all
  const panel = K.createControlPanel({ controlStatus: () => null, controlBusy: () => false, controlNote: () => null, applyControl: () => {} })("swing_ud", { omit: ctl.omit });
  panel.draw(aircon());
  assert.equal(panel.node.hidden, true);
  const ro = view({}, aircon({ controls: false })).v;
  assert.equal(ro.node.querySelector('[data-ctl="swing_ud:3"]'), null);
});

test("review 3.1: with 3D auto only a fixed position ends it; swinging follows the normal rule", async () => {
  const sw = text("swing_ud", "Flap boven/onder", "Zwaaien", "0");
  const v = V.vaneModel(aircon({ entrust: true, ud: sw })).vanes[0];
  assert.equal(V.selectable(v, "0"), false); // held swinging is not sent again (it would not end 3D auto)
  assert.equal(V.selectable(v, "2"), true);
  const plain = V.vaneModel(aircon({ entrust: true })).vanes[0]; // reports Hoog
  assert.equal(V.selectable(plain, "0"), true); // a change to swinging, as always
  const { v: view1, sent } = view({}, aircon({ entrust: true, ud: sw }));
  fire(view1.node.querySelector('[data-ctl="swing_ud:0"]'));
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(sent, []);
  assert.match(view1.node.textContent, /een vaste stand kiezen zet 3D auto uit/);
});

test("review 3.3: with 3D auto a requested position is drawn dashed, also the one last reported", () => {
  const { v, statuses, d } = view({}, aircon({ entrust: true }));
  statuses.set("swing_ud", { state: "busy", value: "2" }); // the reported Hoog
  v.draw(d);
  const svg = svgOf(v, "swing_ud");
  assert.ok(svg.querySelector('[class="vane-blade pending"]'));
  assert.match(v.node.textContent, /gevraagd: Hoog/);
});

test("review 3.4: one command per unit: 3D auto being sent blocks the vanes, a vane being sent blocks 3D auto", async () => {
  const a = view({}, aircon({ entrust: true }));
  a.statuses.set("entrust", { state: "busy", value: false });
  a.v.draw(a.d);
  const ud = svgOf(a.v, "swing_ud");
  assert.equal(ud.querySelector('[data-ctl="swing_ud:3"]').getAttribute("aria-disabled"), "true");
  pressEnter(ud, ud.querySelector('[data-ctl="swing_ud:3"]'));
  fire(a.v.node.querySelector('[data-ctl="swing_lr:6"]'));
  const b = view({}, aircon());
  b.statuses.set("swing_lr", { state: "busy", value: "3" });
  b.v.draw(b.d);
  const sw = b.v.node.querySelector('[data-ctl="entrust:switch"]');
  assert.equal(sw.getAttribute("aria-disabled"), "true");
  assert.equal(svgOf(b.v, "swing_ud").querySelector('[data-ctl="swing_ud:3"]').getAttribute("aria-disabled"), "true");
  await new Promise((r) => setTimeout(r));
  assert.deepEqual([a.sent, b.sent], [[], []]);
});

test("review 3.2: a control item says control is off when it can only show the vanes, or its own control is gone", () => {
  const allowed = aircon();
  const denied = aircon({ controls: false });
  const only = V.tileVanes({ type: "control", device: "d1", show_vanes: true });
  assert.deepEqual([only.controlOff(allowed), only.controlOff(denied)], [false, true]);
  const fan = V.tileVanes({ type: "control", device: "d1", control: "power", show_vanes: true });
  assert.deepEqual([fan.controlOff(allowed), fan.controlOff(denied)], [false, true]);
  const plain = V.tileVanes({ type: "control", device: "d1", control: "power" });
  assert.deepEqual([plain.controlOff(allowed), plain.controlOff(denied)], [false, true]);
  assert.equal(V.tileVanes({ type: "status", device: "d1", show_vanes: true }).controlOff(denied), false); // a status only shows
  assert.equal(V.tileVanes({ type: "control", rule: 4 }).controlOff(denied), false); // a manual action
});

test("review 3.5: editor flow: device and type, vanes on and off, and the saved item round-trips", () => {
  const d = aircon();
  const keys = (cs) => cs.map((c) => c.key);
  // a control item on the air conditioner: every control offered while the vanes are off
  const it = { type: "control", device: "d1", control: "swing_ud" };
  assert.deepEqual(keys(V.tileVanes(it).controls(d)), ["power", "swing_ud", "swing_lr", "entrust"]);
  // vanes on: a vane control chosen is left to the drawing, and is no longer offered
  V.setTileVanes(it, true);
  assert.deepEqual([it.control, it.show_vanes], ["", true]);
  assert.deepEqual(keys(V.tileVanes(it).controls(d)), ["power"]);
  it.control = "power";
  // a control that is not a vane stays when the vanes go off again
  V.setTileVanes(it, false);
  assert.deepEqual([it.control, it.show_vanes], ["power", false]);
  V.setTileVanes(it, true);
  // another device with vanes (the editor clears the control) keeps the option
  V.retargetTileItem(it, { id: "d2", d: { ...aircon(), id: "d2" } });
  assert.deepEqual([it.device, it.control, it.show_vanes], ["d2", "", true]);
  assert.deepEqual(keys(V.tileVanes(it).controls(d)), ["power"]);
  // a status item keeps its metric with the vanes on; other types never draw them
  const st = V.setTileVanes({ type: "status", device: "d1", metric: "mode" }, true);
  assert.deepEqual([st.metric, V.tileVanes(st).vanes, V.tileVanes(st).readOnly], ["mode", true, true]);
  assert.equal(V.tileVanes(V.setTileVanes({ type: "value", device: "d1", metric: "indoor" }, true)).vanes, false);
  // what is saved: the same item back from JSON (the gateway keeps show_vanes for status and control)
  const saved = JSON.parse(JSON.stringify({ items: [it, st] })).items;
  assert.deepEqual(saved, [{ type: "control", device: "d2", control: "", show_vanes: true }, { type: "status", device: "d1", metric: "mode", show_vanes: true }]);
  assert.deepEqual(saved.map(V.tileItemEmpty), [false, false]);
  assert.deepEqual([V.tileVanes(saved[0]).vanes, V.tileVanes(saved[1]).vanes], [true, true]);
});

test("review 3 nit: the Klimaat card leaves the offline notice to its pill; tiles keep it", () => {
  const stale = aircon({ online: false });
  assert.doesNotMatch(view({ freshness: false }, stale).v.node.textContent, /Offline: laatst bekende/);
  assert.match(view({ readOnly: true }, stale).v.node.textContent, /Offline: laatst bekende/);
});

test("review 4: a deliberate switch to a device without vanes, or to an action, drops the vanes and needs a choice again", () => {
  const plug = { id: "p1", controls: [{ key: "power", label: "Aan", kind: "switch", metric: "power" }], reading: { online: true, metrics: [{ key: "power", kind: "bool", value: true }] } };
  // control item, vanes only: to a socket
  const it = { type: "control", device: "d1", control: "", show_vanes: true };
  assert.equal(V.tileItemEmpty(it), false);
  V.retargetTileItem(it, { id: "p1", d: plug });
  assert.deepEqual(it, { type: "control", device: "p1", control: "" });
  assert.equal(V.tileItemEmpty(it), true); // not savable until a control is chosen
  it.control = "power";
  assert.equal(V.tileItemEmpty(it), false);
  // to a manual action
  const act = V.retargetTileItem({ type: "control", device: "d1", control: "fan", show_vanes: true }, { rule: 7 });
  assert.deepEqual(act, { type: "control", device: "", control: "", rule: 7 });
  assert.equal(V.tileItemEmpty(act), false);
  // status item: the metric is required again
  const st = V.retargetTileItem({ type: "status", device: "d1", metric: "", show_vanes: true }, { id: "p1", d: plug });
  assert.deepEqual(st, { type: "status", device: "p1", metric: "", metric2: "" });
  assert.equal(V.tileItemEmpty(st), true);
  // a loaded air-conditioner item keeps its vanes while the unit is offline or has no reading: nothing resets it
  const kept = { type: "status", device: "d1", show_vanes: true };
  const offline = { ...aircon({ online: false }), reading: undefined, controls: undefined };
  assert.equal(V.hasVanes(offline), false);
  assert.deepEqual([V.tileVanes(kept).vanes, V.tileItemEmpty(kept)], [true, false]);
  assert.deepEqual(kept, { type: "status", device: "d1", show_vanes: true });
});

test("review 4: turning the vanes on and off again in one edit gives back the vane control chosen before", () => {
  const it = { type: "control", device: "d1", control: "swing_lr" };
  V.setTileVanes(it, true);
  assert.deepEqual([it.control, it.show_vanes], ["", true]);
  V.setTileVanes(it, false);
  assert.deepEqual([it.control, it.show_vanes], ["swing_lr", false]);
  // a control chosen meanwhile wins over the remembered one
  V.setTileVanes(it, true);
  it.control = "power";
  V.setTileVanes(it, false);
  assert.equal(it.control, "power");
  // a device switch forgets it
  const sw = { type: "control", device: "d1", control: "entrust" };
  V.setTileVanes(sw, true);
  V.retargetTileItem(sw, { id: "d1", d: aircon() });
  V.setTileVanes(sw, false);
  assert.deepEqual([sw.control, sw.show_vanes], ["", false]);
  assert.equal(V.tileItemEmpty(sw), true);
  // saved: show_vanes false is the same as off (the gateway drops it)
  assert.deepEqual(JSON.parse(JSON.stringify(it)), { type: "control", device: "d1", control: "power", show_vanes: false });
});
