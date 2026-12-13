// The time chart (charts.js) on the fake DOM: signed bars on the left axis
// (a negative price below the zero line, unknown not drawn), and the keyboard
// focus outside the svg image with a live text of the values.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install, Element } from "./fakedom.mjs";

install();
globalThis.ResizeObserver ??= class { observe() {} disconnect() {} };
Element.prototype.getBoundingClientRect = () => ({ left: 0, top: 0, width: 400, height: 200 });
globalThis.window.innerWidth = 800;
globalThis.window.innerHeight = 600;
globalThis.document.getElementById = () => null; // no tooltip element: the live text still speaks
const { timeChart } = await import("../static/charts.js");
const { h } = await import("../static/util.js");

const H = 36e5;
test("signed price bars: negative below the zero line, unknown not drawn; focus and values outside the svg", () => {
  const box = h("div", {});
  timeChart(box, { from: 0, to: 4 * H, tz: "UTC", label: "Prijs", format: (l, p) => String(p.v),
    layers: [{ kind: "bars", axis: "left", step: H, name: "prijs", color: "red", points: [{ t: H, v: 0.2 }, { t: 2 * H, v: -0.1 }, { t: 3 * H, v: null }] }] });
  const svg = box.children[0];
  const rects = svg.all().filter((e) => e.tagName === "RECT" && /bar/.test(e.getAttribute("class") || ""));
  assert.equal(rects.length, 2, "the unknown price has no bar");
  assert.equal(rects.filter((r) => /neg/.test(r.getAttribute("class"))).length, 1);
  assert.equal(svg.all().filter((e) => e.getAttribute("class") === "baseline").length, 1, "a zero line with a negative price");
  assert.equal(svg.getAttribute("role"), "img");
  assert.equal(svg.all().some((e) => e.getAttribute("tabindex") != null), false, "nothing focusable inside the image");
  assert.equal(box.getAttribute("tabindex"), "0");
  const live = box.children.find((e) => e.getAttribute("aria-live") === "polite");
  assert.ok(live, "a live text outside the svg");
  box.onkeydown({ key: "ArrowRight", preventDefault() {} });
  assert.match(live.textContent, /prijs: -0\.1/);
});

test("shaded ranges (unknown) behind the bars with their label, and labels every xStep", () => {
  const box = h("div", {});
  box.clientWidth = 400;
  const M = 60e3;
  timeChart(box, { from: 0, to: 120 * M, tz: "UTC", xStep: 30 * M, label: "Neerslag",
    shade: [{ from: 40 * M, to: 120 * M, label: "onbekend" }, { from: 200 * M, to: 300 * M, label: "buiten beeld" }],
    layers: [{ kind: "bars", axis: "left", step: 5 * M, name: "neerslag", color: "blue", points: [{ t: 2.5 * M, v: 1 }, { t: 42.5 * M, v: null }] }] });
  const svg = box.children[0];
  const shades = svg.all().filter((e) => e.getAttribute("class") === "shade");
  assert.equal(shades.length, 1, "a range outside the chart is not drawn");
  assert.equal(svg.all().filter((e) => e.getAttribute("class") === "shade-label").map((e) => e.textContent).join(), "onbekend");
  const labels = svg.all().filter((e) => e.tagName === "TEXT" && /^\d\d:\d\d$/.test(e.textContent)).map((e) => e.textContent);
  assert.deepEqual(labels, ["00:00", "00:30", "01:00", "01:30", "02:00"]);
  assert.equal(svg.all().filter((e) => /bar/.test(e.getAttribute("class") || "")).length, 1, "the unknown slot has no bar");
});

