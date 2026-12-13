// Tests for Klimaat Plugins (#177): what a card shows per plugin type (tado,
// HomeKit, MHI, Tuya) by the roles the gateway gives, the order of the
// types, and the control panel: nothing invented when a value is unknown,
// everything disabled offline, and a redraw that changes nothing skipped
// with the focus kept.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const K = await import("../static/klimaatview.js");

const num = (key, label, value, unit, role) => ({ key, label, kind: "number", value, unit, ...(role ? { role } : {}) });
const bool = (key, label, value, role) => ({ key, label, kind: "bool", value, ...(role ? { role } : {}) });
const text = (key, label, value, role) => ({ key, label, kind: "text", value, ...(role ? { role } : {}) });
const keys = (ms) => ms.map((m) => m.key);
const shown = (v) => [v.roomM, v.setM, v.humM, ...v.chips, ...v.rows].filter(Boolean).map((m) => m.key);

const tado = {
  id: "t1", plugin_type: "tado", reading: { online: true, metrics: [
    num("temp", "Temperatuur", 19.4, "°C", "room"), num("target", "Ingesteld", 20, "°C", "setpoint"),
    num("humidity", "Luchtvochtigheid", 51, "%"), num("heating", "Verwarming", 40, "%", "demand"),
    bool("power", "Aan", true, "on"), text("mode", "Stand", "Schema"), bool("window", "Raam open", true)] },
  controls: [
    { key: "target", label: "Ingesteld", kind: "setpoint", metric: "target", min: 5, max: 25, step: 0.5, unit: "°C" },
    { key: "mode", label: "Stand", kind: "select", metric: "mode", options: [{ value: "schedule", label: "Schema" }, { value: "manual", label: "Handmatig" }, { value: "off", label: "Uit" }] },
    { key: "off", label: "Uit", kind: "action", hidden: true }],
};
const homekit = {
  id: "h1", plugin_type: "homekit", reading: { online: true, metrics: [
    num("temp", "Temperatuur", 18.4, "°C", "room"), num("target", "Ingesteld", 19, "°C", "setpoint"), num("humidity", "Luchtvochtigheid", 52, "%"),
    num("heating", "Verwarming", 100, "%", "demand"), bool("power", "Aan", true, "on"), text("mode", "Stand", "Verwarmen", "mode")] },
  controls: [
    { key: "target", label: "Ingesteld", kind: "setpoint", metric: "target", min: 5, max: 30, step: 0.5, unit: "°C" },
    { key: "mode", label: "Stand", kind: "select", metric: "mode", options: [{ value: "off", label: "Uit" }, { value: "heat", label: "Verwarmen" }, { value: "auto", label: "Automatisch" }] }],
};
const mhiMetrics = (room) => [
  bool("power", "Aan", false, "on"), text("mode", "Modus", "Verwarmen", "mode"), num("preset", "Ingesteld", 21.5, "°C", "setpoint"),
  num("indoor", "Binnen (airco)", 18, "°C", "room"), num("outdoor", "Buiten (airco)", 5, "°C"), text("fan", "Ventilator", "Stil"),
  bool("entrust", "3D auto", false), bool("compressor", "Compressor", false), ...(room ? [room] : [])];
const mhiControls = [
  { key: "power", label: "Aan", kind: "switch", metric: "power" },
  { key: "preset", label: "Ingesteld", kind: "setpoint", metric: "preset", min: 16, max: 30, step: 0.5, unit: "°C" },
  { key: "fan", label: "Ventilator", kind: "select", metric: "fan", options: ["Automatisch", "Stil", "Laag", "Midden", "Hoog"].map((l) => ({ value: l.toLowerCase(), label: l })) }];
const tuya = {
  id: "y1", plugin_type: "tuya", reading: { online: true, metrics: [
    bool("dp1", "Aan", false, "on"), num("dp2", "Ingesteld", 18, "°C", "setpoint"), num("dp3", "Temperatuur", 15, "°C", "room"),
    text("dp4", "Modus", "Eco"), bool("dp7", "Kinderslot", false), num("dp19", "Correctie", 0, "°C"),
    num("room", "Kamer · eigen sensor", 15, "°C")] },
  controls: [
    { key: "dp1", label: "Aan", kind: "switch", metric: "dp1" },
    { key: "dp2", label: "Ingesteld", kind: "setpoint", metric: "dp2", min: 5, max: 35, step: 0.5, unit: "°C" },
    { key: "dp4", label: "Modus", kind: "select", metric: "dp4", options: [{ value: "comfort", label: "Comfort" }, { value: "eco", label: "Eco" }] }],
};

test("tado: room, setpoint and humidity on top, each once; states as chips", () => {
  const v = K.cardValues(tado);
  assert.equal(v.roomM.key, "temp");
  assert.equal(v.setKey, "target");
  assert.equal(v.setM, null); // the setpoint control shows it
  assert.equal(v.humM.key, "humidity");
  assert.equal(v.onKey, ""); // no switch: the on state is a chip
  assert.deepEqual(keys(v.chips), ["heating", "power", "window"]);
  assert.deepEqual(keys(v.rows), []);
  assert.equal(new Set(shown(v)).size, shown(v).length);
  assert.ok(!shown(v).includes("target") && !shown(v).includes("mode")); // shown by the controls
  assert.equal(K.chipText(tado.reading.metrics.find((m) => m.key === "power")), "Aan/uit · Aan");
});

test("HomeKit: only what it reports; the mode is the control, the demand a chip", () => {
  const v = K.cardValues(homekit);
  assert.equal(v.roomM.key, "temp");
  assert.equal(v.setKey, "target");
  assert.deepEqual(keys(v.chips), ["heating", "power"]);
  assert.deepEqual(keys(v.rows), []);
  assert.equal(K.chipText({ ...homekit.reading.metrics[4], value: false }), "Aan/uit · Uit");
});

test("MHI: the airco's own sensor is the room; outdoor never; with a linked sensor its own reading stays a row", () => {
  let v = K.cardValues({ id: "m1", reading: { online: true, metrics: mhiMetrics() }, controls: mhiControls });
  assert.equal(v.roomM.key, "indoor");
  assert.equal(v.roomLabel, "Kamer");
  assert.equal(v.onKey, "power");
  assert.ok(!shown(v).includes("power") && !shown(v).includes("preset") && !shown(v).includes("fan"));
  assert.deepEqual(keys(v.rows), ["outdoor"]);
  // only outdoor: no room temperature at all
  v = K.cardValues({ id: "m2", reading: { online: true, metrics: [num("outdoor", "Buiten (airco)", 5, "°C")] }, controls: [] });
  assert.equal(v.roomM, null);
  assert.deepEqual(keys(v.rows), ["outdoor"]);
  // a linked tado sensor: the room, and the airco's own reading as a row
  v = K.cardValues({ id: "m3", reading: { online: true, metrics: mhiMetrics(num("room", "Kamer · Woonkamer", 19.4, "°C")) }, controls: mhiControls });
  assert.equal(v.roomM.key, "room");
  assert.equal(v.roomLabel, "Kamer · Woonkamer");
  assert.ok(keys(v.rows).includes("indoor"));
});

test("Tuya: the own sensor is shown once", () => {
  const v = K.cardValues(tuya);
  assert.equal(v.roomM.key, "room");
  assert.equal(v.roomLabel, "Kamer · eigen sensor");
  assert.ok(!shown(v).includes("dp3")); // the same reading as the room
  assert.equal(v.onKey, "dp1");
  assert.deepEqual(keys(v.chips), ["dp7"]);
  assert.deepEqual(keys(v.rows), ["dp19"]);
});

test("without roles (an older gateway) the same by key and label", () => {
  const strip = (d) => ({ ...d, reading: { ...d.reading, metrics: d.reading.metrics.map(({ role, ...m }) => m) } });
  for (const d of [tado, homekit, tuya]) {
    const a = K.cardValues(d), b = K.cardValues(strip(d));
    assert.equal(b.roomM?.key, a.roomM?.key, d.id);
    assert.equal(b.setKey, a.setKey, d.id);
  }
});

test("types: controlled ones first, new ones in the gateway's order, ista last", () => {
  const types = [{ type: "ista" }, { type: "zz" }, { type: "aa" }, { type: "mhi" }];
  const order = ["ista", "aa", "mhi", "zz", "tado"].sort((a, b) => K.typeRank(a, types) - K.typeRank(b, types));
  assert.deepEqual(order, ["tado", "mhi", "zz", "aa", "ista"]);
});

// ---------- the control panel ----------
const statuses = new Map();
const panel = K.createControlPanel({
  controlStatus: (dev, key) => statuses.get(dev + "|" + key) || null,
  controlBusy: (st) => !!st && st.state === "busy",
  controlNote: (st) => (st ? { text: st.state === "busy" ? "Bezig…" : "Mislukt", error: st.state === "error" } : null),
  applyControl: () => {},
});
const find = (node, ctl) => node.querySelector('[data-ctl="' + ctl + '"]');
const disabled = (el) => el.hasAttribute("disabled") || el.disabled === true;

test("an unknown setpoint is never invented: – and no steps", () => {
  const p = panel(null, {});
  const off = structuredClone(tado);
  off.reading.metrics = off.reading.metrics.filter((m) => m.key !== "target"); // tado off: no setpoint
  p.draw(off);
  assert.match(p.node.textContent, /–/);
  assert.doesNotMatch(p.node.textContent, /15,0/); // not (min+max)/2
  assert.ok(disabled(find(p.node, "target:up")) && disabled(find(p.node, "target:down")));
});

test("an unknown choice: a list shows –, buttons have none pressed", () => {
  const d = structuredClone(tado);
  d.reading.metrics = d.reading.metrics.filter((m) => m.key !== "mode");
  const list = panel(null, {});
  list.draw(d);
  const sel = find(list.node, "mode:select");
  assert.equal(sel.children[0].textContent, "–");
  assert.ok(sel.children[0].hasAttribute("selected"));
  const seg = panel(null, { segmented: true });
  seg.draw(d);
  for (const o of ["schedule", "manual", "off"]) assert.equal(find(seg.node, "mode:" + o).getAttribute("aria-pressed"), "false");
});

test("offline: every control is disabled", () => {
  const d = structuredClone(homekit);
  d.reading.online = false;
  const p = panel(null, { segmented: true });
  p.draw(d);
  for (const ctl of ["target:up", "target:down", "mode:off", "mode:heat", "mode:auto"]) assert.ok(disabled(find(p.node, ctl)), ctl);
  const m = { id: "m1", reading: { online: false, metrics: mhiMetrics() }, controls: mhiControls };
  const q = panel(null, {});
  q.draw(m);
  assert.ok(disabled(find(q.node, "fan:select")));
  assert.ok(find(q.node, "power:switch").disabled);
  // online again: enabled
  q.draw({ ...m, reading: { ...m.reading, online: true } });
  assert.ok(!disabled(find(q.node, "fan:select")));
});

test("an unknown switch state is –, never Uit, and cannot be switched", () => {
  const controls = [...mhiControls, { key: "entrust", label: "3D auto", kind: "switch", metric: "entrust" }];
  const m = { id: "m1", reading: { online: true, metrics: mhiMetrics().filter((x) => x.key !== "power" && x.key !== "entrust") }, controls };
  const p = panel(null, {});
  p.draw(m);
  for (const ctl of ["power:switch", "entrust:switch"]) {
    const input = find(p.node, ctl);
    assert.ok(input.disabled, ctl);
    assert.equal(input.checked, false, ctl);
    assert.equal(input.parentNode.textContent.trim(), "–", ctl);
  }
  // reported again: its state, switchable
  p.draw({ ...m, reading: { ...m.reading, metrics: mhiMetrics() } });
  for (const ctl of ["power:switch", "entrust:switch"]) {
    const input = find(p.node, ctl);
    assert.ok(!input.disabled, ctl);
    assert.equal(input.parentNode.textContent.trim(), "Uit", ctl);
  }
});

test("offline: a switch keeps its last state but is disabled; unknown and offline is –", () => {
  const controls = [...mhiControls, { key: "entrust", label: "3D auto", kind: "switch", metric: "entrust" }];
  const metrics = mhiMetrics().map((x) => (x.key === "power" ? { ...x, value: true } : x)).filter((x) => x.key !== "entrust");
  const p = panel(null, {});
  p.draw({ id: "m1", reading: { online: false, metrics }, controls });
  const power = find(p.node, "power:switch");
  assert.ok(power.disabled);
  assert.equal(power.checked, true);
  assert.equal(power.parentNode.textContent.trim(), "Aan");
  const entrust = find(p.node, "entrust:switch");
  assert.ok(entrust.disabled);
  assert.equal(entrust.parentNode.textContent.trim(), "–");
});

test("a redraw that changes nothing is skipped; a real one keeps the focus", () => {
  const m = { id: "m1", reading: { online: true, metrics: mhiMetrics() }, controls: mhiControls };
  const p = panel(null, {});
  p.draw(m);
  const sel = find(p.node, "fan:select");
  sel.focus();
  // a live update of another metric: nothing redrawn
  p.draw({ ...m, reading: { ...m.reading, metrics: mhiMetrics().map((x) => (x.key === "outdoor" ? { ...x, value: 6 } : x)) } });
  assert.equal(find(p.node, "fan:select"), sel);
  // the fan changed elsewhere: redrawn, the focus on the new list
  p.draw({ ...m, reading: { ...m.reading, metrics: mhiMetrics().map((x) => (x.key === "fan" ? { ...x, value: "Hoog" } : x)) } });
  const now = find(p.node, "fan:select");
  assert.notEqual(now, sel);
  assert.equal(globalThis.document.activeElement, now);
});

test("the command state is announced in one live note", () => {
  statuses.set("plugin:m1|fan", { state: "busy", value: "laag" });
  const m = { id: "m1", reading: { online: true, metrics: mhiMetrics() }, controls: mhiControls };
  const p = panel(null, {});
  p.draw(m);
  const live = p.node.all().filter((e) => e.hasAttribute("aria-live"));
  assert.equal(live.length, 1);
  assert.match(live[0].textContent, /Bezig/);
  statuses.clear();
});
