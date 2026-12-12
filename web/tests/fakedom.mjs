// A minimal DOM for the node tests of the PWA: enough for util.h, the tile and
// charts.heatGrid. Like a browser, append and replaceChildren turn null and
// undefined into the text "null" and "undefined", so a test sees that bug.
class Node {
  constructor() { this.childNodes = []; this.parentNode = null; }
  get textContent() { return this.childNodes.map((c) => c.textContent).join(""); }
  set textContent(v) { this.childNodes = v === "" || v == null ? [] : [new Text(String(v))]; }
}
class Text extends Node {
  constructor(data) { super(); this.data = data; }
  get textContent() { return this.data; }
  set textContent(v) { this.data = String(v); }
}
const toNode = (c) => (c instanceof Node ? c : new Text(String(c)));
export class Element extends Node {
  constructor(tag) {
    super();
    this.tagName = tag.toUpperCase();
    this.attributes = new Map();
    this.listeners = {};
    const props = new Map();
    this.style = { setProperty: (k, v) => props.set(k, v), getPropertyValue: (k) => props.get(k) ?? "" };
    this.dataset = {};
    this.classList = { add: (c) => { this.className = `${this.className || ""} ${c}`.trim(); } };
  }
  get children() { return this.childNodes.filter((c) => c instanceof Element); }
  get firstChild() { return this.childNodes[0] || null; }
  setAttribute(k, v) { this.attributes.set(k, String(v)); if (k === "class") this.className = String(v); }
  getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null; }
  removeAttribute(k) { this.attributes.delete(k); }
  hasAttribute(k) { return this.attributes.has(k); }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
  removeEventListener() {}
  appendChild(c) { const n = toNode(c); n.parentNode = this; this.childNodes.push(n); return n; }
  append(...cs) { for (const c of cs) this.appendChild(c); }
  replaceChildren(...cs) { this.childNodes = []; this.append(...cs); }
  remove() { if (this.parentNode) this.parentNode.childNodes = this.parentNode.childNodes.filter((c) => c !== this); }
  /** Every element below this one, depth first. */
  all() { return this.children.flatMap((c) => [c, ...c.all()]); }
  set innerHTML(v) { this.childNodes = []; this.rawHTML = v; }
  get innerHTML() { return this.rawHTML || ""; }
}
export function install() {
  globalThis.document = {
    createElement: (tag) => new Element(tag),
    createTextNode: (t) => new Text(t),
    createElementNS: (_, tag) => new Element(tag),
    addEventListener() {}, removeEventListener() {}, visibilityState: "visible",
  };
  globalThis.window ??= {};
  globalThis.window.addEventListener ??= () => {};
  globalThis.window.removeEventListener ??= () => {};
}
