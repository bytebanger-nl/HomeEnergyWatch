// Unsaved changes in Instellingen. A settings form that wants the guard calls
// track(form) once and tells it three things: loaded() when the shown values
// are the saved ones, begin() just before it sends a save (it gets back what it
// sends), and saved(sent) when that save succeeded. A failed save tells nothing,
// so the form stays changed. Only tracked forms are watched; nothing else in the
// app (the API client, other views) knows about this module. Saved values live in
// memory only, never in browser storage.

const dirty = new Set();   // tracked forms with unsaved edits
const MESSAGE = "Er zijn wijzigingen die nog niet zijn opgeslagen. Weggaan en ze verliezen?";

/** The fields a form saves, in document order (buttons, hidden and self-saving controls excluded). */
export function fieldsOf(form) {
  return [...form.querySelectorAll("input, select, textarea")]
    .filter((el) => !["button", "submit", "reset", "hidden", "file"].includes(el.type))
    // a control that saves itself at once (data-autosave) is not an edit
    .filter((el) => !el.hasAttribute("data-autosave"));
}

const valueOf = (el) => (el.type === "checkbox" || el.type === "radio" ? el.checked : el.value);

function serialize(form) {
  return JSON.stringify(fieldsOf(form).map(valueOf));
}

/**
 * track registers a form. Until loaded() is called nothing counts as an edit,
 * so values filled in by asynchronous initialisation never raise the warning.
 * snapshot() says what the form would save, as a string; by default the values
 * of its fields. A form whose content is more than its fields (a list of steps
 * that can be added, removed or moved) passes what it would send, so every
 * such change counts too. reset() needs the default.
 */
export function track(form, snapshot = () => serialize(form)) {
  let baseline = null; // what the server holds (a snapshot), null until loaded
  const refresh = () => {
    if (baseline === null || snapshot() === baseline) dirty.delete(form);
    else dirty.add(form);
  };
  form.addEventListener("input", refresh);
  form.addEventListener("change", refresh);
  return {
    /** The values now shown are the saved ones. */
    loaded() { baseline = snapshot(); refresh(); },
    /** Returns what a save will send; keep it for saved(). */
    begin() { return snapshot(); },
    /** The save succeeded: what was sent is saved; edits made meanwhile stay unsaved. */
    saved(sent) { baseline = sent; refresh(); },
    /** The app changed a field itself (for example a reset button). */
    changed() { refresh(); },
    /**
     * reset(values, sent) after a successful reset whose request started with
     * sent = begin(): the stored values are the values (one per field, in fieldsOf
     * order). A field the user changed during the request keeps that new value;
     * every other field shows the stored value. The stored values become the baseline.
     */
    reset(values, sent) {
      const els = fieldsOf(form);
      const was = JSON.parse(sent); // begin() returns the serialized values
      els.forEach((el, i) => {
        if (JSON.stringify(valueOf(el)) !== JSON.stringify(was[i])) return; // typed meanwhile
        if (el.type === "checkbox" || el.type === "radio") el.checked = values[i];
        else el.value = values[i];
      });
      baseline = JSON.stringify(values);
      refresh();
    },
    /** Whether this form has edits the server does not hold. */
    dirty() { refresh(); return dirty.has(form); },
    /** The form is gone (re-rendered or left): it no longer counts. */
    drop() { dirty.delete(form); },
  };
}

export function hasUnsaved() {
  for (const form of dirty) if (!form.isConnected) dirty.delete(form);
  return dirty.size > 0;
}

/** Asks before leaving Instellingen with unsaved changes; true when the app may leave. */
export function confirmLeave() {
  if (!hasUnsaved()) return true;
  if (!window.confirm(MESSAGE)) return false;
  dirty.clear();
  return true;
}

window.addEventListener("beforeunload", (e) => {
  if (hasUnsaved()) e.preventDefault();
});

/**
 * saveTracked sends a save for a tracked form. request() rejects on failure, and
 * then nothing changes. On success the form is redrawn with redraw(result) only if
 * nothing new was typed meanwhile; otherwise the typed input stays and the caller is
 * told so (kept: true). The guard's baseline is always what was sent.
 */
export async function saveTracked(guard, request, redraw) {
  const sent = guard.begin();
  const result = await request();
  guard.saved(sent);
  if (guard.dirty()) return { result, kept: true };
  await redraw(result);
  return { result, kept: false };
}

/**
 * The lifecycle of an editor form (contracts and scenarios for energy, water
 * and ista, the appliances of Energieadvies).
 * Unsaved edits are what a save would send (payload()), so adding or
 * removing a row counts as much as typing; leaving the screen with them asks
 * first (unsaved.js), and data-dirty on the form marks its tab. submit(send)
 * locks the whole form while the save runs, so nothing typed meanwhile is
 * dropped when it closes; send(data) gets exactly the payload the guard keeps
 * as sent. A failed save shows its error and keeps the edits.
 */
export function formLifecycle(form, payload, { error, save, onCancel }) {
  const guard = track(form, () => JSON.stringify(payload()));
  const mark = () => { form.dataset.dirty = String(guard.dirty()); };
  for (const type of ["input", "change"]) form.addEventListener(type, mark);
  // a button that adds or removes a row changes what a save sends
  form.addEventListener("click", () => { guard.changed(); mark(); });
  guard.loaded();
  mark();
  return {
    cancel() { guard.drop(); onCancel(); },
    async submit(send) {
      error.hidden = true;
      const sent = guard.begin();
      form.inert = true;
      save.disabled = true;
      form.setAttribute("aria-busy", "true");
      try {
        const res = await send(JSON.parse(sent));
        guard.saved(sent);
        guard.drop();
        return { ok: true, res };
      } catch (err) {
        error.textContent = err.message;
        error.hidden = false;
        return { ok: false };
      } finally {
        form.inert = false;
        save.disabled = false;
        form.removeAttribute("aria-busy");
      }
    },
  };
}

