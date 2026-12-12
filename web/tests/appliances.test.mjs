// Tests for Apparaten en profielen (#174): the texts of the list and the
// profile, the checks of the editor before a save, the weekday × hour grid
// (charts.heatGrid) and the times typed in the gateway's zone.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
const A = await import("../static/appliances.js");
const { zonedISO, clockText } = await import("../static/util.js");
const tz = "Europe/Amsterdam";

test("durations read as hours and minutes", () => {
  assert.equal(A.durationText(105), "1u 45m");
  assert.equal(A.durationText(120), "2u 00m");
  assert.equal(A.durationText(45), "45m");
  assert.equal(A.durationText(null), "onbekend");
});

test("the list summary per kind of use, never an empty or broken value", () => {
  assert.equal(A.summaryLine({ usage: "cycle", summary: { kwh_per_cycle: 0.55, duration_min: 105, per_week: 3.2 } }), "0,55 kWh/cyclus · 1u 45m · 3,2× per week");
  assert.equal(A.summaryLine({ usage: "variable", summary: { kwh_per_day: 6 } }), "ca. 6 kWh/dag");
  assert.equal(A.summaryLine({ usage: "cycle", summary: { kwh_per_cycle: null, duration_min: null, per_week: null } }), "Nog geen waarden");
  assert.equal(A.summaryLine({ usage: "cycle" }), "Nog geen waarden");
});

test("learning progress counts usable observations, not a percentage", () => {
  assert.equal(A.progressText({ usable: 3, needed: 5, unit: "cycli" }), "3 van minstens 5 bruikbare cycli");
  assert.equal(A.progressText({ usable: 9, needed: 14, unit: "dagen" }), "9 van minstens 14 dagen gemeten");
  assert.equal(A.progressText(null), "");
});

test("the source: a meter, a shared meter (no learned energy) or none", () => {
  assert.equal(A.sourceText({ source: { device_name: "Wasmachine", shared: false } }), "Meter “Wasmachine”");
  assert.equal(A.sourceText({ source: { device_name: "Groep 3", shared: true } }), "Gedeelde meter “Groep 3”");
  assert.equal(A.sourceText({ source: null }), "Geen energiemeter");
});

test("field values, spread, origin and confidence as the table shows them", () => {
  const f = { key: "energy_kwh", value: 0.55, origin: "measured", confidence: "high", sample: 74, spread: { p10: 0.45, p90: 0.7 },
    period: { from: "2026-09-30T00:00:00+02:00", to: "2026-12-11T00:00:00+01:00" } };
  assert.equal(A.fieldValueText(f), "0,55 kWh");
  assert.equal(A.spreadText(f), "0,45–0,7");
  assert.equal(A.spreadText({ ...f, spread: { p10: 1.25, p90: 1.25 } }), "", "no spread when both ends read the same");
  assert.equal(A.confidenceText(f, "cycle", tz), "hoog · 74 cycli, 30 sep–11 dec");
  assert.equal(A.originText({ origin: "manual", pinned: true }), "handmatig vastgezet");
  assert.equal(A.originText({ origin: "default" }), "standaard geschat");
  assert.equal(A.confidenceText({ origin: "manual" }, "cycle", tz), "—");
  assert.equal(A.fieldValueText({ key: "usual_start", value: { weekday: 5, from: "09:00", until: "11:00" } }), "zaterdag 09:00–11:00");
  assert.equal(A.fieldValueText({ key: "duration_min", value: null }), "onbekend");
});

test("a moment of use shows its origin and the user's judgement; an orphan asks for a check", () => {
  assert.deepEqual(A.eventChips({ origin: "measured", user_state: "none" }), [["gemeten", ""]]);
  assert.deepEqual(A.eventChips({ origin: "measured", user_state: "confirmed" }), [["bevestigd", "ok"]]);
  assert.deepEqual(A.eventChips({ origin: "registered", user_state: "none", linked: true }), [["geregistreerd", ""], ["gekoppeld aan meting", ""]]);
  assert.deepEqual(A.eventChips({ origin: "measured", user_state: "confirmed", orphan: true }), [["bevestigd", "ok"], ["meting gewijzigd, controleer", "warn"]]);
  const text = A.eventSpan({ effective: { start: "2026-12-11T13:00:00Z", end: "2026-12-11T14:30:00Z" } }, tz);
  assert.match(text, /11 dec 14:00–15:30$/);
});

test("why the profile is what it is, with dropped cycles and the rule", () => {
  const p = { analysed_at: "2026-12-11T10:02:00Z", why: { from: "2026-09-12T00:00:00Z", to: "2026-12-11T00:00:00Z", usable: 74, dropped_gaps: 3, coverage: 0.97, standby_w: 4, rule: "Een cyclus loopt van …" } };
  assert.equal(A.whyText(p, "cycle", tz, "2026-12-11"), "Gebaseerd op 74 bruikbare cycli tussen 12 sep en 11 dec, 97% gemeten. 3 cycli vielen weg door meetgaten. Sluimerverbruik ca. 4 W. Een cyclus loopt van … Laatste analyse: 11:02.");
  assert.equal(A.whyText({ why: null }, "cycle", tz, "2026-12-11"), "Er is nog niets geanalyseerd.");
  assert.match(A.whyText({ why: { ...p.why, usable: 0, coverage: 0, dropped_gaps: 0, standby_w: null, rule: "" } }, "cycle", tz, "2026-12-11"), /^Nog geen bruikbare cycli sinds 12 sep\./);
  assert.match(A.whyText({ why: { ...p.why, dropped_gaps: 1 } }, "variable", tz, "2026-12-11"), /74 gemeten dagen .* 1 dag viel weg door een meetgat\./);
});

test("why: an unknown period (null or Go's zero time) is no date, and the standby is said once", () => {
  const why = { from: null, to: null, usable: 0, dropped_gaps: 0, coverage: 0, standby_w: null, rule: "" };
  assert.equal(A.whyText({ why }, "cycle", tz, "2026-12-11"), "Nog geen meetperiode om op te baseren.");
  const zero = { ...why, from: "0001-01-01T00:00:00Z", to: "0001-01-01T00:00:00Z" };
  assert.equal(A.whyText({ why: zero }, "cycle", tz, "2026-12-11"), "Nog geen meetperiode om op te baseren.");
  assert.doesNotMatch(A.whyText({ why: zero }, "cycle", tz, "2026-12-11"), /sinds/);
  const rule = "Een cyclus loopt van het eerste kwartier boven het sluimerverbruik (ca. 0 W) tot het eerste kwartier zonder verbruik";
  const text = A.whyText({ why: { ...why, standby_w: 0, rule } }, "cycle", tz, "2026-12-11");
  assert.equal((text.match(/sluimerverbruik/gi) || []).length, 1);
  assert.match(text, /zonder verbruik\.$/, "a rule without a full stop gets one");
});

test("key figure hints: one day reads 'laatste dag', a default band reads as a typical estimate", () => {
  const hint = (usage, key) => A.kpiSpec(usage).find((k) => k[1] === key)[2];
  const f = (days) => ({ origin: "measured", value: 3, period: { from: "2026-12-10T00:00:00Z", to: new Date(Date.parse("2026-12-10T00:00:00Z") + days * 86400000).toISOString() } });
  assert.equal(hint("cycle", "per_week")(f(1)), "laatste dag");
  assert.equal(hint("cycle", "per_week")(f(28)), "laatste 28 dagen");
  assert.equal(hint("cycle", "per_week")({ ...f(1), period: { from: "0001-01-01T00:00:00Z", to: "0001-01-01T00:00:00Z" } }), "");
  assert.equal(hint("cycle", "duration_min")({ key: "duration_min", origin: "default", value: 165, spread: { p10: 120, p90: 210 } }), "typisch 2u 00m–3u 30m (schatting)");
  const shifted = { ...f(28), value: 3.2, detail: { recent: 3.2, base: 2.9 } };
  assert.equal(hint("cycle", "per_week")(shifted), "laatste 28 dagen; langere periode: 2,9×");
  assert.equal(hint("cycle", "per_week")({ ...shifted, value: 2.9, detail: { recent: 3.2, base: 2.9 } }), "laatste 28 dagen", "not shifted: the value is the base");
});

test("key figures follow the fields the gateway learns per kind of use", () => {
  const keys = (usage) => A.kpiSpec(usage).map((k) => k[1]);
  assert.deepEqual(keys("cycle"), ["energy_kwh", "duration_min", "per_week", "usual_start"]);
  assert.deepEqual(keys("continuous"), ["kwh_per_day", "power_kw", "per_week", "temperature"]);
  assert.deepEqual(keys("variable"), ["kwh_per_day", "power_kw", "temperature"]);
});

test("the list redraws a socket as Stekker once the app knows its devices", async () => {
  const list = { types: [{ type: "washer", label: "Wasmachine", usage: "cycle", icon: "washer" }], limits: {},
    appliances: [{ id: "w1", name: "Wasmachine", type: "washer", usage: "cycle", status: "auto", learning: "on", confidence: "high",
      source: { device_id: "skt1", device_name: "Wasmachine", shared: false }, summary: {}, progress: null }] };
  const answers = { "/api/appliances": list, "/api/advice": { profiles: [], timezone: tz, now: new Date().toISOString(), valid_until: new Date(Date.now() + 60000).toISOString() } };
  const saved = globalThis.fetch;
  globalThis.fetch = async (path) => {
    const body = answers[String(path).split("?")[0]];
    return { ok: !!body, status: body ? 200 : 404, json: async () => body ?? { error: "niet gevonden" } };
  };
  try {
    const devices = new Map();
    let ready;
    const devicesLoaded = new Promise((r) => { ready = r; });
    const body = document.createElement("div");
    const stop = A.renderAppliances(body, "", { devices: () => devices, devicesLoaded });
    const settle = () => new Promise((r) => setTimeout(r, 20));
    await settle();
    assert.match(body.textContent, /Meter “Wasmachine”/, "before the devices are known");
    devices.set("skt1", { id: "skt1", kind: "socket" });
    ready();
    await settle();
    assert.match(body.textContent, /Stekker “Wasmachine”/);
    stop?.();
  } finally {
    globalThis.fetch = saved;
  }
});

test("pinning uses the gateway's pin key, and never a learned 0", () => {
  assert.equal(A.pinKey("kwh_per_day"), "energy_kwh");
  assert.equal(A.pinKey("per_week"), "per_week");
  assert.ok(A.canPin({ key: "kwh_per_day", value: 6, origin: "measured" }));
  assert.ok(!A.canPin({ key: "per_week", value: 0, origin: "measured" }), "the gateway refuses 0");
  assert.ok(!A.canPin({ key: "energy_kwh", value: 1, origin: "manual" }));
  assert.ok(!A.canPin({ key: "usual_start", value: {}, origin: "measured" }));
});

test("a moment's energy is more than 0 and at most 200 kWh; a name counts characters, not code units", () => {
  assert.ok(!A.energyOk(0));
  assert.ok(A.energyOk(0.01));
  assert.ok(A.energyOk(200));
  assert.ok(!A.energyOk(200.01));
  const types = [];
  assert.equal(A.validateConfig({ ...A.blankConfig(null), name: "🧺".repeat(60) }, { types }), null, "60 emoji are 60 characters");
  assert.match(A.validateConfig({ ...A.blankConfig(null), name: "🧺".repeat(61) }, { types }), /60 tekens/);
});

test("the temperature panel groups days per 4 °C with the median, coldest first", () => {
  const bins = A.temperatureBins([{ temp_c: 5, kwh: 6 }, { temp_c: 6.5, kwh: 8 }, { temp_c: 7, kwh: 7 }, { temp_c: -1, kwh: 10 }, { temp_c: null, kwh: 1 }]);
  assert.deepEqual(bins, [{ from: -4, to: 0, kwh: 10, days: 1 }, { from: 4, to: 8, kwh: 7, days: 3 }]);
  assert.match(A.temperatureText({ slope_kwh_per_c: -0.4, mode: null }), /Per graad kouder ca\. 0,4 kWh per dag meer\. Verwarmen en koelen zijn niet gescheiden/);
  assert.match(A.temperatureText(null), /minstens 20 gemeten dagen/);
});

// ---------- the editor's checks ----------

const cfg = (over = {}, manual = {}) => {
  const c = A.blankConfig({ type: "washer", usage: "cycle" });
  return { ...c, name: "Wasmachine", ...over, manual: { ...c.manual, ...manual } };
};

test("energy or power × duration, never both; a power needs a duration", () => {
  assert.equal(A.validateConfig(cfg({}, { energy_kwh: 1.1, duration_min: 120 })), null);
  assert.equal(A.validateConfig(cfg({}, { power_kw: 1, duration_min: 120 })), null);
  assert.match(A.validateConfig(cfg({}, { energy_kwh: 1, power_kw: 1, duration_min: 60 })), /óf het vermogen/);
  assert.match(A.validateConfig(cfg({}, { power_kw: 1 })), /hoort een duur/);
});

test("limits: 200 kWh, 50 kW, 24 hours in quarters, a name of 1–60 that is unique", () => {
  assert.match(A.validateConfig(cfg({}, { energy_kwh: 201 })), /hoogstens 200 kWh/);
  assert.match(A.validateConfig(cfg({}, { power_kw: 51, duration_min: 60 })), /hoogstens 50 kW/);
  assert.match(A.validateConfig(cfg({}, { duration_min: 1500 })), /24 uur/);
  assert.match(A.validateConfig(cfg({}, { duration_min: 50 })), /veelvoud van 15/);
  assert.match(A.validateConfig(cfg({ name: "" })), /naam/);
  assert.match(A.validateConfig(cfg({ name: "x".repeat(61) })), /60 tekens/);
  assert.match(A.validateConfig(cfg({ id: "b" }), { others: [{ id: "a", name: "WASMACHINE" }] }), /al een apparaat/);
  assert.equal(A.validateConfig(cfg({ id: "a" }), { others: [{ id: "a", name: "Wasmachine" }] }), null, "its own name is fine");
});

test("time windows: at most the limit, both ends, whole quarters", () => {
  const w = (list) => cfg({}, { windows: list });
  assert.equal(A.validateConfig(w([{ from: "19:00", until: "21:00" }]), { limits: { max_windows: 4 } }), null);
  assert.match(A.validateConfig(w(Array(5).fill({ from: "19:00", until: "21:00" })), { limits: { max_windows: 4 } }), /Hoogstens 4/);
  assert.match(A.validateConfig(w([{ from: "19:00", until: "" }]), { limits: { max_windows: 4 } }), /begin en een einde/);
  assert.match(A.validateConfig(w([{ from: "19:10", until: "21:00" }]), { limits: { max_windows: 4 } }), /kwartieren/);
  assert.match(A.validateConfig(cfg({ flex: { ...cfg().flex, quiet_from: "23:00", quiet_until: "" } })), /stille uren/);
});

test("a meter must be chosen when the source is a meter", () => {
  assert.match(A.validateConfig(cfg({ source: { device_id: "", shared: false } })), /Kies de meter/);
  assert.equal(A.validateConfig(cfg({ source: { device_id: "skt1", shared: false } })), null);
});

test("the gateway's rules: a fixed usage, per week, energy against power, windows, delay, quiet hours, comfort, saving", () => {
  const types = [{ type: "washer", label: "Wasmachine", usage: "cycle" }, { type: "other", label: "Overig", usage: "cycle" }];
  assert.match(A.validateConfig(cfg({ type: "washer", usage: "variable" }), { types }), /Een wasmachine gebruikt energie/);
  assert.equal(A.validateConfig(cfg({ type: "other", usage: "variable" }), { types }), null, "Overig chooses its usage");
  assert.match(A.validateConfig(cfg({ type: "fridge" }), { types }), /type/);
  assert.match(A.validateConfig(cfg({}, { per_week: 169 })), /168/);
  assert.match(A.validateConfig(cfg({}, { energy_kwh: 0 })), /groter dan 0/);
  assert.match(A.validateConfig(cfg({}, { power_kw: 40, duration_min: 360 })), /meer dan 200 kWh/);
  assert.match(A.validateConfig(cfg({}, { energy_kwh: 30, duration_min: 15 })), /meer dan 50 kW/);
  assert.match(A.validateConfig(cfg({}, { windows: [{ from: "19:00", until: "19:00" }] }), { limits: { max_windows: 4 } }), /ander einde/);
  const flex = (f) => cfg({ flex: { ...cfg().flex, ...f } });
  assert.match(A.validateConfig(flex({ max_delay_min: 50 })), /kwartieren/);
  assert.match(A.validateConfig(flex({ quiet_from: "23:00", quiet_until: "23:00" })), /ander einde/);
  assert.match(A.validateConfig(flex({ comfort_min_c: 4 })), /tussen 5 en 35/);
  assert.match(A.validateConfig(flex({ comfort_min_c: 20, comfort_max_c: 20 })), /onder de hoogste/);
  assert.match(A.validateConfig(cfg({ min_saving_eur: 11 })), /€ 10/);
  assert.equal(A.validateConfig(cfg({ min_saving_eur: 0 })), null);
});

test("a type fixes its usage, except Overig; a new appliance takes the advice defaults", () => {
  assert.equal(A.fixedUsage({ type: "washer", usage: "cycle" }), "cycle");
  assert.equal(A.fixedUsage({ type: "other", usage: "cycle" }), null);
  const blank = A.blankConfig({ type: "aircon", usage: "variable" }, { learn_new: false, notify_default: true, min_saving_eur: 0.1 });
  assert.equal(blank.usage, "variable");
  assert.equal(blank.learning, "paused");
  assert.equal(blank.notify, true);
  assert.equal(blank.min_saving_eur, null, "empty: the default threshold");
  assert.equal(A.blankConfig(null).learning, "on");
  assert.equal(A.blankConfig(null).notify, false);
});

test("the list: a socket reads Stekker, and the status line says how firm in a word", () => {
  const a = { source: { device_id: "s", device_name: "Wasmachine" } };
  assert.equal(A.sourceText(a, "socket"), "Stekker “Wasmachine”");
  assert.equal(A.sourceText(a, "kwh"), "Meter “Wasmachine”");
  assert.equal(A.sourceText({ source: { ...a.source, shared: true } }, "socket"), "Gedeelde stekker “Wasmachine”");
  assert.equal(A.firmText({ status: "ok", confidence: "high" }), "Betrouwbaar");
  assert.equal(A.firmText({ status: "ok", confidence: "medium" }), "Redelijk");
  assert.equal(A.firmText({ status: "manual", confidence: "none" }), "Aanname");
  assert.equal(A.firmText({ status: "learning", progress: { usable: 12, needed: 14, unit: "dagen" } }), "12 van minstens 14 dagen gemeten");
});

test("a merged-away moment says where it went and offers nothing; a merge must stay within a day", () => {
  const ev = (id, start, end, extra = {}) => ({ id, start, end, origin: "measured", user_state: "none", effective: { start, end }, ...extra });
  const into = ev("a", "2026-06-10T08:00:00Z", "2026-06-10T10:00:00Z");
  const gone = ev("b", "2026-06-10T09:00:00Z", "2026-06-10T09:30:00Z", { merged: true, linked: false });
  assert.deepEqual(A.eventChips(gone, () => "samengevoegd met X"), [["samengevoegd met X", "muted"]]);
  assert.deepEqual(A.eventActions(gone, into), { shown: [], more: [] });
  assert.equal(A.mergedInto(gone, [into, gone]), into);
  assert.equal(A.mergedInto(gone, [gone]), null);
  const merge = (a, b) => [...A.eventActions(a, b).shown, ...A.eventActions(a, b).more].some(([, x]) => x === "merge");
  assert.ok(merge(ev("c", "2026-06-10T12:00:00Z", "2026-06-10T13:00:00Z"), into));
  assert.ok(!merge(ev("c", "2026-06-11T12:00:00Z", "2026-06-11T13:00:00Z"), into), "more than 24 hours together");
});

test("the month sentence: the complete month furthest from the average, only when well measured", () => {
  const m = (month, count, complete = true, coverage = 1) => ({ month, count, complete, coverage });
  const year = [m("2026-01", 12), m("2026-02", 12), m("2026-03", 13), m("2026-08", 10), m("2026-09", 12), m("2026-12", 3, false, 0.4)];
  assert.equal(A.monthNote(year, "cycle"), "Augustus lager (10 tegen gemiddeld 12).");
  assert.equal(A.monthNote(year.slice(0, 2), "cycle"), "", "too few complete months");
  assert.equal(A.monthNote([m("2026-01", 12), m("2026-02", 12), m("2026-03", 12)], "cycle"), "", "nothing differs");
  assert.equal(A.monthNote([m("2026-01", 12, true, 0.5), m("2026-02", 12), m("2026-03", 2)], "cycle"), "", "badly measured months do not count");
});

test("a type's default band reads as an estimate range", () => {
  assert.equal(A.bandText({ kwh_min: 0.9, kwh_max: 1.3, duration_min_min: 120, duration_min_max: 210 }), "0,9–1,3 kWh per cyclus, 2u 00m–3u 30m");
  assert.equal(A.bandText(null), "");
});

// ---------- the pattern grid ----------

test("the grid: null is hatched 'onbekend (niet gemeten)', 0 is measured without use, each row says its summary", () => {
  const cells = Array.from({ length: 7 }, () => Array(24).fill(0));
  cells[0] = Array(24).fill(null);
  cells[5][9] = 0.86;
  cells[5][19] = 0.1;
  const node = A.patternGrid(cells, "starts", false);
  const all = node.all();
  const spans = all.filter((e) => e.tagName === "SPAN" && /\bhm\b/.test(e.getAttribute("class") || ""));
  assert.equal(spans.length, 7 * 24);
  assert.ok(spans.slice(0, 24).every((s) => s.getAttribute("class") === "hm none" && /onbekend \(niet gemeten\)$/.test(s.getAttribute("aria-label"))));
  const sat9 = spans[5 * 24 + 9];
  assert.equal(sat9.getAttribute("aria-label"), "zaterdag 09:00–10:00: vaak");
  assert.equal(sat9.style.getPropertyValue("--v"), "1.000");
  assert.equal(spans[5 * 24 + 19].getAttribute("aria-label"), "zaterdag 19:00–20:00: soms");
  assert.equal(spans[1 * 24 + 3].getAttribute("aria-label"), "dinsdag 03:00–04:00: gemeten, geen gebruik");
  const rows = all.filter((e) => e.tagName === "TR" && e.getAttribute("tabindex") === "0");
  assert.equal(rows.length, 7, "every row takes the keyboard focus");
  assert.equal(rows[0].getAttribute("aria-label"), "maandag: onbekend (niet gemeten)");
  assert.equal(rows[5].getAttribute("aria-label"), "zaterdag: het meest rond 09:00");
  assert.doesNotMatch(node.textContent, /null|undefined|NaN/);
});

test("the grid on a phone: blocks of three hours, a block is null only when all its hours are", () => {
  const cells = Array.from({ length: 7 }, () => Array(24).fill(0));
  cells[2] = [null, null, 0.3, ...Array(21).fill(null)];
  const node = A.patternGrid(cells, "active", true);
  const spans = node.all().filter((e) => e.tagName === "SPAN" && /\bhm\b/.test(e.getAttribute("class") || ""));
  assert.equal(spans.length, 7 * 8);
  assert.equal(spans[2 * 8].getAttribute("aria-label"), "woensdag 00:00–03:00: vaak");
  assert.equal(spans[2 * 8 + 1].getAttribute("class"), "hm none");
});

test("R2: registered starts are a ring apart from what was measured, with their own legend entry", () => {
  const cells = Array.from({ length: 7 }, () => Array(24).fill(null));
  cells[1][8] = 0;
  const registered = Array.from({ length: 7 }, () => Array(24).fill(0));
  registered[5][9] = 2; // on an hour that was never measured
  registered[1][8] = 1; // on a measured hour without use
  const node = A.patternGrid(cells, "starts", false, registered);
  const spans = node.all().filter((e) => e.tagName === "SPAN" && /\bhm\b/.test(e.getAttribute("class") || ""));
  const sat9 = spans[5 * 24 + 9];
  assert.equal(sat9.getAttribute("class"), "hm none", "still unknown as a measurement");
  assert.equal(sat9.getAttribute("aria-label"), "zaterdag 09:00–10:00: onbekend (niet gemeten); 2 geregistreerde starts");
  assert.ok(sat9.children.some((c) => c.getAttribute("class") === "hm-dot"), "a visible mark, not colour only");
  assert.equal(spans[1 * 24 + 8].getAttribute("aria-label"), "dinsdag 08:00–09:00: gemeten, geen gebruik; 1 geregistreerde start");
  assert.equal(spans[0].children.length, 0, "no mark without registrations");
  assert.match(node.textContent, /geregistreerde start/, "the legend explains the ring");
  assert.match(node.textContent, /onbekend \(niet gemeten\)/);
  const plain = A.patternGrid(cells, "starts", false, null);
  assert.doesNotMatch(plain.textContent, /geregistreerde start/, "no legend entry without registrations");
});

test("R2: a lower bound from registrations reads 'minstens', as an assumption with low confidence", () => {
  const f = { key: "per_week", value: 2, bound: "min", origin: "derived", confidence: "low" };
  assert.equal(A.fieldValueText(f), "minstens 2× per week");
  assert.equal(A.boundText(f), "minstens 2× per week (alleen uit registraties)");
  assert.equal(A.confidenceText(f, "cycle", tz), "laag · alleen uit registraties");
  assert.deepEqual(A.fieldChip(f), ["Aanname · laag", "warn"]);
  const measured = { key: "per_week", value: 2, origin: "measured", confidence: "high" };
  assert.equal(A.boundText(measured), "2× per week");
  assert.equal(A.fieldChip(measured), null);
});

test("R2: a month known only from registrations is 'geen meting', not a measured month", () => {
  assert.ok(A.registeredOnly({ month: "2026-03", count: 2, coverage: 0 }, "cycle"));
  assert.ok(!A.registeredOnly({ month: "2026-03", count: 2, coverage: 0.4 }, "cycle"));
  assert.ok(!A.registeredOnly({ month: "2026-03", count: null, coverage: 0 }, "cycle"));
  assert.ok(A.registeredOnly({ month: "2026-03", kwh: 3, coverage: 0 }, "variable"));
});

test("R1: what the migration kept is listed with its reason, and the list asks to check it", () => {
  const m = { kept: [{ field: "from", value: "07:00", reason: "een beschikbaarheid heeft hier een tijdvenster" }, { field: "notify", value: true, reason: "x" }, { field: "odd", value: { a: 1 }, reason: "" }] };
  assert.deepEqual(A.keptLines(m), ["Beschikbaar vanaf: 07:00 — een beschikbaarheid heeft hier een tijdvenster", "Melding: aan — x", 'odd: {"a":1}']);
  assert.deepEqual(A.keptLines(null), []);
  assert.deepEqual(A.attentionChips({ attention: ["migration"] }), [["Uit oud profiel overgenomen — controleer", "warn"]]);
  assert.deepEqual(A.attentionChips({ attention: [] }), []);
  assert.deepEqual(A.attentionChips({}), [], "an older gateway without attention");
});

test("R4: while a relearn is pending the list says so and shows no learned values", () => {
  const a = { status: "relearning", usage: "cycle", summary: { kwh_per_cycle: 1.2, duration_min: 90 } };
  assert.equal(A.STATUS.relearning.text, "Wordt opnieuw geanalyseerd");
  assert.equal(A.summaryLine(a), "Geleerde waarden volgen na de analyse");
  assert.doesNotMatch(A.firmText(a), /Betrouwbaar|Redelijk/);
});

test("R5: a moment from the airco says its mode and that it is no energy measurement", () => {
  const ev = { id: "x", start: "2026-12-10T08:00:00Z", end: "2026-12-10T10:00:00Z", origin: "activity", mode: "heat", user_state: "none", kwh: null };
  assert.deepEqual(A.eventChips(ev), [["uit de airco", ""], ["Verwarmen", ""]]);
  assert.deepEqual(A.eventChips({ ...ev, mode: "cool" })[1], ["Koelen", ""]);
  assert.deepEqual(A.eventChips({ ...ev, mode: "other" })[1], ["Anders", "muted"]);
});

test("R5: the meter linked to an airco is offered as its energy meter, unless it is the chosen one", () => {
  const meters = [{ id: "s1", name: "Airco", kind: "socket" }, { id: "k1", name: "Groep 3", kind: "kwh" }];
  assert.deepEqual(A.linkedMeterOffer({ id: "mhi1", linked_meter_id: "s1" }, meters, ""), { id: "s1", text: "Stekker gekoppeld aan deze airco: “Airco”. Gebruiken als energiemeter?" });
  assert.match(A.linkedMeterOffer({ id: "mhi1", linked_meter_id: "k1" }, meters, "s1").text, /^Meter gekoppeld/);
  assert.equal(A.linkedMeterOffer({ id: "mhi1", linked_meter_id: "s1" }, meters, "s1"), null, "already chosen");
  assert.equal(A.linkedMeterOffer({ id: "mhi1", linked_meter_id: null }, meters, ""), null);
  assert.equal(A.linkedMeterOffer({ id: "mhi1", linked_meter_id: "gone" }, meters, ""), null, "a meter the gateway no longer has");
  assert.equal(A.linkedMeterOffer(undefined, meters, ""), null);
  assert.equal(A.ACTIVITY_NOTE, "Aan/uit-tijden komen uit de airco; dat is geen energiemeting.");
});

test("R5: hours on come from the airco, never shown as energy; power gives way to them only with an activity source", () => {
  assert.equal(A.fieldValueText({ key: "active_hours_day", value: 3.25 }), "3,3 uur per dag");
  assert.equal(A.fieldValueText({ key: "active_hours_week", value: 21 }), "21 uur per week");
  assert.equal(A.fieldValueText({ key: "active_hours_day", value: null }), "onbekend");
  assert.deepEqual(A.kpiSpec("variable", true).map((k) => k[1]), ["kwh_per_day", "active_hours_day", "temperature"]);
  assert.deepEqual(A.kpiSpec("variable").map((k) => k[1]), ["kwh_per_day", "power_kw", "temperature"]);
  assert.match(A.kpiSpec("variable", true)[1][2](), /geen meting/);
  assert.ok(A.fromActivity({ events: [{ origin: "activity" }] }));
  assert.ok(A.fromActivity({ events: [], fields: [{ key: "active_hours_day", value: 2 }] }));
  assert.ok(A.fromActivity({ events: [], fields: [{ key: "active_hours_day", value: null }] }), "listed only with an activity source, also before any hours are known");
  assert.ok(!A.fromActivity({ events: [{ origin: "measured" }], fields: [{ key: "kwh_per_day", value: 3 }] }));
  assert.ok(!A.fromActivity(null));
});

test("R5: without a meter an airco's energy per day is the stated power × its hours on, said as an assumption", () => {
  const f = { key: "kwh_per_day", value: 3.15, origin: "manual", detail: { power_kw: 0.9, active_hours_day: 3.5 } };
  assert.equal(A.assumedEnergyText(f), "aanname: 0,9 kW × 3,5 uur per dag (opgegeven vermogen)");
  assert.equal(A.kpiSpec("variable", true)[0][2](f), "aanname: 0,9 kW × 3,5 uur per dag (opgegeven vermogen)");
  assert.equal(A.assumedEnergyText({ ...f, origin: "measured" }), "", "a meter measured it");
  assert.equal(A.assumedEnergyText({ key: "kwh_per_day", value: 3, origin: "manual" }), "");
  const cfg2 = (manual) => ({ name: "Airco", type: "airco", usage: "variable", source: null, manual: { energy_kwh: null, power_kw: null, duration_min: null, per_week: null, windows: [], ...manual }, flex: {}, pinned: [] });
  assert.equal(A.validateConfig({ ...cfg2({ power_kw: 0.9 }), activity: { plugin_device_id: "mhi1" } }), null, "the hours on stand in for a duration");
  assert.equal(A.validateConfig(cfg2({ power_kw: 0.9 })), "Bij een vermogen hoort een duur.");
  assert.match(A.POWER_ASSUMPTION, /aanname \(opgegeven vermogen\)/);
});

test("R5: the list shows an airco's hours on, and the profile one temperature relation per mode", () => {
  assert.equal(A.summaryLine({ status: "learning", usage: "variable", summary: { kwh_per_day: null, active_hours_day: 3.5 } }), "ca. 3,5 uur aan per dag");
  const heat = { mode: "heat", points: [], slope_kwh_per_c: -0.4 }, cool = { mode: "cool", points: [], slope_kwh_per_c: 0.3 };
  assert.deepEqual(A.temperatureRelations({ temperatures: [heat, cool], temperature: heat }), [heat, cool]);
  assert.deepEqual(A.temperatureRelations({ temperatures: [], temperature: heat }), [heat]);
  assert.deepEqual(A.temperatureRelations({ temperatures: [] }), [null], "the panel says why there is none yet");
});

test("R2/R5 list: a rate from registrations reads 'minstens', and an airco's activity source is named next to the meter", () => {
  assert.equal(A.summaryLine({ status: "mixed", usage: "cycle", summary: { kwh_per_cycle: 2.4, duration_min: 120, per_week: 2.7, per_week_bound: "min" } }), "2,4 kWh/cyclus · 2u 00m · minstens 2,7× per week");
  assert.equal(A.summaryLine({ status: "auto", usage: "cycle", summary: { per_week: 3 } }), "3× per week");
  assert.equal(A.sourceText({ source: null, activity: { plugin_device_id: "m1", name: "Airco woonkamer" } }), "Activiteit uit airco “Airco woonkamer” · geen energiemeter");
  assert.equal(A.sourceText({ source: null, activity: { plugin_device_id: "m1", name: "" } }), "Activiteit uit airco · geen energiemeter");
  assert.equal(A.sourceText({ source: { device_name: "Airco", shared: false }, activity: { plugin_device_id: "m1", name: "Airco woonkamer" } }, "socket"), "Stekker “Airco” · activiteit uit airco “Airco woonkamer”");
  assert.equal(A.sourceText({ source: null, activity: null }), "Geen energiemeter");
});

test("one observation is said in the singular", () => {
  const f = (sample) => ({ key: "per_week", value: 2, origin: "measured", confidence: "low", sample });
  assert.match(A.confidenceText(f(1), "variable", tz), /1 dag\b/);
  assert.match(A.confidenceText(f(2), "variable", tz), /2 dagen/);
  assert.match(A.confidenceText(f(1), "cycle", tz), /1 cyclus/);
});

test("SF2: an airco without its own meter shows its energy per day as an assumption", () => {
  const act = { plugin_device_id: "m1", name: "Airco" };
  assert.equal(A.summaryLine({ status: "manual", usage: "variable", source: null, activity: act, summary: { kwh_per_day: 3.15 } }), "aanname ca. 3,2 kWh/dag");
  assert.equal(A.summaryLine({ status: "auto", usage: "variable", source: { device_name: "Airco" }, activity: act, summary: { kwh_per_day: 3.15 } }), "ca. 3,2 kWh/dag", "its own meter measured it");
  assert.equal(A.summaryLine({ status: "manual", usage: "variable", source: null, activity: null, summary: { kwh_per_day: 4 } }), "ca. 4 kWh/dag");
});

test("SF3: closing the migration notice says shifting stays off; the gateway's reason is shown on the profile", () => {
  assert.equal(A.MIGRATION_SHIFT_NOTE, "Verschuiven blijft uit tot je het onder Aanpassen aanzet.");
  assert.equal(A.SHIFT_OFF.migration, "Verschuiven staat uit sinds de overname; zet het aan onder Aanpassen.");
  assert.equal(A.SHIFT_OFF[undefined], undefined, "no reason: no note");
});

test("NIT: an airco without a meter counts days with on/off data, not measured days", () => {
  const p = { usable: 3, needed: 14, unit: "dagen" };
  assert.equal(A.progressText(p, { source: null, activity: { plugin_device_id: "m1", name: "" } }), "3 van minstens 14 dagen met aan/uit-gegevens van de airco");
  assert.equal(A.progressText(p, { source: { device_name: "x" }, activity: { plugin_device_id: "m1" } }), "3 van minstens 14 dagen gemeten");
  assert.equal(A.progressText(p), "3 van minstens 14 dagen gemeten");
  assert.equal(A.firmText({ status: "learning", progress: p, source: null, activity: { plugin_device_id: "m1" } }), "3 van minstens 14 dagen met aan/uit-gegevens van de airco");
});

test("NIT: a rate from registrations that do not yet cover enough days says so instead of a value", () => {
  const f = { key: "per_week", value: null, bound: "min", origin: "derived", confidence: "none" };
  assert.equal(A.fieldValueText(f), "nog te weinig registraties");
  assert.equal(A.boundText(f), "nog te weinig registraties");
  assert.equal(A.fieldValueText({ key: "per_week", value: null }), "onbekend");
  assert.equal(A.fieldValueText(null), "onbekend");
});

// ---------- times in the gateway's zone ----------

test("typed times become instants in the gateway's zone, also around DST", () => {
  assert.equal(zonedISO("2026-12-11", "14:00", tz), "2026-12-11T13:00:00.000Z");
  assert.equal(zonedISO("2026-06-11", "00:15", tz), "2026-06-10T22:15:00.000Z");
  assert.equal(zonedISO("2026-10-25", "02:30", tz), "2026-10-25T00:30:00.000Z", "the first of the two 02:30s");
  assert.equal(zonedISO("2026-03-29", "02:30", tz), "2026-03-29T01:30:00.000Z", "a skipped time moves forward");
  assert.equal(clockText("2026-12-11T13:00:00Z", tz, "2026-12-11"), "14:00");
});

test("the other value of a field says where it comes from", () => {
  const f = (origin) => ({ key: "energy_kwh", value: 1.1, candidate: { value: 1.25, origin } });
  assert.equal(A.candidateText(f("manual")), "jouw waarde: 1,25 kWh");
  assert.equal(A.candidateText(f("default")), "standaard geschat: 1,25 kWh");
  assert.equal(A.candidateText(f("measured")), "automatisch: 1,25 kWh");
  assert.equal(A.candidateText(f("derived")), "automatisch: 1,25 kWh");
  assert.equal(A.candidateText({ key: "energy_kwh", value: 1.1, candidate: { value: 1.1, origin: "manual" } }), "", "the same value is not repeated");
  assert.equal(A.candidateText({ key: "energy_kwh", value: 1.1, candidate: null }), "");
});

test("the editor says what a chosen meter measured and that the app learns from it", () => {
  const year = A.meterHistoryText({ from: "2025-10-03T00:00:00Z", days: 435 });
  assert.match(year, /^Er zijn metingen van deze stekker sinds 3 okt\.? 2025 \(ruim 1 jaar\)\./);
  assert.match(year, /leert de app daaruit zelf energie per keer, duur, hoe vaak en wanneer je hem gebruikt \(het laatste jaar telt mee\)/);
  const months = A.meterHistoryText({ from: "2026-09-01T00:00:00Z", days: 102 }, { kind: "kwh", cycle: false });
  assert.match(months, /deze kWh-meter .*\(ruim 3 maanden\).*het verbruik per dag/);
  assert.doesNotMatch(months, /laatste jaar/);
  assert.match(A.meterHistoryText({ from: null, days: 0 }), /^Er zijn nog geen metingen van deze stekker\. De app leert vanaf nu/);
  assert.match(A.meterHistoryText({ from: "2025-10-03T00:00:00Z", days: 435 }, { shared: true }), /^Gedeelde meter: /);
  assert.equal(A.meterHistoryText(null), "");
  assert.equal(A.meterHistoryText({ from: "0001-01-01T00:00:00Z", days: 0 }).startsWith("Er zijn nog geen metingen"), true);
});
