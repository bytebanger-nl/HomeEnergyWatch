// Run: node --test scripts/jstest/*.test.mjs
// The guard is tested on a small fake form: the real module, no browser.
import { test } from "node:test";
import assert from "node:assert/strict";

const asks = [];
let answer = false;
globalThis.window = { addEventListener() {}, confirm: (m) => { asks.push(m); return answer; } };
const { track, hasUnsaved, confirmLeave, saveTracked } = await import("../../web/static/unsaved.js");

// a form with text fields; type() fires the input event the way a browser does
function fakeForm(values) {
  const listeners = {};
  const fields = values.map((value) => ({ type: "text", value, hasAttribute: () => false }));
  const form = {
    isConnected: true,
    querySelectorAll: () => fields,
    addEventListener: (t, fn) => { (listeners[t] ||= []).push(fn); },
    type(index, value) { fields[index].value = value; for (const fn of listeners.input || []) fn({ target: form }); },
    fields,
  };
  return form;
}

test("values shown after loading are not an edit", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("an edit after loading is unsaved", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  assert.equal(hasUnsaved(), true);
  assert.equal(g.dirty(), true);
  g.drop();
});

test("values filled in before loaded() raise no warning (async initialisation)", () => {
  const form = fakeForm([""]);
  const g = track(form);
  form.type(0, "70"); // the app fills the form after its GET
  assert.equal(hasUnsaved(), false);
  g.loaded();
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("a successful save clears the warning", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  const sent = g.begin();
  g.saved(sent);
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("a failed save keeps the form changed", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  g.begin(); // the request fails: saved() is never called
  assert.equal(hasUnsaved(), true);
  g.drop();
});

test("typing during a slow save stays unsaved after it succeeds", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  const sent = g.begin();      // sends 85
  form.type(0, "90");          // typed while the request is in flight
  g.saved(sent);               // the request succeeds
  assert.equal(g.dirty(), true, "the newer edit must not be cleared");
  assert.equal(form.fields[0].value, "90", "the typed value is kept");
  g.drop();
});

test("a programmatic change (reset button) counts once the app reports it", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.fields[0].value = ""; // set by the app, no input event
  assert.equal(hasUnsaved(), false);
  g.changed();
  assert.equal(hasUnsaved(), true);
  g.drop();
});

test("cancelling the leave keeps the form and the warning", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  answer = false;
  assert.equal(confirmLeave(), false);
  assert.equal(hasUnsaved(), true);
  assert.equal(asks.length, 1);
  g.drop();
});

test("confirming the leave clears the warning", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  answer = true;
  assert.equal(confirmLeave(), true);
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("a form that left the page no longer counts", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  form.isConnected = false;
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("no warning when nothing was changed and the form was never tracked", () => {
  const form = fakeForm(["80"]);
  form.type(0, "1"); // not tracked: no listener, no effect
  assert.equal(hasUnsaved(), false);
});

test("reset: a value changed before the click is reset to the stored value", () => {
  const form = fakeForm(["80", "5"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");                  // changed before the reset click
  const sent = g.begin();              // the reset request starts
  g.reset(["", ""], sent);             // the stored values after a reset
  assert.deepEqual(form.fields.map((f) => f.value), ["", ""]);
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("reset: input typed during a delayed reset response is kept", () => {
  const form = fakeForm(["80", "5"]);
  const g = track(form);
  g.loaded();
  const sent = g.begin();              // reset starts
  form.type(1, "7");                   // typed while the response is pending
  g.reset(["", ""], sent);             // the response arrives
  assert.equal(form.fields[0].value, "", "untouched field shows the stored value");
  assert.equal(form.fields[1].value, "7", "the new input is kept");
  assert.equal(g.dirty(), true, "the kept input is still unsaved");
  g.drop();
});

test("reset: the stored values, not a guess, become the baseline", () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "90");
  g.reset(["60"], g.begin());          // the server stored 60 (for example a default)
  assert.equal(form.fields[0].value, "60");
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("saveTracked: a clean save redraws the form", async () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  let redrawn = null;
  const out = await saveTracked(g, async () => "ok", (r) => { redrawn = r; });
  assert.equal(out.kept, false);
  assert.equal(redrawn, "ok");
  assert.equal(hasUnsaved(), false);
  g.drop();
});

test("saveTracked: input typed during the save is kept and not redrawn over", async () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  let redrawn = false;
  const pending = saveTracked(g, async () => { form.type(0, "86"); return "ok"; }, () => { redrawn = true; });
  const out = await pending;
  assert.equal(out.kept, true);
  assert.equal(redrawn, false);
  assert.equal(form.fields[0].value, "86");
  assert.equal(g.dirty(), true);
  g.drop();
});

test("saveTracked: a failed save changes nothing and stays unsaved", async () => {
  const form = fakeForm(["80"]);
  const g = track(form);
  g.loaded();
  form.type(0, "85");
  let redrawn = false;
  await assert.rejects(saveTracked(g, async () => { throw new Error("buiten bereik"); }, () => { redrawn = true; }));
  assert.equal(redrawn, false);
  assert.equal(hasUnsaved(), true);
  assert.equal(form.fields[0].value, "85");
  g.drop();
});

test("a form with its own snapshot: a change without a field (a step added or moved) is an edit", () => {
  const form = fakeForm([]);
  let steps = ["switch", "notify"];
  const g = track(form, () => JSON.stringify(steps));
  g.loaded();
  assert.equal(g.dirty(), false);
  steps = ["switch", "notify", "notify"];   // a push message added: no field changed
  g.changed();
  assert.equal(g.dirty(), true);
  steps = ["switch", "notify"];             // removed again: as stored
  g.changed();
  assert.equal(g.dirty(), false);
  steps = ["notify", "switch"];             // the same steps in another order
  g.changed();
  assert.equal(g.dirty(), true);
  const sent = g.begin();
  g.saved(sent);
  assert.equal(g.dirty(), false, "what was sent is the new baseline");
  g.drop();
});
