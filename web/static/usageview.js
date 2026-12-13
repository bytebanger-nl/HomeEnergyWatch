// What "Verbruik en Kosten" offers, without the DOM: the kinds, the periods,
// the destinations of the left menu and their routes, the contract periods
// and which tabs of Kosten apply, and the rooms to choose for heating. usage.js draws the screen from these;
// web/tests/usageview.test.mjs tests them.

/**
 * The kinds. base is the timeline the panels and the API use (energy, water,
 * heating); part limits an energy view to electricity or gas (null: both).
 * Stroom and Gas are Energie with a part, nothing more. slug is the kind's
 * part of a route (#/verbruik/stroom, #/kosten/water).
 */
export const KINDS = {
  energy: { label: "Energie", base: "energy", part: null, slug: "energie" },
  electricity: { label: "Stroom", base: "energy", part: "electricity", slug: "stroom" },
  gas: { label: "Gas", base: "energy", part: "gas", slug: "gas" },
  water: { label: "Water", base: "water", part: null, slug: "water" },
  heating: { label: "Verwarming", base: "heating", part: null, slug: "verwarming" },
};

export const PERIODS = [
  { id: "today", label: "Vandaag" },
  { id: "yesterday", label: "Gisteren" },
  { id: "week", label: "7 dagen" },
  { id: "month", label: "Maand" },
  { id: "year", label: "Jaar" },
  { id: "contract", label: "Contractperiode" },
  { id: "all", label: "Alles" },
  { id: "compare", label: "Vergelijk" },
];

// the views; a saved view "weken" (heating, removed) falls back to Verbruik
export const VIEWS = ["verbruik", "kosten", "net"];

// the device kinds with costs (and water) and with grid quality
const COST_KINDS = new Set(["p1", "socket", "kwh"]);
const NET_KINDS = new Set(["p1", "kwh"]);
export const NET_SLUG = "netkwaliteit";

/** The route of a destination of the menu: a view and a kind. */
export function routeOf(view, kind) {
  if (view === "net") return `#/verbruik/${NET_SLUG}`;
  return `#/${view === "kosten" ? "kosten" : "verbruik"}/${KINDS[kind].slug}`;
}

/**
 * What a route asks for ({view, kind}, either may be missing). name is the
 * route name (verbruik, kosten or the old historie), sub its part after the
 * slash. The old links keep their meaning: #/kosten is the costs of energy,
 * #/kosten/water and #/kosten/verwarming those of water and heating,
 * #/historie the usage; #/verbruik alone asks for nothing (the saved choice).
 */
export function routeChoice(name, sub) {
  const kind = Object.keys(KINDS).find((k) => KINDS[k].slug === sub);
  if (name === "historie") return { view: "verbruik" };
  if (name === "kosten") return { view: "kosten", kind: kind || "energy" };
  if (sub === NET_SLUG) return { view: "net" };
  return kind ? { view: "verbruik", kind } : {};
}

/**
 * The devices of a destination, in the order of the device choice: for
 * energy the P1 meter (the whole connection) first, then sockets, kWh meters
 * and batteries by name; gas only the P1 meter with gas; water the water
 * meter. Kosten leaves out what has no costs (a battery), Netkwaliteit what
 * has no grid quality. gasMeter(d) says whether a P1 meter measures gas.
 */
export function devicesFor(all, view, kind, gasMeter) {
  let list;
  if (kind === "water") list = all.filter((d) => d.kind === "water");
  else if (kind === "gas") list = all.filter(gasMeter);
  else {
    const p1 = all.filter((d) => d.kind === "p1");
    const rest = all.filter((d) => ["socket", "kwh", "battery"].includes(d.kind))
      .sort((a, b) => (a.name || "").localeCompare(b.name || "", "nl"));
    list = [...p1, ...rest];
  }
  if (view === "kosten" && kind !== "water") list = list.filter((d) => COST_KINDS.has(d.kind));
  if (view === "net") list = list.filter((d) => NET_KINDS.has(d.kind));
  return list;
}

/**
 * Which destinations the menu shows: per view and kind true or false. gas,
 * water and ista say what the home has (a P1 meter with gas, a water meter,
 * heating data from ista); current is the kind on screen (Gas stays while it
 * is shown, as before).
 */
export function destinations(all, { gasMeter, ista, current }) {
  const has = (view, kind) => devicesFor(all, view, kind, gasMeter).length > 0;
  const gas = all.some(gasMeter) || current === "gas";
  const water = all.some((d) => d.kind === "water");
  const shown = (view) => ({
    energy: view === "verbruik" || has(view, "energy"),
    electricity: view === "verbruik" || has(view, "electricity"),
    gas,
    water,
    heating: !!ista,
  });
  return { verbruik: shown("verbruik"), kosten: shown("kosten"), net: has("net", "energy") };
}

export const COST_TABS = [["overzicht", "Overzicht"], ["voorschot", "Voorschot"], ["contracten", "Contracten"], ["scenarios", "Scenario's"]];

/**
 * The tabs of Kosten that apply. Contracts, advance and scenarios belong to
 * the whole connection (or the water meter, or the ista address); a single
 * meter has only its overview. Scenarios are for energy only; the advance
 * tab only when there is an advance to show (ista always shows its own).
 */
export function costTabs({ base, whole, advance }) {
  const tabs = ["overzicht"];
  if (whole && (advance || base === "heating")) tabs.push("voorschot");
  if (whole) tabs.push("contracten");
  if (whole && base === "energy") tabs.push("scenarios");
  return tabs;
}

const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
const parseDate = (s) => { const [y, m, d] = s.split("-").map(Number); return new Date(y, m - 1, d); };
const addDays = (d, n) => { const x = new Date(d); x.setDate(x.getDate() + n); return x; };

/**
 * Contract periods, newest first: each contract on its own, except that a
 * contract that continues the one before (a tariff change) joins its period.
 * end is the last day (inclusive) or "" while it runs.
 */
export function contractPeriods(contracts) {
  const cs = [...contracts].sort((a, b) => a.start.localeCompare(b.start));
  const out = [];
  cs.forEach((c, i) => {
    const following = cs[i + 1];
    const end = c.end || (following ? iso(addDays(parseDate(following.start), -1)) : "");
    const last = out[out.length - 1];
    if (c.continues && last) {
      last.parts.push(c);
      last.end = end;
    } else {
      out.push({ start: c.start, end, parts: [c] });
    }
  });
  return out.reverse();
}

// ---------- the rooms of heating ----------

/** A room name without surrounding spaces and with single spaces inside (as the gateway's roomGroups). */
const tidy = (s) => String(s || "").trim().replace(/\s+/g, " ");

/** The key two radiators share when they are in the same room: the tidy name, case left out (as the gateway's roomGroups). */
export const roomKey = (s) => tidy(s).toLowerCase();

/** A radiator's name: its room, with its radiator number when the room has more than one. */
export function roomName(r, addr) {
  const name = tidy(r.name);
  if (!name) return `Radiator ${r.rad_nr}`;
  const same = addr.rooms.filter((x) => roomKey(x.name) === roomKey(name)).length > 1;
  return same ? `${name} · radiator ${r.rad_nr}` : name;
}

/**
 * The rooms to choose from: one per room of the address (the gateway's
 * room_groups), each with its radiators' ids. value ("id,id") is what the
 * room is filtered by; a room with two radiators counts both, once. Its
 * radiators follow it, each on its own, so every radiator stays a choice
 * (ista only gives a room name, so two rooms with the same name share a
 * group).
 */
export function roomChoices(addr) {
  const byId = new Map((addr?.rooms || []).map((r) => [r.id, r]));
  const groups = addr?.room_groups || (addr?.rooms || []).map((r) => ({ name: r.name, ids: [r.id] }));
  return groups.flatMap((g) => {
    const name = tidy(g.name) || (byId.has(g.ids[0]) ? roomName(byId.get(g.ids[0]), addr) : "Kamer");
    if (g.ids.length < 2) return [{ value: g.ids.join(","), ids: g.ids, name, label: name }];
    const one = (id) => {
      const r = byId.get(id);
      const n = r ? `${name} · radiator ${r.rad_nr}` : name;
      return { value: String(id), ids: [id], name: n, label: n };
    };
    return [{ value: g.ids.join(","), ids: g.ids, name, label: `${name} (${g.ids.length} radiatoren)` }, ...g.ids.map(one)];
  });
}

/** The room choice for a saved value (a room's ids, or one radiator's id); null when the address has no such choice. */
export function roomChoice(addr, value) {
  if (!value) return null;
  return roomChoices(addr).find((c) => c.value === value) || null;
}
