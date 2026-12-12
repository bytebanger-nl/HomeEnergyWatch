// Requests of "Verbruik en Kosten" per selection, for comparing two builds
// (#169: the redesign must ask the gateway exactly what the old screen asked).
// Every selection is set the way both builds read it (the saved choice
// hw.usage, then #/verbruik), the period is moved back with ‹ and the PDF
// button is pressed (the report request is recorded, not sent). Run it against
// the old and the new build on the same data and compare the two files:
//   node scripts/jstest/usage.requests.mjs http://localhost:8081 before.json
//   node scripts/jstest/usage.requests.mjs http://localhost:8080 after.json
// Only reads: writes are refused by the recorder.
import { writeFileSync } from 'node:fs';
import { openEdge } from '../screenshots/cdp.mjs';

// an optional fourth argument records only the selections whose key contains it
const [, , base = 'http://localhost:8080', out = 'requests.json', profile = 'hwlocal-vkreq', only = ''] = process.argv;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const edge = await openEdge({ port: 9337, profile });
const { send, run } = edge;
await send('Page.enable');
await send('Runtime.enable');
await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
// record every API request; writes and the PDF are answered here and never reach the gateway
await send('Page.addScriptToEvaluateOnNewDocument', { source: `
  window.__req = [];
  const real = window.fetch.bind(window);
  window.fetch = (input, init = {}) => {
    const url = typeof input === 'string' ? input : input.url;
    const method = (init.method || 'GET').toUpperCase();
    if (url.startsWith('/api/')) window.__req.push(method + ' ' + url);
    if (method !== 'GET' || url.startsWith('/api/reports/pdf')) return Promise.resolve(new Response('{"error":"test"}', { status: 418, headers: { 'Content-Type': 'application/json' } }));
    return real(input, init);
  };` });

// the devices of the simulator
await send('Page.navigate', { url: base + '/#/apparaten' });
await sleep(4000);
const devs = await run(`(async () => { const { state } = await import('/app.js'); return [...state.devices.values()].map((d) => ({ id: d.id, kind: d.kind, name: d.name })); })()`);
const ista = await run(`fetch('/api/ista').then((r) => r.json()).then((r) => (r.addresses || [])[0]?.rooms?.map((x) => String(x.id)) || [])`);
const id = (kind) => devs.find((d) => d.kind === kind)?.id;
const P1 = id('p1'), SOCKET = id('socket'), KWH = id('kwh'), WATER = id('water'), BATTERY = id('battery');

// [kind, view, device, period, times ‹]
const S = [
  ['energy', 'verbruik', P1, 'today', 0], ['energy', 'verbruik', P1, 'yesterday', 1], ['energy', 'verbruik', P1, 'week', 0],
  ['energy', 'verbruik', P1, 'month', 1], ['energy', 'verbruik', P1, 'year', 0], ['energy', 'verbruik', P1, 'contract', 0],
  ['energy', 'verbruik', P1, 'all', 0], ['energy', 'verbruik', P1, 'compare', 0],
  ['electricity', 'verbruik', P1, 'month', 0], ['gas', 'verbruik', P1, 'today', 0], ['gas', 'verbruik', P1, 'week', 1],
  ['energy', 'verbruik', SOCKET, 'today', 0], ['energy', 'verbruik', KWH, 'week', 0], ['energy', 'verbruik', BATTERY, 'today', 0],
  ['energy', 'kosten', P1, 'today', 0], ['energy', 'kosten', P1, 'month', 2], ['energy', 'kosten', P1, 'year', 0],
  ['energy', 'kosten', P1, 'contract', 0], ['energy', 'kosten', P1, 'all', 0], ['energy', 'kosten', P1, 'compare', 0],
  ['electricity', 'kosten', P1, 'month', 0], ['electricity', 'kosten', P1, 'year', 1], ['gas', 'kosten', P1, 'year', 0], ['gas', 'kosten', P1, 'compare', 0],
  ['energy', 'kosten', SOCKET, 'month', 0], ['electricity', 'kosten', KWH, 'week', 1],
  ['energy', 'net', P1, 'today', 0], ['electricity', 'net', P1, 'week', 0], ['energy', 'net', KWH, 'yesterday', 0],
  ['water', 'verbruik', WATER, 'month', 0], ['water', 'kosten', WATER, 'year', 0], ['water', 'kosten', WATER, 'contract', 0],
  ['water', 'kosten', WATER, 'compare', 0], ['water', 'verbruik', WATER, 'compare', 0],
  ['heating', 'verbruik', '', 'month', 0], ['heating', 'verbruik', ista[0] || '', 'year', 0], ['heating', 'verbruik', '', 'yesterday', 1],
  ['heating', 'kosten', '', 'month', 1], ['heating', 'kosten', '', 'contract', 0], ['heating', 'verbruik', '', 'compare', 0],
  ['heating', 'kosten', '', 'compare', 0],
];

const result = {};
let n = 0;
for (const [kind, view, device, period, back] of S) {
  const key = [kind, view, device, period, back].join(' ');
  if (only && !key.includes(only)) continue;
  await send('Page.navigate', { url: base + '/manifest.webmanifest' });
  await sleep(200);
  await run(`localStorage.clear(); localStorage.setItem('hw.usage', JSON.stringify(${JSON.stringify({ kind, view, device, period })}))`);
  await send('Page.navigate', { url: `${base}/?n=${++n}#/verbruik` });
  await sleep(5000);
  for (let i = 0; i < back; i++) {
    await run(`[...document.querySelectorAll('button')].find((b) => b.textContent === '‹' && b.getClientRects().length && !b.disabled)?.click()`);
    await sleep(2000);
  }
  await run(`[...document.querySelectorAll('.pdf-button')].find((b) => b.getClientRects().length && !b.hidden)?.click()`);
  await sleep(800);
  const reqs = await run('window.__req');
  const shown = await run(`(document.querySelector('.period-label')?.textContent || '') + ' | ' + [...document.querySelectorAll('.summary .tile .value')].filter((e) => e.getClientRects().length).map((e) => e.textContent).join(' ')`);
  // the first sparkline seed of the app (from now) is not part of the screen
  result[key] = { requests: [...new Set(reqs.filter((r) => !r.includes('points=20')))].sort(), shown };
  console.log(key, result[key].requests.length, shown);
}
writeFileSync(out, JSON.stringify({ base, devices: devs, result }, null, 1));
edge.close();
process.exit(0);
