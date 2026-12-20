// A minimal DOM for the node tests of the PWA: enough for util.h, the tiles,
// the cards and the charts. Like a browser, append and replaceChildren turn null and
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
  setAttribute(k, v) {
    this.attributes.set(k, String(v));
    if (k === "class") this.className = String(v);
    // as a browser: data-foo-bar is dataset.fooBar
    if (k.startsWith("data-")) this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = String(v);
  }
  getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null; }
  removeAttribute(k) { this.attributes.delete(k); }
  hasAttribute(k) { return this.attributes.has(k); }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
  removeEventListener() {}
  appendChild(c) { const n = toNode(c); n.parentNode = this; this.childNodes.push(n); return n; }
  append(...cs) { for (const c of cs) this.appendChild(c); }
  replaceChildren(...cs) { this.childNodes = []; this.append(...cs); }
  /** Moves (or adds) c before ref, or to the end without ref. */
  insertBefore(c, ref) {
    const n = toNode(c);
    if (n.parentNode) n.parentNode.childNodes = n.parentNode.childNodes.filter((x) => x !== n);
    n.parentNode = this;
    const i = ref ? this.childNodes.indexOf(ref) : -1;
    if (i < 0) this.childNodes.push(n); else this.childNodes.splice(i, 0, n);
    return n;
  }
  remove() { if (this.parentNode) this.parentNode.childNodes = this.parentNode.childNodes.filter((c) => c !== this); }
  /** Whether n is this element or below it. */
  contains(n) { for (let x = n; x; x = x.parentNode) if (x === this) return true; return false; }
  /** The first element below this one that matches an attribute selector [name="value"] (all a test needs). */
  querySelector(sel) {
    const m = /^\[([\w-]+)="((?:[^"\\]|\\.)*)"\]$/.exec(sel);
    if (!m) throw new Error(`fakedom: unsupported selector ${sel}`);
    const want = m[2].replace(/\\(.)/g, "$1");
    return this.all().find((e) => e.getAttribute(m[1]) === want || (m[1].startsWith("data-") && e.dataset[m[1].slice(5)] === want)) || null;
  }
  focus() { globalThis.document.activeElement = this; }
  /** The nearest element up from this one with class c (".c", all a test needs). */
  closest(sel) {
    const c = sel.replace(/^\./, "");
    for (let x = this; x instanceof Element; x = x.parentNode) if ((x.className || "").split(" ").includes(c)) return x;
    return null;
  }
  /** Every element below this one with class c (".c"). */
  querySelectorAll(sel) {
    const c = sel.replace(/^\./, "");
    return this.all().filter((e) => (e.className || "").split(" ").includes(c));
  }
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
    addEventListener() {}, removeEventListener() {}, visibilityState: "visible", activeElement: null,
  };
  globalThis.window ??= {};
  globalThis.window.addEventListener ??= () => {};
  globalThis.window.removeEventListener ??= () => {};
}
