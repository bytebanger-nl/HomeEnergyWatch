// Checks of the dashboard's cost status (web/static/costview.js): what the
// cards say about complete, estimated and incomplete costs.
// Run: node --test web/tests/
import { test } from "node:test";
import assert from "node:assert/strict";
import { todayStatus, todayNotes, roundingGap, shortMissingText } from "../static/costview.js";

// local times, so the formatted clock is the same in every time zone
const at = (h, m = 0, s = 0) => new Date(2026, 11, 11, h, m, s).toISOString();
const none = { quarters: 0, partial: 0, anomalous: 0, prices: 0, gas_prices: 0, contract_days: 0 };
const bucket = (over = {}) => {
  const m = { ...none, ...(over.missing || {}) };
  return {
    start: at(0), processed_to: at(16, 30), gas_processed_to: at(16, 30),
    missing: m, missing_electricity: { ...m, gas_prices: 0 }, missing_gas: { ...m, prices: 0 },
    ...over,
  };
};
const live = (over = {}) => ({
  as_of: at(16, 47, 19), behind: false, gas_behind: false,
  difference: { import_kwh: 0.17, export_kwh: 0, gas_m3: 0.01, water_m3: null },
  ...over,
});
const energy = { carriers: ["electricity", "gas"], online: true };
const detail = (st, term) => st.details.find(([dt]) => dt === term)?.[1];

test("complete: total, one time, no badge", () => {
  const st = todayStatus(bucket(), live(), energy);
  assert.equal(st.state, "complete");
  assert.equal(st.badge, null);
  assert.equal(st.totalLabel, "Totaal tot nu toe");
  assert.equal(st.line, "Verbruik verwerkt tot 16:30");
});

test("estimated quarter hours: a total, marked as estimated, not as behind", () => {
  // the case of #165: two estimated quarter hours, the rest processed
  const st = todayStatus(bucket({ missing: { partial: 2 } }), live(), energy);
  assert.equal(st.state, "estimated");
  assert.equal(st.badge, "Geschat");
  assert.equal(st.totalLabel, "Totaal tot nu toe");
  assert.equal(st.line, "Verbruik verwerkt tot 16:30 · 2 kwartieren geschat");
  assert.doesNotMatch(st.line, /ontbreken/);
});

test("missing quarter hours inside the day: incomplete, the time is not a claim of completeness", () => {
  const st = todayStatus(bucket({ missing: { quarters: 3 } }), live(), energy);
  assert.equal(st.state, "incomplete");
  assert.equal(st.totalLabel, "Berekende kosten");
  assert.equal(st.badge, "Onvolledig");
  assert.equal(st.line, "Verbruik verwerkt tot 16:30 · 3 kwartieren nog zonder meting");
});

test("missing prices make it incomplete", () => {
  const st = todayStatus(bucket({ missing: { prices: 4 } }), live(), { carriers: ["electricity"], part: "electricity", online: true });
  assert.equal(st.state, "incomplete");
  assert.match(st.line, /4 kwartieren zonder stroomprijs/);
});

test("behind (stale): the reason in words, only then", () => {
  const b = bucket({ processed_to: at(13, 45), gas_processed_to: at(13, 45) });
  const st = todayStatus(b, live({ behind: true, gas_behind: true }), energy);
  assert.equal(st.state, "incomplete");
  assert.equal(st.totalLabel, "Berekende kosten");
  assert.equal(st.line, "Verbruik verwerkt tot 13:45. De meest recente verbruikskosten ontbreken nog.");
  assert.match(detail(st, "Stroom verwerkt tot"), /loopt achter/);
});

test("gas and electricity with their own times; only gas behind", () => {
  const b = bucket({ gas_processed_to: at(15) });
  const st = todayStatus(b, live({ gas_behind: true }), { ...energy, gasTime: at(15, 2) });
  assert.equal(st.line, "Stroom verwerkt tot 16:30, gas verwerkt tot 15:00. De meest recente gaskosten ontbreken nog.");
  assert.match(detail(st, "Gas verwerkt tot"), /gasmeter meldde zijn stand om 15:02/);
  // a different time without being behind is shown, not called missing
  const calm = todayStatus(b, live(), energy);
  assert.equal(calm.state, "complete");
  assert.equal(calm.line, "Stroom verwerkt tot 16:30, gas verwerkt tot 15:00");
});

test("live minus processed keeps its sign; unknown is not zero", () => {
  let st = todayStatus(bucket(), live(), energy);
  assert.equal(detail(st, "Meterstand − verwerkt"), "stroom +0,17 kWh · gas +0,010 m³");
  st = todayStatus(bucket(), live({ difference: { import_kwh: -0.05, gas_m3: 0 } }), energy);
  assert.equal(detail(st, "Meterstand − verwerkt"), "stroom −0,05 kWh · gas 0,000 m³");
  st = todayStatus(bucket(), live({ difference: { import_kwh: null, gas_m3: null } }), energy);
  assert.equal(detail(st, "Meterstand − verwerkt"), "stroom onbekend · gas onbekend");
});

test("without a live reading: actuality unknown, not complete", () => {
  const st = todayStatus(bucket(), null, energy);
  assert.equal(st.state, "unverified");
  assert.equal(st.badge, "Niet actueel");
  assert.equal(st.totalLabel, "Berekende kosten");
  assert.equal(st.line, "Verbruik verwerkt tot 16:30 · geen live meting, actualiteit onbekend");
  assert.equal(detail(st, "Meterstand"), "geen live meting");
  assert.equal(detail(st, "Meterstand − verwerkt"), "stroom onbekend · gas onbekend");
  // no device known either: the same
  assert.equal(todayStatus(bucket(), live(), { carriers: ["electricity"] }).state, "unverified");
});

test("a stale live reading (meter offline) is not called live, and not complete", () => {
  const st = todayStatus(bucket(), live({ as_of: at(14, 2, 10) }), { ...energy, online: false, lastSeen: at(14, 2, 10) });
  assert.equal(st.state, "unverified");
  assert.equal(st.line, "Verbruik verwerkt tot 16:30 · meter niet bereikbaar sinds 14:02, actualiteit onbekend");
  assert.equal(detail(st, "Meterstand"), "laatste meting 14:02:10; de meter is nu niet bereikbaar");
  assert.doesNotMatch(detail(st, "Meterstand"), /live/);
  assert.match(detail(st, "Meterstand − verwerkt"), /tegen de laatste meting/);
  // quality stays its own signal: missing quarter hours still say incomplete
  const gaps = todayStatus(bucket({ missing: { quarters: 2 } }), live(), { ...energy, online: false });
  assert.equal(gaps.state, "incomplete");
  assert.match(gaps.line, /2 kwartieren nog zonder meting · meter niet bereikbaar sinds 16:47, actualiteit onbekend$/);
});

test("recent quarter hours are not claimed final", () => {
  const st = todayStatus(bucket(), live(), energy);
  assert.equal(detail(st, "Kwartieren"), "geen ontbrekende of geschatte kwartieren gemeld; die van het laatste uur kunnen nog worden aangevuld");
  assert.doesNotMatch(st.details.map((d) => d[1]).join(" "), /alle afgeronde kwartieren gemeten/);
});

test("the explanation of the difference stays neutral (#144)", () => {
  const [, diff] = todayNotes({ fixed: 1, gap: 0 });
  assert.match(diff, /geschatte kwartieren, een datagat of een meterafwijking/);
  assert.match(diff, /Negatief betekent/);
  assert.match(diff, /geen betrouwbare dagstand/);
  assert.doesNotMatch(diff, /^Het verschil tussen live en verwerkt is dat deel/);
  // a negative difference is shown with its sign, not as zero
  const st = todayStatus(bucket({ missing: { partial: 1 } }), live({ difference: { import_kwh: -0.3, gas_m3: -0.02 } }), energy);
  assert.equal(detail(st, "Meterstand − verwerkt"), "stroom −0,30 kWh · gas −0,020 m³");
});

test("day change: nothing of the new day processed yet", () => {
  const b = bucket({ processed_to: at(0), gas_processed_to: at(0) });
  let st = todayStatus(b, live({ as_of: at(0, 10) }), energy);
  assert.equal(st.line, "Nog geen verbruik van vandaag verwerkt");
  assert.equal(st.state, "complete");
  st = todayStatus(b, live({ as_of: at(0, 40), behind: true, gas_behind: true }), energy);
  assert.equal(st.line, "Nog geen verbruik van vandaag verwerkt. De meest recente verbruikskosten ontbreken nog.");
  // an older gateway without processed_to: no time at all
  st = todayStatus(bucket({ processed_to: undefined, gas_processed_to: undefined }), live(), energy);
  assert.equal(st.line, "Nog geen verbruik van vandaag verwerkt");
});

test("water card and the part's own missing counts", () => {
  const st = todayStatus(bucket({ missing: { gas_prices: 2 } }), live({ difference: { water_m3: 0.012 } }), { carriers: ["electricity"], part: "electricity", online: true });
  assert.equal(st.state, "complete", "gas prices do not belong to the electricity part");
  const w = todayStatus(bucket(), live({ difference: { water_m3: 0.012 } }), { carriers: ["water"], online: true });
  assert.equal(detail(w, "Meterstand − verwerkt"), "water +12,0 L");
});

test("rounding: the shown parts can differ a cent from the shown total", () => {
  // 1,954 + 0,844 = 2,798: shown as € 1,95 + € 0,84 and € 2,80
  assert.equal(roundingGap(2.798, [1.954, 0.844]), 1);
  assert.equal(roundingGap(2.836585, [2.086404, 0.093189, 0.656991]), 0);
  assert.equal(roundingGap(-0.145, [-0.145]), 0);
  const notes = todayNotes({ fixed: 0.5, asOf: new Date(2026, 11, 11, 16, 47), gap: 1 });
  assert.ok(notes.some((n) => /0,01/.test(n) && /op centen afgerond/.test(n)));
  assert.ok(!todayNotes({ fixed: 0.5, asOf: null, gap: 0 }).some((n) => /op centen afgerond/.test(n)));
  assert.ok(todayNotes({ fixed: -0.1, asOf: null, gap: 0 }).some((n) => /negatief/.test(n)));
  // an explanation only for what happened today
  const own = /^(Geschatte kwartieren hebben|Kwartieren zonder meting tellen|Bij een meterafwijking)/;
  assert.ok(!todayNotes({ fixed: 1, gap: 0, missing: none }).some((n) => own.test(n)));
  const all = todayNotes({ fixed: 1, gap: 0, missing: { ...none, partial: 1, quarters: 1, anomalous: 1 } });
  assert.equal(all.filter((n) => own.test(n)).length, 3);
});

test("shortMissingText stays as before", () => {
  assert.equal(shortMissingText({ ...none, partial: 1, quarters: 2 }), "2 kwartieren nog zonder meting, 1 kwartier geschat");
});
