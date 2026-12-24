# Screenshots

The images in `docs/img` (README) and `docs/img/handleiding` (the user guide,
`docs/GEBRUIKSHANDLEIDING.md`) are made from the simulator with demo data, so
they can be made again after a UI change.

1. Start the simulator with a data dir of its own and a price backfill from the
   start of the year:

   ```bash
   HWLOCAL_PRICE_BACKFILL_FROM=2026-01-01 scripts/dev-sim.sh data/shots
   ```

2. Fill it once with demo history, device names, contracts and a scenario:

   ```bash
   node scripts/screenshots/demo-data.mjs
   ```

   The rest of the demo was set up by hand in the app and is kept in
   `data/shots` (not in git): the MHI, Tuya and ista plugins (ista:
   `sim@example.org` / `sim`, all radiators added, contracts for 2025/26 with
   a settlement and 2026/27 with an advance), control allowed for the living
   room air conditioner, the alerts and automations, and a few own dashboard
   tiles. `dash-flap` needs a tile *Flapstand airco* with one item: Bediening
   of the living room air conditioner, *Ventilator*, with *Ook de flapstand
   als tekening* ticked; `klimaat-flap` is taken with that unit's flap
   boven/onder on *Hoog*, links/rechts on *Rechts-midden* and 3D auto off
   (`dash-flap` and `klimaat-airco` the same), `klimaat-flap-links-midden`
   the same with links/rechts on *Links-midden*, and `klimaat-flap-auto`
   with *Rechts-midden* and 3D auto on (switch it off again after). Pair the battery after every restart of the simulator (Apparaten →
   Koppelen). `bat-automatisering` also needs the plugin *Thuisbatterij (via
   P1-meter)* with control allowed (add the P1's API v2 on port 18443 by hand
   and pair it first); it opens the example from *Nieuwe automatisering*.

   `dash-prijzen` and `instellingen-runeflow` need RuneFlow switched on (Instellingen → Energie → RuneFlow); give it a minute
   to fetch the forecast, so the price chart shows hatched forecast hours and
   the card shows the status and the quality measurement. `dash-gasprijzen` and
   `instellingen-gasprijsverwachting` need Gasprijsverwachting switched on the
   same way (the simulator has a fake EEX).

3. Shoot:

   ```bash
   node scripts/screenshots/shoot.mjs docs/img scripts/screenshots/readme.mjs
   node scripts/screenshots/shoot.mjs docs/img/handleiding scripts/screenshots/handleiding.mjs
   ```

   A third argument shoots only the shots whose name contains it. Each shot
   lists its page, the clicks to make (`steps`) and what to cut out (`sel`,
   with a little margin); without `sel` it is the top of the page.

`shoot.mjs` drives headless Edge over the DevTools protocol (Windows path in
the script; Node 22 or later). It clears the app's local storage before every
shot, so remembered choices do not carry over.
