// The automation rules seen without the page: what a save sends, what a copy
// starts as, the short state of a rule and how the editor places actions.
// No DOM and no app state, so the editor (autoform.js), the overview
// (automations.js) and the tests share one definition.

/**
 * The body a save sends for rule (as opened) with the values f of the form:
 * {kind, name, message, match, forS, manual, conditions, actions, elseActions,
 * enabled}. enabled is the rule's stored flag at save time (defaults to the
 * one it was opened with). An automation made into a manual action is
 * switched on: it only starts when the user starts it, and a switched-off
 * action cannot be started from the dashboard. A manual action has no time
 * window to stop at.
 */
export function ruleBody(rule, f) {
  const manual = !!f.manual;
  const stored = f.enabled ?? rule.enabled ?? true;
  const body = {
    kind: f.kind, name: f.name, enabled: manual && !rule.manual ? true : stored, message: f.message, match: f.match,
    for_s: f.forS,
    conditions: manual ? [] : f.conditions,
    actions: f.actions,
    else_actions: f.elseActions,
    manual,
  };
  if (manual) body.actions = body.actions.map((a) => (a.type === "regulate" ? { ...a, stop_window: false, off_at_end: false } : a));
  return body;
}

/**
 * The draft a copy of rule r starts as. An automatic copy is off until it is
 * switched on, so it does not steer the same device as the original; a manual
 * action only starts when it is started, so its copy stays on.
 */
export function copyOf(r) {
  const { id: _id, state: _s, ...rule } = structuredClone(r);
  return r.manual
    ? { ...rule, name: `${r.name} Kopie`, enabled: true, hint: `Kopie van ‘${r.name}’.` }
    : { ...rule, name: `${r.name} Kopie`, enabled: false,
      hint: `Kopie van ‘${r.name}’. Na opslaan staat de kopie uit; schakel hem in als hij moet gaan sturen (kies je bij Starten ‘handmatig’, dan staat hij meteen aan).` };
}

/**
 * The short state of a rule for a list row: {tone, text}. tone is "off"
 * (switched off), "busy" (doing something now: running, waiting, regulating,
 * a manual action that is on), "ready" (waits for its conditions) or "idle"
 * (fired, or waits until the conditions were false once).
 */
export function ruleState(r) {
  const s = r.state || {};
  if (!r.enabled) return { tone: "off", text: "Uitgeschakeld" };
  if (s.run) return { tone: "busy", text: s.run.type === "wait" ? `Wacht (actie ${s.run.step})` : "Regelt" };
  if (r.manual) {
    if (s.momentary) return s.active ? { tone: "busy", text: "Bezig" } : { tone: "ready", text: "Klaar om uit te voeren" };
    return s.active ? { tone: "busy", text: "Aan" } : { tone: "idle", text: "Uit" };
  }
  if (s.active_since && s.armed) return { tone: "ready", text: "Voorwaarden gelden" };
  if (s.active_since) return { tone: "idle", text: "Uitgevoerd" };
  if (s.armed) return { tone: "ready", text: "Klaar om af te gaan" };
  return { tone: "idle", text: "Wacht tot de voorwaarden niet gelden" };
}

// ---------- the actions of a rule, as the editor builds them ----------
//
// The gateway runs the actions in order; a wait step holds back everything
// after it. The editor shows them in parts: the first actions, then every
// wait step with the actions after it, and regulating (at most one) at the
// end. Within a part it keeps the authoring rules the editor always had:
// sockets, then devices, then at most one push message; a new action goes in
// that place and an action only changes places with one of its own kind. A
// stored rule keeps its own order.

/** The parts of actions: {segments: [{wait, actions}], regulate}; the first segment has no wait. */
export function segmentsOf(actions) {
  const segments = [{ wait: null, actions: [] }];
  let regulate = null;
  for (const a of actions) {
    if (a.type === "wait") segments.push({ wait: a, actions: [] });
    else if (a.type === "regulate") regulate = a;
    else segments[segments.length - 1].actions.push(a);
  }
  return { segments, regulate };
}

/** The actions of segments (and regulate) in the order the gateway runs them. */
export function flatten({ segments, regulate }) {
  return [...segments.flatMap((s) => (s.wait ? [s.wait, ...s.actions] : s.actions)), ...(regulate ? [regulate] : [])];
}

const RANK = { switch: 0, plugin_set: 1, notify: 2 };

/** Whether a part with actions of types may get one more of type: a push message once per part. */
export function canAdd(types, type) {
  return type !== "notify" || !types.includes("notify");
}

/** Where a new action of type goes in a part with actions of types: after the last one of its own or an earlier kind. */
export function insertIndex(types, type) {
  let at = 0;
  types.forEach((t, i) => { if (RANK[t] <= RANK[type]) at = i + 1; });
  return at;
}

/** Whether action i of a part may change places with its neighbour by (−1, +1): only sockets with sockets and devices with devices. */
export function canMove(types, i, by) {
  const j = i + by;
  if (j < 0 || j >= types.length) return false;
  return (types[i] === "switch" || types[i] === "plugin_set") && types[j] === types[i];
}

/** What says whether two stored versions of a rule differ in what it does (not whether it is on, or its state). */
export function ruleKey(r) {
  const canon = (v) => (Array.isArray(v) ? v.map(canon) : v && typeof v === "object"
    ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, canon(v[k])])) : v);
  const { id: _i, state: _s, enabled: _e, hint: _h, ...rest } = r;
  return JSON.stringify(canon(rest));
}
