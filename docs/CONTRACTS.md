# Energie- en watercontracten en kosten

Doel: per periode berekenen wat energie kostte, met het contract dat op dat
moment gold, en "wat als"-vergelijkingen met andere contracten maken.

## Uitgangspunten

- Basis is de kwartierhistorie (`quarter_hours`): afname en teruglevering
  (kWh) apart, gas en water per kwartier. Kosten zijn daardoor ook achteraf te
  berekenen voor alle opgeslagen historie.
- De day-ahead-markt (EPEX/SDAC) rekent sinds 1 oktober 2025 per kwartier;
  dynamische stroomprijzen sluiten dus 1-op-1 aan op de kwartierdata.
- Salderen stopt per 1 januari 2027: teruglevering wordt apart vergoed
  (en mogelijk belast met terugleverkosten). Afname en teruglevering worden
  daarom nooit tegen elkaar weggestreept vóór de berekening.

## Begrippen

**Contract** (leveranciersdeel), met geldigheid `van`–`tot` (datum):

- type `dynamisch`: marktprijs per kwartier + opslag per kWh (afname),
  vergoeding/opslag per kWh (teruglevering), gas: dagprijs + opslag per m³;
  met `electricity.hourly` rekent de leverancier per uur af: elk kwartier
  krijgt het gemiddelde van de vier kwartierprijzen van zijn klokuur
  (`HourAverage`; onbekend zolang het uur niet compleet is). Dat loopt via
  `quarter()`, dus kosten, voorschot, scenario's en de all-in prijzen van
  `/api/prices` en automatiseringen volgen het vanzelf;
- type `vast`/`variabel`: prijs per kWh (normaal/dal of enkel), per m³ gas,
  terugleververgoeding per kWh;
- vaste leveringskosten per maand (stroom en gas), eventuele
  terugleverkosten.
- `split`: stroom en gas apart (twee contracten in één, bijvoorbeeld bij twee
  leveranciers). `type` geldt dan voor stroom, `gas_type` voor gas; `advance`
  is het stroomvoorschot, `gas_advance` het gasvoorschot; elke vaste post
  heeft een `part` (`electricity`, standaard, of `gas`). Datums, vervolg
  (`continues`), afrekenjaar, btw en verwacht jaarverbruik zijn gedeeld; een
  afwijkende periode is een apart contract. Zonder `split` worden `gas_type`,
  `gas_advance` en `part` bij het opslaan gewist.

**Tijdlijn**: de reeks werkelijke contracten. Wisselen kan op elke datum;
een periode zonder contract wordt gemeld, niet stil overgeslagen.

**Overheidskosten per kalenderjaar** (handmatig in te voeren):
energiebelasting stroom en gas (per kWh / m³, staffels), vermindering
energiebelasting (per jaar, per dag toegerekend), btw-percentage.

**Regiokosten per kalenderjaar** (handmatig, afhankelijk van netbeheerder):
netbeheerkosten stroom en gas (per dag/maand, op basis van aansluiting).

**Scenario ("wat als")**: een alternatieve tijdlijn (bijv. "heel 2026 vast
contract X") die op dezelfde kwartierdata en dezelfde overheids- en
regiokosten wordt doorgerekend en naast de werkelijkheid wordt getoond.

## Prijsbronnen

- Stroom: **gebouwd** (`internal/prices`). EnergyZero (publieke API, geen
  token), dan Nord Pool (onofficiële data-portal-API) en ENTSO-E (A44, token)
  als terugval; opgeslagen in de tabel `prices` (markt `NL-DA`, EUR/MWh, per
  leverperiode, bron erbij). Een fijnere resolutie vervangt een grovere, nooit
  andersom. NL-prijzen zijn bij alle bronnen gelijk (SDAC-koppeling). Compleet
  vanaf 1 januari 2026; ontbrekende dagen worden dagelijks aangevuld.
- Historie: de gebruiker levert een SQLite-bestand met prijshistorie aan
  (vermoedelijk het `market_prices_seed.sqlite`-formaat uit Grip op Energie);
  import volgt.
- Gas (dynamisch): **gebouwd**. EnergyZero, prijs per gasdag (06:00–06:00,
  dus 23 of 25 uur bij de overgang van zomer- en wintertijd), in EUR/m³ zonder
  btw, inkoopvergoeding en energiebelasting; markt `NL-GAS` in dezelfde tabel.
  EnergyZero levert ook `all_in`-prijzen, maar die bevatten hun eigen opslag;
  kosten rekenen we zelf uit met de opslag van het eigen contract.

## Berekening (gebouwd, `internal/costs`)

Per kwartier, alle bedragen incl. btw (opslag en heffingen voert de gebruiker
incl. btw in; de marktprijs is excl. btw en krijgt het btw-percentage van het
contract erbij):

```
dynamisch: stroom = afname × (markt × (1 + btw) + opslag) + afname × energiebelasting
           terug  = teruglevering × (markt' + terugleververgoeding)
                    markt' = markt × (1 + btw) t/m 2026 (mag negatief),
                             markt zonder btw en niet onder 0 vanaf 2027;
                    het contract kan btw altijd aan of uit zetten (export_vat)
           gas    = m³ × (gasdagprijs × (1 + btw) + opslag) + m³ × energiebelasting
vast:      stroom = afname × tarief(normaal/dal) + afname × energiebelasting
                    dal = het deel dat de P1-meter in T1 telde (ook feestdagen),
                    anders volgens de klok: doordeweeks 23–7 uur en weekend
           terug  = teruglevering × terugleververgoeding
           gas    = m³ × tarief + m³ × energiebelasting
saldering (jaar < 2027), per kalenderjaar:
           gesaldeerd(kwartier) = min(cum. afname, cum. teruglevering) na − voor dit kwartier
           dynamisch: + gesaldeerd × energiebelasting
           vast:      + gesaldeerd × (tarief + energiebelasting − terugleververgoeding)
                      (tarief van het kwartier; zonder afname telt de
                      teruglevering voor normaal/dal)
vast per dag = som(maandposten) × 12 / dagen in het jaar   (vandaag naar rato)
totaal = stroom + gas + vast − terug − saldering
```

Normaal of dal volgt de meter zelf. Een P1-meter met twee tarieven telt
afname en teruglevering apart in T1 (dal) en T2 (normaal); de gateway
bewaart per kwartier welk deel in T1 viel (`import_low_kwh`,
`export_low_kwh`, uit de minuutstanden zoals het totaal, of uit de
HomeWizard-export). Zo tellen feestdagen als dal, en een kwartier waarin de
meter omschakelt naar rato. Zonder die gegevens (metingen van vóór deze
versie, sockets, kWh-meters, het kwartier waarin de gateway de T1-stand
voor het eerst zag, een prognose of het voorschot voor de toekomst) geldt
de klokregel. Het deel hoort bij het totaal waar het uit komt: een import
vult het alleen aan bij een gelijk totaal.

Ontbrekende gegevens tellen nooit als 0 maar worden per periode gemeld.
Elk verwacht kwartier is precies één van: compleet gemeten, gedeeltelijk
gemeten (waarde telt mee maar is geschat; ook een kwartier in een
overbrugd watergat, zie hieronder), afwijkend (een meterstand ging
terug, bijv. een reset: geen verbruik geteld) of ontbrekend (niet
meegeteld). Daarnaast: kwartieren met verbruik maar zonder prijs en dagen
zonder contract. Een periode is alleen `complete` als geen van deze
voorkomt.

Twee uitzonderingen, zodat er geen gaten gemeld worden die er niet zijn:

- **Het laatste uur.** De recorder rekent de kwartieren van het laatste uur
  elke minuut opnieuw uit (een gasstand of minuut die later binnenkomt, vult
  ze nog aan). Een kwartier telt pas als ontbrekend of geschat als het
  daarbuiten valt (`Calculator.Settle` = `Recorder.Settle()`); tot dan wordt
  het wel geprijsd, maar niet gemeld.
- **Vóór het begin van de historie.** Van een meter wordt niets verwacht
  vóór zijn eerste complete kwartier (gemeten of geïmporteerd,
  `Store.MeasuredFrom`): niet de dagen voordat hij werd toegevoegd (ook niet
  als dag zonder contract), en niet de kwartieren van de eerste dag vóór de
  start. Een import van oudere historie schuift dat begin vanzelf naar voren.
  `Gaps` geeft het begin mee als `measured_from` als het in de periode valt.

Resultaten van afgesloten dagen worden per apparaat en dag in het geheugen
bewaard, samen met de saldeerstand aan het eind van die dag. Opgeslagen
kwartieren (meting of import), prijzen en contractwijzigingen maken de cache
ongeldig vanaf de eerste geraakte dag; latere dagen in dat jaar hangen er via
de saldering van af en worden dus ook opnieuw berekend.

## Voorschot en prognose (gebouwd, `internal/costs/advance.go`)

- `advance.amounts`: maandbedragen met een datum. Elk bedrag is een
  betaling op zijn datum en daarna elke maand op dezelfde dag in zijn geheel
  (de 31e wordt in een kortere maand de laatste dag). Een bedrag met een
  latere datum in de reeks (ook in een vervolgcontract) neemt het over: vanaf
  die datum geldt het eerdere niet meer. Een betaling telt vanaf het begin
  van zijn dag als betaald, nooit naar rato; op een dag van een contract
  zonder voorschot wordt niets betaald. *Nieuwe periode* zet het bedrag van
  het vervolgcontract op de eerstvolgende betaaldag.
- Afrekenperiode: het contractjaar vanaf de `start` van het eerste contract
  in de reeks, begrensd door de `end` van het laatste contract in de reeks of
  door het volgende contract. Een reeks is een contract plus de contracten
  met `continues: true` die er direct op aansluiten (tariefwijzigingen bij
  dezelfde leverancier). Een vervolgcontract moet de dag na de einddatum van
  het vorige beginnen.
- Betaald: de betalingen met een datum in de afrekenperiode, tot en met
  vandaag; de rest van de periode is nog te betalen.
- De periode wordt per kwartier doorgerekend met `quarter()`, met de
  saldeerstand vanaf 1 januari. Per kwartier geldt de meting. Een dag met
  minstens 92% van zijn kwartieren (`day_min_pct`) telt als gemeten; de
  ontbrekende kwartieren krijgen het daggemiddelde (teruglevering naar
  daglicht, `fillDay`).
- `through` van een periode is de tijd tot waar de volumes aaneengesloten
  gemeten zijn: van het begin van de periode tot het eerste kwartier dat
  ontbreekt, geschat (`partial`), afwijkend (`anomalous`, zoals een meterreset)
  of nog niet afgerond is. Alleen `complete` kwartieren verlengen de run. Het
  stroomvolume en het gas hebben elk hun eigen run (`through` en
  `gas_through`): een gat in het gas houdt het gas op, niet de stroom. Begint
  de meting na het begin van de periode, dan telt de periode als gemeten tot
  haar begin, nooit tot het begin van de meting. Een periode zonder kwartieren
  is verwerkt tot haar begin. Een samengestelde periode (maand, jaar, totaal)
  volgt haar onderdelen in tijdsvolgorde: een gat in één dag houdt de run
  daar op. `through` zegt niets over de prijzen; die staan in `missing_*` en
  `complete_*`.
- `processed_to` (stroom, of water) en `gas_processed_to` zijn het einde van het
  laatste kwartier dat de periode telt, welke kwaliteit het ook heeft: tot daar
  reiken de bedragen. Anders dan `through` houdt een gat of schatting ervoor
  ze niet op (die staan in `missing_*`), en een kwartier telt zodra het is
  opgeslagen, niet pas na `Settle`. Een samengestelde periode neemt de
  laatste van haar onderdelen; zonder kwartieren is het het begin van de
  periode. Aanleiding (#165): na een herstart om 13:52 waren de kwartieren
  13:45 en 14:00 geschat; `through` bleef de rest van de dag op 13:45 staan,
  terwijl de kosten alle kwartieren tot 16:30 telden. Het dashboard toonde
  `through` als "verwerkt t/m" en suggereerde zo drie uur achterstand.
- Het dashboard houdt één verversingsbron voor de kostenkaarten
  (`web/static/costfeed.js`, getest met `node --test web/tests/costfeed.test.mjs`): één verzoek
  per meter en periode, dat naar alle kaarten van die meter gaat, zodat ze
  hetzelfde moment tonen. Er zijn geen aparte timers of tijdelijke caches per
  kaart.
- Vandaag: `costs.NewToday` zet de live tellers (`history.Recorder.Today`)
  naast de verwerkte dagperiode. `difference` is live min verwerkt, per
  teller, met teken: positief is verbruik dat de kosten nog niet tellen,
  negatief is verbruik dat de kosten tellen maar de live teller niet (meer)
  toont. De oorzaak is niet altijd bekend (schattingen, gaten, een reset), dus
  het dashboard toont het verschil neutraal (in de toelichting,
  "Meterstand − verwerkt") en rekent niet zelf na. Is de meter niet bereikbaar
  (apparaatstatus) of is er geen live meting, dan heet de stand niet "live"
  en is de kaart *Niet actueel*: meetkwaliteit en actualiteit zijn twee
  aparte signalen. Niets wordt afgekapt of op nul gezet; een
  onbekende live teller heeft geen verschil (`null`).
- `behind` en `gas_behind` in `today`: de opgeslagen kwartieren
  (`processed_to`, `gas_processed_to`) liggen meer dan `history.Recorder.Lag`
  achter op de live meting (een kwartier + `MaxGap` + één minuut: zo lang doet
  een gezonde bron erover tot een afgerond kwartier is opgeslagen). Alleen dan
  zegt het dashboard dat de meest recente verbruikskosten nog ontbreken.
  `gas_behind` is altijd `false` voor een meter zonder gas. Er is geen extra
  polling of cache: de bron loopt achter, of niet.
- De kostenkaarten van het dashboard lezen de bucket via
  `web/static/costview.js` (getest met `node --test web/tests/costview.test.mjs`):
  status *compleet*, *geschat* (alleen geschatte kwartieren) of *onvolledig*
  (kwartieren of prijzen ontbreken, of `behind`), één statusregel en de
  toelichting achter de informatieknop. Bedragen komen ongewijzigd uit de
  bucket; `roundingGap` vergelijkt alleen de getoonde (op centen afgeronde)
  bedragen, om een centverschil tussen regels en totaal te verklaren.
- De live teller van een meter is de stand sinds middernacht. De stand van
  middernacht is een meting binnen 5 minuten (de maximale afstand tussen twee
  metingen) ervoor of erna; een latere meting zegt niets over middernacht en
  wordt niet gebruikt. Start de gateway later op de dag, of zit er geen meting
  rond middernacht, dan is de teller **onbekend** (`null`), niet nul en niet de
  hele teller. De tegels tonen dan "geen meterstand van middernacht". Een
  uurlijkse gasmeter (DSMR 4) die op een ander moment dan rond middernacht
  meet, heeft die dag dus geen stand van middernacht: het gas blijft onbekend.
  Dat is een bekende beperking, geen fout; het venster is niet verruimd.
- Tegels `Afname/Teruglevering/Gas vandaag` lezen dezelfde waarde uit de
  live meting (`device.today`); `today.live` in `/api/costs` is dezelfde
  bron, op het moment van de aanvraag.
- Eigenaarschap van de cijfers (één plek per pad; de rest leest):

  | Pad | Volumes | Bedragen | Eigenaar |
  |---|---|---|---|
  | Kostenpagina's, totaal, maand, jaar | kwartieren | `quarter()`, `finish` | `costs.Calculator` |
  | Verbruik per apparaat (`scope=usage`) | kwartieren, alleen import | `quarter()` | `costs.Usage` |
  | Scenario's | kwartieren, zelfde tijdlijn en klok | `quarter()` | `costs.Compare` |
  | Vergelijking (`compare`) | uit `costs.Calculate` | derived velden | `compare` (geen eigen som) |
  | Rapporten (PDF) | uit `costs.Calculate` | derived velden | `report` (geen eigen som) |
  | Vandaag: tegels | live meting | geen | `history.Recorder.Today` |
  | Vandaag: kaarten | `today` in `/api/costs` | derived velden | `costs.NewToday` |
  | Ketel (gas per 5 min) | ketelstappen | geen | `boiler`; sluit aan op de kwartieren (test) |
  | Ista (verwarming) | ista-bron | eigen | `ista`; apart domein, niet vergeleken met de gasmeter |
  | Water | kwartieren water | `waterQuarter()` | `costs` (water) |
  | Prijs per kWh en m³ (`UnitPrices`, `GasUnitPrices`; regels en meldingen) | prijzen rond één moment | `quarter()`, `gasUnit` | `costs` (`tariffsAt`, één snapshot) |
  | Batterij (`Battery`: laden en ontladen in euro) | kwartieren, prijzen en tijdlijn | `quarter()` | `costs.Battery` via `load` |
  | Voorschot en prognose (`Advance`) | gemeten `Calculate` plus kwartieren en prijzen van vorig jaar | `quarter()`, `split` | `costs` (`advance.go`); eigen lezingen, zie hieronder |
  | Gemiddelde dagprijs (rapport, `Dynamic`) | prijzen en kwartieren van de periode | `weighted`: een gemiddelde prijs, geen bedrag | `report` (geen som in euro) |
  | Gastarief per m³ (`priceRange`, `/api/prices`-reeks) | tijdlijn en gasprijzen | geen som; het tarief zelf | `server` (alleen weergave van het tarief) |
  | Klimaat (`climateDays`) | kwartieren van de klimaatmeters | geen bedrag; verdeling over de kwartieren | `costs` (`climate.go`) |
  | Planning (regelingsperiode, `schedule`) | tijdlijn | geen; datums | `report` (datums, geen bedrag) |

- Eén invoer per berekening: `Calculate`, `Usage`, `Compare` en `Gaps` laden
  de tijdlijn, de kwartieren en de prijzen één keer in één leestransactie
  (`costs.load`, `store.Store.BeginRead`). Scenario's rekenen met dezelfde
  invoer en wijzigen alleen de tariefcontext. Het dagcache (`Calculator.days`)
  wordt alleen gebruikt zolang de generatie van de invoer nog gelijk is aan
  `Calculator.gen`; na een schrijfactie rekent de berekening het jaar opnieuw
  uit de eigen invoer. Zo kan een oudere berekening nooit een nieuwere dag
  uit het cache halen. `Compare` rekent de werkelijke kosten en elk scenario
  direct uit dezelfde invoer, zonder dagcache: de werkelijke kosten en de
  scenario's zijn dan altijd dezelfde revisie, ook als de database is gewijzigd
  voordat `Invalidate` is aangeroepen.
- Bekende reststap: het voorschot leest zijn kwartieren en prijzen van vorig
  jaar en de gemeten stand apart, met andere vensters. Een schrijfactie tussen
  die lezingen kan dus in één voorschotsberekening terechtkomen. Het voorschot
  is een prognose, geen afgerekend bedrag; de lezingen zouden één venster
  moeten delen om dat op te lossen, wat een grotere wijziging is.

- Afgeleide bedragen rekent `costs.finish` één keer uit en levert ze in de
  bucket: `electricity_gross_eur` (levering + belasting), `credit_eur`
  (teruglevering + saldering), `electricity_net_eur`, `gas_gross_eur`,
  `water_gross_eur`, `fixed_electricity_eur`, `electricity_part_eur`,
  `gas_part_eur` (die twee tellen samen op tot `total_eur` zonder water) en
  `variable_eur`. Per deel: `missing_electricity`/`missing_gas` en
  `complete_electricity`/`complete_gas`; een ontbrekende gasprijs maakt de
  stroom niet onvolledig en andersom. Dashboard, kostenpagina's en rapporten
  kiezen dat veld; ze rekenen niet zelf na.
- Wat niet gemeten is, komt per veld (`import_kwh`, `export_kwh`, `gas_m3`;
  water `water_m3`) uit `Method.Sources`:
  1. `contract`: `estimate` van het contract (de laatste in de reeks met een
     waarde) × maandaandeel / dagen in de maand (profielen in
     `profiles.go`; teruglevering over de daglichturen verdeeld). Gaat
     altijd voor;
  2. `previous`: de vorige periode, de 12 maanden vóór de start van de
     afrekenperiode (los van contracten), als minstens 90%
     (`period_min_pct`) van die dagen bruikbaar is: dezelfde dag een jaar
     eerder (aangevuld met `fillDay`), of voor een dag daarvan zonder meting
     het jaarverbruik van die periode (gemeten dagen / hun profielaandeel) ×
     het profiel. Met de trend vermenigvuldigd;
  3. `none`: nooit gemeten (bijv. teruglevering zonder panelen), dus 0 en
     niet nodig;
  4. `missing`: geen prognose voor de onderdelen die dit veld nodig hebben
     (stroom: afname en teruglevering; gas: gas; zonder `split`: alles). Die
     status krijgt de gemeten kosten zonder schatting en `forecast_error`.
- Trend (`trend`, standaard aan): per veld met bron `previous` de verhouding
  van deze periode tot nu tegenover dezelfde dagen van de vorige periode
  (alleen dagen die in beide bruikbaar zijn), als er minstens 60 zulke dagen
  zijn (gas: ook 30 in oktober t/m april) en de vorige periode daarin genoeg
  verbruik had.
- Weer (`weather`, standaard aan; `costs/weather.go`, `internal/weather`):
  bij gas met bron `previous` en graaddagen van `Calculator.Weather` (KNMI,
  gewogen graaddagen, normalen = gemiddelde per kalenderdag over de laatste
  20 hele jaren, ±7 dagen gladgestreken) wordt gas per dag = a + b ×
  graaddagen gefit op de bruikbare dagen van de vorige periode (minstens 60,
  spreiding van de graaddagen minstens 3, b > 0; a < 0 → door nul). Een dag
  die dezelfde dag een jaar eerder volgt, krijgt factor (a + b × graaddagen
  van die dag) / (a + b × graaddagen een jaar eerder), begrensd op 0,2–5;
  graaddagen van een dag zijn gemeten als bekend, anders normaal. De trend
  van gas deelt dan door het weergecorrigeerde gas van de vergeleken dagen.
  `weather_gas` in `Method.Percentages` is het effect op het gas van de rest
  van de periode, `Method.Weather` de fit en de graaddagen. Zonder fit of
  graaddagen: zoals zonder weer.
  Afname met bron `previous`: het verbruik van de meters van klimaatapparaten
  (`Calculator.Climate`, `store.ClimateMeters`: alle plugins behalve de
  thuisbatterij; per dag opgeteld, alleen dagen die elke meter mat) wordt
  gefit als a + b × graaddagen + c × koelgraaddagen (gemiddelde − 18 °C, niet
  gewogen); een term onder nul valt weg en de rest wordt opnieuw gefit. Een
  dag die dezelfde dag een jaar eerder volgt, krijgt het verschil van het
  model tussen zijn weer en dat van een jaar eerder erbij (nooit meer eraf dan
  de airco toen gebruikte), verdeeld over de kwartieren zoals de airco toen
  draaide; de trend van de afname deelt door de zo gecorrigeerde afname van
  de vergeleken dagen. `weather_electricity` en `Method.WeatherElectricity`.
  Nooit de sensoren van een apparaat zelf.
- Dynamische prijzen: opgeslagen prijzen waar bekend; anders het gemiddelde
  per uur van dezelfde maand vorig jaar (minimaal 20 dagen), of anders van de
  laatste 30 dagen.
- Bandbreedte: √ van de som van de kwadraten van onafhankelijke delen:
  per veld (afname: levering + energiebelasting; teruglevering: vergoeding +
  saldering; gas; water) de verwachte kosten × de verbruiksmarge van dat
  veld; het marktprijsdeel (marktprijs × btw × (afname − teruglevering), of ×
  m³ gas) van de kwartieren met een verwachte prijs × de prijsmarge (10%);
  en de geschatte dagen in het verleden (hun energieaandeel van de kosten tot
  nu) × de verbruiksmarge. Verbruiksmarge bij `previous`: de gewogen
  spreiding van de maanden van deze periode (minstens 20 vergeleken dagen)
  rond de trend, tussen 3 en 25%, bij minder dan 2 maanden 8%; bij
  `contract` 10%.
- Alle percentages staan in `internal/forecast` (`Defaults`) en zijn aan te
  passen onder Instellingen (`/api/settings/forecast`, tabel `settings`);
  `Method.Percentages` zegt per prognose wat er gebruikt is en waar het
  vandaan komt.
- Advies: (verwachte totale kosten − betaald tot nu) / resterende betalingen
  in de periode, afgerond op hele euro's; niet bij minder dan twee weken of
  zonder resterende betaling.
- Stroom en gas apart (`split`): `Calculator.Advances` geeft per onderdeel
  met voorschot een status (`part`), uit één simulatie. Het gasdeel is gas
  (levering + energiebelasting) plus de vaste posten met `part: gas` op dagen
  van een gesplitst contract (`Bucket.gasVar`/`gasFixed`); het stroomdeel is
  de rest van het totaal. De prijsmarge telt alleen voor een dynamisch
  onderdeel; ontbrekende prijzen van het andere onderdeel worden niet
  gemeld. Zonder `split` is er één status (`part` leeg) zoals voorheen.

## Scenario's (gebouwd, `internal/costs/scenario.go`)

- Een scenario is een contract zonder datums, voorschot of vervolg, opgeslagen
  in de tabel `scenarios`. Het telt nooit mee in kosten of voorschot.
- `Compare` rekent de gemeten kwartieren door met `computeWith`: dezelfde
  functie als de echte kosten, maar met een andere tijdlijn en zonder cache.
  De tijdlijn is het scenario over de perioden van de echte contracten, zodat
  beide over precies dezelfde dagen gaan.
- `rules_2027`: de regels van 2027 gelden ook voor eerdere jaren (`rulesYear`
  in `quarter()`): geen salderen, teruglevering zonder btw en niet onder 0.
- Ontbrekende metingen worden niet geschat; ze tellen voor werkelijk en
  scenario gelijk mee en worden gemeld. Alleen bij water ontbreekt een gat
  tussen twee bekende meterstanden (tot 31 dagen, `history.MaxBridge`) niet:
  de recorder en de import verdelen het verschil gelijk over de kwartieren
  ertussen, die dan gedeeltelijk gemeten (geschat) zijn. Water heeft één prijs
  per m³, dus de kosten hangen niet van die verdeling af; stroom en gas
  worden nooit overbrugd.

## Water (gebouwd)

- Watercontracten staan in een eigen tabel (`water_contracts`) met een eigen
  tijdlijn: ze overlappen nooit met energiecontracten. Zelfde `Contract`-type
  met `type: "water"` en `water.rate_ct` / `water.tax_ct` (ct per m³ incl.
  btw), vaste kosten per maand, voorschot, `estimate.water_m3` en
  `continues` voor tariefwijzigingen.
- Een tweede `Calculator` op de watertijdlijn rekent de kwartieren van de
  watermeter door (`waterQuarter` in plaats van `quarter()`):
  `water = m³ × tarief + belaste m³ × belasting op leidingwater`, waarbij de
  belasting alleen over de eerste 300 m³ per kalenderjaar telt. Die
  jaarstand speelt de rol van de saldeerstand: elke dag hangt af van de
  dagen ervoor in zijn jaar, en de cache werkt hetzelfde.
- Een kwartier ontbreekt voor water als er geen watermeting is.
- Voorschot en prognose: dezelfde code als energie (afrekenjaar, reeks,
  vorige periode, trend, profiel), met een vrijwel vlak waterprofiel en het
  jaarverbruik in m³; geen marktprijzen, dus de marge komt alleen van het
  verbruik.
- API onder `/api/water/` (`contracts`, `costs`, `advance`); standaard de
  eerste watermeter. Geen scenario's.

## Nog te bouwen

- Staffels energiebelasting, een waarschuwing
  als een vaste terugleververgoeding onder de wettelijke 50% van het kale
  leveringstarief ligt (2027–2029).

## Contractprijzen en prijsverwachting op het dashboard

De prijskaart leest via `Calculator.UnitRange` een tarief per kwartier.
De prijs van één extra kWh vóór individuele saldering volgt `importUnit`
en de gasprijs volgt `gasUnit`. Beide gebruiken `quarter`, dus dezelfde
contracttijdlijn als de kosten. Vaste lasten tellen niet mee in het tarief
per kwartier.

RuneFlow levert EUR/kWh exclusief belastingen. Alleen in de tijdelijke
prijsset voor het dashboard wordt het marktdeel naar EUR/MWh omgerekend.
Officiële prijzen winnen per interval, ook bij gedeeltelijke uurdekking. Bij
uurafrekening wordt het samengestelde uur pas gewaardeerd als alle kwartieren
beschikbaar zijn. Onder- en bovengrens doorlopen dezelfde tariefberekening
voor volledig voorspelde uren. De prognosetabel staat los van `prices` en de
kostencache.

De dashboardgrafiek gebruikt die tijdelijke set via `UnitRange` en
`WithForecast`. Daarvoor zijn de contracten en marktprijzen voldoende,
zonder meterhistorie. Alleen de expliciete dashboardaanvraag
(`GET /api/prices?tariffs=1&forecast=1`) gebruikt de verwachting, en alleen
als RuneFlow aanstaat (instelling `runeflow`).

De set gebruikt alleen een geldige generatie en kapt voorspellingen af om
00.00 uur Nederlandse tijd aan het begin van D+8. Ontbrekende intervallen
blijven onbekend. Kwaliteitsmeting vergelijkt uitsluitend groothandelsprijzen
in `internal/prices`. Zie de [meetmethode](onderzoek/194-runeflow.md).

Voor gas werkt het hetzelfde, met een eigen instelling (`gas_forecast`).
`prices.GasForecast.Outlook` geeft de gasdagen zonder gepubliceerde prijs, in
EUR/m³ zonder btw zoals `NL-GAS`: de voorlopige EEX-prijs, of als schatting de
laatst bekende prijs met een band uit de eigen prijshistorie. `UnitRange` vult
daarmee alleen ontbrekende kwartieren vanaf nu en prijst ze, met de band, via
`gasUnit`. Een contractwissel binnen een gasdag werkt dus door en een vast
contract negeert de verwachting. De gasdagen staan alleen in het antwoord aan
het dashboard, nooit in `prices`.
