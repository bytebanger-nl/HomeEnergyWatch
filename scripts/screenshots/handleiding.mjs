// Screenshots for docs/GEBRUIKSHANDLEIDING.md (desktop 1200 px, phone 390 px, both at 2x)
const card = (t) => `has('.card', ${JSON.stringify(t)})`;
// Automatisering: the editor with its regulate action open; the save bar does not stick in a shot
const EDIT_REGULATE = "click('Bewerken'); await wait(400); q('.auto-step[data-type=regulate] .auto-step-toggle')?.click(); await wait(300); qa('.auto-form-actions').forEach((e) => e.style.position = 'static')";
// the user's own Klimaat tiles on the dashboard board
const OWN_TILES = "qa('.board-item').filter((e) => e.querySelector('.my-tile'))";
// Klimaat: choose the living room air conditioner in the menu
const KLIMAAT_AIRCO = "const r = has('.klimaat-nav li', 'Woonkamer').querySelector('a'); r.click(); await wait(1500)";
export default [
  // ---- dashboard
  { name: 'dash-live', hash: '#/dashboard', wait: 6000, sel: "[q('.hero'), ...qa('.board-item.size-s').slice(0, 6)]" },
  { name: 'dash-kosten', hash: '#/dashboard', wait: 6000, sel: "qav('.today-costs').filter((e) => e.querySelector('.info-btn'))", pad: 12 },
  { name: 'dash-tegels', hash: '#/dashboard', wait: 7000, sel: OWN_TILES },
  { name: 'dash-prijzen', hash: '#/dashboard', wait: 6000, sel: "q('.price-card')" },
  { name: 'dash-apparaten', hash: '#/dashboard', wait: 6000, sel: "[...qa('.grid')].filter(g => g.querySelector('.device'))[0].querySelectorAll('.device')[0].parentElement" , maxH: 700 },
  // ---- weer (the tile, #/weer and the card Weer en locatie; fresh forecast from the simulator)
  { name: 'dash-weer', hash: '#/dashboard', wait: 6000, sel: "q('.wx-tile')" },
  { name: 'dash-flap', hash: '#/dashboard', wait: 7000, sel: "qa('.board-item').find((e) => e.textContent.includes('Flapstand airco'))" },
  { name: 'weer-details', hash: '#/weer', wait: 4000, sel: "q('.wx-page')", maxH: 2600 },
  { name: 'instellingen-weer', hash: '#/instellingen/prognose', wait: 4000, sel: "q('.wx-settings')", maxH: 1600 },
  { name: 'dash-aanpassen', hash: '#/dashboard', wait: 6000, steps: "click('Aanpassen')", sel: `(${OWN_TILES}).slice(0, 2)` },
  // ---- verbruik en kosten
  { name: 'vk-keuzes', hash: '#/verbruik/energie', sel: "[q('.vk-nav'), q('.vk-period')]" },
  { name: 'vk-verbruik-dag', hash: '#/verbruik/energie', sel: "[qv('.usage-panel .summary'), ...qav('.usage-panel .chart-card').slice(0, 2)]" },
  { name: 'vk-verbruik-jaar', hash: '#/verbruik/energie', steps: "click('Jaar')", sel: "qav('.usage-panel .chart-card').filter(vis)[0]" },
  // needs a tado zone and some hours of gas: in data/shots add the tado plugin (sim) first
  { name: 'cv-ketel', hash: '#/verbruik/gas', wait: 2500, sel: "qv('[aria-label=\"CV-ketel\"]')" },
  { name: 'vk-eerdere-jaren', hash: '#/verbruik?period=compare&view=verbruik', wait: 2500, sel: "qv('.years-card')" },
  { name: 'vk-kosten', hash: '#/kosten', steps: "click('Maand')", sel: "[qv('.usage-panel .summary'), qv('.usage-panel .chart-card')]" },
  { name: 'vk-onvolledig', hash: '#/kosten', steps: "qv('.incomplete-tile').click()", sel: "qv('.gaps-card')", maxH: 900 },
  { name: 'vk-voorschot', hash: '#/kosten', steps: "click('Voorschot')", sel: "[qv('.vk-tabs'), qv('.advance-card')]" },
  { name: 'vk-contracten', hash: '#/kosten', steps: "click('Contracten')", sel: "[qv('.vk-tabs'), qv('.contract-list')]" },
  { name: 'vk-contract-form', hash: '#/kosten', steps: "click('Contracten'); await wait(300); click('Bewerken')", sel: "q('.contract-form')", maxH: 2600 },
  { name: 'vk-vergelijken', hash: '#/kosten', steps: "click(\"Scenario's\")", sel: "[qv('.compare-card'), qv('.compare-card').parentElement.querySelector('.contract-list')]" },
  { name: 'vk-water', hash: '#/kosten/water', steps: "click('Jaar')", sel: "[qv('.usage-panel .summary'), qv('.usage-panel .chart-card')]" },
  { name: 'vk-verwarming-verbruik', hash: '#/verbruik/verwarming', sel: "qv('.usage-panel')", maxH: 1100 },
  { name: 'vk-verwarming-kosten', hash: '#/kosten/verwarming', steps: "click('Voorschot')", sel: "[qv('.vk-tabs'), qv('.usage-panel .advance-card')]" },
  // ---- meldingen
  { name: 'meld-aanzetten', hash: '#/meldingen', sel: "qa('.card')[0]" },
  { name: 'meld-lijst', hash: '#/meldingen', sel: "[qa('.contract-list .card')[0], qa('.contract-list .card')[2]]" },
  { name: 'meld-form', hash: '#/meldingen', steps: "click('Binnen te koud')", sel: "q('.rule-form')", maxH: 1800 },
  { name: 'meld-voorbeelden', hash: '#/meldingen', sel: "[byText('h3', 'Voorbeelden'), byText('h3', 'Voorbeelden').nextElementSibling]" },
  // ---- automatisering
  // the rule that regulates the living room (rule 12 in data/shots); the form with its regulate action open
  { name: 'auto-kaart', hash: '#/automatisering/12', sel: "q('.automations')", maxH: 1500 },
  { name: 'auto-form', hash: '#/automatisering/12', steps: `${EDIT_REGULATE}`, sel: "q('.auto-form')", maxH: 3600 },
  // ---- apparaten
  { name: 'berichten', hash: '#/berichten', wait: 4000, sel: "[...qa('#view > .chart-head, #view > .card')]", maxH: 1100 },
  { name: 'berichten-icoon', hash: '#/dashboard', wait: 5000, sel: "q('.topbar')" },
  { name: 'app-lijst', hash: '#/apparaten', wait: 5000, steps: "q('.dev-row details.outages:not(.none)')?.setAttribute('open', '')", sel: "qa('.dev-row').slice(0, 3)" },
  { name: 'app-toevoegen', hash: '#/apparaten', sel: "[byText('h2', 'Toevoegen'), byText('h2', 'Toevoegen').nextElementSibling]" },
  { name: 'app-prijsbronnen', hash: '#/instellingen', wait: 3000, steps: "for (const p of qa('p')) if (p.textContent.includes('computernaam: ')) p.textContent = p.textContent.replace(/computernaam: .*$/, 'computernaam: thuis-pc.')", sel: "[byText('h2', 'Prijsbronnen'), byText('h2', 'Toegang op afstand').nextElementSibling]" },
  // ---- klimaat
  { name: 'klimaat', hash: '#/klimaat', wait: 5000, full: true, maxH: 1600 },
  // a device chosen in the menu (the first Woonkamer is the air conditioner); its vanes as drawings
  { name: 'klimaat-airco', hash: '#/klimaat', wait: 5000, steps: KLIMAAT_AIRCO, sel: "q('.klimaat-card')" },
  { name: 'klimaat-flap', hash: '#/klimaat', wait: 5000, steps: KLIMAAT_AIRCO, sel: "q('.klimaat-card .vane-view')" },
  // with the flap links/rechts on Links-midden (README); taken on its own: shoot.mjs … handleiding.mjs klimaat-flap-links
  { name: 'klimaat-flap-links-midden', hash: '#/klimaat', wait: 5000, steps: KLIMAAT_AIRCO, sel: "q('.klimaat-card .vane-view')" },
  // only with 3D auto on (README); taken on its own: shoot.mjs … handleiding.mjs klimaat-flap-auto
  { name: 'klimaat-flap-auto', hash: '#/klimaat', wait: 5000, steps: KLIMAAT_AIRCO, sel: "q('.klimaat-card .vane-view')" },
  { name: 'klimaat-historie', hash: '#/klimaat', wait: 5000, steps: "const t = has('.plugin-tile', 'Airco'); [...t.querySelectorAll('button')].find(b => b.textContent === 'Historie').click()", sel: "has('.plugin-tile', 'Airco')", maxH: 1800 },
  { name: 'klimaat-tegel-maken', hash: '#/klimaat', wait: 5000, steps: "click('Dashboardtegel maken'); await wait(500); has('button', 'Waarde').click()", sel: "q('.my-tile-editor')" },
  // ---- thuisbatterij (the plugin "Thuisbatterij (via P1-meter)", control allowed, the example automation)
  { name: 'bat-tegel', hash: '#/klimaat', wait: 6000, sel: "has('.plugin-tile', 'Thuisbatterij')" },
  { name: 'bat-stand', hash: '#/klimaat', wait: 6000, steps: "const s = has('.plugin-tile', 'Thuisbatterij').querySelector('select'); s.value = 'discharge_only'; s.dispatchEvent(new Event('change', { bubbles: true })); await wait(8000)", sel: "has('.plugin-tile', 'Thuisbatterij')" },
  { name: 'bat-plugin', hash: '#/instellingen', wait: 6000, steps: "qa('details').forEach(d => d.open = true)", sel: "has('.plugins .plugin-card', 'Thuisbatterij')" },
  { name: 'bat-automatisering', hash: '#/automatisering/nieuw', wait: 4000, steps: "has('.auto-template', 'Thuisbatterij').querySelector('button').click(); await wait(500); qa('.auto-step-toggle[aria-expanded]').forEach((b) => b.click()); qa('.auto-form-actions').forEach((e) => e.style.position = 'static')", sel: "q('.auto-form')", maxH: 2400 },
  // ---- energieadvies: needs a few appliances (Apparaten en profielen), the first one with a meter that has some days of
  // cycles, and the tile Energieadvies on the dashboard (Aanpassen)
  { name: 'advies-adviezen', hash: '#/advies/adviezen', wait: 4000, sel: "q('.settings-content')", maxH: 1600 },
  { name: 'advies-adviezen-telefoon', hash: '#/advies/adviezen', mobile: true, wait: 4000, sel: "q('.settings-content')", maxH: 2400 },
  { name: 'advies-apparaten', hash: '#/advies/apparaten', wait: 3000, sel: "q('.settings-content')" },
  { name: 'advies-profiel', hash: '#/advies/apparaten', wait: 3000, steps: "qa('.appl-name').find((a) => a.textContent === 'Wasmachine').click(); await wait(2500)", sel: "q('.settings-content')", maxH: 2200 },
  { name: 'advies-bewerken', hash: '#/advies/apparaten', wait: 3000, steps: "qa('.appl-name').find((a) => a.textContent === 'Wasmachine').click(); await wait(2500); click('Aanpassen'); await wait(1500); qa('.form-actions').forEach((e) => e.style.position = 'static')", sel: "q('.appl-form')", maxH: 2400 },
  { name: 'advies-tegel', hash: '#/dashboard', wait: 6000, sel: "q('.advice-tile')" },
  // the tile when no appliance needs a shift: taken with Minimale besparing (Instellingen) at € 0,20, set back after
  { name: 'advies-tegel-geen-verschuiving', hash: '#/dashboard', wait: 6000, sel: "q('.advice-tile')" },
  // the same tile on a phone, with tomorrow chosen
  { name: 'advies-tegel-telefoon', hash: '#/dashboard', mobile: true, wait: 6000, steps: "byText('.advice-tile button', 'Morgen')?.click(); await wait(300); scrollTo(0, q('.advice-tile').getBoundingClientRect().top + scrollY - 8)", sel: "q('.advice-tile')", maxH: 1600 },
  { name: 'advies-instellingen', hash: '#/advies/instellingen', wait: 3000, sel: "q('.advice-settings')" },
  // ---- klimaatadvies: needs a zone (Apparaten en profielen › Ruimtes en zones) with a comfort schedule and flexibility,
  // fresh weather and prices; its own values pinned on the profile give a prognosis before it has learned
  { name: 'advies-klimaat', hash: '#/advies/klimaat', wait: 5000, sel: "q('.settings-content')", maxH: 2600 },
  { name: 'advies-zone-profiel', hash: '#/advies/apparaten', wait: 3000, steps: "qa('.climate-zones .appl-name')[0].click(); await wait(3000)", sel: "q('.settings-content')", maxH: 2200 },
  { name: 'advies-comfort', hash: '#/advies/instellingen', wait: 3000, steps: "qa('.climate-comfort-list a')[0].click(); await wait(2500)", sel: "q('.climate-form')", maxH: 2000 },
  // ---- instellingen
  { name: 'inst-plugins', hash: '#/instellingen', wait: 6000, steps: "qa('details').forEach(d => d.open = true)", sel: "[q('.plugins .plugin-card')]" },
  { name: 'inst-toevoegen', hash: '#/instellingen', wait: 6000, steps: "const s = has('.card', 'Plugin toevoegen').querySelector('select'); s.value = [...s.options].find(o => o.textContent.includes('tado')).value; s.dispatchEvent(new Event('change', { bubbles: true }))", sel: "has('.card', 'Plugin toevoegen')" },
  { name: 'inst-rapporten', hash: '#/instellingen', wait: 6000, sel: "[byText('h2', 'Rapporten'), byText('h2', 'Rapporten').nextElementSibling]" },
  { name: 'inst-tabvolgorde', hash: '#/instellingen', wait: 6000, steps: "q('.tab-order-box').open = true", sel: "[byText('h2', 'Tabbladen'), byText('h2', 'Tabbladen').nextElementSibling]" },
  { name: 'inst-tabbladen', hash: '#/instellingen', wait: 6000, sel: "has('.card', 'Eigen tabbladen')" },
  // ---- instellingen layout (scale 1, as placed in the guide)
  { name: 'instellingen-desktop', hash: '#/instellingen/prognose', w: 1440, h: 900, scale: 1, wait: 5000 },
  { name: 'instellingen-desktop-donker', hash: '#/instellingen/prognose', w: 1440, h: 900, scale: 1, dark: true, wait: 5000 },
  { name: 'instellingen-telefoon-overzicht', hash: '#/instellingen', mobile: true, w: 375, h: 760, scale: 1, wait: 4000 },
  { name: 'instellingen-telefoon-sectie', hash: '#/instellingen/prognose', mobile: true, w: 375, h: 760, scale: 1, wait: 4000 },
  // ---- phone (also the README phone shots)
  { name: 'tel-dashboard', hash: '#/dashboard', mobile: true, wait: 6000 },
  { name: 'tel-tegels', hash: '#/dashboard', mobile: true, wait: 7000, steps: "scrollTo(0, q('.my-tile').getBoundingClientRect().top + scrollY - 8)", sel: OWN_TILES, maxH: 1500 },
  { name: 'tel-kosten', hash: '#/kosten', mobile: true },
  { name: 'tel-klimaat', hash: '#/klimaat', mobile: true, wait: 5000, steps: KLIMAAT_AIRCO, sel: "q('.klimaat-card')", maxH: 1500 },
  { name: 'tel-klimaat-menu', hash: '#/klimaat', mobile: true, wait: 5000, sel: "q('.klimaat-nav')", maxH: 1500 },
  { name: 'tel-instellingen', hash: '#/instellingen', mobile: true, wait: 6000, sel: "[q('.plugins .plugin-card'), qa('.plugins .plugin-card')[1]]" },
];
