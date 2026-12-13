// The dashboard below its fixed top card: one board of tiles in the order
// the user chooses. With "Aanpassen" every tile can be moved (arrows, or
// dragged with a mouse) and hidden, hidden tiles can be added again, and the
// user's own Klimaat tiles (tiles.js) can be made and edited as before. The
// standard tiles are defined by live.js; this module only arranges them.
//
// The layout is stored on the gateway (/api/dashboard/layout, in the
// stream's snapshot as dashboard_layout) and shared by every client: the
// order of the keys and the hidden keys. Keys are the standard tiles' keys
// and "tile:<id>" for own tiles. A tile missing from the stored order (new
// in this version, or just made) goes to its default spot; keys of tiles
// that no longer exist are skipped. Hidden tiles are not made at all, so a
// hidden cost card fetches nothing.
import { state, subscribe } from "./app.js";
import { tileView, tileEditor, tilesApi } from "./tiles.js";
import { h, api, orderKeys } from "./util.js";

const OWN = "tile:";

/**
 * dashboard(defs, opts) makes the board. defs are the standard tiles in
 * their default order: {key, label, size ("s" value tile, "m" card, "full"
 * a whole row), atEnd (optional: at the end of a stored layout that does
 * not list it yet), make() → {node, update?(change), stop?()}}. The user's own
 * tiles go after the standard tile opts.ownAfter by default. Returns
 * {node, start(), update(change), stop()}; update passes a stream change on
 * to every tile that is shown.
 */
export function dashboard(defs, { ownAfter }) {
  const byKey = new Map(defs.map((d) => [d.key, d]));
  const board = h("div", { class: "board", "aria-label": "Dashboard" });
  const msg = h("p", { class: "notice-inline", role: "status", hidden: true });
  const addPanel = h("section", { class: "card board-add", hidden: true, "aria-label": "Tegel toevoegen" });
  const editBtn = h("button", { class: "btn-link", type: "button", onclick: () => setEditing(!editing) }, "Aanpassen");
  const addBtn = h("button", { class: "btn-ghost", type: "button", hidden: true, onclick: () => { adding = !adding; render(); } }, "Tegel toevoegen");
  const resetBtn = h("button", { class: "btn-ghost", type: "button", hidden: true, onclick: reset }, "Standaard herstellen");
  const node = h("div", { class: "board-wrap" },
    h("div", { class: "board-head" }, addBtn, resetBtn, editBtn), msg, addPanel, board);

  let own = []; // the user's own tiles, from /api/dashboard/tiles
  let ownKnown = false; // own was loaded; until then stored "tile:" keys are kept as they are
  let maxOwn = 20;
  let editing = false;
  let adding = false;
  let editorFor = null; // id of the own tile being edited, 0 for a new one
  let editor = null;
  let dragKey = null;
  const items = new Map(); // key -> {wrap, tile, view}; only tiles that are shown

  const layout = () => state.dashboardLayout || { order: [], hidden: [] };
  const ownTile = (key) => own.find((t) => OWN + t.id === key);
  const label = (key) => byKey.get(key)?.label || ownTile(key)?.name || key;
  const sequence = () => {
    const keys = defs.map((d) => d.key);
    const at = keys.indexOf(ownAfter) + 1;
    keys.splice(at, 0, ...own.map((t) => OWN + t.id));
    return keys;
  };
  // a standard tile marked atEnd that a stored layout does not list yet (it
  // is newer than the layout) goes to the end of it
  const atEnd = defs.filter((d) => d.atEnd).map((d) => d.key);
  const allKeys = () => orderKeys(sequence(), layout().order, OWN, atEnd);
  const hiddenKeys = () => new Set(layout().hidden || []);

  // save stores the layout. Hidden keys of tiles that no longer exist are
  // dropped (the order drops them through allKeys); while the own tiles are
  // unknown (not loaded, or a gateway without plugins), the stored keys of
  // own tiles are kept as they are.
  async function save(order, hidden) {
    const known = new Set(sequence());
    hidden = hidden.filter((k) => known.has(k));
    if (!ownKnown) {
      const stored = layout();
      order = [...order, ...(stored.order || []).filter((k) => k.startsWith(OWN))];
      hidden = [...hidden, ...(stored.hidden || []).filter((k) => k.startsWith(OWN))];
    }
    state.dashboardLayout = { order, hidden };
    render();
    try {
      // the gateway answers the effective layout (a reset gives the default hidden tiles)
      const saved = await api("PUT", "/api/dashboard/layout", { order, hidden });
      if (saved) { state.dashboardLayout = saved; render(); }
      msg.hidden = true;
    } catch (e) {
      msg.hidden = false;
      msg.textContent = `Indeling niet opgeslagen: ${e.message}`;
      // what the gateway has now (a later save may have succeeded)
      try { state.dashboardLayout = await api("GET", "/api/dashboard/layout"); } catch { /* keep what is shown */ }
      render();
    }
  }

  // move puts key before (or after) another key in the full order, hidden
  // tiles included, so their spot is kept for when they come back
  function move(key, target, after) {
    if (key === target) return;
    const order = allKeys().filter((k) => k !== key);
    const at = order.indexOf(target);
    if (at < 0) return;
    order.splice(after ? at + 1 : at, 0, key);
    save(order, [...hiddenKeys()]);
  }
  function step(key, dir) {
    const hidden = hiddenKeys();
    const shown = allKeys().filter((k) => !hidden.has(k));
    const i = shown.indexOf(key);
    const j = i + dir;
    if (i < 0 || j < 0 || j >= shown.length) return;
    move(key, shown[j], dir > 0);
  }
  const setHidden = (key, hide) => {
    const hidden = hiddenKeys();
    if (hide) hidden.add(key); else hidden.delete(key);
    save(allKeys(), [...hidden]);
  };
  async function reset() {
    if (!confirm("De standaardindeling van het dashboard terugzetten? Verborgen tegels komen terug; je eigen Klimaattegels blijven bestaan.")) return;
    save([], []);
  }

  function setEditing(on) {
    editing = on;
    adding = false;
    if (!on) editorFor = null;
    render();
  }

  // one tile on the board: the tile itself, a stand-in while it has nothing
  // to show (only seen while editing) and the edit buttons
  function makeItem(key) {
    const def = byKey.get(key);
    const t = ownTile(key);
    const view = def ? def.make() : tileView(t);
    view.node.dataset.widget = key;
    const size = def ? def.size : t.size === "wide" ? "wide" : "own";
    const bar = h("div", { class: "board-edit" });
    const wrap = h("div", { class: `board-item size-${size}` },
      view.node, h("div", { class: "card board-empty" }, `${label(key)}: nu niets te tonen`), bar);
    wrap.addEventListener("dragstart", (e) => { dragKey = key; e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", key); wrap.classList.add("dragging"); });
    wrap.addEventListener("dragend", () => { dragKey = null; wrap.classList.remove("dragging"); });
    wrap.addEventListener("dragover", (e) => { if (dragKey && dragKey !== key) { e.preventDefault(); wrap.classList.add("drop"); } });
    wrap.addEventListener("dragleave", () => wrap.classList.remove("drop"));
    wrap.addEventListener("drop", (e) => {
      e.preventDefault();
      wrap.classList.remove("drop");
      if (!dragKey) return;
      // dropped on the later half: after this tile
      const r = wrap.getBoundingClientRect();
      move(dragKey, key, e.clientX > r.left + r.width / 2);
    });
    return { wrap, bar, view, tile: t, def };
  }

  function editBar(it, key, first, last) {
    it.wrap.draggable = editing;
    it.bar.replaceChildren(...(editing ? [
      h("button", { class: "btn-ghost", type: "button", "aria-label": `${label(key)} naar voren`, disabled: first, onclick: () => step(key, -1) }, "←"),
      h("button", { class: "btn-ghost", type: "button", "aria-label": `${label(key)} naar achteren`, disabled: last, onclick: () => step(key, 1) }, "→"),
      it.tile ? h("button", { class: "btn-ghost", type: "button", onclick: () => { editorFor = it.tile.id; render(); } }, "Bewerken") : null,
      h("button", { class: "btn-ghost", type: "button", "aria-label": `${label(key)} verbergen`, onclick: () => setHidden(key, true) }, "Verbergen"),
    ].filter(Boolean) : []));
  }

  function editorNode(t) {
    if (!editor || editor.for !== editorFor) {
      editor = {
        for: editorFor,
        node: h("div", { class: "board-item size-full" }, tileEditor(t, {
          onDone: () => { editorFor = null; loadOwn(); },
          onCancel: () => { editorFor = null; render(); },
        })),
      };
    }
    return editor.node;
  }

  function renderAdd() {
    addPanel.hidden = !editing || !adding;
    if (addPanel.hidden) return;
    const hidden = hiddenKeys();
    const keys = allKeys().filter((k) => hidden.has(k));
    const row = (key) => h("li", {}, h("span", {}, label(key)),
      h("button", { class: "btn-ghost", type: "button", onclick: () => setHidden(key, false) }, "Toevoegen"));
    const std = keys.filter((k) => byKey.has(k));
    const mine = keys.filter((k) => !byKey.has(k));
    addPanel.replaceChildren(
      h("h3", {}, "Tegel toevoegen"),
      h("h4", {}, "Standaardtegels"),
      std.length ? h("ul", { class: "board-add-list" }, ...std.map(row)) : h("p", { class: "muted small" }, "Alle standaardtegels staan op het dashboard."),
      h("h4", {}, "Klimaattegels"),
      ...(mine.length ? [h("ul", { class: "board-add-list" }, ...mine.map(row))] : []),
      own.length < maxOwn
        ? h("button", { class: "btn-ghost", type: "button", onclick: () => { adding = false; editorFor = 0; render(); } }, "Nieuwe klimaattegel")
        : h("p", { class: "muted small" }, `Je hebt het maximum van ${maxOwn} klimaattegels.`));
  }

  function render() {
    editBtn.textContent = editing ? "Klaar" : "Aanpassen";
    addBtn.hidden = !editing || editorFor != null;
    addBtn.textContent = adding ? "Sluit toevoegen" : "Tegel toevoegen";
    resetBtn.hidden = !editing || editorFor != null;
    board.classList.toggle("editing", editing);
    renderAdd();

    const hidden = hiddenKeys();
    const shown = allKeys().filter((k) => !hidden.has(k));
    const keep = new Set(shown);
    for (const [key, it] of items) {
      // gone, hidden, or an own tile that was saved (its view is of the old one)
      if (!keep.has(key) || (it.tile && it.tile !== ownTile(key))) {
        it.view.stop?.();
        it.wrap.remove();
        items.delete(key);
      }
    }
    const children = [];
    if (editorFor === 0) children.push(editorNode(null));
    shown.forEach((key, i) => {
      const t = ownTile(key);
      if (t && editorFor === t.id) { children.push(editorNode(t)); return; }
      let it = items.get(key);
      if (!it) { it = makeItem(key); items.set(key, it); }
      editBar(it, key, i === 0, i === shown.length - 1);
      children.push(it.wrap);
    });
    if (editorFor == null) editor = null;
    board.replaceChildren(...children); // moves existing nodes, keeps their state
  }

  async function loadOwn() {
    try {
      const res = await tilesApi.list();
      own = res.tiles || [];
      maxOwn = res.max || maxOwn;
      ownKnown = true;
    } catch {
      own = []; // e.g. a gateway without plugins
    }
    render();
  }

  const unsubscribe = subscribe((change) => {
    if (change.type === "dashboard_layout" || change.type === "snapshot") render();
  });

  return {
    node,
    start() { render(); loadOwn(); },
    update(change) {
      for (const it of items.values()) {
        if (it.def) it.view.update?.(change);
        else if (change.type === "plugin") it.view.update(change.id);
        else if (change.type === "plugins" || change.type === "snapshot") it.view.update();
      }
    },
    stop() {
      unsubscribe();
      for (const it of items.values()) it.view.stop?.();
      items.clear();
    },
  };
}
