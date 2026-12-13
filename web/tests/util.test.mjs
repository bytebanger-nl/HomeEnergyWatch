// Tests of the shared helpers in util.js that need a DOM (fakedom).
import { test } from "node:test";
import assert from "node:assert/strict";
import { install, Element } from "./fakedom.mjs";

install();
Element.prototype.focus = function () { globalThis.document.activeElement = this; };
Element.prototype.click = function () { for (const fn of this.listeners.click || []) fn({ target: this }); };
const { h, keepUi } = await import("../static/util.js");

test("keepUi: a live redraw keeps open details, an expanded toggle and the focus", () => {
  const root = h("div", {});
  let opened = 0;
  const draw = () => {
    const toggle = h("button", { type: "button", "aria-expanded": "false" }, "Als tabel");
    toggle.addEventListener("click", () => { opened++; toggle.setAttribute("aria-expanded", "true"); });
    root.replaceChildren(
      h("details", {}, h("summary", {}, "Waarom dit advies?"), h("p", {}, "uitleg")),
      h("details", {}, h("summary", {}, "Als tabel"), h("p", {}, "rijen")),
      toggle,
      h("a", { href: "#/x" }, "Profiel bekijken"));
  };
  draw();
  const [why, , toggle, link] = root.children;
  why.open = true;
  toggle.click();
  link.focus();
  keepUi(root, draw);
  const [why2, tbl2, toggle2, link2] = root.children;
  assert.notEqual(why2, why, "redrawn");
  assert.equal(why2.open, true, "the open details stay open");
  assert.notEqual(tbl2.open, true, "a closed one stays closed");
  assert.equal(toggle2.getAttribute("aria-expanded"), "true", "the expanded toggle is opened again");
  assert.equal(opened, 2);
  assert.equal(globalThis.document.activeElement, link2, "the focus is on the same element");
});

test("keepUi: a toggle whose text changes when opened stays open by its data-key", () => {
  const root = h("div", {});
  const draw = () => {
    const t = h("button", { type: "button", "aria-expanded": "false", "data-key": "tbl" }, "Als tabel");
    t.addEventListener("click", () => { const o = t.getAttribute("aria-expanded") !== "true"; t.setAttribute("aria-expanded", String(o)); t.textContent = o ? "Tabel verbergen" : "Als tabel"; });
    root.replaceChildren(t);
  };
  draw();
  root.children[0].click();
  assert.equal(root.children[0].textContent, "Tabel verbergen");
  keepUi(root, draw);
  assert.equal(root.children[0].getAttribute("aria-expanded"), "true", "opened again after the redraw");
  assert.equal(root.children[0].textContent, "Tabel verbergen");
});
