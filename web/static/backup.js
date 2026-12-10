// Back-up card in Instellingen: the folder the daily backup goes to (editable
// on the server, validated there), when the last one was made (or why it
// failed), the backups that are kept and a button to make one now. A backup
// holds every password, so the app can neither download one; it can only point
// the backups at another folder, and only when the setting is not fixed by
// HWLOCAL_BACKUP_DIR or -backup-dir.
import { h, api, dates } from "./util.js";
import { track } from "./unsaved.js";

const size = (bytes) => bytes >= 1e6 ? `${(bytes / 1e6).toFixed(1).replace(".", ",")} MB` : `${Math.max(1, Math.round(bytes / 1e3))} kB`;

// the folder icon of the picker rows (static markup)
const FOLDER_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>';
const iconSpan = () => {
  const span = h("span", { class: "folder-icon" });
  span.innerHTML = FOLDER_ICON;
  return span;
};

const sourceText = {
  default: "standaardmap (<datamap>/backups)",
  user: "ingesteld in de app",
  override: "vastgezet door HWLOCAL_BACKUP_DIR of -backup-dir",
};

export function backupCard() {
  const node = h("section", { class: "card" }, h("p", { class: "secondary" }, "Laden…"));

  function folderSection(st) {
    const blocked = st.locked;
    const input = h("input", { type: "text", value: st.source === "default" ? "" : st.dir || "", placeholder: st.default_dir || "", "aria-label": "Doelmap van de back-ups", disabled: blocked });
    const msg = h("div", { class: "form-error", role: "alert", hidden: true });
    const fail = (e) => { msg.textContent = e.message; msg.hidden = false; };
    const save = h("button", { class: "btn", type: "submit", disabled: blocked }, "Map opslaan");
    const reset = h("button", { class: "btn secondary", type: "button", disabled: blocked || st.source === "default" }, "Standaardmap herstellen");
    // guard: only the folder form is tracked (blocked: nothing to save)
    let guard = null;
    let busy = false; // one save or reset at a time
    // isReset: the stored folder is the response's, not what was typed
    const run = async (request, isReset) => {
      if (busy || !guard) return;
      busy = true;
      save.disabled = reset.disabled = true;
      msg.hidden = true;
      const sent = guard.begin();
      try {
        const res = await request();
        if (isReset) guard.reset([res.source === "default" ? "" : res.dir || ""], sent);
        else guard.saved(sent);
        if (guard.dirty()) {
          msg.textContent = (isReset ? "Standaardmap hersteld." : "Map opgeslagen.") + " Je hebt intussen een nieuwe map ingevoerd die nog niet is opgeslagen.";
          msg.hidden = false;
          save.disabled = reset.disabled = false;
        } else {
          render(res);
        }
      } catch (e) {
        fail(e);
        save.disabled = reset.disabled = false;
      } finally {
        busy = false;
      }
    };
    reset.addEventListener("click", () => run(() => api("PUT", "/api/settings/backup/dir", { dir: "" }), true));
    // the folder picker: browses the folders on the gateway (Windows drives or /)
    const picker = h("div", { class: "folder-picker", hidden: true });
    const showFolder = async (path) => {
      picker.hidden = false;
      picker.replaceChildren(h("p", { class: "secondary" }, "Laden…"));
      try {
        const l = await api("GET", "/api/settings/backup/browse" + (path ? `?path=${encodeURIComponent(path)}` : ""));
        const up = l.path ? h("button", { class: "btn secondary", type: "button", onclick: () => showFolder(l.parent) }, "Omhoog") : null;
        const choose = l.path ? h("button", { class: "btn", type: "button", onclick: () => { picker.hidden = true; input.value = l.path; run(() => api("PUT", "/api/settings/backup/dir", { dir: l.path }), false); } }, "Deze map kiezen") : null;
        const close = h("button", { class: "btn secondary", type: "button", onclick: () => { picker.hidden = true; } }, "Sluiten");
        const names = l.path ? l.dirs : l.roots;
        // one row per folder: a folder icon, the name and an arrow into it
        const list = h("ul", { class: "folder-list" }, ...names.map((p) => h("li", {},
          h("button", { class: "folder-row", type: "button", onclick: () => showFolder(p) },
            iconSpan(), h("span", {}, l.path ? p.split(/[\\/]/).pop() : p)))));
        picker.replaceChildren(
          h("p", { class: "folder-picker-head" }, l.path || "Kies een station"),
          h("div", { class: "folder-picker-actions" }, up, choose, close),
          names.length ? list : h("p", { class: "secondary" }, "Geen mappen hier."));
      } catch (e) {
        picker.replaceChildren(h("p", { class: "form-error", role: "alert" }, e.message));
      }
    };
    const browse = h("button", { class: "btn secondary", type: "button", onclick: () => showFolder(input.value.trim()) }, "Bladeren…");
    const form = blocked ? null : h("form", { class: "folder-form", onsubmit: (e) => { e.preventDefault(); run(() => api("PUT", "/api/settings/backup/dir", { dir: input.value.trim() }), false); } },
      h("label", {}, "Nieuwe map (op de gateway, bijv. D:\\Back-ups of \\\\NAS\\hwlocal)", input),
      h("p", { class: "secondary" }, "Het pad wordt op de gateway gecontroleerd. Bestaande back-ups blijven waar ze staan; de lijst toont na het wisselen alleen de back-ups in de nieuwe map. Een NAS of netwerkshare moet bereikbaar zijn voor de service-account."),
      h("div", { class: "row form-actions" }, browse, save, reset),
      picker,
      msg);
    if (form) { guard = track(form); guard.loaded(); }
    return h("div", {},
      h("p", {}, "Map: ", h("code", {}, st.enabled ? st.dir : "uit"), h("span", { class: "secondary" }, ` (${sourceText[st.source] || st.source})`)),
      st.locked
        ? h("p", { class: "secondary" }, "Deze map is vastgezet door de start-instelling. Wijzigen kan alleen door die instelling aan te passen en de gateway te herstarten.")
        : form);
  }

  function render(st) {
    const folder = folderSection(st);
    if (!st.enabled) {
      node.replaceChildren(
        h("p", { class: "secondary" }, "Back-ups staan uit (HWLOCAL_BACKUP_DIR=off). Zet ze aan met een map; zie de handleiding."),
        folder);
      return;
    }
    const last = st.last;
    const newest = st.backups[0];
    const status = last?.error
      ? h("p", { class: "form-error", role: "alert" }, `Laatste poging (${dates.dayTime(new Date(last.at))}) mislukt: ${last.error}`)
      : h("p", {}, newest ? `Laatste back-up: ${dates.dayTime(new Date(newest.at))} (${size(newest.size)}).` : "Nog geen back-up gemaakt.");
    const list = st.backups.length
      ? h("details", {}, h("summary", {}, `${st.backups.length} van ${st.keep} bewaard`),
        h("ul", {}, ...st.backups.map((b) => h("li", {}, `${b.file} · ${size(b.size)}`))))
      : null;
    const msg = h("div", { class: "form-error", role: "alert", hidden: true });
    const now = h("button", { class: "btn", type: "button", disabled: st.running }, st.running ? "Bezig…" : "Nu back-up maken");
    now.addEventListener("click", async () => {
      now.disabled = true;
      now.textContent = "Bezig…";
      msg.hidden = true;
      try {
        render(await api("POST", "/api/settings/backup", {}));
      } catch (e) {
        msg.textContent = e.message;
        msg.hidden = false;
        now.disabled = false;
        now.textContent = "Nu back-up maken";
      }
    });
    // a native replaceChildren writes a null child as the text "null": keep real nodes only
    node.replaceChildren(...[
      h("p", { class: "secondary" },
        `Elke dag om ${st.at} maakt de gateway een back-up van de database, de sleutel voor de opgeslagen wachtwoorden en de instellingen. Terugzetten: stop de gateway en gebruik 'hwlocal restore'.`),
      folder,
      status,
      st.next ? h("p", { class: "secondary" }, `Volgende: ${dates.dayTime(new Date(st.next))}.`) : null,
      list,
      h("div", { class: "row form-actions" }, now),
      msg,
    ].filter(Boolean));
  }

  api("GET", "/api/settings/backup").then(render).catch((e) => node.replaceChildren(h("p", { class: "form-error" }, e.message)));
  return node;
}
