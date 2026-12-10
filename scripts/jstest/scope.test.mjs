// Run: node --test scripts/jstest/
import { test } from "node:test";
import assert from "node:assert/strict";
import { scope } from "../../web/static/scope.js";

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

test("a timer started before close runs until close", async () => {
  const s = scope();
  let n = 0;
  s.every(() => n++, 5);
  await wait(30);
  s.close();
  const seen = n;
  await wait(30);
  assert.equal(n, seen, "interval kept running after close");
});

test("an async call that finishes after close starts no timer", async () => {
  // this is the plugins.connect() case: the view is left during the request
  const s = scope();
  let ran = false;
  const request = wait(10).then(() => s.every(() => { ran = true; }, 5));
  s.close(); // the user navigates away while the request is pending
  await request;
  await wait(30);
  assert.equal(ran, false, "a timer was registered after the view was closed");
  assert.equal(s.closed, true);
});

test("a delayed status poll after close does not call back into the view", async () => {
  // this is the ista block: its update() schedules the next poll after an await
  const s = scope();
  let calls = 0;
  const update = async () => {
    await wait(10);
    s.timeout(() => { calls++; update(); }, 5);
  };
  update();
  s.close();
  await wait(60);
  assert.equal(calls, 0);
});

test("own() runs an unsubscribe at once when already closed", () => {
  const s = scope();
  s.close();
  let unsubscribed = 0;
  s.own(() => unsubscribed++);
  assert.equal(unsubscribed, 1);
});

test("own() runs every registered unsubscribe on close, once", () => {
  const s = scope();
  let a = 0, b = 0;
  s.own(() => a++);
  s.own(() => b++);
  s.close();
  s.close();
  assert.equal(a, 1);
  assert.equal(b, 1);
});

test("stop() cancels one timer and is safe twice", async () => {
  const s = scope();
  let n = 0;
  const t = s.timeout(() => n++, 5);
  s.stop(t);
  s.stop(t);
  s.stop(null);
  await wait(20);
  assert.equal(n, 0);
});
