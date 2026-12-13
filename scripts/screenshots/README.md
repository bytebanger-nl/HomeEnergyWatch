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

   The `advies-*` shots need the energy advice set up by hand as well:

   - under Energieadvies → Apparaten en profielen, an appliance *Wasmachine*
     (type Wasmachine) on the socket `3c39e7a1b002` (the demo's
     "Wasmachine"), with *Gedeelde meter* off, so it learns from the demo
     history (give the background analysis a minute after adding it);
   - one or two more appliances, for example a *Vaatwasser* without a meter
     with the typical value accepted, so the list and the advice show more
     than one status;
   - under Energieadvies → Instellingen, *Alleen stroom van het net* ticked,
     so the advice shows final amounts instead of scenarios;
   - the tile *Energieadvies* switched on in the dashboard (Aanpassen; it
     starts hidden).

   The `advies-klimaat`, `advies-zone-profiel` and `advies-comfort` shots
   need a climate zone: under Energieadvies → Apparaten en profielen →
   *Ruimtes en zones*, take over the suggestion *Radiator badkamer* as
   *Badkamer*, give it a comfort schedule with *Max. eerder starten* (under
   Instellingen → Comfort per zone) and pin a few own values on its profile
   (passive cooling, the rise after 1 hour, the energy per hour), so it gives a
   prognosis before it has learned.

   Take `advies-tegel` (and `advies-adviezen`) after 13:00, when
   tomorrow's prices are known, so the tile shows a real advice instead of
   "no prices for tomorrow yet".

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
