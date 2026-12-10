// Back-up card in Instellingen: the folder the daily backup goes to (editable
// on the server, validated there), when the last one was made (or why it
// failed), the backups that are kept and a button to make one now. A backup
// holds every password, so the app can neither download one; it can only point
// the backups at another folder, and only when the setting is not fixed by
// HWLOCAL_BACKUP_DIR or -backup-dir.
import { h, api, dates } from "./util.js";

const size = (bytes) => bytes >= 1e6 ? `${(bytes / 1e6).toFixed(1).replace(".", ",")} MB` : `${Math.max(1, Math.round(bytes / 1e3))} kB`;

const sourceText = {
  default: "standaardmap (<datamap>/backups)",
  user: "ingesteld in de app",
  override: "vastgezet door HWLOCAL_BACKUP_DIR of -backup-dir",
};

export function backupCard() {
  const node = h("section", { class: "card" }, h("p", { class: "secondary" }, "Laden…"));

  function folderSection(st) {
    const blocked = st.locked || st.folder_needs_password;
    const input = h("input", { type: "text", value: st.source === "default" ? "" : st.dir || "", placeholder: st.default_dir || "", "aria-label": "Doelmap van de back-ups", disabled: blocked });
    const msg = h("div", { class: "form-error", role: "alert", hidden: true });
    const fail = (e) => { msg.textContent = e.message; msg.hidden = false; };
    const save = h("button", { class: "btn", type: "button", disabled: blocked }, "Map opslaan");
    const reset = h("button", { class: "btn secondary", type: "button", disabled: blocked || st.source === "default" }, "Standaardmap herstellen");
    const put = async (dir) => {
      msg.hidden = true;
      try {
        render(await api("PUT", "/api/settings/backup/dir", { dir }));
      } catch (e) {
        fail(e);
      }
    };
    save.addEventListener("click", () => put(input.value.trim()));
    reset.addEventListener("click", () => put(""));
    return h("div", {},
      h("p", {}, "Map: ", h("code", {}, st.enabled ? st.dir : "uit"), h("span", { class: "secondary" }, ` (${sourceText[st.source] || st.source})`)),
      st.locked
        ? h("p", { class: "secondary" }, "Deze map is vastgezet door de start-instelling. Wijzigen kan alleen door die instelling aan te passen en de gateway te herstarten.")
        : st.folder_needs_password
          ? h("p", { class: "secondary" }, "De back-upmap wijzigen vraagt een wachtwoord. Stel dat in via Instellingen → Beveiliging en log daarna in.")
          : h("div", {},
          h("label", {}, "Nieuwe map (op de gateway, bijv. D:\\Back-ups of \\\\NAS\\hwlocal)", input),
          h("p", { class: "secondary" }, "Het pad wordt op de gateway gecontroleerd. Bestaande back-ups blijven waar ze staan; de lijst toont na het wisselen alleen de back-ups in de nieuwe map. Een NAS of netwerkshare moet bereikbaar zijn voor de service-account."),
          h("div", { class: "row form-actions" }, save, reset),
          msg));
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
    node.replaceChildren(
      h("p", { class: "secondary" },
        `Elke dag om ${st.at} maakt de gateway een back-up van de database, de sleutel voor de opgeslagen wachtwoorden en de instellingen. Terugzetten: stop de gateway en gebruik 'hwlocal restore'.`),
      folder,
      status,
      st.next ? h("p", { class: "secondary" }, `Volgende: ${dates.dayTime(new Date(st.next))}.`) : null,
      list,
      h("div", { class: "row form-actions" }, now),
      msg,
    );
  }

  api("GET", "/api/settings/backup").then(render).catch((e) => node.replaceChildren(h("p", { class: "form-error" }, e.message)));
  return node;
}
