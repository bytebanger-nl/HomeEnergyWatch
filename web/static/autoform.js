// The editor of an automation (Automatisering → Bewerken): one form with
// cards in the order the gateway works through a rule: Algemeen, Als, Dan
// (the actions numbered in their order), what happens when the conditions no
// longer hold (or a manual action is switched off) and the push message.
// It only arranges the existing fields: a saved rule opens and saves without
// any change (ruleview.js ruleBody, tests in scripts/jstest), and the actions
// keep exactly the order they have.
import { state } from "./app.js";
import { h, api } from "./util.js";
import { iconSpan } from "./icons.js";
import { track } from "./unsaved.js";
import { ruleBody, canMove, canAdd, insertIndex, segmentsOf } from "./ruleview.js";
import {
  PLUGIN, pluginDevice, pluginMetric, controllable, regulable, roomTemp, deviceName, who, num, formatValue, currentValue,
  describeAction, rangeOf, select, numberInput, metricOptions, withStored, deviceOptions, conditionRow, switchRow, pluginSetRow,
  durationInputs, DURATION_HINT,
} from "./rules.js";

let uid = 0; // names of radio groups, one set per form

const STALE = "Deze automatisering is intussen ergens anders gewijzigd (bijvoorbeeld doel of marge). Opslaan zet jouw versie terug over die wijziging heen. Toch opslaan?";

const ACTION_ICON = { switch: "power", plugin_set: "sliders", notify: "bell", wait: "hourglass", regulate: "thermometer" };
export const actionIcon = (a) => ACTION_ICON[a.type] || "sliders";

const capital = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);
const unitOf = (a) => pluginDevice(a.device)?.controls?.find((x) => x.key === a.key)?.unit || "";

/** One line for an action: describeAction, but a regulate action in short (its details are in the editor and the overview). */
export function actionSummary(a) {
  if (a.type === "regulate") {
    const c = pluginDevice(a.device)?.controls?.find((x) => x.key === a.key);
    const sensorUnit = pluginMetric(a.sensor?.device, a.sensor?.metric)?.unit || unitOf(a);
    return `${deviceName(a.device)}: ${(c?.label || a.key || "instelling").toLowerCase()} regelen op ${who(a.sensor?.device, a.sensor?.metric)} ${num(a.target)} ± ${num(a.band)}${sensorUnit ? " " + sensorUnit : ""}`;
  }
  if (a.type === "notify") return "Pushmelding sturen";
  return capital(describeAction(a));
}

/**
 * The band target ± margin on a small scale, with the measured value when there is one.
 * set(target, band, now, unit) draws it; now null leaves the marker out.
 */
export function bandView() {
  const zone = h("span", { class: "auto-band-zone" });
  const mid = h("span", { class: "auto-band-target" });
  const now = h("span", { class: "auto-band-now", hidden: true });
  const lo = h("span"), center = h("span"), hi = h("span");
  const node = h("div", { class: "auto-band", role: "img" },
    h("div", { class: "auto-band-track" }, zone, mid, now),
    h("div", { class: "auto-band-scale" }, lo, center, hi));
  const set = (target, band, value, unit = "") => {
    if (!Number.isFinite(target) || !Number.isFinite(band)) { node.hidden = true; return; }
    node.hidden = false;
    const span = Math.max(band * 4, 1);
    let a = target - span, b = target + span;
    if (value != null && Number.isFinite(value)) { a = Math.min(a, value - band); b = Math.max(b, value + band); }
    const pct = (v) => `${((v - a) / (b - a)) * 100}%`;
    zone.style.left = pct(target - band);
    zone.style.width = `${((2 * band) / (b - a)) * 100}%`;
    mid.style.left = pct(target);
    const has = value != null && Number.isFinite(value);
    now.hidden = !has;
    if (has) now.style.left = pct(value);
    const u = unit ? " " + unit : "";
    lo.textContent = num(Math.round(a * 10) / 10);
    hi.textContent = num(Math.round(b * 10) / 10);
    center.textContent = `doel ${num(target)} ± ${num(band)}${u}`;
    node.setAttribute("aria-label", `Doel ${num(target)} ± ${num(band)}${u}${has ? `, nu ${num(value)}${u}` : ""}`);
  };
  return { node, set };
}

const iconBtn = (name, label, onclick) =>
  h("button", { class: "btn-icon", type: "button", "aria-label": label, title: label, onclick }, iconSpan(name, "icon"));

/** A card of the editor: a title with an icon and its fields. */
function card(icon, title, ...children) {
  return h("section", { class: "card auto-card" }, h("h3", { class: "auto-card-title" }, iconSpan(icon), title), ...children);
}
/** A labelled field with an optional hint under it. */
function labelled(text, input, hint, cls = "") {
  return h("label", { class: `field ${cls}`.trim() }, h("span", {}, text), input, hint ? h("small", { class: "secondary" }, hint) : null);
}
/** Choice cards (radio buttons) for a few options: [[value, title, hint]]; value() reads the chosen one. */
function choice(options, value, aria) {
  const name = `auto-choice-${++uid}`;
  const inputs = options.map(([v]) => h("input", { type: "radio", name, value: v, checked: v === value }));
  const node = h("div", { class: "auto-choice", role: "radiogroup", "aria-label": aria },
    options.map(([, title, hint], i) => h("label", { class: "auto-option" }, inputs[i],
      h("span", {}, h("strong", {}, title), hint ? h("small", { class: "secondary" }, hint) : null))));
  return { node, inputs, value: () => inputs.find((i) => i.checked)?.value ?? options[0][0] };
}

/** A wait step: until a condition holds (at most some minutes) or a fixed time. */
function waitBody(w) {
  const room = roomTemp();
  const until = w.until || (room ? { device: PLUGIN + room[0].id, metric: room[1].key, op: ">=", value: 19 } : { device: "", metric: "power_w", op: "<", value: 0 });
  // a new wait step waits for a condition; a stored one without a condition waits a fixed time
  const mode = select([["until", "Wacht tot"], ["time", "Wacht"]], w.until || w.fresh ? "until" : "time", { "aria-label": "Soort wachtstap" });
  const cond = conditionRow(until, { help: true });
  const rmCond = cond.querySelector('[aria-label="Voorwaarde verwijderen"]');
  if (rmCond) rmCond.hidden = true;
  const max = numberInput(Math.round((w.max_s || 1800) / 60), { min: 1, max: 1440, class: "num-short", "aria-label": "Minuten" });
  const maxLabel = h("span", { class: "secondary" });
  const refresh = () => {
    const withCond = mode.value === "until";
    cond.hidden = !withCond;
    maxLabel.textContent = withCond ? "het volgende geldt, hooguit" : "";
  };
  mode.addEventListener("change", refresh);
  refresh();
  const node = h("div", { class: "auto-wait" },
    h("div", { class: "row" }, mode, maxLabel, max, h("span", { class: "secondary" }, "minuten")),
    cond,
    h("small", { class: "secondary" }, "De acties hierna gaan verder als dit geldt of de tijd om is, ook als de voorwaarden van de automatisering dan al niet meer gelden."));
  return { node, read: () => ({ type: "wait", max_s: Math.round(Number(max.value || 0) * 60), ...(mode.value === "until" ? { until: cond.read() } : {}) }) };
}

/** A regulate action for the first device that can be regulated, on the room temperature. */
function defaultRegulate() {
  const d = regulable()[0];
  const c = d?.controls.find((x) => x.kind === "setpoint" && !x.hidden);
  const room = roomTemp(d);
  return {
    type: "regulate", device: d ? PLUGIN + d.id : "", key: c?.key || "",
    sensor: room ? { device: PLUGIN + room[0].id, metric: room[1].key } : { device: "", metric: "" },
    target: 19, band: 0.2, step: c?.step || 0.5, every_s: 900,
    offset: 1, below: 2, above: 2, boost: false, stop_window: false, off_at_end: false,
  };
}

/** Regulate: keep a measured value at a target by stepping a device's temperature, in four groups. */
function regulateBody(a) {
  const options = regulable().map((d) => [PLUGIN + d.id, `${d.name} (${d.plugin_name})`]);
  if (a.device && !options.some(([id]) => id === a.device)) options.push([a.device, `${deviceName(a.device)} (niet te regelen)`]);
  const deviceSel = select(options, a.device, { "aria-label": "Apparaat dat geregeld wordt" });
  const controlSlot = h("span");
  let controlSel = null;
  const setControls = (keep, stored) => {
    const cs = (pluginDevice(deviceSel.value)?.controls || []).filter((c) => c.kind === "setpoint" && (!c.hidden || c.key === keep));
    controlSel = select(withStored(cs.map((c) => [c.key, c.label]), stored ? keep : null, "nu niet beschikbaar"), keep, { "aria-label": "Instelling" });
    controlSlot.replaceChildren(controlSel);
  };
  deviceSel.addEventListener("change", () => setControls(controlSel?.value));
  setControls(a.key, true);

  const sensorDev = select(deviceOptions(a.sensor?.device, false).filter(([id]) => id !== "price"), a.sensor?.device, { "aria-label": "Apparaat van de meetwaarde" });
  const sensorSlot = h("span");
  const now = h("small", { class: "secondary rule-now" });
  let sensorMetric = null;
  const sensorNow = () => (sensorMetric ? currentValue(sensorDev.value, sensorMetric.value) : null);
  const setSensor = (keep, stored) => {
    sensorMetric = select(withStored(metricOptions(sensorDev.value, true), stored ? keep : null), keep, { "aria-label": "Meetwaarde" });
    sensorSlot.replaceChildren(sensorMetric);
  };
  sensorDev.addEventListener("change", () => setSensor(sensorMetric?.value));
  setSensor(a.sensor?.metric, true);

  const n = (v, label, attrs = {}) => numberInput(v, { class: "num-short", "aria-label": label, ...attrs });
  const target = n(a.target ?? 19, "Doel");
  const band = n(a.band ?? 0.2, "Marge", { min: 0.05, max: 5 });
  const step = n(a.step ?? 0.5, "Stap", { min: 0.1, max: 5 });
  const every = n(Math.round((a.every_s || 900) / 60), "Minuten", { min: 1, max: 1440 });
  const offset = n(a.offset ?? 0, "Correctie", { min: -10, max: 10 });
  const below = n(a.below ?? 2, "Ondergrens: doel min", { min: -10, max: 10 });
  const above = n(a.above ?? 2, "Bovengrens: doel plus", { min: -10, max: 10 });
  const boost = h("input", { type: "checkbox", checked: !!a.boost });
  const stopWindow = h("input", { type: "checkbox", checked: !!a.stop_window });
  const offAtEnd = h("input", { type: "checkbox", checked: !!a.off_at_end });
  const notifySteps = h("input", { type: "checkbox", checked: !!a.notify_steps });
  const offLabel = h("label", { class: "check" }, offAtEnd, "dan het apparaat uitzetten");

  const band2 = bandView();
  const startNow = h("strong", { class: "auto-computed" });
  const limitsNow = h("strong", { class: "auto-computed" });
  const boostNow = h("small", { class: "secondary" });
  const unitNow = h("span", { class: "secondary" });
  const show = () => {
    const unit = pluginDevice(deviceSel.value)?.controls?.find((x) => x.key === controlSel?.value)?.unit || "";
    const u = unit ? " " + unit : "";
    const r = rangeOf({ target: Number(target.value), offset: Number(offset.value), below: Number(below.value), above: Number(above.value) });
    startNow.textContent = `${num(r.mid)}${u}`;
    limitsNow.textContent = `${num(r.min)} – ${num(r.max)}${u}`;
    unitNow.textContent = unit;
    boostNow.textContent = boost.checked
      ? `Te koud: eerst ${num(r.max)}${u}; te warm: eerst ${num(r.min)}${u}. Binnen doel ± marge gaat hij naar ${num(r.mid)}${u} en regelt dan verder in stappen.`
      : `Begint op ${num(r.mid)}${u} en regelt dan in stappen.`;
    offLabel.hidden = !stopWindow.checked;
    const v = sensorNow();
    const sUnit = sensorMetric ? pluginMetric(sensorDev.value, sensorMetric.value)?.unit || "" : "";
    now.textContent = v == null ? "" : `nu: ${formatValue(sensorDev.value, sensorMetric.value, v)}`;
    band2.set(Number(target.value), Number(band.value), v, sUnit);
  };
  const group = (icon, title, ...children) => h("fieldset", { class: "auto-group" }, h("legend", {}, iconSpan(icon), title), ...children);
  const s = (t) => h("span", { class: "secondary" }, t);

  const node = h("div", { class: "auto-regulate" },
    group("thermometer", "Gewenste kamertemperatuur",
      labelled("Meetbron", h("span", { class: "row" }, sensorDev, sensorSlot, now)),
      h("div", { class: "row auto-pair" }, labelled("Doel", target), labelled("Marge ±", band)),
      band2.node,
      h("small", { class: "secondary" }, "Tussen doel − marge en doel + marge blijft het apparaat staan.")),
    group("sliders", "Apparaatinstellingen",
      labelled("Te regelen apparaat", h("span", { class: "row" }, deviceSel, controlSlot)),
      labelled("Correctie: apparaat op doel +", h("span", { class: "row" }, offset, unitNow),
        "Een airco of radiator meet bij het apparaat: om de kamer op 19 °C te houden moet hij vaak op 20 °C staan. Vul dat verschil in (dan +1)."),
      h("div", { class: "auto-computed-row" }, s("Startwaarde"), startNow),
      h("div", { class: "row auto-pair" }, labelled("Ondergrens: doel −", below), labelled("Bovengrens: doel +", above)),
      h("div", { class: "auto-computed-row" }, s("Het apparaat blijft tussen"), limitsNow)),
    group("trend", "Regelgedrag",
      h("div", { class: "row" }, s("Elke"), every, s("minuten een stap van"), step, s("omhoog of omlaag")),
      h("label", { class: "check" }, boost, "Eerst snel naar het doel"),
      boostNow,
      h("small", { class: "secondary" }, "Boven doel + marge gaat de temperatuur van het apparaat een stap omlaag, onder doel − marge een stap omhoog; daartussen blijft hij staan. Na een stap met de afstandsbediening gaat het regelen verder vanaf die stand.")),
    group("bell", "Stoppen en meldingen",
      h("p", { class: "secondary" }, "Het regelen stopt als het apparaat uit gaat."),
      h("div", { class: "auto-auto-only" }, h("label", { class: "check" }, stopWindow, "Ook stoppen als het tijdvenster eindigt"), offLabel,
        h("small", { class: "secondary" }, "Kan alleen met een tijdvenster bij de voorwaarden.")),
      h("label", { class: "check" }, notifySteps, "Pushmelding bij elke stap en als het regelen stopt (ter controle)")));
  node.addEventListener("input", show);
  node.addEventListener("change", show);
  show();
  return {
    node,
    refresh: show, // the measured value changes while the editor is open
    read: () => ({
      type: "regulate", device: deviceSel.value, key: controlSel?.value || "",
      sensor: { device: sensorDev.value, metric: sensorMetric?.value || "" },
      target: Number(target.value), band: Number(band.value), step: Number(step.value),
      every_s: Math.round(Number(every.value || 0) * 60),
      offset: Number(offset.value), below: Number(below.value), above: Number(above.value), boost: boost.checked,
      stop_window: stopWindow.checked, off_at_end: stopWindow.checked && offAtEnd.checked,
      notify_steps: notifySteps.checked,
    }),
  };
}

/** One action: a numbered summary line that opens its fields. Only sockets and devices move (ctx.move). */
function stepItem(a, open, ctx) {
  let body = null;
  if (a.type === "switch" || a.type === "plugin_set") {
    const row = a.type === "switch" ? switchRow(a) : pluginSetRow(a);
    row.querySelector('[aria-label="Actie verwijderen"]')?.remove(); // removing is the list's job
    body = { node: row, read: () => row.read() };
  } else if (a.type === "wait") body = waitBody(a);
  else if (a.type === "regulate") body = regulateBody(a);
  const read = body ? body.read : () => ({ type: "notify" });

  const num = h("span", { class: "auto-step-num" });
  const sum = h("span", { class: "auto-step-sum" });
  const chevron = body ? iconSpan("chevron", "icon auto-step-chevron") : null;
  const head = body
    ? h("button", { class: "auto-step-toggle", type: "button", "aria-expanded": "false" }, num, iconSpan(actionIcon(a)), sum, chevron)
    : h("div", { class: "auto-step-toggle" }, num, iconSpan(actionIcon(a)), sum);
  const movable = a.type === "switch" || a.type === "plugin_set";
  const up = movable ? iconBtn("up", "Actie eerder", () => ctx.move(li, -1)) : null;
  const down = movable ? iconBtn("down", "Actie later", () => ctx.move(li, 1)) : null;
  const rm = iconBtn("close", a.type === "wait" ? "Wachtstap en de acties erna verwijderen" : "Actie verwijderen", () => ctx.remove(li));
  const panel = body ? h("div", { class: "auto-step-body", hidden: true }, body.node) : null;
  const li = h("li", { class: "auto-step", "data-type": a.type }, h("div", { class: "auto-step-head" }, head, h("span", { class: "auto-step-tools" }, up, down, rm)), panel);
  li.read = read;
  li.type = a.type;
  li.num = num;
  li.up = up;
  li.down = down;
  li.body = body;
  li.setOpen = (on) => {
    if (!panel) return;
    panel.hidden = !on;
    head.setAttribute("aria-expanded", String(on));
    li.classList.toggle("open", on);
  };
  li.summary = () => { sum.textContent = actionSummary(read()); };
  if (body) {
    head.addEventListener("click", () => li.setOpen(panel.hidden));
    panel.addEventListener("input", li.summary);
    panel.addEventListener("change", li.summary);
  }
  li.summary();
  li.setOpen(open);
  return li;
}

/**
 * The actions of a list (Dan, or what happens afterwards), numbered in the
 * order the gateway runs them, in parts (ruleview.js segmentsOf): the first
 * actions, every wait step with the actions after it, and regulating last.
 * Each part adds its own sockets, devices and one push message in the place
 * the editor always gave them; removing a wait step removes its part. steps
 * allows wait and regulate steps (only in Dan, as the gateway requires).
 */
function actionList(actions, { steps, label }) {
  const parts = steps ? segmentsOf(actions) : { segments: [{ wait: null, actions }], regulate: null };
  const canSwitch = [...state.devices.values()].some((d) => d.can_switch);
  const canSet = controllable().length > 0;
  const canReg = regulable().length > 0;
  const addBtn = (icon, text, title, disabled, fn) =>
    h("button", { class: "btn auto-add", type: "button", disabled, title, onclick: fn }, iconSpan(icon), text);

  const segBox = h("div", { class: "auto-segs" });
  const endList = h("ol", { class: "auto-steps" });
  const empty = h("p", { class: "secondary auto-empty" }, "Nog geen acties.");
  const segs = [];
  const segItems = (seg) => [...seg.list.children];
  const items = () => [...segs.flatMap((seg) => (seg.waitLi ? [seg.waitLi, ...segItems(seg)] : segItems(seg))), ...endList.children];
  const segOf = (li) => segs.find((seg) => seg.waitLi === li || seg.list.contains(li));

  const renumber = () => {
    const all = items();
    all.forEach((li, i) => { li.num.textContent = String(i + 1); });
    for (const seg of segs) {
      const lis = segItems(seg);
      const types = lis.map((li) => li.type);
      lis.forEach((li, i) => {
        if (li.up) li.up.disabled = !canMove(types, i, -1);
        if (li.down) li.down.disabled = !canMove(types, i, 1);
      });
      const full = !canAdd(types, "notify");
      seg.addNotify.disabled = full;
      seg.addNotify.title = full ? "Hier staat al een pushmelding." : "Een pushbericht naar de apps waar meldingen aan staan";
    }
    empty.hidden = all.length > 0;
    if (addReg) addReg.hidden = endList.children.length > 0;
  };
  const ctx = {
    move: (li, by) => {
      const seg = segOf(li);
      const lis = segItems(seg);
      const i = lis.indexOf(li);
      if (!canMove(lis.map((x) => x.type), i, by)) return;
      if (by < 0) seg.list.insertBefore(li, lis[i - 1]);
      else seg.list.insertBefore(lis[i + 1], li);
      renumber();
      (by < 0 ? li.up : li.down).focus();
    },
    remove: (li) => {
      const all = items();
      const i = all.indexOf(li);
      const seg = segOf(li);
      if (seg && seg.waitLi === li) { seg.box.remove(); segs.splice(segs.indexOf(seg), 1); } // the wait step and its part
      else li.remove();
      renumber();
      const left = items();
      const next = left[Math.min(i, left.length - 1)];
      (next ? next.querySelector(".auto-step-toggle") : root.querySelector(".auto-add:not(:disabled)"))?.focus?.();
    },
  };
  const add = (seg, a) => {
    const lis = segItems(seg);
    const types = lis.map((li) => li.type);
    if (!canAdd(types, a.type)) return;
    const li = stepItem(a, true, ctx);
    seg.list.insertBefore(li, lis[insertIndex(types, a.type)] || null);
    renumber();
    li.querySelector(".auto-step-body select, .auto-step-body input")?.focus();
  };
  const makeSeg = (wait, acts, open) => {
    const seg = { list: h("ol", { class: "auto-steps" }), waitLi: wait ? stepItem(wait, open, ctx) : null };
    for (const a of acts) seg.list.append(stepItem(a, false, ctx));
    seg.addNotify = addBtn("bell", "Pushmelding", "", false, () => add(seg, { type: "notify" }));
    const addRow = h("div", { class: "row auto-add-row" },
      addBtn("power", "Socket schakelen", canSwitch ? "" : "Er is geen socket die geschakeld kan worden (alleen Energy Sockets via API v1).", !canSwitch,
        () => add(seg, { type: "switch", device: "", on: false })),
      addBtn("sliders", "Apparaat bedienen", canSet ? "" : "Zet eerst ‘Bediening toestaan’ aan bij de plugin (Instellingen → Plugins).", !canSet,
        () => add(seg, { type: "plugin_set" })),
      seg.addNotify);
    seg.box = wait
      ? h("div", { class: "auto-seg auto-seg-wait" }, h("ol", { class: "auto-steps" }, seg.waitLi),
        h("div", { class: "auto-seg-body" }, h("p", { class: "secondary auto-seg-lead" }, "Daarna:"), seg.list, addRow))
      : h("div", { class: "auto-seg" }, seg.list, addRow);
    segs.push(seg);
    segBox.append(seg.box);
    return seg;
  };
  parts.segments.forEach((s) => makeSeg(s.wait, s.actions, false));
  if (parts.regulate) endList.append(stepItem(parts.regulate, false, ctx));

  const addReg = steps ? addBtn("thermometer", "Regelen", canReg ? "Houd een meetwaarde op een doel door een airco of elektrische radiator in stappen bij te stellen; altijd de laatste actie"
    : "Regelen kan bij een airco of elektrische radiator met bediening aan (Instellingen → Plugins).", !canReg, () => {
    const li = stepItem(defaultRegulate(), true, ctx);
    endList.append(li);
    renumber();
    li.querySelector(".auto-step-body select, .auto-step-body input")?.focus();
  }) : null;
  const addWait = steps ? addBtn("hourglass", "Wachtstap", "Wacht tot iets geldt (of een vaste tijd) en voer daarna de acties van die stap uit", false, () => {
    const seg = makeSeg({ type: "wait", max_s: 1800, fresh: true }, [], true);
    renumber();
    seg.waitLi.querySelector(".auto-step-body select, .auto-step-body input")?.focus();
  }) : null;
  renumber();
  const root = h("div", { class: "auto-actions", role: "group", "aria-label": label }, empty, segBox, endList,
    steps ? h("div", { class: "row auto-add-row auto-add-steps" }, addWait, addReg) : null,
    canSet ? null : h("small", { class: "secondary" }, "Airco, tado of Tuya bedienen: zet eerst ‘Bediening toestaan’ aan bij de plugin."));
  return {
    node: root,
    read: () => items().map((li) => li.read()),
    refresh: () => { for (const li of items()) li.body?.refresh?.(); },
  };
}

/**
 * The editor of automation rule (stored, a template or a copy). opts: onSaved(saved rule),
 * onCancel(), enabled() the rule's stored enabled flag now (a switch elsewhere may have changed it),
 * write(request) runs the save (the view uses it to keep its own loads in step), onDirty(dirty)
 * when that changes, stale() true when the stored rule changed elsewhere since the editor opened.
 * Returns {node, guard, refresh, body, saving}: refresh() redraws the measured values, body() is
 * what a save sends, saving() whether a save runs.
 */
export function automationForm(rule, opts = {}) {
  const name = h("input", { type: "text", maxlength: 80, value: rule.name || "", required: true });
  const start = choice([
    ["conditions", "Automatisch", "als de voorwaarden gelden"],
    ["manual", "Handmatig", "aan en uit op het dashboard of hier"],
  ], rule.manual ? "manual" : "conditions", "Starten");
  const match = choice([["all", "Alle voorwaarden gelden"], ["any", "Eén van de voorwaarden geldt"]], rule.match || "all", "Hoe de voorwaarden samengaan");
  const conditions = h("div", { class: "rule-rows auto-conds" });
  for (const c of rule.conditions || []) conditions.append(conditionRow(c, { help: true }));
  const addCond = h("button", { class: "btn auto-add", type: "button", onclick: () => {
    const row = conditionRow({ device: "", metric: "power_w", op: "<", value: 0 }, { help: true });
    conditions.append(row);
    row.querySelector("select")?.focus();
  } }, iconSpan("plus"), "Voorwaarde");
  const dur = durationInputs(rule.for_s);
  const message = h("input", { type: "text", maxlength: 300, value: rule.message || "", placeholder: "leeg = de voorwaarden met hun waarde" });
  const then = actionList(rule.actions || [], { steps: true, label: "Acties in volgorde" });
  const otherwise = actionList(rule.else_actions || [], { steps: false, label: "Acties daarna" });

  const error = h("div", { class: "form-error", role: "alert", hidden: true });
  const submit = h("button", { class: "btn primary", type: "submit" }, "Opslaan");
  const cancel = h("button", { class: "btn", type: "button" }, "Annuleren");
  const ifCard = card("branch", "Als",
    match.node,
    conditions,
    h("div", { class: "row" }, addCond),
    labelled("Gedurende", h("span", { class: "row" }, dur.amount, dur.unit), DURATION_HINT, "auto-duration"),
    h("small", { class: "secondary" }, "Een nieuwe of gewijzigde automatisering kijkt meteen naar de situatie van dat moment."));
  const thenCard = card("play", "Dan", h("p", { class: "secondary auto-lead" }, "In deze volgorde. Een wachtstap houdt de acties erna tegen tot iets geldt of de tijd om is; regelen is altijd de laatste actie."), then.node);
  const elseTitle = h("span", {}, "");
  const elseCard = h("section", { class: "card auto-card" }, h("h3", { class: "auto-card-title" }, iconSpan("undo"), elseTitle, h("span", { class: "auto-optional" }, "optioneel")),
    h("p", { class: "secondary auto-lead" }, "Eén keer, nadat de automatisering is afgegaan (of de handmatige actie aan stond): bijvoorbeeld de airco weer uit, of de CV weer op schema."),
    otherwise.node);
  const pushCard = card("bell", "Pushmeldingen",
    labelled("Tekst van de melding (optioneel)", message, "Voor de actie ‘Pushmelding sturen’. Het bericht komt aan op de apps waar meldingen aan staan (zie Meldingen)."));
  const form = h("form", { class: "auto-form" },
    rule.hint ? h("p", { class: "auto-hint" }, iconSpan("info"), h("span", {}, rule.hint)) : null,
    card("sliders", "Algemeen",
      labelled("Naam", name, "ook de titel van een pushmelding"),
      h("div", { class: "field" }, h("span", {}, "Starten"), start.node),
      h("small", { class: "secondary auto-manual-only" }, "Een handmatige actie zet je aan en uit op een dashboardtegel (Bediening → kies de actie) of hier. Heeft hij geen acties bij uitzetten, geen wachtstap en geen regelen, dan is het een knop die de acties één keer uitvoert.")),
    ifCard, thenCard, elseCard, pushCard, error,
    h("div", { class: "row form-actions auto-form-actions" }, submit, cancel));

  const manual = () => start.value() === "manual";
  /** What a save sends now. */
  const read = () => ruleBody(rule, {
    kind: "automation", name: name.value, message: message.value, match: match.value(), forS: dur.seconds(), manual: manual(),
    conditions: [...conditions.children].map((row) => row.read()), actions: then.read(), elseActions: otherwise.read(),
    enabled: opts.enabled?.(),
  });
  const syncStart = () => {
    form.classList.toggle("manual", manual());
    ifCard.hidden = manual();
    elseTitle.textContent = manual() ? "Bij uitzetten" : "Als de voorwaarden niet meer gelden";
  };
  start.node.addEventListener("change", syncStart);
  syncStart();

  // a field in a closed action opens it when the browser reports it as invalid
  form.addEventListener("invalid", (e) => e.target.closest?.(".auto-step")?.setOpen?.(true), true);

  // Unsaved is what a save would send, not the fields: adding, removing or
  // moving an action (a push message has no field) changes it too. Whether
  // the rule is on is not an edit (the switch saves that itself).
  const snapshot = () => { const { enabled: _e, ...body } = read(); return JSON.stringify(body); };
  const guard = track(form, snapshot);
  let wasDirty = false;
  const check = () => {
    guard.changed();
    const now = guard.dirty();
    if (now !== wasDirty) { wasDirty = now; opts.onDirty?.(now); }
  };
  form.addEventListener("input", check);
  form.addEventListener("change", check);
  // buttons that add, move or remove an action or a condition change no field
  new MutationObserver(check).observe(form, { childList: true, subtree: true });
  cancel.addEventListener("click", () => { guard.drop(); opts.onCancel?.(); });

  // While a save runs the whole form is locked (inert): nothing typed can get
  // lost when the save closes the editor.
  let saving = false;
  const lock = (on) => {
    saving = on;
    form.inert = on;
    form.toggleAttribute("aria-busy", on);
    submit.textContent = on ? "Opslaan…" : "Opslaan";
  };
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (saving) return;
    error.hidden = true;
    if (opts.stale?.() && !window.confirm(STALE)) return;
    const sent = guard.begin();
    const body = read();
    const request = () => (rule.id ? api("PUT", `/api/rules/${rule.id}`, body) : api("POST", "/api/rules", body));
    lock(true);
    let saved;
    try {
      saved = await (opts.write ? opts.write(request) : request());
    } catch (err) {
      lock(false);
      error.textContent = err.message;
      error.hidden = false;
      return;
    }
    guard.saved(sent);
    guard.drop();
    lock(false);
    await opts.onSaved?.(saved);
  });
  guard.loaded();
  return { node: form, guard, refresh: () => then.refresh(), body: read, saving: () => saving };
}
