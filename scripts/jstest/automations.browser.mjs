// Browser checks of Automatisering (#167) against a running gateway with the
// simulator (scripts/dev-sim.sh; the demo data of scripts/screenshots or
// data/kamersim):
//   node scripts/jstest/automations.browser.mjs [http://localhost:8080]
// 1. Round trip: every fixture (the examples that fit the devices, and
//    complex automatic and manual rules with all condition and action kinds)
//    is stored, opened in the editor and saved unchanged; the stored rule
//    must stay exactly the same, actions in the same order.
// 2. Live updates: while editing, the 10-second poll and a resize to phone
//    width keep the typed input, the focus, the open action and the tab, and
//    the poll only reads (no PUT, POST, PATCH or DELETE).
// 3. Phone: list, detail, back.
// 4. The review findings of #167 (R1-R6): unsaved changes without a field
//    (push messages added, removed, moved), parts and places of actions,
//    stored values without metadata, saving while typing, tuning while the
//    editor is open, a failed poll, listeners after replacing the detail and
//    a poll that answers after a write.
// Fixtures are stored switched off and deleted afterwards; existing rules are
// not saved.
import { openEdge } from '../screenshots/cdp.mjs';

const base = process.argv[2] || 'http://localhost:8080';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const edge = await openEdge({ port: 9336, profile: 'hwlocal-autotest' });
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
await send('Emulation.setDeviceMetricsOverride', { width: 1200, height: 900, deviceScaleFactor: 1, mobile: false });
await send('Page.navigate', { url: base + '/#/automatisering' });
await sleep(5000);

let failed = 0;
const check = (ok, what, detail) => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${!ok && detail ? '\n     ' + detail : ''}`);
  if (!ok) failed++;
};

// ---- 1. round trip ----
const roundTrip = await run(`(async () => {
  const { automationForm } = await import('/autoform.js');
  const R = await import('/rules.js');
  const { state } = await import('/app.js');
  const { api } = await import('/util.js');
  const P = R.PLUGIN;
  const plugins = [...state.plugins.values()];
  const devices = [...state.devices.values()];
  const reg = R.regulable()[0];
  const ctl = R.controllable();
  const setOf = (d) => d && d.controls.find((c) => c.kind === 'setpoint' && !c.hidden);
  const sw = (d) => d && d.controls.find((c) => c.kind === 'switch' && !c.hidden);
  const sel = (d) => d && d.controls.find((c) => c.kind === 'select' && !c.hidden);
  const socket = devices.find((d) => d.can_switch);
  const p1 = devices.find((d) => d.kind === 'p1');
  const room = R.roomTemp(reg);
  const textMetric = plugins.flatMap((d) => (d.reading?.metrics || []).filter((m) => m.kind === 'text').map((m) => [d, m]))[0];
  const boolMetric = plugins.flatMap((d) => (d.reading?.metrics || []).filter((m) => m.kind === 'bool').map((m) => [d, m]))[0];
  const fixtures = [];
  for (const t of R.AUTOMATION_TEMPLATES) {
    if (t.available && !t.available()) continue;
    fixtures.push({ label: 'voorbeeld: ' + t.label, rule: { kind: 'automation', name: t.label, enabled: false, match: 'all', for_s: 60, ...t.rule(devices[0]) } });
  }
  const setActs = [];
  const onOff = ctl.map((d) => [d, sw(d)]).find(([, c]) => c);
  const choose = ctl.map((d) => [d, sel(d)]).find(([, c]) => c && c.options?.length);
  if (onOff) setActs.push({ type: 'plugin_set', device: P + onOff[0].id, key: onOff[1].key, value: true });
  if (choose) setActs.push({ type: 'plugin_set', device: P + choose[0].id, key: choose[1].key, value: choose[1].options[0].value });
  const regAct = reg && room ? { type: 'regulate', device: P + reg.id, key: setOf(reg).key, sensor: { device: P + room[0].id, metric: room[1].key },
    target: 20.5, band: 0.4, step: 0.5, every_s: 600, offset: -1.5, below: 1, above: 3, boost: true, stop_window: true, off_at_end: true, notify_steps: true } : null;
  const conds = [
    { device: 'price', metric: 'gas_price_all_in', scale: 0.5, op: '>', value: 0.02, ref: { device: 'price', metric: 'price_all_in', scale: 0.8 } },
    { device: 'time', metric: 'window', op: '=', value: 1, days: [1, 2, 3, 4, 5], from: '06:30', to: '22:00' },
    { device: 'time', metric: 'window', op: '=', value: 0, days: [6, 7], from: '23:00', to: '07:00' },
    p1 ? { device: p1.id, metric: 'power_w', op: '<=', value: -1500 } : null,
    p1 ? { device: p1.id, metric: 'online', op: '=', value: 1 } : null,
    boolMetric ? { device: P + boolMetric[0].id, metric: boolMetric[1].key, op: '=', value: 0 } : null,
    textMetric ? { device: P + textMetric[0].id, metric: textMetric[1].key, op: '!=', value: 0, text: 'Verwarmen' } : null,
  ].filter(Boolean);
  fixtures.push({ label: 'automatisch, één voorwaarde, alle soorten', rule: {
    kind: 'automation', name: 'Test complex', enabled: false, match: 'any', for_s: 3600, message: 'Testtekst',
    conditions: conds,
    actions: [
      ...(socket ? [{ type: 'switch', device: socket.id, on: true }] : []),
      ...setActs.slice(0, 1),
      { type: 'notify' },
      ...(room ? [{ type: 'wait', until: { device: P + room[0].id, metric: room[1].key, op: '>=', value: 19 }, max_s: 1800 }] : []),
      ...setActs.slice(1),
      { type: 'wait', max_s: 600 },
      ...(socket ? [{ type: 'switch', device: socket.id, on: false }] : []),
      { type: 'notify' },
      ...(regAct ? [regAct] : []),
    ],
    else_actions: [...setActs.slice(0, 1).map((a) => ({ ...a, value: false })), { type: 'notify' }, ...(socket ? [{ type: 'switch', device: socket.id, on: false }] : [])],
  } });
  fixtures.push({ label: 'automatisch, 90 seconden, regelen zonder boost', rule: {
    kind: 'automation', name: 'Test seconden', enabled: false, match: 'all', for_s: 90,
    conditions: [{ device: 'price', metric: 'price_cheaper_hours', op: '<', value: 4 }],
    actions: [...setActs, ...(regAct ? [{ ...regAct, boost: false, notify_steps: false, stop_window: false, off_at_end: false, offset: 0 }] : [])],
    else_actions: [],
  } });
  fixtures.push({ label: 'handmatig met wachten, regelen en bij uitzetten', rule: {
    kind: 'automation', name: 'Test handmatig', enabled: true, manual: true, match: 'all', for_s: 0, conditions: [],
    actions: [...setActs.slice(0, 1), { type: 'wait', max_s: 300 }, ...(regAct ? [{ ...regAct, stop_window: false, off_at_end: false }] : [])],
    else_actions: setActs.slice(0, 1).map((a) => ({ ...a, value: false })),
  } });
  fixtures.push({ label: 'handmatige knop (eenmalig)', rule: {
    kind: 'automation', name: 'Test knop', enabled: true, manual: true, match: 'all', for_s: 0, conditions: [],
    actions: [...(socket ? [{ type: 'switch', device: socket.id, on: true }] : setActs.slice(0, 1)), { type: 'notify' }], else_actions: [],
  } });
  const { rules: existing } = await R.loadRules();
  for (const r of existing.filter((x) => x.kind === 'automation')) {
    const { id, state: _s, ...rule } = r;
    fixtures.push({ label: 'kopie van bestaande: ' + r.name, rule: { ...rule, name: r.name + ' (test)', enabled: r.manual ? true : false } });
  }
  const canon = (v) => Array.isArray(v) ? v.map(canon) : v && typeof v === 'object'
    ? Object.fromEntries(Object.keys(v).sort().filter((k) => k !== 'state').map((k) => [k, canon(v[k])])) : v;
  const out = [];
  const host = document.createElement('div');
  host.hidden = true;
  document.body.append(host);
  for (const f of fixtures) {
    let id = null;
    try {
      id = (await api('POST', '/api/rules', f.rule)).id;
      const find = async () => (await R.loadRules()).rules.find((r) => r.id === id);
      const stored = await find();
      const { state: _s, ...open } = structuredClone(stored);
      const form = automationForm(open, {});
      host.append(form.node);
      const body = form.body();
      form.node.remove();
      form.guard.drop();
      await api('PUT', '/api/rules/' + id, body);
      const again = await find();
      const a = JSON.stringify(canon(stored)), b = JSON.stringify(canon(again));
      out.push({ label: f.label, ok: a === b, actions: stored.actions.map((x) => x.type).join(','), detail: a === b ? '' : a + ' <> ' + b });
    } catch (e) {
      out.push({ label: f.label, ok: false, detail: e.message });
    } finally {
      if (id) await api('DELETE', '/api/rules/' + id).catch(() => {});
    }
  }
  host.remove();
  return out;
})()`);
if (typeof roundTrip === 'string') check(false, 'round trip', roundTrip);
else for (const r of roundTrip) check(r.ok, `openen en ongewijzigd opslaan: ${r.label} [${r.actions || ''}]`, r.detail);

// ---- 1b. devices that are not known now (offline, no reading yet, removed) ----
const unknown = await run(`(async () => {
  const { automationForm } = await import('/autoform.js');
  const rule = {
    kind: 'automation', name: 'Onbekend', enabled: false, message: '', match: 'all', for_s: 60, manual: false,
    conditions: [
      { device: 'plugin:weg', metric: 'temp', op: '<', value: 18 },
      { device: 'plugin:weg', metric: 'mode', op: '!=', value: 0, text: 'Verwarmen' },
      { device: 'weg-socket', metric: 'power_w', op: '>', value: 5 },
    ],
    actions: [
      { type: 'switch', device: 'weg-socket', on: true },
      { type: 'plugin_set', device: 'plugin:weg', key: 'mode', value: 'HEAT' },
      { type: 'wait', max_s: 600, until: { device: 'plugin:weg', metric: 'temp', op: '>=', value: 19 } },
      { type: 'regulate', device: 'plugin:weg', key: 'preset', sensor: { device: 'plugin:weg', metric: 'temp' }, target: 19, band: 0.2, step: 0.5,
        every_s: 900, offset: 1, below: 2, above: 2, boost: false, stop_window: false, off_at_end: false, notify_steps: false },
    ],
    else_actions: [{ type: 'plugin_set', device: 'plugin:weg', key: 'power', value: false }],
  };
  const form = automationForm(structuredClone(rule), {});
  const body = form.body();
  form.guard.drop();
  const canon = (v) => Array.isArray(v) ? v.map(canon) : v && typeof v === 'object'
    ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, canon(v[k])])) : v;
  const a = JSON.stringify(canon(rule)), b = JSON.stringify(canon(body));
  return a === b ? 'ok' : a + ' <> ' + b;
})()`);
check(unknown === 'ok', 'openen en opslaan met apparaten zonder meting verandert niets', unknown);

// ---- 2. live updates while editing ----
const firstId = await run(`(async () => { const R = await import('/rules.js'); const { rules } = await R.loadRules();
  const r = rules.find((x) => x.kind === 'automation' && x.actions.length > 1) || rules.find((x) => x.kind === 'automation'); return r ? r.id : null; })()`);
if (!firstId) {
  check(false, 'live updates', 'no automation to open');
} else {
  await send('Page.navigate', { url: base + '/#/automatisering/' + firstId });
  await sleep(4000);
  const prep = await run(`(async () => {
    window.__calls = [];
    const f = window.fetch;
    window.fetch = (u, o = {}) => { window.__calls.push((o.method || 'GET') + ' ' + String(u).replace(location.origin, '')); return f(u, o); };
    const tab = [...document.querySelectorAll('.auto-tabs [role=tab]')].find((b) => b.textContent === 'Bewerken');
    tab.click();
    await new Promise((r) => setTimeout(r, 300));
    const name = document.querySelector('.auto-form input[type=text]');
    name.focus();
    name.value = 'Getypt maar niet opgeslagen';
    name.dispatchEvent(new Event('input', { bubbles: true }));
    const step = document.querySelector('.auto-step-toggle[aria-expanded]');
    step.click();
    window.__probe = { name, step: step.closest('.auto-step'), scroll: (window.scrollTo(0, 300), window.scrollY) };
    name.focus();
    return 'ok';
  })()`);
  check(prep === 'ok', 'editor geopend en invoer getypt', prep);
  await sleep(21000); // two polls
  const after = await run(`(() => {
    const p = window.__probe;
    const tab = document.querySelector('.auto-tabs [aria-selected=true]');
    return JSON.stringify({
      connected: p.name.isConnected, value: p.name.value, focus: document.activeElement === p.name,
      open: p.step.isConnected && p.step.classList.contains('open'), tab: tab && tab.textContent, scroll: window.scrollY === p.scroll,
      dirtyTab: document.querySelector('.auto-tabs .dirty') != null,
      calls: window.__calls,
    });
  })()`);
  const a = JSON.parse(after);
  check(a.connected && a.value === 'Getypt maar niet opgeslagen', 'invoer blijft staan na twee polls');
  check(a.focus, 'focus blijft in het veld na twee polls');
  check(a.open, 'uitgeklapte actie blijft open');
  check(a.tab === 'Bewerken', 'tab Bewerken blijft gekozen');
  check(a.scroll, 'scrollpositie blijft');
  check(a.dirtyTab, 'tab Bewerken toont niet-opgeslagen wijzigingen');
  const writes = a.calls.filter((c) => !c.startsWith('GET '));
  const polls = a.calls.filter((c) => c.startsWith('GET /api/rules') && !c.includes('prices') && !c.includes('periods'));
  check(writes.length === 0, 'poll schrijft niets', writes.join(', '));
  check(polls.length >= 1 && polls.length <= 3, `één lijst-poll per 10 s (${polls.length} in 21 s)`, a.calls.join(', '));

  await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await sleep(1500);
  const phone = JSON.parse(await run(`JSON.stringify({ connected: window.__probe.name.isConnected, value: window.__probe.name.value,
    visible: window.__probe.name.getClientRects().length > 0, overflow: document.documentElement.scrollWidth > window.innerWidth })`));
  check(phone.connected && phone.value === 'Getypt maar niet opgeslagen' && phone.visible, 'naar telefoonbreedte: editor en invoer blijven');
  check(!phone.overflow, 'telefoon: geen horizontale overflow (editor open)');
  await send('Emulation.setDeviceMetricsOverride', { width: 1200, height: 900, deviceScaleFactor: 1, mobile: false });
  await sleep(1000);
  const back = JSON.parse(await run(`JSON.stringify({ connected: window.__probe.name.isConnected, value: window.__probe.name.value })`));
  check(back.connected && back.value === 'Getypt maar niet opgeslagen', 'terug naar desktop: invoer blijft');

  // leaving with unsaved input asks first (the dialog is declined: the page stays)
  await run(`location.hash = '#/automatisering/nieuw'`);
  await sleep(1500);
  const stay = await run(`location.hash`);
  check(dialogs.length === 1 && stay === '#/automatisering/' + firstId, 'weggaan met niet-opgeslagen invoer vraagt eerst', JSON.stringify({ dialogs, stay }));
  await run(`[...document.querySelectorAll('.auto-form button')].find((b) => b.textContent === 'Annuleren').click()`);
  await sleep(500);
  const cancelled = JSON.parse(await run(`JSON.stringify({ tab: document.querySelector('.auto-tabs [aria-selected=true]').textContent, form: !!document.querySelector('.auto-form') })`));
  check(cancelled.tab === 'Overzicht' && !cancelled.form, 'Annuleren sluit de editor zonder opslaan');
}


// ---- 4. review findings (R1-R6) ----
// helpers in the page: the select control of a controllable device, reading back a stored rule
const PAGE = `
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const { api } = await import('/util.js');
  const R = await import('/rules.js');
  const { state } = await import('/app.js');
  const canon = (v) => Array.isArray(v) ? v.map(canon) : v && typeof v === 'object'
    ? Object.fromEntries(Object.keys(v).sort().filter((k) => k !== 'state' && k !== 'id').map((k) => [k, canon(v[k])])) : v;
  const ctl = R.controllable();
  const choose = ctl.map((d) => [d, d.controls.find((c) => c.kind === 'select' && !c.hidden && c.options?.length > 1)]).find(([, c]) => c);
  const setA = (v) => ({ type: 'plugin_set', device: R.PLUGIN + choose[0].id, key: choose[1].key, value: v ?? choose[1].options[0].value });
  const stored = async (id) => (await R.loadRules()).rules.find((r) => r.id === id);
`;

// R6: parts, places and removing a wait step (and R1: every such change is unsaved)
const r6 = JSON.parse(await run(`(async () => {${PAGE}
  const { automationForm } = await import('/autoform.js');
  const { hasUnsaved } = await import('/unsaved.js');
  const o = choose[1].options;
  const rule = { kind: 'automation', name: 'R6', enabled: false, message: '', match: 'all', for_s: 60, manual: false,
    conditions: [{ device: 'price', metric: 'price', op: '<', value: 0 }],
    actions: [setA(o[0].value), { type: 'notify' }, { type: 'wait', max_s: 600 }, setA(o[1].value), setA(o[0].value)], else_actions: [] };
  const dirty = [];
  const form = automationForm(structuredClone(rule), { onDirty: (d) => dirty.push(d) });
  document.body.append(form.node);
  const out = {};
  const types = () => form.body().actions.map((a) => a.type + (a.value != null ? ':' + a.value : '')).join(',');
  const segs = form.node.querySelectorAll('.auto-card')[2].querySelectorAll('.auto-seg');
  const btn = (seg, text) => [...seg.querySelectorAll(':scope > .auto-add-row .auto-add, :scope > .auto-seg-body > .auto-add-row .auto-add')].find((b) => b.textContent.includes(text));
  const flush = () => wait(30);
  out.opened = types();
  out.cleanAtOpen = !form.guard.dirty() && !hasUnsaved();
  out.notifyFull = btn(segs[0], 'Pushmelding').disabled;
  out.notifyFreeInWait = !btn(segs[1], 'Pushmelding').disabled;
  segs[0].querySelector('.auto-step[data-type=notify] [aria-label="Actie verwijderen"]').click();
  await flush();
  out.removeNotifyDirty = form.guard.dirty() && hasUnsaved() && dirty.at(-1) === true;
  btn(segs[0], 'Pushmelding').click();
  await flush();
  out.readdClean = !form.guard.dirty() && types() === out.opened && dirty.at(-1) === false;
  btn(segs[1], 'Pushmelding').click();
  await flush();
  out.addInWait = types();
  out.addInWaitDirty = form.guard.dirty();
  segs[1].querySelector('.auto-step[data-type=notify] [aria-label="Actie verwijderen"]').click();
  await flush();
  const lis = segs[1].querySelectorAll('.auto-seg-body .auto-step');
  out.moveUpFirstDisabled = lis[0].querySelector('[aria-label="Actie eerder"]').disabled;
  lis[0].querySelector('[aria-label="Actie later"]').click();
  await flush();
  out.moved = types();
  out.moveDirty = form.guard.dirty();
  segs[1].querySelectorAll('.auto-seg-body .auto-step')[1].querySelector('[aria-label="Actie eerder"]').click();
  await flush();
  out.moveBackClean = !form.guard.dirty() && types() === out.opened;
  out.notifyFixed = !segs[0].querySelector('.auto-step[data-type=notify] [aria-label="Actie eerder"]');
  const sw = btn(segs[0], 'Socket');
  if (!sw.disabled) {
    sw.click(); await flush();
    out.socketFirst = form.body().actions[0].type === 'switch';
    segs[0].querySelector('.auto-step[data-type=switch] [aria-label="Actie verwijderen"]').click(); await flush();
  } else out.socketFirst = 'geen socket';
  segs[1].querySelector('.auto-step[data-type=wait] [aria-label="Wachtstap en de acties erna verwijderen"]').click();
  await flush();
  out.afterWaitRemoved = types();
  out.waitRemovedDirty = form.guard.dirty();
  form.guard.drop();
  form.node.remove();
  return JSON.stringify(out);
})()`));
check(r6.cleanAtOpen, 'R1: geopend = niets gewijzigd');
check(r6.notifyFull && r6.notifyFreeInWait, 'R6: één pushmelding per deel (knop uit waar er al een staat)', JSON.stringify(r6));
check(r6.removeNotifyDirty, 'R1: pushmelding verwijderen = niet-opgeslagen wijziging (ook bij weggaan)');
check(r6.readdClean, 'R1/R6: pushmelding opnieuw toevoegen komt op zijn oude plek, dan weer ongewijzigd', JSON.stringify(r6));
check(r6.addInWait.endsWith('notify') && r6.addInWaitDirty, 'R6: pushmelding na de wachtstap komt achteraan in dat deel', r6.addInWait);
check(r6.moveUpFirstDisabled && r6.moveDirty && r6.moved !== r6.opened, 'R1/R6: apparaten wisselen binnen hun deel; andere volgorde = gewijzigd', JSON.stringify(r6));
check(r6.moveBackClean && r6.notifyFixed, 'R1/R6: terugzetten = weer ongewijzigd; een pushmelding verplaatst niet');
check(r6.socketFirst === true || r6.socketFirst === 'geen socket', 'R6: een socket komt vóór de apparaten van zijn deel', String(r6.socketFirst));
check(!r6.afterWaitRemoved.includes('wait') && r6.afterWaitRemoved.split(',').length === 2 && r6.waitRemovedDirty, 'R6: wachtstap verwijderen verwijdert ook de acties erna', r6.afterWaitRemoved);

// R2: stored conditions and values without metadata are saved exactly as stored
const r2 = JSON.parse(await run(`(async () => {${PAGE}
  const { automationForm } = await import('/autoform.js');
  const rule = { kind: 'automation', name: 'R2', enabled: false, message: '', match: 'any', for_s: 0, manual: false,
    conditions: [
      { device: 'plugin:weg', metric: 'raam_open', op: '!=', value: 1 },
      { device: 'plugin:weg', metric: 'temp', op: '<=', value: 18.5 },
      { device: 'plugin:weg', metric: 'stand', op: '=', value: 0, text: 'Verwarmen' },
      { device: 'price', metric: 'price_all_in', op: '<', scale: 1, value: 0.05, ref: { device: 'plugin:weg', metric: 'kosten', scale: 2 } },
      { device: 'price', metric: 'price', op: '<', value: 0 },
    ],
    actions: [setA('BESTAAT_NIET'), { ...setA(), value: 3 }, { type: 'notify' }],
    else_actions: [],
  };
  const form = automationForm(structuredClone(rule), {});
  document.body.append(form.node);
  const body = form.body();
  const a = JSON.stringify(canon(rule)), b = JSON.stringify(canon(body));
  const sel = form.node.querySelector('.auto-step[data-type=plugin_set] select[aria-label=Waarde]');
  const label = sel.selectedOptions[0]?.textContent;
  sel.value = choose[1].options[0].value;
  sel.dispatchEvent(new Event('change', { bubbles: true }));
  const changed = form.body().actions[0].value;
  const kept = form.node.querySelectorAll('.rule-kept:not([hidden])').length;
  form.guard.drop();
  form.node.remove();
  return JSON.stringify({ same: a === b, a, b, label, changed, want: choose[1].options[0].value, kept });
})()`));
check(r2.same, 'R2: zonder metadata (ja/nee, getal, tekst, referentie, verdwenen keuze, waarde-type) blijft de payload gelijk', r2.a + ' <> ' + r2.b);
check(/nu niet beschikbaar/.test(r2.label || '') && r2.changed === r2.want, 'R2: verdwenen keuze blijft gekozen en is te wijzigen', JSON.stringify(r2));
check(r2.kept === 3, 'R2: voorwaarden zonder meting zeggen dat ze ongewijzigd blijven', String(r2.kept));


// R3-R5 in the real view, on a copy of a regulating rule (switched off, removed afterwards)
const fx = await run(`(async () => {${PAGE}
  const src = (await R.loadRules()).rules.find((r) => r.kind === 'automation' && r.actions.some((a) => a.type === 'regulate'));
  if (!src) return 'geen regel met regelen';
  const { id: _i, state: _s, ...rule } = structuredClone(src);
  const made = await api('POST', '/api/rules', { ...rule, name: 'R3 test', enabled: false });
  return made.id;
})()`);
if (typeof fx !== 'number') check(false, 'R3-R5: testregel', String(fx));
else {
  const view = async (js) => JSON.parse(await run(`(async () => {${PAGE} return JSON.stringify(await (async () => { ${js} })()); })()`));
  const tab = (t) => `[...document.querySelectorAll('.auto-tabs [role=tab]')].find((b) => b.textContent === '${t}').click()`;
  await send('Page.navigate', { url: base + '/#/automatisering/' + fx });
  await sleep(4000);

  // R3a: a slow save locks the form; typing during it is impossible, and the save closes the editor with what was sent
  await run(`(async () => {
    ${tab('Bewerken')};
    await new Promise((r) => setTimeout(r, 300));
    const name = document.querySelector('.auto-form input[type=text]');
    name.value = 'R3 test opgeslagen';
    name.dispatchEvent(new Event('input', { bubbles: true }));
    const f = window.fetch;
    window.__slow = true;
    window.fetch = async (u, o = {}) => { if (window.__slow && o.method === 'PUT') await new Promise((r) => setTimeout(r, 2500)); return f(u, o); };
    name.focus();
    document.querySelector('.auto-form button[type=submit]').click();
    return 'ok';
  })()`);
  await sleep(300);
  await send('Input.insertText', { text: ' EXTRA' });
  const during = await view(`const f = document.querySelector('.auto-form'); return { inert: f.inert, busy: f.hasAttribute('aria-busy'), name: f.querySelector('input[type=text]').value,
    enable: document.querySelector('.auto-enable input').disabled };`);
  check(during.inert && during.busy && during.name === 'R3 test opgeslagen' && during.enable, 'R3: tijdens opslaan is de editor op slot; typen komt er niet in', JSON.stringify(during));
  await sleep(3500);
  const after = await view(`const { hasUnsaved } = await import('/unsaved.js'); window.__slow = false;
    return { name: (await stored(${fx})).name, form: !!document.querySelector('.auto-form'), unsaved: hasUnsaved(), tab: document.querySelector('.auto-tabs [aria-selected=true]').textContent };`);
  check(after.name === 'R3 test opgeslagen' && !after.form && !after.unsaved && after.tab === 'Overzicht', 'R3: na opslaan staat precies het verstuurde, editor dicht, niets openstaand', JSON.stringify(after));

  // R3b: edit (no edits) → Overzicht → tune → edit → save keeps the tuned target
  const t0 = await view(`return (await stored(${fx})).actions.find((a) => a.type === 'regulate').target;`);
  await run(`(async () => { ${tab('Bewerken')}; await new Promise((r) => setTimeout(r, 300)); ${tab('Overzicht')};
    document.querySelector('.auto-reg [aria-label="Doel hoger"]').click(); return 'ok'; })()`);
  await sleep(4500);
  const t1 = await view(`return (await stored(${fx})).actions.find((a) => a.type === 'regulate').target;`);
  await run(`(async () => { ${tab('Bewerken')}; await new Promise((r) => setTimeout(r, 300)); document.querySelector('.auto-form button[type=submit]').click(); return 'ok'; })()`);
  await sleep(2500);
  const t2 = await view(`const r = await stored(${fx}); return { target: r.actions.find((a) => a.type === 'regulate').target };`);
  check(t1 !== t0 && t2.target === t1, 'R3: bewerken → overzicht → doel aanpassen → bewerken → opslaan houdt het nieuwe doel', JSON.stringify({ t0, t1, t2 }));

  // R3c: with unsaved edits the tune controls are locked; a change elsewhere is not overwritten silently
  const lock = await view(`${tab('Bewerken')}; await wait(300);
    const name = document.querySelector('.auto-form input[type=text]');
    name.value = 'R3 test bewerkt'; name.dispatchEvent(new Event('input', { bubbles: true }));
    ${tab('Overzicht')}; await wait(200);
    const tune = document.querySelector('.auto-reg').firstElementChild.nextElementSibling;
    return { inert: tune.inert, note: !document.querySelector('.auto-tune-note').hidden, dirtyTab: !!document.querySelector('.auto-tabs .dirty') };`);
  check(lock.inert && lock.note && lock.dirtyTab, 'R3: met niet-opgeslagen wijzigingen staat doel/marge in Overzicht op slot', JSON.stringify(lock));
  const n0 = dialogs.length;
  const other = await view(`await api('PATCH', '/api/rules/${fx}/regulate', { target: 23, band: 0.5 }); return 'ok';`);
  await sleep(11000); // a poll brings the change
  await run(`(async () => { ${tab('Bewerken')}; await new Promise((r) => setTimeout(r, 300)); document.querySelector('.auto-form button[type=submit]').click(); return 'ok'; })()`);
  await sleep(1500);
  const kept = await view(`const r = await stored(${fx}); return { target: r.actions.find((a) => a.type === 'regulate').target, name: r.name, form: !!document.querySelector('.auto-form') };`);
  check(other === 'ok' && dialogs.length === n0 + 1 && /intussen/.test(dialogs.at(-1)) && kept.target === 23 && kept.form,
    'R3: wijziging elders (bijv. dashboardtegel) → opslaan vraagt eerst; geweigerd = niets overschreven, invoer blijft', JSON.stringify({ kept, dialog: dialogs.at(-1) }));
  await run(`[...document.querySelectorAll('.auto-form button')].find((b) => b.textContent === 'Annuleren').click()`);

  // R4: a failed poll says the data is not current, also after live events, until a load succeeds
  await run(`(async () => { const f = window.fetch; window.__fail = true;
    window.fetch = (u, o = {}) => (window.__fail && String(u).includes('/api/rules') && (o.method || 'GET') === 'GET' ? Promise.reject(new TypeError('netwerk weg')) : f(u, o)); return 'ok'; })()`);
  await sleep(11000);
  const st1 = await view(`for (const fn of state.listeners) fn({ type: 'snapshot' }); for (const fn of state.listeners) fn({ type: 'plugins' }); await wait(100);
    const s = [...document.querySelectorAll('.auto-stale')].filter((e) => !e.hidden).map((e) => e.textContent);
    return { shown: s.length, text: s[0] || '', rows: document.querySelectorAll('.auto-nav li').length };`);
  check(st1.shown >= 1 && /Niet bijgewerkt/.test(st1.text) && st1.rows > 0, 'R4: mislukte poll: melding "niet bijgewerkt" blijft staan, ook na live-events; gegevens blijven zichtbaar', JSON.stringify(st1));
  await run(`window.__fail = false`);
  await sleep(11000);
  const st2 = await view(`return { shown: [...document.querySelectorAll('.auto-stale')].filter((e) => !e.hidden).length };`);
  check(st2.shown === 0, 'R4: na een geslaagde load verdwijnt de melding', JSON.stringify(st2));

  // R5: the menu closes on a click outside; replacing the detail leaves no listener behind
  const menu = await view(`const m = document.querySelector('.auto-menu'); m.open = true; document.body.click(); await wait(50); return { closed: !m.open };`);
  check(menu.closed, 'R5: menu sluit bij klikken ernaast');
  const clicks = async () => {
    const doc = await send('Runtime.evaluate', { expression: 'document' });
    const got = await send('DOMDebugger.getEventListeners', { objectId: doc.result.result.objectId });
    return got.result.listeners.filter((l) => l.type === 'click').length;
  };
  const c0 = await clicks();
  const ids = await view(`return (await R.loadRules()).rules.filter((r) => r.kind === 'automation').map((r) => r.id);`);
  for (const id of [...ids.slice(0, 3), fx]) { await run('location.hash = "#/automatisering/' + id + '"'); await sleep(800); }
  const c1 = await clicks();
  const menu2 = await view(`const m = document.querySelector('.auto-menu'); m.open = true; document.body.click(); await wait(50); return { closed: !m.open };`);
  check(c1 === c0 && menu2.closed, 'R5: na wisselen van automatisering geen achtergebleven klik-listeners; menu werkt nog', JSON.stringify({ c0, c1, menu2 }));

  // R5: a poll that started before a write never shows older data after it
  const race = await view(`
    const f = window.fetch;
    window.fetch = async (u, o = {}) => { if (String(u).includes('/api/rules') && (o.method || 'GET') === 'GET' && window.__hold) { const r = await f(u, o); await wait(window.__hold); return r; } return f(u, o); };
    const before = (await stored(${fx})).enabled;
    window.__started = 0;
    window.__hold = 3000;
    const f2 = window.fetch;
    window.fetch = (u, o = {}) => { if (String(u).includes('/api/rules') && (o.method || 'GET') === 'GET') window.__started++; return f2(u, o); };
    // wait until a poll is on its way (it answers 3 s late, with what is stored now) ...
    for (let i = 0; i < 120 && !window.__started; i++) await wait(100);
    const polled = window.__started > 0;
    await wait(200);
    document.querySelector('.auto-enable input').click(); // ... and the switch writes meanwhile
    await wait(8000);
    window.__hold = 0;
    const now = (await stored(${fx})).enabled;
    return { polled, before, now, shown: document.querySelector('.auto-enable input').checked };`);
  check(race.polled && race.now !== race.before && race.shown === race.now, 'R5: een oudere load na een schrijfactie overschrijft het scherm niet', JSON.stringify(race));

  await run(`(async () => { const { api } = await import('/util.js'); await api('DELETE', '/api/rules/${fx}'); return 'ok'; })()`);
}


// R5 (re-review): a write that ends after the user went elsewhere finishes, but never navigates back
{
  const slow = (method) => `(() => { const f = window.fetch; window.fetch = async (u, o = {}) => {
    if (o.method === '${method}' && String(u).includes('/api/rules')) await new Promise((r) => setTimeout(r, 2500)); return f(u, o); }; return 'ok'; })()`;
  const ids = JSON.parse(await run(`(async () => { const R = await import('/rules.js'); return JSON.stringify((await R.loadRules()).rules.filter((r) => r.kind === 'automation').map((r) => r.id)); })()`));
  const other = ids[0];
  acceptDialogs = true;

  // a new automation: slow POST, then to Meldingen
  await send('Page.navigate', { url: base + '/#/automatisering/nieuw' });
  await sleep(3000);
  await run(slow('POST'));
  await run(`(async () => {
    document.querySelector('.auto-template button').click(); // an example: a valid rule
    await new Promise((r) => setTimeout(r, 300));
    const name = document.querySelector('.auto-form input[type=text]');
    name.value = 'Vertraagd nieuw'; name.dispatchEvent(new Event('input', { bubbles: true }));
    document.querySelector('.auto-form button[type=submit]').click();
    await new Promise((r) => setTimeout(r, 300));
    location.hash = '#/meldingen';
    return 'ok';
  })()`);
  await sleep(4500);
  const post = JSON.parse(await run(`(async () => { const R = await import('/rules.js'); const r = (await R.loadRules()).rules.find((x) => x.name === 'Vertraagd nieuw');
    return JSON.stringify({ hash: location.hash, made: r?.id ?? null }); })()`));
  check(post.hash === '#/meldingen' && post.made != null, 'R5: vertraagde POST na wegnavigeren: opgeslagen, maar geen terugsprong', JSON.stringify(post));

  // the saved one: slow DELETE, then to another automation
  if (post.made != null) {
    await send('Page.navigate', { url: base + '/#/automatisering/' + post.made });
    await sleep(3000);
    await run(slow('DELETE'));
    await run(`(async () => {
      const m = document.querySelector('.auto-menu'); m.open = true;
      [...m.querySelectorAll('button')].find((b) => b.textContent.includes('Verwijderen')).click();
      await new Promise((r) => setTimeout(r, 300));
      location.hash = '#/automatisering/${other}';
      return 'ok';
    })()`);
    await sleep(4500);
    const del = JSON.parse(await run(`(async () => { const R = await import('/rules.js');
      return JSON.stringify({ hash: location.hash, gone: !(await R.loadRules()).rules.some((x) => x.id === ${post.made}) }); })()`));
    check(del.hash === '#/automatisering/' + other && del.gone, 'R5: vertraagde DELETE na wegnavigeren: verwijderd, maar geen terugsprong naar de lijst', JSON.stringify(del));
  }

  // an edited automation: slow PUT, then to another automation; then the detail is replaced in the same view (phone width)
  const fx2 = JSON.parse(await run(`(async () => { const { api } = await import('/util.js');
    const R = await import('/rules.js');
    const { id: _i, state: _s, ...src } = (await R.loadRules()).rules.find((x) => x.kind === 'automation');
    const r = await api('POST', '/api/rules', { ...src, name: 'Vertraagd bewerkt', enabled: false });
    return JSON.stringify(r.id); })()`));
  await send('Page.navigate', { url: base + '/#/automatisering/' + fx2 });
  await sleep(3000);
  await run(slow('PUT'));
  await run(`(async () => {
    [...document.querySelectorAll('.auto-tabs [role=tab]')].find((b) => b.textContent === 'Bewerken').click();
    await new Promise((r) => setTimeout(r, 300));
    const name = document.querySelector('.auto-form input[type=text]');
    name.value = 'Vertraagd bewerkt 2'; name.dispatchEvent(new Event('input', { bubbles: true }));
    document.querySelector('.auto-form button[type=submit]').click();
    await new Promise((r) => setTimeout(r, 300));
    location.hash = '#/automatisering/${other}';
    return 'ok';
  })()`);
  await sleep(4500);
  const put = JSON.parse(await run(`(async () => { const R = await import('/rules.js');
    return JSON.stringify({ hash: location.hash, name: (await R.loadRules()).rules.find((x) => x.id === ${fx2})?.name,
      title: document.querySelector('.auto-title')?.textContent }); })()`));
  check(put.hash === '#/automatisering/' + other && put.name === 'Vertraagd bewerkt 2' && put.title !== 'Vertraagd bewerkt 2',
    'R5: vertraagde PUT na wisselen van automatisering: opgeslagen, scherm blijft bij de nieuwe keuze', JSON.stringify(put));
  await run(`(async () => { const { api } = await import('/util.js'); await api('DELETE', '/api/rules/${fx2}'); return 'ok'; })()`);
  acceptDialogs = false;
}

// ---- 3. phone: list, detail, back ----
await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
await send('Page.navigate', { url: base + '/#/automatisering' });
await sleep(3500);
const list = JSON.parse(await run(`JSON.stringify({ rows: document.querySelectorAll('.auto-nav li a').length, content: !!document.querySelector('.settings-content').getClientRects().length,
  overflow: document.documentElement.scrollWidth > window.innerWidth })`));
check(list.rows > 0 && !list.content && !list.overflow, 'telefoon: alleen de lijst, zonder overflow', JSON.stringify(list));
await run(`document.querySelector('.auto-nav li a').click()`);
await sleep(2500);
const det = JSON.parse(await run(`JSON.stringify({ nav: !!document.querySelector('.auto-nav').getClientRects().length, title: document.activeElement?.classList.contains('auto-title'),
  overflow: document.documentElement.scrollWidth > window.innerWidth })`));
check(!det.nav && det.title && !det.overflow, 'telefoon: detail met focus op de titel, zonder overflow', JSON.stringify(det));
await run(`document.querySelector('.settings-back').click()`);
await sleep(2000);
const back2 = await run(`document.activeElement?.closest('.auto-nav') ? 'nav' : String(document.activeElement?.tagName)`);
check(back2 === 'nav', 'telefoon: terug naar de lijst, focus op de rij', back2);

edge.close();
console.log(failed ? `${failed} FAILED` : 'all passed');
process.exit(failed ? 1 : 0);
