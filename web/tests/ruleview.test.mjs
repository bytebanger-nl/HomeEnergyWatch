// Run: node --test web/tests/ruleview.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { ruleBody, copyOf, ruleState, canMove, canAdd, insertIndex, segmentsOf, flatten, ruleKey } from "../static/ruleview.js";

const form = (over = {}) => ({
  kind: "automation", name: "A", message: "", match: "all", forS: 60, manual: false,
  conditions: [{ device: "price", metric: "price", op: "<", value: 0 }],
  actions: [{ type: "notify" }], elseActions: [], ...over,
});

test("a save sends every field, the stored enabled flag kept", () => {
  assert.deepEqual(ruleBody({ enabled: false }, form()), {
    kind: "automation", name: "A", enabled: false, message: "", match: "all", for_s: 60,
    conditions: [{ device: "price", metric: "price", op: "<", value: 0 }],
    actions: [{ type: "notify" }], else_actions: [], manual: false,
  });
  assert.equal(ruleBody({}, form()).enabled, true, "a new rule is on");
  assert.equal(ruleBody({ enabled: true }, form({ enabled: false })).enabled, false, "the flag stored now wins over the one at opening");
});

test("an automation made manual is switched on and loses its conditions and time-window stop", () => {
  const reg = { type: "regulate", device: "plugin:a", key: "preset", stop_window: true, off_at_end: true, target: 19 };
  const b = ruleBody({ enabled: false, manual: false }, form({ manual: true, actions: [{ type: "notify" }, reg] }));
  assert.equal(b.enabled, true);
  assert.deepEqual(b.conditions, []);
  assert.deepEqual(b.actions[1], { ...reg, stop_window: false, off_at_end: false });
  assert.equal(b.actions[0].type, "notify", "the order of the actions is kept");
  // a manual action that stays manual keeps its own flag
  assert.equal(ruleBody({ enabled: false, manual: true }, form({ manual: true })).enabled, false);
});

test("copies: automatic off, manual on, without id and state", () => {
  const auto = copyOf({ id: 3, name: "X", enabled: true, manual: false, state: { armed: true }, actions: [] });
  assert.equal(auto.enabled, false);
  assert.equal(auto.name, "X Kopie");
  assert.equal("id" in auto || "state" in auto, false);
  assert.match(auto.hint, /staat de kopie uit/);
  const manual = copyOf({ id: 4, name: "Y", enabled: false, manual: true, actions: [] });
  assert.equal(manual.enabled, true);
});

test("the short state of a rule", () => {
  assert.deepEqual(ruleState({ enabled: false, state: { run: { type: "regulate" } } }), { tone: "off", text: "Uitgeschakeld" });
  assert.equal(ruleState({ enabled: true, state: { run: { type: "regulate", step: 3 } } }).text, "Regelt");
  assert.equal(ruleState({ enabled: true, state: { run: { type: "wait", step: 2 } } }).text, "Wacht (actie 2)");
  assert.deepEqual(ruleState({ enabled: true, manual: true, state: { momentary: true } }), { tone: "ready", text: "Klaar om uit te voeren" });
  assert.deepEqual(ruleState({ enabled: true, manual: true, state: { active: true } }), { tone: "busy", text: "Aan" });
  assert.deepEqual(ruleState({ enabled: true, manual: true, state: {} }), { tone: "idle", text: "Uit" });
  assert.equal(ruleState({ enabled: true, state: { armed: true } }).text, "Klaar om af te gaan");
  assert.equal(ruleState({ enabled: true, state: { active_since: "x" } }).text, "Uitgevoerd");
  assert.equal(ruleState({ enabled: true, state: { active_since: "x", armed: true } }).text, "Voorwaarden gelden");
  assert.equal(ruleState({ enabled: true, state: {} }).tone, "idle");
});

test("actions split in parts as the gateway runs them, and back unchanged", () => {
  const acts = [
    { type: "plugin_set", key: "a" }, { type: "switch" }, { type: "notify" },
    { type: "wait", max_s: 60 }, { type: "notify" }, { type: "notify" },
    { type: "wait", max_s: 120 },
    { type: "regulate" },
  ];
  const s = segmentsOf(acts);
  assert.equal(s.segments.length, 3);
  assert.equal(s.segments[0].wait, null);
  assert.deepEqual(s.segments[0].actions.map((a) => a.type), ["plugin_set", "switch", "notify"]);
  assert.equal(s.segments[1].wait.max_s, 60);
  assert.deepEqual(s.segments[2].actions, []);
  assert.equal(s.regulate.type, "regulate");
  assert.deepEqual(flatten(s), acts, "a stored order (even one the editor would not make) comes back as it was");
  assert.deepEqual(flatten(segmentsOf([])), []);
});

test("new actions go where the editor always put them: sockets, devices, one push message", () => {
  assert.equal(insertIndex([], "switch"), 0);
  assert.equal(insertIndex(["switch", "plugin_set", "notify"], "switch"), 1);
  assert.equal(insertIndex(["switch", "plugin_set", "notify"], "plugin_set"), 2);
  assert.equal(insertIndex(["switch", "plugin_set"], "notify"), 2);
  assert.equal(insertIndex(["plugin_set", "notify"], "switch"), 0);
  assert.equal(insertIndex(["plugin_set", "switch"], "switch"), 2, "a stored odd order: after the last socket");
  assert.equal(canAdd(["switch"], "notify"), true);
  assert.equal(canAdd(["switch", "notify"], "notify"), false, "one push message per part");
  assert.equal(canAdd(["notify"], "switch"), true);
});

test("an action only changes places with one of its own kind", () => {
  const t = ["switch", "switch", "plugin_set", "plugin_set", "notify"];
  assert.equal(canMove(t, 0, 1), true);
  assert.equal(canMove(t, 1, 1), false, "a socket does not pass a device");
  assert.equal(canMove(t, 2, -1), false);
  assert.equal(canMove(t, 2, 1), true);
  assert.equal(canMove(t, 3, 1), false, "a device does not pass the push message");
  assert.equal(canMove(t, 4, -1), false, "the push message does not move");
  assert.equal(canMove(t, 0, -1), false);
});

test("ruleKey: only what a rule does counts, not whether it is on or its state", () => {
  const r = { id: 1, kind: "automation", name: "A", enabled: true, actions: [{ type: "regulate", target: 19, band: 0.2 }], state: { armed: true } };
  assert.equal(ruleKey(r), ruleKey({ ...r, enabled: false, state: {} }));
  assert.notEqual(ruleKey(r), ruleKey({ ...r, actions: [{ type: "regulate", target: 19.5, band: 0.2 }] }));
  assert.equal(ruleKey({ b: 1, a: [{ y: 1, x: 2 }] }), ruleKey({ a: [{ x: 2, y: 1 }], b: 1 }), "key order does not matter");
});
