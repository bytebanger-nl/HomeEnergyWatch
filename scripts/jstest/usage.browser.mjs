// Browser checks of Verbruik en Kosten (#169) against a running gateway with
// the simulator and the demo data of scripts/screenshots:
//   node scripts/jstest/usage.browser.mjs [http://localhost:8080]
// 1. Routes: the new destinations and the old links (#/kosten, #/kosten/water,
//    #/kosten/verwarming, #/historie, #/verbruik?view=…&kind=…&device=…&period=…),
//    the saved choice (hw.usage) and which tabs apply.
// 2. Navigation: back and forward, the period offset kept within a kind and
//    reset for another kind, the tab of Kosten kept, a single meter without
//    contract tabs.
// 3. Contracts and scenarios (energy, a fixed split contract, water, ista):
//    opened and saved unchanged they stay exactly the same, with one PUT and
//    no other write; Nieuwe periode and Verwijderen (with confirmation).
// 4. Unsaved edits (also a removed row, which has no input event), a slow save
//    with the form locked and the screen left meanwhile, a failed save, a slow
//    delete with the screen left, live updates and a resize while editing.
// 5. Quick switching with a delayed answer, the costs of today as on the
//    dashboard, and the phone: menu, detail, back, no horizontal overflow.
// Fixtures are made through the API and deleted afterwards.
import { openEdge } from '../screenshots/cdp.mjs';

const base = process.argv[2] || 'http://localhost:8080';
// optional: a file to write the bodies of the unchanged saves to (to compare with what the old screen sent)
const sentFile = process.argv[3] || '';
const sentBodies = {};
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const edge = await openEdge({ port: 9338, profile: 'hwlocal-usagetest' });
const { send, run } = edge;
const dialogs = [];
let acceptDialogs = false; // declined unless a check says otherwise
edge.on((m) => {
  if (m.method === 'Page.javascriptDialogOpening') {
    dialogs.push(m.params.message);
    send('Page.handleJavaScriptDialog', { accept: acceptDialogs });
  }
});
await send('Page.enable');
await send('Runtime.enable');
// every API request is recorded; a check can delay or fail requests (window.__ctl)
await send('Page.addScriptToEvaluateOnNewDocument', { source: `
  window.__req = [];
  // delay, fail: [{method?, url, ms?}]; patch: [{url, fn(json)}] changes an answer; alias: {from, to} sends a made-up id to a real one
  window.__ctl = { delay: [], fail: [], patch: [], alias: null };
  const real = window.fetch.bind(window);
  const hit = (rule, method, url) => (!rule.method || rule.method === method) && url.includes(rule.url);
  window.fetch = async (input, init = {}) => {
    let url = typeof input === 'string' ? input : input.url;
    if (window.__ctl.alias && url.includes(window.__ctl.alias.from)) { url = url.split(window.__ctl.alias.from).join(window.__ctl.alias.to); input = url; }
    const method = (init.method || 'GET').toUpperCase();
    if (url.startsWith('/api/')) window.__req.push({ method, url, body: init.body || null });
    const d = window.__ctl.delay.find((r) => hit(r, method, url));
    if (d) await new Promise((r) => setTimeout(r, d.ms));
    if (window.__ctl.fail.some((r) => hit(r, method, url))) return new Response('{"error":"testfout"}', { status: 500, headers: { 'Content-Type': 'application/json' } });
    const res = await real(input, init);
    const p = window.__ctl.patch.find((r) => url.split('?')[0] === r.url);
    if (!p || !res.ok) return res;
    const json = p.fn(await res.json());
    return new Response(JSON.stringify(json), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };` });
const desktop = () => send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
const phone = () => send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
await desktop();

let failed = 0;
const check = (ok, what, detail) => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${!ok && detail !== undefined ? '\n     ' + JSON.stringify(detail) : ''}`);
  if (!ok) failed++;
};
const H = `
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const q = (s) => document.querySelector(s);
  const qa = (s) => [...document.querySelectorAll(s)];
  const vis = (e) => !!e && e.getClientRects().length > 0;
  const byText = (s, t) => qa(s).find((e) => vis(e) && e.textContent.trim() === t);
  const click = (t, s = 'button,a') => { const b = byText(s, t); if (!b) throw new Error('no ' + t); b.click(); };
  const navTo = (label) => { const a = qa('.vk-nav a').find((x) => x.getAttribute('aria-label') === label); if (!a) throw new Error('no menu ' + label); a.click(); };
  const title = () => q('.vk-title')?.textContent;
  const tab = () => qa('.vk-tabs button').find((b) => vis(b) && b.getAttribute('aria-selected') === 'true')?.textContent || '';
  const tabs = () => qa('.vk-tabs button').filter(vis).map((b) => b.textContent);
  const label = () => q('.period-label')?.textContent;
  const writes = () => window.__req.filter((r) => r.method !== 'GET');
  const until = async (fn, ms = 10000) => { for (let t = 0; t < ms; t += 200) { if (fn()) return true; await wait(200); } return false; };
`;
const page = (js) => run(`(async () => { ${H} ${js} })()`);
const load = async (hash, ms = 5000) => {
  await send('Page.navigate', { url: base + '/manifest.webmanifest' });
  await sleep(200);
  await send('Page.navigate', { url: `${base}/?t=${Date.now()}${hash}` });
  await sleep(ms);
};
const api = (method, path, body) => run(`fetch(${JSON.stringify(path)}, { method: '${method}', headers: { 'Content-Type': 'application/json' }${body ? `, body: ${JSON.stringify(JSON.stringify(body))}` : ''} }).then(async (r) => r.status === 204 ? null : r.json())`);

await send('Page.navigate', { url: base + '/manifest.webmanifest' });
await sleep(300);
await run('localStorage.clear()');

// ---- 1. routes and old links ----
await load('#/kosten');
const devs = await page(`const { state } = await import('/app.js'); return [...state.devices.values()].map((d) => ({ id: d.id, kind: d.kind, name: d.name }));`);
const dev = (kind) => devs.find((d) => d.kind === kind);
let r = await page(`return { title: title(), tab: tab(), tabs: tabs(), current: q('.vk-nav a[aria-current="page"]')?.getAttribute('aria-label') };`);
check(r.title === 'Kosten · Energie' && r.tab === 'Overzicht' && r.current === 'Kosten: Energie', '#/kosten opens Kosten · Energie, tab Overzicht, marked in the menu', r);
check(JSON.stringify(r.tabs) === JSON.stringify(['Overzicht', 'Voorschot', 'Contracten', "Scenario's"]), 'the whole connection has all four tabs', r.tabs);
// #/historie is Verbruik of the remembered kind (here Verwarming, from the link before it), as before
for (const [hash, want] of [['#/kosten/water', 'Kosten · Water'], ['#/kosten/verwarming', 'Kosten · Verwarming'], ['#/historie', 'Verbruik · Verwarming'],
  ['#/verbruik/stroom', 'Verbruik · Stroom'], ['#/kosten/gas', 'Kosten · Gas'], ['#/verbruik/netkwaliteit', 'Netkwaliteit']]) {
  await page(`location.hash = '${hash}'; await wait(2500);`);
  r = await page('return title();');
  check(r === want, `${hash} shows ${want}`, r);
}
r = await page(`return { tabs: tabs(), compare: vis(qa('.period-buttons button').find((b) => b.dataset.id === 'compare')) };`);
check(r.tabs.length === 0 && r.compare === false, 'Netkwaliteit has no tabs and does not offer Vergelijk', r);
await page(`location.hash = '#/kosten/verwarming'; await wait(2500);`);
r = await page('return tabs();');
check(JSON.stringify(r) === JSON.stringify(['Overzicht', 'Voorschot', 'Contracten']), 'ista: Overzicht, Voorschot, Contracten (no scenarios)', r);
await run(`localStorage.removeItem('hw.usage')`);
await load('#/verbruik?view=kosten&kind=water&period=year');
r = await page(`return { title: title(), period: q('.period-buttons button[aria-pressed="true"]')?.textContent, tabs: tabs(), saved: localStorage.getItem('hw.usage') };`);
check(r.title === 'Kosten · Water' && r.period === 'Jaar' && !r.tabs.includes("Scenario's"), 'old query link: Kosten · Water, Jaar, no scenarios for water', r);
check(r.saved === null, 'an old query link without a device is not remembered (as before)', r.saved);
r = await page(`navTo('Kosten: Stroom'); await wait(2500); return JSON.parse(localStorage.getItem('hw.usage'));`);
check(r.view === 'kosten' && r.kind === 'electricity', 'a destination chosen in the menu is remembered (hw.usage)', r);
await load('#/verbruik');
r = await page('return title();');
check(r === 'Kosten · Stroom', 'desktop #/verbruik shows the remembered destination', r);
await run(`localStorage.removeItem('hw.usage')`);
await load(`#/verbruik?view=kosten&device=${dev('socket').id}`);
r = await page(`return { title: title(), device: q('.vk-head select').value, tabs: tabs(), notice: q('.vk-detail > .notice')?.textContent };`);
check(r.title === 'Kosten · Energie' && r.device === dev('socket').id && JSON.stringify(r.tabs) === '["Overzicht"]' && /hele aansluiting/.test(r.notice || ''),
  'old link to the costs of a meter: that meter, only Overzicht, the note about the whole connection', r);
r = await page(`return [...q('.vk-head select').options].map((o) => o.value);`);
check(!r.includes(dev('battery')?.id), 'Kosten offers no battery (it has no costs)', r);
r = await page(`const sel = q('.vk-head select'); sel.value = '${dev('socket').id}'; sel.dispatchEvent(new Event('change')); await wait(1500);
  click('Vergelijk'); await wait(2500);
  const n = q('.vk-detail > .notice'); return { notice: vis(n) ? n.textContent : '', compare: vis(q('.years-card')) };`);
check(r.notice === '' && r.compare, 'Vergelijk for a single meter: the comparison without the note about the whole connection (as before)', r);
// a saved Net of a kind without grid quality shows its Verbruik, as before
await run(`localStorage.setItem('hw.usage', JSON.stringify({ kind: 'gas', view: 'net', device: '', period: 'today' }))`);
await load('#/verbruik');
r = await page('return title();');
check(r === 'Verbruik · Gas', 'a saved choice of Net with Gas opens Verbruik · Gas (as before)', r);
// heating while comparing: only the comparison, no ista costs or contracts (as before)
await run(`localStorage.removeItem('hw.usage')`);
await load('#/kosten/verwarming');
r = await page(`window.__req.length = 0; click('Vergelijk'); await wait(3000);
  return { tabs: tabs(), tab: tab(), ista: window.__req.filter((x) => /\\/api\\/ista\\/(costs|contracts)/.test(x.url)).map((x) => x.url), contracts: qa('.contract').some(vis), compare: vis(q('.years-card')) };`);
check(JSON.stringify(r.tabs) === '["Overzicht"]' && r.ista.length === 0 && !r.contracts && r.compare,
  'Kosten · Verwarming with Vergelijk: only the comparison, no ista cost or contract requests', r);
r = await page(`click('Maand'); await wait(2500); return { tab: tab(), tabs: tabs() };`);
check(r.tab === 'Overzicht' && r.tabs.length === 3, 'after Vergelijk the tabs Voorschot and Contracten come back', r);
// #175: one room shows its own costs (?room=), without the fixed part, contracts or advance; quick switches end on the last room
const rooms175 = (await api('GET', '/api/ista')).addresses?.[0]?.rooms || [];
if (rooms175.length > 1) {
  const pickRoom = (v) => `{ const s = q('.vk-head select'); s.value = '${v}'; s.dispatchEvent(new Event('change', { bubbles: true })); }`;
  const scope = `return { tabs: tabs(), tiles: qa('.usage-panel .summary .tile .label').filter(vis).map((x) => x.textContent), notice: vis(q('.vk-detail > .notice')),
    costs: window.__req.filter((x) => /\\/api\\/ista\\/costs\\?.*from=/.test(x.url)).map((x) => x.url) };`;
  r = await page(`window.__req.length = 0; ${pickRoom(rooms175[0].id)} await wait(2500); ${scope}`);
  check(JSON.stringify(r.tabs) === '["Overzicht"]' && r.notice && r.tiles.length === 1 && r.tiles[0].includes(rooms175[0].name)
    && !r.tiles.some((x) => /Vaste kosten|Totaal/.test(x)) && r.costs.length === 1 && r.costs[0].includes(`room=${rooms175[0].id}`),
  'Kosten · Verwarming for one room: only Overzicht, the room\'s own costs (?room=), no fixed costs', r);
  r = await page(`window.__req.length = 0; window.__ctl.delay.push({ url: 'room=${rooms175[0].id}', ms: 2500 });
    ${pickRoom(rooms175[0].id)} await wait(50); ${pickRoom(rooms175[1].id)} await wait(4000); window.__ctl.delay.length = 0; ${scope}`);
  check(r.tiles.length === 1 && r.tiles[0].includes(rooms175[1].name), 'a slow answer for the room before does not replace the room chosen last', r);
  r = await page(`${pickRoom('')} await wait(2500); ${scope}`);
  check(r.tabs.length === 3 && !r.notice && r.tiles.some((x) => x === 'Vaste kosten'), 'back to the whole address: its totals with the fixed costs, Voorschot and Contracten', r);
}

// ---- 2. navigation, offsets, tabs ----
await run(`localStorage.removeItem('hw.usage')`);
await load('#/verbruik/energie');
r = await page(`click('Maand'); await wait(1500); click('‹'); await wait(1200); click('‹'); await wait(1500); return label();`);
const twoBack = r;
r = await page(`navTo('Kosten: Energie'); await wait(3000); return { title: title(), label: label() };`);
check(r.title === 'Kosten · Energie' && r.label === twoBack, 'Verbruik → Kosten of the same kind keeps the period and its offset', { ...r, twoBack });
r = await page(`click('Contracten'); await wait(500); navTo('Kosten: Stroom'); await wait(3000); return { title: title(), tab: tab(), label: label() };`);
check(r.title === 'Kosten · Stroom' && r.tab === 'Contracten' && r.label !== twoBack, 'another kind: the tab stays, the offset starts again', { ...r, twoBack });
r = await page(`history.back(); await wait(2500); const a = title(); history.back(); await wait(2500); const b = title(); history.forward(); await wait(2500); return [a, b, title()];`);
check(JSON.stringify(r) === JSON.stringify(['Kosten · Energie', 'Verbruik · Energie', 'Kosten · Energie']), 'back and forward go through the destinations', r);
r = await page(`click('Contracten'); await wait(300); const sel = q('.vk-head select'); sel.value = '${dev('socket').id}'; sel.dispatchEvent(new Event('change')); await wait(2500);
  const a = { tab: tab(), tabs: tabs() }; sel.value = '${dev('p1').id}'; sel.dispatchEvent(new Event('change')); await wait(2500); return { a, b: { tab: tab(), tabs: tabs() } };`);
check(r.a.tab === 'Overzicht' && r.a.tabs.length === 1 && r.b.tab === 'Contracten', 'a single meter falls back to Overzicht; the whole connection gets its tab back', r);

// ---- 3. contracts and scenarios: saved unchanged, nothing changes ----
const fixed = await api('POST', '/api/contracts', {
  name: 'Testcontract vast gesplitst', type: 'fixed', start: '2099-01-01', end: '2099-12-31', vat_pct: 21, continues: false, split: true, gas_type: 'dynamic',
  electricity: { markup_ct: 0, hourly: false, rate_ct: 0, normal_ct: 31.5, low_ct: 28.25, tax_ct: 11.08, export_ct: 8 },
  gas: { markup_ct: 7.5, rate_ct: 0, tax_ct: 72.37 },
  monthly: [{ name: 'Vaste leveringskosten stroom', eur: 6.99, part: 'electricity' }, { name: 'Netbeheerkosten gas', eur: 20.49, part: 'gas' }, { name: 'Vermindering energiebelasting', eur: -52.62, part: 'electricity' }],
  advance: { amounts: [{ from: '2099-01-14', eur: 150.57 }, { from: '2099-02-22', eur: 126 }] },
  gas_advance: { amounts: [{ from: '2099-01-22', eur: 80 }] },
  estimate: { import_kwh: 2800, export_kwh: 2400, gas_m3: 1050 }, export_vat: false,
});
check(fixed && fixed.id, 'fixture: a fixed, split contract with two advances', fixed);
const scen = await api('POST', '/api/scenarios', { name: 'Testscenario 2027', rules_2027: true, contract: { name: 'Testscenario 2027', type: 'dynamic', vat_pct: 21, split: false, gas_type: '', electricity: { markup_ct: 2, hourly: true, tax_ct: 11.08, export_ct: -1.5 }, gas: { markup_ct: 7.5, tax_ct: 72.37 }, monthly: [{ name: 'Vast', eur: 5, part: 'electricity' }], export_vat: null } });

// What the gateway means by a stored contract (internal/costs Contract.Normalize):
// a fixed cost without a part belongs to gas when its name says gas, else to
// electricity, which is what the form fills in; vat_pct only applies to market
// prices, so not to water. Saving unchanged may write those out; it must not
// change anything else. Every such difference is printed.
const notes = [];
function semantic(c, water) {
  if (!c) return c;
  const x = structuredClone(c.contract ? c.contract : c);
  if (!x.split) for (const m of x.monthly || []) m.part ||= /gas/i.test(m.name) ? 'gas' : 'electricity';
  if (water) delete x.vat_pct;
  return c.contract ? { ...c, contract: x } : x;
}
async function roundTrip(what, hash, tabName, listPath, find, cardTitle, pick = (l) => l) {
  await load(hash);
  const before = pick(await api('GET', listPath));
  const item = find(before);
  r = await page(`click(${JSON.stringify(tabName)}); await wait(500);
    const card = qa('.contract').filter(vis).find((c) => c.querySelector('h3')?.textContent === ${JSON.stringify(cardTitle)});
    if (!card) return 'no card';
    [...card.querySelectorAll('button')].find((b) => b.textContent === 'Bewerken').click(); await wait(600);
    window.__req.length = 0;
    const form = qa('form.contract-form').find(vis);
    const dirty = form.dataset.dirty;
    form.requestSubmit(); await wait(2500);
    return { dirty, writes: writes().map((w) => w.method + ' ' + w.url), body: writes()[0]?.body, formGone: !qa('form.contract-form').some(vis) };`);
  if (r && r.body) { sentBodies[what] = JSON.parse(r.body); delete r.body; }
  const after = pick(await api('GET', listPath));
  const water = listPath.startsWith('/api/water');
  const same = JSON.stringify(semantic(find(after), water)) === JSON.stringify(semantic(item, water));
  if (same && JSON.stringify(find(after)) !== JSON.stringify(item)) notes.push(`${what}: written out by the gateway's normalisation: ${JSON.stringify(item)} -> ${JSON.stringify(find(after))}`);
  check(r !== 'no card' && r.dirty === 'false' && r.writes.length === 1 && r.writes[0].startsWith('PUT') && r.formGone && same,
    `${what}: opened and saved unchanged, one PUT, stored exactly as before`, { r, before: item, after: find(after) });
}
const contracts0 = (await api('GET', '/api/contracts')).contracts;
await roundTrip('energy contract (dynamic)', '#/kosten/energie', 'Contracten', '/api/contracts', (l) => l.contracts.find((c) => c.id === contracts0[0].id), contracts0[0].name);
await roundTrip('energy contract (fixed, split, two advances)', '#/kosten/energie', 'Contracten', '/api/contracts', (l) => l.contracts.find((c) => c.id === fixed.id), fixed.name);
const water0 = (await api('GET', '/api/water/contracts')).contracts;
if (water0.length) await roundTrip('water contract', '#/kosten/water', 'Contracten', '/api/water/contracts', (l) => l.contracts.find((c) => c.id === water0[0].id), water0[0].name);
const sc0 = (await api('GET', '/api/scenarios')).scenarios;
for (const s of sc0) await roundTrip(`scenario ${s.name}`, '#/kosten/energie', "Scenario's", '/api/scenarios', (l) => l.scenarios.find((x) => x.id === s.id), s.name);
const ista = await api('GET', '/api/ista');
const cuid = ista.addresses?.[0]?.cuid;
if (cuid) {
  const ic = (await api('GET', `/api/ista/contracts?cuid=${cuid}`)).contracts;
  for (const k of ic) {
    const p = ista.addresses[0].periods.find((x) => x.y === k.y);
    await roundTrip(`ista contract ${k.y}`, '#/kosten/verwarming', 'Contracten', `/api/ista/contracts?cuid=${cuid}`, (l) => l.contracts.find((x) => x.y === k.y), `Afrekenperiode ${p.start.slice(0, 4)}/${p.end.slice(2, 4)}`);
  }
}
// Nieuwe periode: a copy from today that continues the contract; then both deleted with confirmation
await load('#/kosten/energie');
r = await page(`click('Contracten'); await wait(500);
  const card = qa('.contract').filter(vis).find((c) => c.querySelector('h3')?.textContent === ${JSON.stringify(fixed.name)});
  [...card.querySelectorAll('button')].find((b) => b.textContent === 'Nieuwe periode').click(); await wait(600);
  const form = qa('form.contract-form').find(vis);
  const start = form.querySelector('input[type="date"]').value;
  const cont = [...form.querySelectorAll('label.check')].find((l) => l.textContent.includes('Vervolg')).querySelector('input').checked;
  window.__req.length = 0;
  form.requestSubmit(); await wait(2500);
  return { start, cont, writes: writes().map((w) => w.method + ' ' + w.url) };`);
const today = new Date(); const todayIso = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;
let list = (await api('GET', '/api/contracts')).contracts;
const copy = list.find((c) => c.name === fixed.name && c.id !== fixed.id);
check(r.start === todayIso && r.cont && r.writes.length === 1 && r.writes[0].startsWith('POST') && copy?.continues && copy.start === todayIso,
  'Nieuwe periode: from today, as a continuation, one POST', { r, copy });
acceptDialogs = true;
dialogs.length = 0;
for (const id of [copy?.id, fixed.id].filter(Boolean)) {
  r = await page(`const card = qa('.contract').filter(vis).find((c) => c.querySelector('h3')?.textContent === ${JSON.stringify(fixed.name)} && [...c.querySelectorAll('button')].some((b) => b.textContent === 'Verwijderen'));
    window.__req.length = 0;
    [...card.querySelectorAll('button')].find((b) => b.textContent === 'Verwijderen').click(); await wait(2500);
    return writes().map((w) => w.method + ' ' + w.url);`);
}
acceptDialogs = false;
list = (await api('GET', '/api/contracts')).contracts;
check(!list.some((c) => c.name === fixed.name) && dialogs.length === 2 && dialogs.every((d) => /verwijderen\?/.test(d)), 'Verwijderen asks first and deletes', { dialogs, left: list.map((c) => c.name) });

// ---- 4. unsaved edits, save and delete lifecycles, live updates ----
await load('#/kosten/energie');
const name0 = contracts0[0].name;
const openEditor = `await until(() => byText('button', 'Contracten')); click('Contracten'); await wait(400);
  const card = qa('.contract').filter(vis).find((c) => c.querySelector('h3')?.textContent === ${JSON.stringify(name0)});
  [...card.querySelectorAll('button')].find((b) => b.textContent === 'Bewerken').click(); await wait(500);
  const form = qa('form.contract-form').find(vis); const name = form.querySelector('input[type="text"]');`;
dialogs.length = 0;
r = await page(`${openEditor}
  name.value = 'Bewerkt'; name.dispatchEvent(new Event('input', { bubbles: true }));
  const dot = qa('.vk-tabs button').find((b) => b.textContent === 'Contracten').classList.contains('dirty');
  navTo('Verbruik: Energie'); await wait(1500);
  return { dot, hash: location.hash, value: q('form.contract-form input[type="text"]')?.value };`);
check(r.dot && r.hash === '#/kosten/energie' && r.value === 'Bewerkt' && dialogs.length === 1, 'unsaved edits mark the tab; leaving asks, and declining keeps the input', { r, dialogs });
r = await page(`const form = q('form.contract-form'); const name = form.querySelector('input[type="text"]');
  name.value = ${JSON.stringify(name0)}; name.dispatchEvent(new Event('input', { bubbles: true }));
  const { hasUnsaved } = await import('/unsaved.js');
  const clean = !hasUnsaved();
  form.querySelector('.monthly-row button').click();
  const removed = hasUnsaved() && form.dataset.dirty === 'true';
  click('Annuleren'); await wait(300);
  return { clean, removed, after: hasUnsaved(), list: vis(q('.contract')), dot: qa('.vk-tabs button').some((b) => b.classList.contains('dirty')) };`);
check(r.clean && r.removed && !r.after && r.list && !r.dot, 'typing back is clean; removing a row (no field event) counts; Annuleren drops it', r);

// a slow save: the form is locked; leaving meanwhile does not bring the user back
acceptDialogs = true;
dialogs.length = 0;
r = await page(`${openEditor}
  name.value = ${JSON.stringify(name0 + ' (test)')}; name.dispatchEvent(new Event('input', { bubbles: true }));
  window.__ctl.delay.push({ method: 'PUT', url: '/api/contracts/', ms: 2500 });
  form.requestSubmit(); await wait(300);
  const locked = form.inert;
  location.hash = '#/verbruik/water'; await wait(4000);
  return { locked, hash: location.hash, title: title() };`);
let c1 = (await api('GET', '/api/contracts')).contracts.find((c) => c.id === contracts0[0].id);
check(r.locked && r.hash === '#/verbruik/water' && r.title === 'Verbruik · Water' && c1.name === name0 + ' (test)' && dialogs.length === 1,
  'a slow save locks the form; the screen left meanwhile stays left and the save is stored', { r, name: c1.name, dialogs });
await api('PUT', `/api/contracts/${contracts0[0].id}`, contracts0[0]);
acceptDialogs = false;
// a failed save keeps the form and the input
await load('#/kosten/energie');
r = await page(`${openEditor}
  name.value = 'Mislukt'; name.dispatchEvent(new Event('input', { bubbles: true }));
  window.__ctl.fail.push({ method: 'PUT', url: '/api/contracts/' });
  form.requestSubmit(); await wait(800);
  const err = qa('.form-error').find(vis)?.textContent;
  const { hasUnsaved } = await import('/unsaved.js');
  const out = { err, open: vis(form), value: name.value, inert: form.inert, unsaved: hasUnsaved() };
  window.__ctl.fail.length = 0; click('Annuleren'); return out;`);
c1 = (await api('GET', '/api/contracts')).contracts.find((c) => c.id === contracts0[0].id);
check(r.err === 'testfout' && r.open && r.value === 'Mislukt' && !r.inert && r.unsaved && c1.name === name0, 'a failed save shows the error and keeps the form and its input', r);
// a slow delete: the screen left meanwhile stays left, no message
const tmp = await api('POST', '/api/contracts', { name: 'Testcontract wissen', type: 'fixed', start: '2098-01-01', end: '2098-12-31', vat_pct: 21, electricity: { rate_ct: 30, tax_ct: 11.08 }, gas: { rate_ct: 120, tax_ct: 72.37 }, monthly: [] });
check(tmp && tmp.id, 'fixture: a contract to delete', tmp);
await load('#/kosten/energie');
acceptDialogs = true;
dialogs.length = 0;
r = await page(`click('Contracten'); await wait(400);
  window.__ctl.delay.push({ method: 'DELETE', url: '/api/contracts/', ms: 2500 });
  const card = qa('.contract').filter(vis).find((c) => c.querySelector('h3')?.textContent === 'Testcontract wissen');
  [...card.querySelectorAll('button')].find((b) => b.textContent === 'Verwijderen').click(); await wait(300);
  location.hash = '#/kosten/water'; await wait(4000);
  return { hash: location.hash, title: title() };`);
acceptDialogs = false;
list = (await api('GET', '/api/contracts')).contracts;
check(r.hash === '#/kosten/water' && r.title === 'Kosten · Water' && !list.some((c) => c.id === tmp.id) && dialogs.length === 1,
  'a slow delete finishes; the screen left meanwhile stays left, no message', { r, dialogs });
// live updates and a resize while editing keep the form, its input, the focus and the tab
await load('#/kosten/energie');
r = await page(`${openEditor}
  name.focus(); name.value = 'Live'; name.dispatchEvent(new Event('input', { bubbles: true }));
  window.__req.length = 0;
  const { state, applyDevice } = await import('/app.js');
  const d = [...state.devices.values()].find((x) => x.kind === 'socket');
  applyDevice({ ...d, name: d.name + ' ' }); await wait(1500);
  applyDevice(d); await wait(1500);
  return { value: name.value, focus: document.activeElement === name, tab: tab(), connected: name.isConnected, writes: writes().length };`);
await phone(); await sleep(800); await desktop(); await sleep(800);
const r2 = await page(`const name = q('form.contract-form input[type="text"]'); const out = { value: name?.value, focus: document.activeElement === name, tab: tab() };
  name.value = ${JSON.stringify(name0)}; name.dispatchEvent(new Event('input', { bubbles: true })); click('Annuleren'); return out;`);
check(r.value === 'Live' && r.focus && r.tab === 'Contracten' && r.connected && r.writes === 0, 'a device update redraws without touching the form (input, focus, tab), and writes nothing', r);
check(r2.value === 'Live' && r2.focus && r2.tab === 'Contracten', 'phone width and back keep the form, its input, the focus and the tab', r2);

// ---- 5. quick switching, the dashboard, the phone ----
await load('#/kosten/energie');
r = await page(`window.__ctl.delay.push({ url: 'bucket=day', ms: 2500 });
  click('Maand'); await wait(100); click('Jaar'); await wait(4000);
  const { partTotal } = await import('/costview.js'); const { eur } = await import('/util.js');
  const now = new Date(); const from = new Date(now.getFullYear(), 0, 1), to = new Date(now.getFullYear() + 1, 0, 1);
  const res = await (await fetch('/api/costs?from=' + from.toISOString() + '&to=' + to.toISOString() + '&bucket=month')).json();
  const tile = qa('.summary .tile').filter(vis)[0];
  return { label: label(), shown: tile.querySelector('.value').textContent, want: eur(partTotal(res.result.total, null)) };`);
check(r.label === String(new Date().getFullYear()) && r.shown === r.want, 'a slow answer for an older choice does not replace the newer one', r);
await load('#/dashboard', 6000);
const dash = await page(`return qa('.today-costs').filter(vis)[0]?.querySelector('.today-costs-total .value')?.textContent;`);
await page(`location.hash = '#/kosten/energie'; await wait(300); click('Vandaag'); await wait(2500);`);
const kost = await page(`return qa('.summary .tile').filter(vis)[0]?.querySelector('.value')?.textContent;`);
check(dash && dash === kost, 'the costs of today: the same amount as on the dashboard', { dash, kost });

await phone();
await load('#/verbruik');
r = await page(`return { nav: vis(q('.vk-nav')), detail: vis(q('.vk-title')) };`);
check(r.nav && !r.detail, 'phone: #/verbruik shows the menu only', r);
const overflow = [];
for (const label of ['Verbruik: Energie', 'Verbruik: Gas', 'Verbruik: Water', 'Verbruik: Verwarming', 'Kosten: Energie', 'Kosten: Water', 'Kosten: Verwarming', 'Netkwaliteit']) {
  r = await page(`navTo(${JSON.stringify(label)}); await wait(2500);
    const out = [{ at: location.hash, w: document.documentElement.scrollWidth, nav: vis(q('.vk-nav')), back: vis(q('.settings-back')) }];
    for (const t of tabs().slice(1)) { click(t); await wait(400); out.push({ at: location.hash + ' ' + t, w: document.documentElement.scrollWidth }); }
    if (tabs().includes('Contracten')) { click('Contracten'); await wait(300); const b = qa('.contract button').find((x) => vis(x) && x.textContent === 'Bewerken'); if (b) { b.click(); await wait(500); out.push({ at: location.hash + ' editor', w: document.documentElement.scrollWidth }); click('Annuleren'); } click('Overzicht'); }
    click('‹ Verbruik en Kosten', 'a'); await wait(1500);
    out.push({ list: vis(q('.vk-nav')), focus: document.activeElement?.getAttribute('aria-label') });
    return out;`);
  const last = r[r.length - 1];
  for (const x of r.slice(0, -1)) if (x.w > 390) overflow.push(x);
  check(!r[0].nav && r[0].back && last.list && last.focus === label, `phone: ${label} opens alone, back returns to the menu with the focus on it`, r);
}
check(!overflow.length, 'phone: no horizontal overflow on any destination, tab or editor', overflow);
await desktop();


// ---- 6. SA review R1-R3 of #170 and the gap details (#171) ----
await desktop();
// R1: an old link or the saved choice keeps its device and falls back to Verbruik, as main did
const bat = dev('battery'), sock = dev('socket'), p1 = dev('p1');
await run(`localStorage.removeItem('hw.usage')`);
if (bat) {
  await load(`#/verbruik?view=kosten&device=${bat.id}`);
  r = await page(`const a = { title: title(), device: q('.vk-head select').value };
    const { state, applyDevice } = await import('/app.js'); const d = state.devices.get('${bat.id}');
    window.__req.length = 0; applyDevice({ ...d, name: d.name + ' ' }); await wait(1500); applyDevice(d); await wait(1500);
    return { a, b: { title: title(), device: q('.vk-head select').value }, costs: window.__req.some((x) => x.url.startsWith('/api/costs')) };`);
  check(r.a.title === 'Verbruik · Energie' && r.a.device === bat.id && r.b.title === r.a.title && r.b.device === bat.id && !r.costs,
    'old link Kosten + battery: Verbruik of the battery, also after a live update, no cost requests (as main)', r);
}
await run(`localStorage.setItem('hw.usage', JSON.stringify({ kind: 'energy', view: 'net', device: '${sock.id}', period: 'today' }))`);
await load('#/verbruik');
r = await page(`return { title: title(), device: q('.vk-head select').value, hist: window.__req.filter((x) => x.url.startsWith('/api/history/energy')).map((x) => new URL(x.url, location.href).searchParams.get('device')) };`);
check(r.title === 'Verbruik · Energie' && r.device === sock.id && r.hist.length && r.hist.every((d) => d === sock.id),
  'saved Net + socket: Verbruik of that socket, requests for that socket (as main)', r);
await run(`localStorage.setItem('hw.usage', JSON.stringify({ kind: 'energy', view: 'net', device: '${p1.id}', period: 'compare' }))`);
await load('#/verbruik');
r = await page(`return { title: title(), period: q('.period-buttons button[aria-pressed="true"]')?.dataset.id, compare: vis(q('.years-card')),
  req: window.__req.filter((x) => x.url.startsWith('/api/history/compare')).map((x) => new URL(x.url, location.href).searchParams.get('view')) };`);
check(r.title === 'Verbruik · Energie' && r.period === 'compare' && r.compare && r.req.length && r.req.every((x) => x === 'verbruik'),
  'saved Net + Vergelijk: Verbruik · Vergelijk (as main), no request for Net', r);
// chosen in the menu: Netkwaliteit with Vergelijk shows today, normalised before anything is drawn or asked
r = await page(`window.__req.length = 0; navTo('Netkwaliteit'); await wait(3000);
  return { title: title(), period: q('.period-buttons button[aria-pressed="true"]')?.dataset.id, label: label(), compare: window.__req.filter((x) => x.url.startsWith('/api/history/compare')).map((x) => x.url), years: vis(q('.years-card')) };`);
check(r.title === 'Netkwaliteit' && r.period === 'today' && !r.compare.length && !r.years && /\d/.test(r.label || ''),
  'Netkwaliteit chosen during Vergelijk: today, no comparison requested or shown', r);
await load('#/verbruik/netkwaliteit');
r = await page(`return { title: title(), period: q('.period-buttons button[aria-pressed="true"]')?.dataset.id };`);
check(r.title === 'Netkwaliteit' && r.period === 'today', 'that choice of today is saved: a reload shows Netkwaliteit of today', r);
// the menu link of the route on screen chooses it (an old link shown as Verbruik)
if (bat) {
  await run(`localStorage.setItem('hw.usage', JSON.stringify({ kind: 'energy', view: 'kosten', device: '${bat.id}', period: 'month' }))`);
  await load('#/kosten/energie');
  r = await page(`const a = title(); navTo('Kosten: Energie'); await wait(2500); return { a, b: title(), device: q('.vk-head select').value, hash: location.hash };`);
  check(r.a === 'Verbruik · Energie' && r.b === 'Kosten · Energie' && r.device === p1.id && r.hash === '#/kosten/energie',
    'saved Kosten + battery shows Verbruik; choosing Kosten in the menu then shows the costs of the connection', r);
}

// R2: while comparing, Kosten shows only the comparison for every kind; the chosen tab comes back after it
await run(`localStorage.removeItem('hw.usage')`);
for (const kind of ['energie', 'stroom', 'gas', 'water']) {
  await load(`#/kosten/${kind}`);
  r = await page(`click('Vergelijk'); await wait(2500);
    return { tabs: tabs(), advance: qa('.advance-card').some(vis), contracts: qa('.contract').some(vis), years: vis(q('.years-card')) };`);
  check(JSON.stringify(r.tabs) === '["Overzicht"]' && !r.advance && !r.contracts && r.years, `Kosten · ${kind} with Vergelijk: only Overzicht with the comparison`, r);
}
await load('#/kosten/gas');
r = await page(`click('Maand'); await wait(1500); click('Voorschot'); await wait(800);
  navTo('Verbruik: Gas'); await wait(2000); click('Vergelijk'); await wait(1500);
  navTo('Kosten: Gas'); await wait(2500);
  const during = { tabs: tabs(), advance: qa('.advance-card').some(vis), years: vis(q('.years-card')) };
  click('Maand'); await wait(2500);
  return { during, after: { tab: tab(), advance: qa('.advance-card').some(vis) } };`);
check(JSON.stringify(r.during.tabs) === '["Overzicht"]' && !r.during.advance && r.during.years && r.after.tab === 'Voorschot' && r.after.advance,
  'Gas: a remembered Vergelijk shows only the comparison; a normal period brings Voorschot back', r);

// R3: another ista address with an open form asks first; a late save closes only its own form
const istaAddr = (await api('GET', '/api/ista')).addresses?.[0];
if (istaAddr) {
  const istaBefore = (await api('GET', `/api/ista/contracts?cuid=${istaAddr.cuid}`)).contracts;
  const two = `window.__ctl.alias = { from: 'sim-2', to: '${istaAddr.cuid}' };
    window.__ctl.patch.push({ url: '/api/ista', fn: (j) => { const a = j.addresses[0]; j.addresses.push({ ...a, cuid: 'sim-2', address: 'Tweede adres' }); return j; } });`;
  await load('#/verbruik/energie');
  r = await page(`${two} location.hash = '#/kosten/verwarming'; await wait(3500);
    const sel = qa('select').find((s) => s.getAttribute('aria-label') === 'Adres');
    return { shown: vis(sel), options: sel ? [...sel.options].map((o) => o.value) : [] };`);
  check(r.shown && r.options.length === 2, 'ista: two addresses (second one simulated in the test)', r);
  const addrSel = `qa('select').find((s) => s.getAttribute('aria-label') === 'Adres')`;
  const editFirst = `click('Contracten'); await wait(500);
    [...qa('.contract').filter(vis)[0].querySelectorAll('button')].find((b) => b.textContent === 'Bewerken').click(); await wait(600);
    const form = qa('form.contract-form').find(vis); const area = form.querySelectorAll('input')[0];`;
  dialogs.length = 0;
  acceptDialogs = false;
  r = await page(`${editFirst}
    const before = ${addrSel}.value;
    const inp = [...form.querySelectorAll('input')].find((i) => i.type !== 'checkbox' && i.type !== 'date' && !i.disabled);
    inp.value = String(Number(inp.value || 0) + 1); inp.dispatchEvent(new Event('input', { bubbles: true }));
    const typed = inp.value;
    const sel = ${addrSel}; sel.value = 'sim-2'; sel.dispatchEvent(new Event('change')); await wait(2000);
    return { before, now: ${addrSel}.value, open: form.isConnected && vis(form), value: inp.value, typed };`);
  check(dialogs.length === 1 && r.now === r.before && r.open && r.value === r.typed, 'ista: another address with unsaved edits asks; no keeps address, form and input', { r, dialogs });
  acceptDialogs = true;
  dialogs.length = 0;
  r = await page(`const form = qa('form.contract-form').find(vis);
    window.__ctl.delay.push({ method: 'PUT', url: '/api/ista/contracts/', ms: 3000 });
    window.__req.length = 0;
    form.requestSubmit(); await wait(300);
    const sel = ${addrSel}; sel.value = 'sim-2'; sel.dispatchEvent(new Event('change')); await wait(2000);
    const add = qa('button').find((b) => vis(b) && b.textContent === 'Contract toevoegen');
    let opened = false;
    if (add) { add.click(); await wait(600); opened = qa('form.contract-form').some(vis); }
    else { const b = [...(qa('.contract').filter(vis)[0]?.querySelectorAll('button') || [])].find((x) => x.textContent === 'Bewerken'); if (b) { b.click(); await wait(600); opened = qa('form.contract-form').some(vis); } }
    const second = qa('form.contract-form').find(vis);
    await wait(3500);
    return { addr: ${addrSel}.value, opened, stillOpen: !!second && second.isConnected && vis(second), puts: writes().map((w) => w.method + ' ' + w.url) };`);
  check(dialogs.length === 1 && r.addr === 'sim-2' && r.opened && r.stillOpen && r.puts.length === 1,
    'ista: a save that ends after switching address leaves the form of the other address open', { r, dialogs });
  // undo the test save (one field +1)
  for (const k of istaBefore) await api('PUT', `/api/ista/contracts/${k.y}?cuid=${istaAddr.cuid}`, k);
  const istaNow = (await api('GET', `/api/ista/contracts?cuid=${istaAddr.cuid}`)).contracts;
  check(JSON.stringify(istaNow) === JSON.stringify(istaBefore), 'ista: the test save is undone', { istaBefore, istaNow });
  acceptDialogs = false;
  await run(`localStorage.clear()`);
}

// #171: the details of "Onvolledig", and from there the usage of that day
await load('#/kosten/energie');
const openGaps = `click('Maand'); await wait(2500); const t = qa('.incomplete-tile').find(vis); if (!t) return 'no tile'; t.click();
  await until(() => !qa('.gaps-card').filter(vis).some((c) => c.textContent.includes('Ophalen')), 8000);
  const card = qa('.gaps-card').find(vis);`;
r = await page(`${openGaps}
  return { head: card?.querySelector('h3')?.textContent, groups: [...card.querySelectorAll('.gap-group h4')].map((x) => x.textContent), error: card?.querySelector('.form-error')?.textContent || '',
    days: qa('.gaps-card button[title="Toon het verbruik van die dag"]').length };`);
check(r !== 'no tile' && r.head === 'Wat ontbreekt er?' && r.groups.length && !r.error, 'Onvolledig: the details open with their groups (was stuck on "Ophalen…" on main)', r);
for (const [kind, other] of [['stroom', 'Geen gasprijs'], ['gas', 'Geen stroomprijs']]) {
  await load(`#/kosten/${kind}`);
  r = await page(`${openGaps} return card ? { groups: [...card.querySelectorAll('.gap-group h4')].map((x) => x.textContent), error: card.querySelector('.form-error')?.textContent || '', head: card.querySelector('h3')?.textContent } : null;`);
  check(r && r !== 'no tile' && r.head === 'Wat ontbreekt er?' && !r.error && !r.groups.some((g) => g.startsWith(other)), `Onvolledig for ${kind}: shown without ${other}`, r);
}
for (const [hash, what] of [['#/kosten/water', 'water'], [`#/verbruik?view=kosten&device=${sock.id}`, 'a socket']]) {
  await load(hash);
  r = await page(`click('Jaar'); await wait(3000); const t = qa('.incomplete-tile').find(vis); if (!t) return 'no tile'; t.click();
    await until(() => !qa('.gaps-card').filter(vis).some((c) => c.textContent.includes('Ophalen')), 8000);
    const card = qa('.gaps-card').find(vis); return { head: card?.querySelector('h3')?.textContent, error: card?.querySelector('.form-error')?.textContent || '' };`);
  check(r === 'no tile' || (r.head === 'Wat ontbreekt er?' && !r.error), `Onvolledig for ${what}: shown (or nothing missing)`, r);
}
// errors are shown, and it recovers; closing hides it
await load('#/kosten/energie');
r = await page(`window.__ctl.fail.push({ url: '/costs/gaps' }); ${openGaps}
  const failed = card?.querySelector('.form-error')?.textContent || '';
  window.__ctl.fail.length = 0; t.click(); await wait(300); t.click();
  await until(() => !qa('.gaps-card').filter(vis).some((c) => c.textContent.includes('Ophalen')), 8000);
  const ok = qa('.gaps-card').find(vis)?.querySelector('h3')?.textContent;
  window.__ctl.patch.push({ url: '/api/costs/gaps', fn: (j) => ({ ...j, result: { ...j.result, gaps: null } }) });
  t.click(); await wait(300); t.click(); await wait(2500);
  const broken = qa('.gaps-card').find(vis)?.querySelector('.form-error')?.textContent || '';
  window.__ctl.patch.length = 0;
  t.click(); await wait(300); t.click();
  await until(() => !qa('.gaps-card').filter(vis).some((c) => c.textContent.includes('Ophalen')), 8000);
  click('Sluiten'); await wait(300);
  return { failed, ok, broken, closed: !qa('.gaps-card').some(vis) };`);
check(r.failed === 'testfout' && r.ok === 'Wat ontbreekt er?' && /Kon niet tonen/.test(r.broken) && r.closed, 'Onvolledig: a failed request and a render error are shown, it recovers, Sluiten closes', r);
// a day link leads to the usage of that day
await load('#/kosten/energie');
r = await page(`${openGaps}
  const b = qa('.gaps-card button[title="Toon het verbruik van die dag"]').find(vis); if (!b) return 'no day link';
  const day = b.textContent; b.click(); await wait(3500);
  return { day, hash: location.hash, title: title(), period: q('.period-buttons button[aria-pressed="true"]')?.dataset.id, label: label(), saved: JSON.parse(localStorage.getItem('hw.usage')) };`);
check(r !== 'no day link' && r.hash === '#/verbruik/energie' && r.title === 'Verbruik · Energie' && r.period === 'today' && r.day.startsWith(r.label) && r.saved.period === 'today',
  'a day under "Wat ontbreekt er?" opens Verbruik of that day', r);
r = await page(`history.back(); await wait(3000); return { hash: location.hash, title: title() };`);
check(r.hash === '#/kosten/energie' && r.title === 'Kosten · Energie', 'back returns to Kosten', r);
// with unsaved edits the move asks; no keeps Kosten, also after a later redraw
await load('#/kosten/energie');
dialogs.length = 0;
acceptDialogs = false;
r = await page(`click('Contracten'); await wait(400);
  [...qa('.contract').filter(vis)[0].querySelectorAll('button')].find((b) => b.textContent === 'Bewerken').click(); await wait(500);
  const name = qa('form.contract-form input[type="text"]').find(vis); name.value = name.value + ' x'; name.dispatchEvent(new Event('input', { bubbles: true }));
  click('Overzicht'); await wait(300); ${openGaps}
  const b = qa('.gaps-card button[title="Toon het verbruik van die dag"]').find(vis); if (!b) return 'no day link';
  b.click(); await wait(1500);
  const a = { hash: location.hash, title: title() };
  click('Jaar'); await wait(2500);
  const out = { a, b: { hash: location.hash, title: title(), label: label() }, value: name.value };
  click('Contracten'); await wait(300); name.value = name.value.slice(0, -2); name.dispatchEvent(new Event('input', { bubbles: true })); click('Annuleren');
  return out;`);
check(r !== 'no day link' && dialogs.length === 1 && r.a.hash === '#/kosten/energie' && r.a.title === 'Kosten · Energie' && r.b.title === 'Kosten · Energie' && r.b.label === String(new Date().getFullYear()) && / x$/.test(r.value),
  'a day link with unsaved edits asks; no keeps Kosten, its period and the input, also after a redraw', { r, dialogs });

// none of the checks above wrote anything they did not mean to (each write was checked where it was made)
for (const s of sc0) if (s.name === 'Testscenario 2027') await api('DELETE', `/api/scenarios/${s.id}`);
if (scen?.id) await api('DELETE', `/api/scenarios/${scen.id}`);
for (const n of notes) console.log('note ' + n);
if (sentFile) (await import('node:fs')).writeFileSync(sentFile, JSON.stringify(sentBodies, null, 1));
console.log(failed ? `\n${failed} FAILED` : '\nall passed');
edge.close();
process.exit(failed ? 1 : 0);
