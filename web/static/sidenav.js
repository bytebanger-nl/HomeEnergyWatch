// Shared parts of the side menus (.settings-nav) whose rows change while the
// page is open: Automatisering (automations.js) and Klimaat (klimaat.js). A
// row is a state dot, a name and a short status, updated in place, so a live
// update never takes the focus, the search or the scroll position.
import { h } from "./util.js";

/** One row linking to href; set() updates it in place, only what changed. */
export function navRow(href) {
  const dot = h("span", { class: "auto-dot" });
  const name = h("span", { class: "auto-row-name" });
  const text = h("small", { class: "auto-row-status" });
  const a = h("a", { href }, dot, h("span", { class: "auto-row-text" }, name, text));
  const li = h("li", {}, a);
  return {
    li, a,
    /** tone: the dot (data-tone); words: what the search matches; current: the chosen row. */
    set({ tone, title, status, words, current }) {
      dot.dataset.tone = tone || "";
      if (name.textContent !== title) name.textContent = title;
      if (text.textContent !== status) text.textContent = status;
      li.dataset.words = (words ?? `${title} ${status}`).toLowerCase();
      if (current) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    },
  };
}

/** Puts lis in ul in this order, moving only what is out of place: moving a focused row would take its focus. */
export function placeRows(ul, lis) {
  lis.forEach((li, i) => { if (ul.children[i] !== li) ul.insertBefore(li, ul.children[i] || null); });
}

/** Shows the rows of groups [{box, ul}] whose words contain q, and a group only with a row shown; returns whether any row is shown. */
export function filterRows(groups, q) {
  q = q.trim().toLowerCase();
  let any = false;
  for (const g of groups) {
    let shown = 0;
    for (const li of g.ul.children) {
      const match = !q || (li.dataset.words || "").includes(q);
      li.hidden = !match;
      if (match) shown++;
    }
    g.box.hidden = shown === 0;
    any ||= shown > 0;
  }
  return any;
}
