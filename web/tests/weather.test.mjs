// Tests for the weather of the PWA (#181 K4): the tile in each state
// (normal, loading, stale, expired, error, off), the warnings (active, none,
// unknown, off: never mixed up), the details' rows, the settings texts and
// the place of the weather tile in a saved dashboard layout. Drawn on the
// small fake DOM, so a null, undefined or NaN in the text fails.
import { test } from "node:test";
import assert from "node:assert/strict";
import { install } from "./fakedom.mjs";

install();
globalThis.ResizeObserver ??= class { observe() {} disconnect() {} };
const wx = await import("../static/weather.js");
const { orderKeys, patchSettings } = await import("../static/util.js");
const { weatherCode } = await import("../static/icons.js");

const tz = "Europe/Amsterdam";
const now = Date.parse("2026-12-13T14:12:00+01:00");
const iso = (s) => new Date(s).toISOString();
const BAD = /null|undefined|NaN|\[object/;

const attribution = [
  { text: "Weerdata: Open-Meteo.com (CC BY 4.0), KNMI HARMONIE en ECMWF", url: "https://open-meteo.com/" },
  { text: "Waarschuwingen: KNMI via MeteoAlarm (EUMETNET, CC BY 4.0)", url: "https://meteoalarm.org/" },
];
const day = (date, o = {}) => ({ date, code: 2, min_c: 2.1, max_c: 7.8, precip_mm: 1.4, precip_prob: 70, wind_ms: 6.7, gust_ms: 11, wind_dir: 225,
  sunrise: iso(`${date}T08:41:00+01:00`), sunset: iso(`${date}T16:28:00+01:00`), ...o });
const days = [day("2026-12-13"), day("2026-12-14", { code: 61 }), day("2026-12-15", { code: 3 })];
const blocks = ["16:00", "18:00", "20:00", "22:00", "00:00", "02:00"].map((t, i) => ({
  at: iso(`2026-12-${i < 4 ? 13 : 14}T${t}:00+01:00`), temp_c: 8 - i, code: i % 2 ? 61 : 2, precip_mm: i % 2 ? 0.6 : 0, precip_prob: 10 * i }));
const noAlerts = { state: "none", checked_at: iso("2026-12-13T14:04:00+01:00"), alerts: [], refresh: { state: "ok" } };
const fresh = {
  status: "fresh", location: { key: "knmi:260", station: 260, name: "Station Voorbeeld" }, source: "open-meteo", model: "knmi_seamless",
  revision: 7, fetched_at: iso("2026-12-13T14:00:00+01:00"),
  current: { at: iso("2026-12-13T14:00:00+01:00"), origin: "model", temp_c: 6.4, feels_c: 3.1, precip_mm: 0.2, code: 2, cloud_pct: 60, wind_ms: 5, wind_dir: 225, gust_ms: 11.4, rh: 84, rad_wm2: 85 },
  expected_now: null, today: days[0], blocks, days, alerts: noAlerts, attribution,
};
const yellow = {
  state: "active", level: 2, checked_at: iso("2026-12-13T14:04:00+01:00"), refresh: { state: "ok" },
  alerts: [{ id: "x", level: 2, color: "yellow", type: "Fog", event: "Matige mist", headline: "Plaatselijk dichte mist", description: "Zicht onder 200 m.",
    area: "Noord", web: "https://www.knmi.nl/", sender_name: "KNMI", onset: iso("2026-12-13T22:00:00+01:00"), expires: iso("2026-12-14T10:00:00+01:00"), active: false }],
};

function text(nodes) { return nodes.map((n) => (typeof n === "string" ? n : n.textContent)).join(" "); }
const tile = (sum) => text(wx.tileContent(wx.tileModel(sum, { now, tz })));

test("normal: temperature, condition, today, facts, hours, days and the source with its age", () => {
  const m = wx.tileModel(fresh, { now, tz });
  assert.equal(m.state, "normal");
  assert.equal(m.big, "6,4");
  assert.equal(m.cond, "Half bewolkt · voelt als 3,1 °C");
  assert.deepEqual(m.sub, ["Vandaag 2° / 8°"]);
  assert.equal(m.blocks.length, 6);
  assert.equal(m.blocks[0].time, "16:00");
  assert.equal(m.blocks[2].night, true, "20:00 is after sunset");
  assert.equal(m.days.length, 3);
  assert.equal(m.src, "Modelwaarde · Open-Meteo.com (KNMI HARMONIE) · bijgewerkt 12 min geleden");
  const t = tile(fresh);
  assert.match(t, /Wind ZW 18 km\/u · stoten 41/);
  assert.match(t, /Vocht 84 %/);
  assert.match(t, /Open-Meteo\.com \(CC BY 4\.0\)/, "attribution");
  assert.doesNotMatch(t, BAD);
  assert.doesNotMatch(t, /Waarschuwingen onbekend|Geen waarschuwingen/, "none shows nothing in the tile");
});

test("unknown values stay unknown, never 0 or sunshine", () => {
  const sum = { ...fresh, current: { at: fresh.current.at, origin: "model", temp_c: null, feels_c: null, precip_mm: null, code: null, wind_ms: null, wind_dir: null, gust_ms: null, rh: null },
    blocks: [{ at: blocks[0].at, temp_c: null, code: null, precip_mm: null, precip_prob: null }], today: { ...days[0], min_c: null, max_c: null } };
  const m = wx.tileModel(sum, { now, tz });
  assert.equal(m.big, null);
  assert.equal(m.cond, "onbekend");
  assert.equal(m.blocks[0].temp, "–");
  assert.equal(m.blocks[0].mm, "–");
  const t = tile(sum);
  assert.match(t, /Wind onbekend/);
  assert.match(t, /Vocht onbekend/);
  assert.doesNotMatch(t, /0 mm|0,0 mm|Onbewolkt/);
  assert.doesNotMatch(t, BAD);
  assert.equal(weatherCode(null).icon, "unknown");
});

test("loading: before the snapshot and while the first fetch runs", () => {
  for (const sum of [null, { status: "error", loading: true, location: fresh.location, attribution, alerts: noAlerts, blocks: [], days: [] }]) {
    const m = wx.tileModel(sum, { now, tz });
    assert.equal(m.state, "loading");
    const t = tile(sum);
    assert.match(t, /Weersverwachting wordt opgehaald/);
    assert.match(t, /Open-Meteo/, "attribution while loading");
    assert.doesNotMatch(t, BAD);
  }
});

test("stale: grey values for the hour, the age and the attempts, no claim about now", () => {
  const sum = { ...fresh, status: "stale", fetched_at: iso("2026-12-13T09:12:00+01:00"), current: null, error: "time-out",
    expected_now: { valid_at: iso("2026-12-13T14:00:00+01:00"), temp_c: 5.8, code: 3 },
    last_attempt: iso("2026-12-13T13:58:00+01:00"), next_attempt: iso("2026-12-13T14:20:00+01:00") };
  const m = wx.tileModel(sum, { now, tz });
  assert.equal(m.state, "stale");
  assert.equal(m.big, "5,8");
  assert.match(m.notes[0], /^Weersverwachting niet actueel · opgehaald 5 u geleden \(vandaag 09:12\)\. De gateway kan de weerbron nu niet bereiken\.$/);
  assert.equal(m.cond, "verwacht voor 14:00 volgens de verwachting van 09:12");
  assert.equal(m.src, "Modelwaarde · Open-Meteo.com (KNMI HARMONIE) · laatste poging 13:58 · volgende poging 14:20");
  const t = tile(sum);
  assert.doesNotMatch(t, /bijgewerkt/);
  assert.doesNotMatch(t, BAD);
});

test("expired: only the age, no values", () => {
  const sum = { ...fresh, status: "expired", current: null, blocks: [], days: [], today: null, fetched_at: iso("2026-12-11T09:00:00+01:00") };
  const m = wx.tileModel(sum, { now, tz });
  assert.equal(m.state, "expired");
  assert.equal(m.big, null);
  assert.match(m.notes[0], /^Weersverwachting verlopen · opgehaald /);
  const t = tile(sum);
  assert.doesNotMatch(t, /°C/);
  assert.doesNotMatch(t, BAD);
});

test("error: never fetched, says why and when it tries again", () => {
  const sum = { status: "error", location: fresh.location, error: "time-out na 20 s", next_attempt: iso("2026-12-13T14:22:00+01:00"), attribution, alerts: noAlerts, blocks: [], days: [] };
  const m = wx.tileModel(sum, { now, tz });
  assert.equal(m.state, "error");
  assert.equal(m.cond, "Nog geen weergegevens");
  assert.equal(m.sub[0], "De weerbron gaf geen antwoord (time-out na 20 s). HEW probeert het om 14:22 opnieuw. Controleer of de gateway internet heeft.");
  const t = tile(sum);
  assert.match(t, /Weerinstellingen/);
  assert.doesNotMatch(t, BAD);
});

test("off: says so and links to the settings, no warnings", () => {
  const sum = { status: "off", location: fresh.location, attribution: [], alerts: { state: "off", alerts: [] }, blocks: [], days: [] };
  const m = wx.tileModel(sum, { now, tz });
  assert.equal(m.state, "off");
  const t = tile(sum);
  assert.match(t, /Weersverwachting staat uit/);
  assert.match(t, /Weerinstellingen/);
  assert.match(t, /Open-Meteo/, "the credit line stays");
  assert.doesNotMatch(t, BAD);
});

test("warnings: active, none, unknown and off never mix", () => {
  const act = wx.alertsModel(yellow, tz, now);
  assert.equal(act.state, "active");
  assert.equal(act.items[0].title, "Code geel · mist");
  assert.equal(act.items[0].when, "vandaag 22:00 tot morgen 10:00");
  assert.equal(act.items[0].source, "KNMI via MeteoAlarm");
  assert.match(tile({ ...fresh, alerts: yellow }), /Code geel · mist · vandaag 22:00 tot morgen 10:00 · KNMI via MeteoAlarm/);

  const none = wx.alertsModel(noAlerts, tz, now);
  assert.equal(none.text, "Geen waarschuwingen voor dit gebied · gecontroleerd 8 min geleden (KNMI via MeteoAlarm).");

  const unknown = wx.alertsModel({ state: "unknown", checked_at: iso("2026-12-13T11:12:00+01:00"), alerts: [], refresh: { state: "error", error: "HTTP 500" } }, tz, now);
  assert.equal(unknown.state, "unknown");
  assert.equal(unknown.text, "Waarschuwingen onbekend · de waarschuwingsbron was niet bereikbaar, laatst gecontroleerd 3 u geleden.");
  assert.match(tile({ ...fresh, alerts: { state: "unknown", alerts: [] } }), /Waarschuwingen onbekend · nog niet gecontroleerd/);
  // no feed at all is unknown, never "geen waarschuwingen"
  assert.equal(wx.alertsModel(null, tz, now).state, "unknown");
  assert.equal(wx.alertsModel({ state: "off", alerts: [] }, tz, now).text, "Waarschuwingen staan uit.");

  for (const feed of [yellow, noAlerts, { state: "unknown", alerts: [] }, { state: "off", alerts: [] }]) {
    const node = wx.alertsBlock(feed, tz, now);
    assert.doesNotMatch(node.textContent, BAD);
  }
  assert.match(wx.alertsBlock(yellow, tz, now).textContent, /Bron: KNMI via MeteoAlarm \(EUMETNET, CC BY 4\.0\)/);
  assert.match(wx.alertsBlock({ state: "unknown", alerts: [] }, tz, now).textContent, /Kijk bij twijfel op knmi\.nl/);
  // orange and red by level when the colour word is missing
  assert.equal(wx.alertTitle({ level: 3, type: "Wind" }), "Code oranje · wind");
  assert.equal(wx.alertTitle({ level: 4, event: "Zware storm" }), "Code rood · zware storm");
});

test("details: the summary, the hours table and the days with Beaufort", () => {
  const v = { ...fresh, forecast: { state: "fresh" }, hours: [
    { valid_at: iso("2026-12-13T14:00:00+01:00"), temp_c: 6.4, feels_c: 3.1, precip_mm: 0, precip_prob: 9, code: 2, wind_ms: 5, wind_dir: 225, gust_ms: 11.4, rh: 84 },
    { valid_at: iso("2026-12-13T15:00:00+01:00"), temp_c: 6.1, feels_c: null, precip_mm: 0.2, precip_prob: 40, code: 61, wind_ms: null, wind_dir: null, gust_ms: null, rh: null },
  ], days };
  const m = wx.detailModel(v, { now, tz });
  assert.equal(m.state, "normal");
  assert.deepEqual(m.sub, ["Half bewolkt · voelt als 3,1 °C · vandaag 2° / 8°", "Zon op 08:41 · onder 16:28"]);
  assert.deepEqual(m.facts, ["Regen komende uur 40 % · 0,2 mm", "ZW 18 km/u · stoten 41 km/u", "Vocht 84 %", "Bewolking 60 %", "Zon 85 W/m²"]);
  assert.equal(m.updated, "bijgewerkt 12 min geleden");
  const rows = wx.hourRows(v, tz);
  assert.equal(rows.length, 2);
  assert.deepEqual(rows[1].slice(1), ["Lichte regen", "6,1 °C", "onbekend", "0,2 mm", "40 %", "Wind onbekend", "onbekend"]);
  const d = wx.dayRows(v);
  assert.deepEqual(d[0], { day: "zo 13 dec", code: 2, min: "2°", max: "8°", rain: "1,4 mm · 70 %", wind: "ZW 24 km/u (4 Bft)" });
  for (const r of rows.flat()) assert.doesNotMatch(String(r), BAD);
});

test("wind words: compass, km/u and Beaufort", () => {
  assert.equal(wx.compass(0), "N");
  assert.equal(wx.compass(225), "ZW");
  assert.equal(wx.compass(350), "N");
  assert.equal(wx.compass(null), null);
  assert.equal(wx.beaufort(0.2), 0);
  assert.equal(wx.beaufort(6.7), 4);
  assert.equal(wx.beaufort(40), 12);
  assert.equal(wx.windText(5, 225, null), "ZW 18 km/u");
});

test("a night code shows the moon, a day code the sun", () => {
  assert.deepEqual(weatherCode(0, true), { icon: "clear-night", text: "Helder" });
  assert.deepEqual(weatherCode(0, false), { icon: "clear", text: "Onbewolkt" });
  assert.equal(weatherCode(2, true).icon, "partly-night");
  assert.equal(weatherCode(61, true).icon, "rain");
  assert.equal(weatherCode(999).text, "onbekend");
});

test("settings: refresh status with the cap, the measured days and the key", () => {
  const f = { state: "fresh", fetched_at: iso("2026-12-13T13:48:00+01:00"), next_attempt: iso("2026-12-13T14:48:00+01:00"),
    requests_today: 27, daily_cap: 36, manual_at: iso("2026-12-13T14:18:00+01:00"), manual_reason: "net ververst; weer mogelijk om 14:18" };
  const r = wx.refreshText(f, tz, now);
  assert.equal(r.line, "vandaag 13:48 · gelukt · volgende ±14:48");
  assert.equal(r.can, false);
  assert.equal(r.hint, "net ververst; weer mogelijk om 14:18 · vandaag 27 van 36 verwachtingen opgehaald (dagplafond)");
  assert.equal(wx.refreshText({ ...f, manual_at: undefined }, tz, now).can, true);
  assert.equal(wx.refreshText({ state: "off" }, tz, now).can, false);

  const st = { ready: true, day_data: { state: "ok", source: "knmi-script", last: "2026-12-12" }, hours: { state: "ok", source: "knmi-script", last: iso("2026-12-11T23:00:00+01:00") } };
  const noKey = wx.measuredText(st, false, tz, now);
  assert.equal(noKey.dayLine, "Via het KNMI-script · laatste dag za 12 dec");
  assert.equal(noKey.dayPill, "sleutel nodig");
  assert.match(noKey.dayHint, /stopt in 2027/);
  assert.equal(noKey.hourLine, "KNMI-uurgegevens via het KNMI-script · laatste uur vr 11 dec 23:00 · loopt 1–2 dagen achter");
  assert.equal(wx.measuredText(st, true, tz, now).dayPill, null, "with a key the script is only the fallback");
  const kdp = wx.measuredText({ ...st, day_data: { state: "ok", source: "kdp", last: "2026-12-12" } }, true, tz, now);
  assert.equal(kdp.dayLine, "Via het KNMI Dataplatform · laatste dag za 12 dec");
  const needs = wx.measuredText({ ...st, day_data: { state: "needs_key", source: "knmi-script", last: "2027-03-01" } }, false, tz, now);
  assert.equal(needs.dayPill, "sleutel nodig");
  assert.match(needs.dayHint, /^KNMI-sleutel nodig: daggegevens na ma 1 mrt ontbreken/);
});

test("the weather card saves only its own settings; the other card's stay", () => {
  const defaults = { weather_station: 260 };
  const stored = { period_min_pct: 85, trend: false, weather_alerts: false };
  const patch = wx.weatherPatch({ station: "280", correction: "", forecast: "off", alerts: "" }, defaults);
  assert.deepEqual(patchSettings(stored, patch), { period_min_pct: 85, trend: false, weather_station: 280, weather_forecast: false });
  // the default station is not stored (follows the default)
  assert.deepEqual(patchSettings({ weather_station: 280 }, wx.weatherPatch({ station: "260", correction: "", forecast: "", alerts: "" }, defaults)), {});
  // the margins card's reset keeps the weather settings
  assert.deepEqual(patchSettings({ weather_forecast: false, gas_pct: 5, trend: false }, { gas_pct: undefined, trend: undefined }), { weather_forecast: false });
});

test("the weather tile is shown by default, at the end of a layout saved before it existed", () => {
  // the standard tiles of live.js, with weather last
  const keys = ["import", "export", "gas", "water", "tariff", "peak", "costs-energy", "costs-electricity", "costs-gas", "costs-water", "heating",
    "prices", "devices", "weather"];
  assert.equal(orderKeys(keys, [], "tile:").at(-1), "weather");
  const saved = ["devices", "tile:3", "import", "prices", "costs-gas", "peak", "export", "gas", "water", "tariff", "costs-energy", "costs-electricity", "costs-water", "heating"];
  const def = wx.weatherTile({ summary: () => null, tz: () => tz });
  const atEnd = def.atEnd ? [def.key] : [];
  const order = orderKeys([...keys.slice(0, 11), "tile:3", ...keys.slice(11)], saved, "tile:", atEnd);
  assert.equal(order.at(-1), "weather", "at the end, even with Apparaten moved to the front");
  assert.equal(order.indexOf("devices"), 0, "the rest of the stored order is kept");
  // a layout saved with the retired Energieadvies tile ("advice", #203) still loads, without it
  assert.deepEqual(orderKeys(keys, [...saved, "advice"], "tile:", atEnd), orderKeys(keys, saved, "tile:", atEnd));
  // once the PWA saved a layout that lists it, its place is the user's
  assert.equal(orderKeys(keys, ["weather", ...saved], "tile:", atEnd)[0], "weather");
  // the tile itself is a standard, medium tile with the key the gateway knows
  assert.equal(def.key, "weather");
  assert.equal(def.size, "m");
});

test("ages and moments in words", () => {
  assert.equal(wx.ageText(iso("2026-12-13T14:11:40+01:00"), now, tz), "zojuist");
  assert.equal(wx.ageText(iso("2026-12-13T14:00:00+01:00"), now, tz), "12 min geleden");
  assert.equal(wx.ageText(iso("2026-12-13T09:12:00+01:00"), now, tz), "5 u geleden");
  assert.equal(wx.when(iso("2026-12-14T10:00:00+01:00"), tz, now), "morgen 10:00");
  assert.equal(wx.when(iso("2026-12-12T22:00:00+01:00"), tz, now), "gisteren 22:00");
  assert.equal(wx.when(iso("2026-12-16T10:00:00+01:00"), tz, now), "wo 16 dec 10:00");
});

test("the wind without a direction has no arrow (tile and icon); the hour strip can be reached with the keyboard", async () => {
  const { windArrow } = await import("../static/icons.js");
  assert.equal(windArrow(null), null);
  assert.equal(windArrow(undefined), null);
  assert.equal(windArrow(225).className, "wa");
  const still = { ...fresh, current: { ...fresh.current, wind_dir: null } };
  const nodes = wx.tileContent(wx.tileModel(still, { now, tz }));
  const els = nodes.flatMap((n) => (n.all ? [n, ...n.all()] : []));
  assert.equal(els.filter((e) => e.className === "wa").length, 0, "no arrow that points nowhere");
  assert.equal(els.filter((e) => e.className === "wa").length, 0);
  const withDir = wx.tileContent(wx.tileModel(fresh, { now, tz })).flatMap((n) => (n.all ? [n, ...n.all()] : []));
  assert.equal(withDir.filter((e) => e.className === "wa").length, 1);
  const strip = els.find((e) => /wx-hours/.test(e.className || ""));
  assert.equal(strip.getAttribute("tabindex"), "0");
  assert.match(strip.getAttribute("aria-label"), /Komende uren/);
  assert.doesNotMatch(text(nodes), BAD);
});

// ---------- rain nowcast ----------

const SLOT = 5 * 60e3;
const slot0 = Math.floor(now / SLOT) * SLOT; // 14:10
// a nowcast as the gateway serves it: slots from the slot of now, the
// periods it derived (rain/dry/unknown), the state and the source
function rainView(values, o = {}) {
  const slots = values.map((v, i) => ({ at: iso(slot0 + i * SLOT), mm_h: v, mm: v == null ? null : v / 12 }));
  const periods = [];
  values.forEach((v, i) => {
    const kind = v == null ? "unknown" : v >= 0.1 ? "rain" : "dry";
    const last = periods[periods.length - 1];
    if (last && last.kind === kind) {
      last.end = iso(slot0 + (i + 1) * SLOT);
      if (kind === "rain") { last.mm += v / 12; last.max_mm_h = Math.max(last.max_mm_h, v); }
    } else {
      periods.push({ kind, start: iso(slot0 + i * SLOT), end: iso(slot0 + (i + 1) * SLOT), ...(kind === "rain" ? { mm: v / 12, max_mm_h: v } : {}) });
    }
  });
  const known = values.filter((v) => v != null);
  return { state: "fresh", source: "buienradar", fetched_at: iso(now - 2 * 60e3), slots, periods,
    complete: known.length === values.length, total_mm: known.length ? known.reduce((a, v) => a + v / 12, 0) : null, max_mm_h: known.length ? Math.max(...known) : null, refresh: { state: "fresh", requests_today: 12, daily_cap: 300 },
    attribution: [{ text: "Neerslagverwachting: Buienradar.nl", url: "https://www.buienradar.nl" }], ...o };
}
const dry24 = Array(24).fill(0);

test("rain text: rain coming, raining until, dry for 2 hours, partly unknown, and unknown never dry", () => {
  const coming = [...dry24]; coming[3] = 1.2; coming[4] = 2.4;
  assert.equal(wx.rainText(rainView(coming), now, tz), "Regen verwacht over circa 15 minuten");
  const soon = [...dry24]; soon[1] = 0.5;
  assert.equal(wx.rainText(rainView(soon), now, tz), "Regen verwacht binnen 5 minuten");
  const until = [...dry24]; until[0] = 3; until[1] = 3; until[2] = 3; until[3] = 3; until[4] = 3;
  assert.equal(wx.rainText(rainView(until), now, tz), "Regen tot circa 14:35");
  assert.equal(wx.rainText(rainView(Array(24).fill(2)), now, tz), "Regen, aanhoudend tot na 16:10");
  const intoUnknown = [2, 2, null, ...Array(21).fill(0)];
  assert.equal(wx.rainText(rainView(intoUnknown), now, tz), "Regen; wanneer het droog wordt is onbekend");
  assert.equal(wx.rainText(rainView(dry24), now, tz), "Komende 2 uur naar verwachting droog");
  const partly = [...dry24.slice(0, 12), ...Array(12).fill(null)];
  assert.equal(wx.rainText(rainView(partly), now, tz), "Droog tot ten minste 15:10; daarna onbekend");
  // an older nowcast covers less: dry up to its end, not "2 uur"
  assert.equal(wx.rainText(rainView(dry24.slice(0, 20), { state: "stale" }), now, tz), "Droog tot ten minste 15:50");
  // unknown before a shower: said so
  const gap = [...dry24]; gap[1] = null; gap[4] = 2;
  assert.equal(wx.rainText(rainView(gap), now, tz), "Regen verwacht over circa 20 minuten; daarvoor deels onbekend");
  // old, failed, missing or off: never dry
  assert.equal(wx.rainText(rainView(Array(24).fill(null), { state: "expired" }), now, tz), "Neerslag komende 2 uur onbekend");
  assert.equal(wx.rainText(rainView(Array(24).fill(null), { state: "error", fetched_at: undefined, refresh: { error: "geen antwoord (time-out na 20 s)" } }), now, tz), "Neerslag komende 2 uur onbekend");
  assert.equal(wx.rainText(rainView(Array(24).fill(null), { state: "error", fetched_at: undefined, refresh: { loading: true } }), now, tz), "Neerslagverwachting wordt opgehaald…");
  assert.equal(wx.rainText({ state: "off" }, now, tz), "Neerslag komende 2 uur: niet ingeschakeld");
  // a shower that ended before now is dropped; the next one counts
  const later = [6, ...dry24.slice(1)]; later[6] = 1;
  assert.equal(wx.rainText(rainView(later), now + 6 * 60e3, tz), "Regen verwacht over circa 20 minuten");
});

test("rain model: mm/u and mm per 5 minutes apart, unknown shaded and counted as unknown, showers and dry periods", () => {
  const v = [...dry24]; v[2] = 1.2; v[3] = 6; v[8] = null; v[9] = null;
  const r = wx.rainModel(rainView(v), { now, tz });
  assert.equal(r.slots.length, 24);
  assert.equal(r.slots[3].mmh, 6);
  assert.equal(r.slots[3].mm, 0.5);
  assert.deepEqual(r.shade.map((s) => [s.from, s.to]), [[slot0 + 8 * SLOT, slot0 + 10 * SLOT]]);
  assert.equal(r.complete, false);
  assert.equal(r.total, "minstens 0,60 mm");
  assert.equal(r.peak, "6,0 mm/u");
  assert.deepEqual(r.periods.map((p) => `${p.when} ${p.text}`), [
    "nu–14:20 droog", "14:20–14:30 bui · 0,60 mm · tot 6,0 mm/u", "14:30–14:50 droog", "14:50–15:00 onbekend", "15:00–16:10 droog"]);
  assert.deepEqual(wx.rainRows(r, tz)[3], ["14:25–14:30", "6,0 mm/u", "0,50 mm"]);
  assert.deepEqual(wx.rainRows(r, tz)[8], ["14:50–14:55", "onbekend", "onbekend"]);
  const all = wx.rainModel(rainView(dry24), { now, tz });
  assert.equal(all.total, "0,00 mm");
  assert.equal(all.complete, true);
  const off = wx.rainModel({ state: "off" }, { now, tz });
  assert.equal(off.off, true);
  assert.equal(off.text, "Neerslag komende 2 uur: niet ingeschakeld");
  assert.deepEqual([off.slots.length, off.periods.length, off.complete], [0, 0, false]);
  assert.equal(wx.rainModel(undefined, { now, tz }), null);
  const exp = wx.rainModel(rainView(Array(24).fill(null), { state: "expired", fetched_at: iso(now - 40 * 60e3) }), { now, tz });
  assert.equal(exp.total, "onbekend");
  assert.equal(exp.peak, "onbekend");
  assert.equal(exp.muted, true);
  assert.equal(exp.src, "Neerslag: Buienradar · niet actueel, opgehaald 40 min geleden");
  assert.equal(wx.rainAge({ state: "error", refresh: { error: "de weerbron is niet bereikbaar" } }, now, tz), "nog niet opgehaald · laatste poging mislukt: de weerbron is niet bereikbaar");
});

test("the tile shows the rain sentence, a compact chart and the source with its age; stale is grey; off says not switched on", () => {
  const v = [...dry24]; v[3] = 1.2;
  // the gateway credits every source in use, Buienradar with its link
  const credits = [...attribution, { text: "Neerslagverwachting: Buienradar.nl", url: "https://www.buienradar.nl" }];
  const nodes = wx.tileContent(wx.tileModel({ ...fresh, attribution: credits, rain: rainView(v) }, { now, tz }));
  const t = text(nodes);
  assert.doesNotMatch(t, BAD);
  assert.match(t, /Regen verwacht over circa 15 minuten/);
  assert.match(t, /Neerslag: Buienradar · bijgewerkt 2 min geleden/);
  assert.match(t, /Buienradar\.nl/, "credit with a link");
  const block = nodes.find((n) => /wx-rain/.test(n.className || ""));
  assert.ok(block, "a rain block");
  assert.ok(block.all().some((e) => e.tagName === "svg" || e.tagName === "SVG"), "a chart");
  const stale = wx.tileContent(wx.tileModel({ ...fresh, rain: rainView(v, { state: "stale", fetched_at: iso(now - 20 * 60e3) }) }, { now, tz }));
  const sb = stale.find((n) => /wx-rain/.test(n.className || ""));
  assert.match(sb.className, /muted/);
  assert.match(text(stale), /Neerslag: Buienradar · niet actueel, opgehaald 20 min geleden/);
  // off (the default): says so, never dry, no chart, no source line
  const off = wx.tileContent(wx.tileModel({ ...fresh, rain: { state: "off", slots: [], periods: [] } }, { now, tz }));
  const ob = off.find((n) => /wx-rain/.test(n.className || ""));
  assert.ok(ob, "an off line");
  assert.match(ob.textContent, /^Neerslag komende 2 uur: niet ingeschakeld$/);
  assert.doesNotMatch(ob.textContent, /droog|Buienradar ·/);
  assert.equal(ob.all().some((e) => e.tagName === "svg" || e.tagName === "SVG"), false);
  // the forecast switched off, the nowcast on: still the rain
  assert.match(tile({ ...fresh, status: "off", rain: rainView(dry24) }), /Komende 2 uur naar verwachting droog/);
  // the place: named as the own location, never with an address
  assert.match(tile({ ...fresh, location: { ...fresh.location, key: "knmi:260@52.09,5.12", point: true, lat: 52.09, lon: 5.12 } }), /Weer · eigen locatie/);
});

test("settings: the place in words, the suggested station, the nowcast status and its switch", () => {
  const station = wx.placeText({ location: { key: "knmi:260", station: 260, name: "De Bilt", lat: 52.1, lon: 5.2 } });
  assert.equal(station.own, false);
  assert.equal(station.line, "Locatie van het KNMI-station De Bilt (52,10° N, 5,20° O)");
  const own = wx.placeText({ location: { key: "knmi:260@52.09,5.12", station: 260, name: "De Bilt", lat: 52.09, lon: 5.12, point: true }, suggested_station: { id: 260, name: "De Bilt", km: 5 } });
  assert.equal(own.line, "Eigen locatie: 52,09° N, 5,12° O (afgerond, ongeveer 1 km)");
  assert.equal(own.hint, "Dichtstbijzijnde KNMI-station: De Bilt (5 km).");
  assert.equal(own.suggested, null);
  const other = wx.placeText({ location: { key: "knmi:280@52.09,5.12", station: 280, name: "Eelde", lat: 52.09, lon: 5.12, point: true }, suggested_station: { id: 260, name: "De Bilt", km: 5 } });
  assert.equal(other.hint, "Dichtstbijzijnde KNMI-station: De Bilt (5 km); je gebruikt nu Eelde.");
  assert.equal(other.suggested.id, 260);
  assert.equal(wx.nowcastLine({ state: "fresh", last_attempt: iso(now - 3 * 60e3), requests_today: 40, daily_cap: 300 }, tz, now),
    "Buienradar, elke 5 minuten · laatste keer 3 min geleden · vandaag 40 van 300 (dagplafond)");
  assert.match(wx.nowcastLine({ state: "stale", error: "te veel verzoeken (HTTP 429)", requests_today: 3, daily_cap: 300 }, tz, now), /laatste poging mislukt: te veel verzoeken/);
  assert.equal(wx.nowcastLine({ state: "off" }, tz, now), "Uit");
  // the nowcast is off by default: only switching it on is stored
  const defaults = { weather_station: 260, weather_nowcast: false };
  assert.equal(wx.weatherPatch({ station: "260", nowcast: "off" }, defaults).weather_nowcast, undefined);
  assert.equal(wx.weatherPatch({ station: "260", nowcast: "" }, defaults).weather_nowcast, true);
  assert.equal(wx.weatherPatch({ station: "260", alerts: "off" }, { weather_station: 260, weather_alerts: true }).weather_alerts, false);
});

