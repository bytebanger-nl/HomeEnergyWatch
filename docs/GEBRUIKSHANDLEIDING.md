# Home Energy Watch — gebruikshandleiding

Deze handleiding laat per scherm zien wat je ziet en hoe je het gebruikt. Hoe
je Home Energy Watch installeert en instelt staat in de
[README](../README.md#installeren); de technische naslag (instellingen, API,
beveiliging) in de [handleiding](HANDLEIDING.md).

> De schermafbeeldingen komen uit de simulator met voorbeeldgegevens. Bij jou
> staan je eigen apparaten, bedragen en namen.

**Inhoud**

1. [Eerste keer openen](#1-eerste-keer-openen)
2. [Dashboard](#2-dashboard)
3. [Verbruik en Kosten](#3-verbruik-en-kosten)
4. [Contracten, voorschot en vergelijken](#4-contracten-voorschot-en-vergelijken)
5. [Water en verwarming](#5-water-en-verwarming)
6. [Meldingen](#6-meldingen)
7. [Automatisering](#7-automatisering)
8. [Apparaten](#8-apparaten)
9. [Klimaat Plugins](#9-klimaat-plugins)
10. [Instellingen](#10-instellingen)
11. [Op je telefoon](#11-op-je-telefoon)

---

## 1. Eerste keer openen

Open in een browser op je computer of telefoon het adres van de gateway,
bijvoorbeeld `http://192.168.1.20:8080` (op de computer waar hij draait ook
`http://localhost:8080`). Er is geen account en geen wachtwoord: iedereen in
je thuisnetwerk kan de app openen.

1. **Lokale API aanzetten.** Zet in de HomeWizard Energy-app per apparaat
   *Lokale API* aan. De gateway vindt de apparaten daarna vanzelf in je
   netwerk; ze verschijnen binnen een minuut op het dashboard.
2. **Niet gevonden?** Voeg het apparaat toe op IP-adres onder
   [Apparaten](#8-apparaten), bijvoorbeeld als je apparaten op een apart
   IoT-netwerk staan.
3. **Plug-In Battery** (en andere apparaten met de nieuwe API) moet je eenmalig
   **koppelen**: klik op *Koppelen* en druk binnen anderhalve minuut op de knop
   van het apparaat.
4. **Je contract invoeren** maakt de kosten compleet: zie
   [Contracten](#4-contracten-voorschot-en-vergelijken).
5. **Historie die je al hebt** (uit de HomeWizard Energy-app) kun je
   importeren onder [Instellingen](#10-instellingen).

Bovenaan staat altijd de verbinding: *Live · elke 2 s* met een groene stip
betekent dat de gegevens binnenkomen.

---

## 2. Dashboard

Het dashboard is het beginscherm: wat er nu gebeurt en wat het vandaag kost.
Bovenaan staat altijd het vermogen nu; alles daaronder zijn tegels die je zelf
indeelt (zie [Het dashboard indelen](#het-dashboard-indelen)).

### Nu en vandaag

![Het netvermogen nu met een lijn van de laatste minuten, de fasen en de tegels van vandaag](img/handleiding/dash-live.png)

- **Je neemt nu af van het net** (of *Je levert nu terug*): het vermogen van
  de slimme meter, elke 2 seconden bijgewerkt, met per fase de spanning, de
  stroom en het vermogen. De lijn rechts toont de laatste 10 minuten.
- **Afname / Teruglevering / Gas / Water vandaag**: sinds middernacht (water
  alleen met een watermeter). Staat er *geen meterstand van middernacht*, dan
  is de gateway pas na middernacht gestart of was hij er niet op dat moment; het
  verbruik sinds middernacht is dan niet bekend, dus het staat er niet als nul.
- **Huidig tarief**: *Normaal* of *Dal* volgens de slimme meter.
- **Maandpiek (kwartier)**: het hoogste kwartiergemiddelde van deze maand, en
  wat het lopende kwartier tot nu toe gemiddeld is.

### Berichten (het belletje)

![Het belletje met het aantal ongelezen berichten, rechtsboven](img/handleiding/berichten-icoon.png)

Is er iets dat je aandacht vraagt, dan staat rechtsboven een belletje met
het aantal. Het is er alleen zolang er iets ongelezen is. Klik erop voor
**Berichten**:

![Berichten: problemen en de storingen van alle apparaten](img/handleiding/berichten.png)

- **Problemen**: bijvoorbeeld een rapport dat niet gemaild kon worden, een
  mislukte back-up, een automatisering die een apparaat niet kon bedienen, of
  ista die het inloggen weigert.
- **Storingen van apparaten**: welke apparaten niet bereikbaar waren, hoe
  vaak en hoe lang. Klik op een apparaat om alleen zijn storingen te zien.

Met **Alles als gelezen markeren** verdwijnt het belletje, ook op je andere
apparaten. Een herstart van de gateway telt niet als storing, en prijzen of
ista-gegevens die nog niet binnen zijn ook niet: die komen vanzelf.

### Kosten van vandaag

![Energie-, stroom-, gas- en waterkosten van vandaag, elk met een statusregel en de knop i](img/handleiding/dash-kosten.png)

- **Energiekosten vandaag**: het totaal tot nu toe, met daarnaast stroom
  (afname min teruglevering), gas en vaste kosten, volgens je contract. Onder
  het totaal staat het verbruik.
- De regel onderaan zegt tot wanneer het verbruik **verwerkt** is (het laatste
  afgeronde kwartier) en wat er bijzonder is. Het bolletje is groen als alles
  gemeten is, oranje met **Geschat** als een paar kwartieren geschat zijn
  (bijvoorbeeld na een herstart) en rood met **Onvolledig** als er kwartieren
  of prijzen ontbreken. Loopt de verwerking echt achter op de meter, dan staat
  er "De meest recente verbruikskosten ontbreken nog" en heet het bedrag
  *Berekende kosten* in plaats van *Totaal tot nu toe*. Het laatste uur telt
  niet als ontbrekend: die kwartieren kunnen nog aangevuld worden, en de tijd
  voordat de gateway begon te meten ook niet.
- De knop **i** opent de toelichting: de tijd van de live meterstand, tot
  wanneer stroom en gas elk verwerkt zijn (en wanneer de gasmeter zijn stand
  meldde), de geschatte of ontbrekende kwartieren en het verschil tussen de
  meterstand en wat de kosten al tellen (met + of −). Dat is vaak het lopende
  kwartier, maar kan ook door een schatting, een gat in de metingen of een
  meterafwijking komen. Is de meter niet bereikbaar of is er geen live
  meting, dan staat er **Niet actueel**: de kosten tellen dan tot de laatste
  verwerking en of ze actueel zijn is onbekend. Vaste kosten lopen
  mee met de klok, los van het verwerkte verbruik. Tellen de afgeronde
  bedragen niet precies op tot het totaal, dan staat daar ook dat dat door de
  afronding komt.
- **Stroomkosten vandaag** en **Gaskosten vandaag**: dezelfde opbouw, apart
  voor stroom en voor gas: verbruik en vaste kosten. Welke vaste kosten bij
  stroom en welke bij gas horen kies je per regel in je contract (*Stroom* of
  *Gas*); de vermindering energiebelasting hoort bij stroom, dus de vaste
  kosten van stroom kunnen negatief zijn. Samen zijn ze de energiekosten.
- **Waterkosten vandaag**: alleen met een watermeter en een watercontract.
- **Verwarming dit seizoen**: alleen met de ista-plugin. Wat de verwarming
  sinds het begin van de afrekenperiode heeft gekost, naast het
  gebouwgemiddelde en hetzelfde moment vorig jaar.

### Energieprijzen

![Bevestigde stroomprijzen voor vandaag en gearceerde voorspellingen voor morgen](img/handleiding/dash-prijzen.png)

[Bekijk de mobiele grafiek](img/handleiding/dash-prijzen-mobiel.png)

De grafiek toont de beschikbare stroomprijzen. Zodra de marktprijzen voor
morgen bekend zijn, komen ze erbij. Het
huidige kwartier is oranje, verstreken kwartieren zijn lichter. Met een
contract zie je het variabele tarief inclusief btw, opslag en energiebelasting.
Ook een vast tarief en normaal- en daluren volgen je contract. Ontbreekt het
tarief of contract, dan blijft de prijs onbekend.

- **Stroom / Gas** wisselt tussen de stroomgrafiek en de gasprijs per gasdag
  (06:00 tot 06:00).
- **15 min / Uur**: rekent je leverancier per uur af, kies dan *Uur*; de app
  begint met wat je bij je contract hebt gekozen.
- **Goedkoopste uur** geldt voor de gekozen periode bij een dynamisch
  stroomcontract. Bij een verwachte prijs staat er *voorspeld*.

Staat de tegel **Energieadvies** op je dashboard en heb je onder
**Energieadvies › Instellingen › Meter en contract** RuneFlow aangevinkt?
Dan zie je bij een dynamisch contract ook voorlopige uurprijzen. De
lichtblauwe arcering markeert voorspellingen. Tik op een balk of beweeg
de muis erover voor de prijs en de indicatieve band, indien beschikbaar.
In de kwartierweergave geldt dezelfde voorspelling voor vier kwartieren.

Kies **Vandaag + morgen** voor het overzicht of een losse dag tot zeven
dagen vooruit. Gepubliceerde tarieven vervangen de voorspellingen vanzelf.
Verberg je Energieadvies of vink je RuneFlow uit, dan toont de grafiek
alleen de bekende tarieven. Zonder prijzen voor morgen vult vandaag de
hele grafiek. Ontbrekende uren tussen bekende prijzen blijven open.

### Weer

![De tegel Weer: nu, de neerslag van de komende 2 uur, de komende uren en dagen, met de bron](img/handleiding/dash-weer.png)

De tegel **Weer** toont de verwachting voor je KNMI-station of, als je die
hebt ingesteld, je eigen locatie: de temperatuur
nu met hoe het voelt, het minimum en maximum van vandaag, de kans op regen
en hoeveel, de wind (richting, snelheid en stoten in km/u) en de
luchtvochtigheid, daaronder de neerslag van de komende 2 uur, zes uurblokken
en drie dagen. Onderaan staat
waar het vandaan komt en hoe oud het is (*Modelwaarde · Open-Meteo.com (KNMI
HARMONIE) · bijgewerkt 12 min geleden*). Op de telefoon scrol je de uren
binnen de tegel. Is de verwachting oud, dan worden de waarden grijs met
*Weersverwachting niet actueel*; de app vult nooit iets in.

**Neerslag komende 2 uur.** Onder de waarden staat in één zin wat er de
komende 2 uur valt, bijvoorbeeld *Regen verwacht over circa 15 minuten*,
*Regen tot circa 14:35* of *Komende 2 uur naar verwachting droog*, met een
kleine grafiek per 5 minuten en de bron (*Neerslag: Buienradar · bijgewerkt
3 min geleden*). Dit staat standaard uit: de gegevens komen van Buienradar,
dat ze alleen gratis geeft voor niet-commercieel gebruik en voor apps om
toestemming vraagt. Zet het zelf aan onder *Weer en locatie* (zie
*Instellen*) als jouw gebruik daaronder valt; tot dan staat er *Neerslag
komende 2 uur: niet ingeschakeld* en vraagt de app Buienradar niets. Staat
het aan, dan haalt de app het elke 5 minuten op. Weet de app het niet
(geen verbinding, of de verwachting is ouder dan een half uur), dan staat er
*Neerslag komende 2 uur onbekend*: onbekend is nooit droog. Een verwachting
van meer dan een kwartier oud wordt grijs, met *niet actueel*.

**Waarschuwingen.** Geeft het KNMI een waarschuwing af (code geel, oranje of
rood), dan staat die bovenaan de tegel, met wanneer hij geldt. Kon de app de
waarschuwingen niet ophalen, dan staat er *Waarschuwingen onbekend*: kijk
dan bij twijfel op knmi.nl. De app maakt zelf nooit een waarschuwing.

**Weer.** Open **Weer** in de hoofdnavigatie, tik op de weertegel of kies
*Weer bekijken* bij Klimaatadvies. De pagina werkt ook zonder Energieadvies.
Je ziet onder meer de
neerslag van de komende 2 uur (een grafiek van de intensiteit in mm per uur,
het totaal en de piek, de buien en droge perioden met begin en einde, en
met *Per 5 minuten als tabel* de intensiteit en de hoeveelheid per 5
minuten; wat onbekend is staat grijs), dan de komende
48 uur in een grafiek (temperatuur, regen per uur en de kans erop, de wind
met stoten; met *Als tabel* als tabel), zeven dagen, zon op en onder, en alle
waarschuwingen of *Geen waarschuwingen*.

![Weerdetails: neerslag komende 2 uur, 48 uur, zeven dagen en de waarschuwingen](img/handleiding/weer-details.png)

**Instellen.** Onder [Instellingen](#10-instellingen) › *Prognose
(geavanceerd)* staat de kaart **Weer en locatie**. Bovenaan vul je je
postcode en huisnummer in en klik je **Opzoeken**: de app zoekt het adres
één keer op en bewaart alleen de plek, afgerond op ongeveer 1 km; je
postcode en huisnummer worden niet bewaard. De verwachting, de
waarschuwingen en de neerslag gelden dan voor je eigen omgeving. De app
noemt het dichtstbijzijnde KNMI-station; met *Kies …* en *Opslaan* gebruik
je dat voor de metingen. **Wissen** zet het weer terug op de locatie van het
station. Wat de klimaatzones geleerd hebben blijft staan als je je eigen
locatie zet, wijzigt of wist; alleen een ander KNMI-station laat ze opnieuw
leren. Daaronder kies je het
KNMI-station, zet je de weersverwachting, de waarschuwingen of de neerslag
van de komende 2 uur aan of uit en
zie je wanneer het weer voor het laatst ververst is. **Nu verversen** haalt
meteen een nieuwe verwachting op (hoogstens eens per 10 minuten en een paar
keer per dag). Voor de daggegevens (graaddagen, voor de prognose van gas en
airco) vraagt het KNMI vanaf 2027 een gratis sleutel van het KNMI
Dataplatform: staat er *sleutel nodig*, vraag hem aan op
dataplatform.knmi.nl en vul hem in bij *KNMI-sleutel*. De sleutel wordt nooit
teruggetoond. De tegel verberg je via *Aanpassen* op het dashboard.

![Weer en locatie: eigen locatie, station, aan/uit, Nu verversen en de KNMI-sleutel](img/handleiding/instellingen-weer.png)

### Apparaten

![Een kaart per apparaat: slimme meter, batterij, zonnepanelen en tussenstekkers](img/handleiding/dash-apparaten.png)

Onderaan een kaart per apparaat met het vermogen nu en het verbruik van
vandaag. Bij tussenstekkers (Energy Sockets) en kWh-meters staat ook wat dat
vandaag kost; klik op *(voorlopig)* voor de uitleg. Een tussenstekker zet je
hier aan en uit met de schakelaar. De meterstanden per tarief zet je per
apparaat aan onder [Apparaten](#8-apparaten).

### Het dashboard indelen

Met **Aanpassen** (onder het vermogen nu) deel je het dashboard in:

- **←** en **→** zetten een tegel eerder of later; met een muis kun je een
  tegel ook verslepen.
- **Verbergen** haalt een tegel weg. Met **Tegel toevoegen** zet je een
  verborgen tegel terug, op zijn oude plek.
- **Standaard herstellen** zet de standaardvolgorde terug en toont alle
  tegels weer.
- **Klaar** sluit het aanpassen.

Een tegel zonder gegevens (bijvoorbeeld *Water vandaag* zonder watermeter)
neemt geen ruimte in; tijdens het aanpassen zie je waar hij staat.

### Eigen tegels (Klimaattegels)

![Eigen tegels met temperaturen, de verwarming per seizoen en per radiator, een grafiek en de bediening van een airco](img/handleiding/dash-tegels.png)

Heb je plugins (airco, tado, Tuya, ista), dan maak je eigen tegels voor het
dashboard: zie [Dashboardtegel maken](#dashboardtegel-maken), of kies onder
**Aanpassen → Tegel toevoegen** voor *Nieuwe klimaattegel*. Ze staan tussen
de andere tegels en verplaats of verberg je op dezelfde manier; met
**Bewerken** wijzig of verwijder je er een.

![Tegels in de stand Aanpassen, met pijltjes en Bewerken](img/handleiding/dash-aanpassen.png)

De tegels staan in de gateway, dus je ziet dezelfde op je telefoon, tablet en
computer.

---

## 3. Verbruik en Kosten

Eén tabblad voor alles wat terugkijkt. Links staat een menu met drie
groepen; rechts zie je wat je daar kiest.

![Het menu met Verbruik, Kosten en Overig, en rechts de keuze van de periode](img/handleiding/vk-keuzes.png)

1. **Verbruik** en **Kosten**, elk met *Energie*, *Stroom*, *Gas* (met een
   slimme meter met gas), *Water* (met een watermeter) en *Verwarming* (met
   ista). *Stroom* en *Gas* zijn *Energie* met alleen dat deel: dezelfde
   keuzes, maar alleen de totalen, grafieken, kosten en vaste kosten van
   stroom of van gas. Onder **Overig** staat *Netkwaliteit* (zie [Net](#net)).
   Je ziet alleen wat bij jouw meters past.
2. **Apparaat**, naast de titel: *Hele aansluiting* (de slimme meter), of één
   tussenstekker of kWh-meter. Bij *Gas* is er alleen de slimme meter; bij
   *Verwarming* kies je een kamer.
3. **Periode**: *Vandaag*, *Gisteren*, *7 dagen*, *Maand*, *Jaar*,
   *Contractperiode* (een contract van begin tot eind) of *Alles*. Met ‹ en ›
   ga je een periode terug of vooruit. *Vergelijk* zet deze contractperiode
   naast eerdere jaren (zie [Vergelijken met eerdere jaren](#vergelijken-met-eerdere-jaren)).
   Ga je van *Verbruik* naar *Kosten* van hetzelfde soort (of terug), dan
   blijft de periode staan, ook als je met ‹ terug was gegaan.

De app onthoudt wat je het laatst bekeek. Op de telefoon zie je eerst het
menu; een tik opent het onderdeel en *‹ Verbruik en Kosten* brengt je terug.

Met **PDF** naast de titel maak je een rapport over de periode die je
ziet (bij *Water* over het water, bij *Stroom* en *Gas* over dat deel). Wat er in een rapport staat, lees je in
[Rapporten en e-mail](#rapporten-en-e-mail).

### Verbruik

![Totalen van vandaag, het vermogen per minuut en de stroom per kwartier](img/handleiding/vk-verbruik-dag.png)

Bovenaan de totalen. Voor één dag zie je daaronder het **vermogen per
minuut** (boven 0 afname, onder 0 teruglevering) en **stroom en gas per
kwartier**. Voor langere perioden staan de staven per dag, maand of jaar:

![Stroomverbruik per maand over een jaar](img/handleiding/vk-verbruik-jaar.png)

Onder elke grafiek opent **Toon als tabel** de getallen. Beweeg over een
grafiek (of tik erop) voor de waarden van dat moment.

*Volledigheid* (of *Onvolledig* bij kosten) betekent dat niet elk kwartier
compleet gemeten is, bijvoorbeeld omdat de gateway even uit stond. Bij water
gaat wat de meter in zo'n gat telde niet verloren: de app verdeelt het
verschil tussen de meterstand voor en na het gat gelijk over die kwartieren.
Het totaal klopt dan, alleen de verdeling binnen het gat is geschat. Bij
stroom en gas blijft een gat leeg, omdat hun prijs per uur of dag verschilt.

### CV-ketel

![Het gas per 5 minuten, verdeeld over verwarming en warm water, met daaronder de warmtevraag van tado](img/handleiding/cv-ketel.png)

Heb je een slimme meter met gas en tado, dan staat bij **Verbruik → Gas**
voor *Vandaag*, *Gisteren* en *7 dagen* de kaart **CV-ketel**. De
staven zijn het gas per 5 minuten (bij 7 dagen per uur):

- **Verwarming**: een tado-zone vroeg om warmte;
- **Warm water**: geen zone vroeg om warmte, dus de ketel maakte warm water
  (douchen, de kraan);
- **Onbekend**: van tado was op dat moment niets bekend.

De lijn eronder is de warmtevraag van tado (*Vraag*; met meer kamers de
hoogste). De regel onderaan zegt hoeveel procent van de tijd de ketel brandde,
hoeveel brandbeurten er waren en hoe lang die gemiddeld duurden, de liters per
soort en het vol vermogen van de ketel. Dat vol vermogen leert de app zelf:
een van de grootste hoeveelheden gas die de ketel in de afgelopen week in 5
minuten voor verwarming gebruikte (niet de allergrootste, zodat één uitschieter
het niet bepaalt). Meldt je gasmeter maar eens per uur (DSMR 4), dan staat dat
boven de grafiek en blijven de brandbeurten weg.

Heb je een [energiecontract](#contracten) ingevuld, dan staat bij de liters ook
wat dat gas ongeveer kostte, bijvoorbeeld *verwarming 1,26 m³ · ±€ 1,58 · warm
water 0,12 m³ · ±€ 0,15*. Dat is het gas zelf tegen de prijs van dat moment
(met energiebelasting en btw, ook bij een dynamisch contract); vastrecht en
netbeheer worden niet verdeeld en staan bij de gaskosten. Als je met de muis
op een staaf staat, zie je ook wat het gas van die staaf kostte. Zonder
contract zie je alleen de liters.

Lees het als een schatting:

- het werkt alleen met een slimme meter die het gas elke 5 minuten doorgeeft
  (DSMR 5), en alleen voor de dagen waarvan de gateway nog minuutgegevens
  heeft;
- tado wordt elk kwartier uitgelezen, dus de vraag is grof;
- een ketel die lang op een laag vermogen brandt, lijkt hier een kortere
  brandbeurt op vol vermogen (de regel noemt daarom ook de langst mogelijke
  lengte);
- warm water terwijl een kamer om warmte vraagt, telt als verwarming (en dus
  ook de kosten ervan).

Op het dashboard zet je dezelfde grafiek in een eigen tegel met
[**+ CV-ketel**](#dashboardtegel-maken).

### Vergelijken met eerdere jaren

![Het verbruik per maand van dit contract naast vorig jaar en het gemiddelde](img/handleiding/vk-eerdere-jaren.png)

Met de periode **Vergelijk** zie je of je verbruik of je kosten hoger of
lager liggen dan in eerdere jaren. Je ziet het begin van je huidige contract
tot en met gisteren, per maand, naast **dezelfde dagen** in elk eerder jaar
waarvan er gegevens zijn. Ben je een maand onderweg, dan vergelijk je die
maand; ben je zes maanden onderweg, dan die zes. Een maand die nog loopt telt
in elk jaar tot dezelfde dag (*november (deel)*), zodat je eerlijk vergelijkt.

- Kies bij *Verbruik* wat je vergelijkt: *Stroom afname*, *Teruglevering*,
  *Gas* of *Water*; bij *Kosten* het *Totaal*, *Stroom*, *Gas* of de *Vaste
  kosten* (bij water *Totaal*, *Water* en *Vaste kosten*).
- De grafiek toont dit jaar, vorig jaar en het gemiddelde van de jaren
  daarvoor. Tik in de legenda op een jaar om het te tonen of te verbergen.
- De tabel eronder heeft elk jaar en het verschil met vorig jaar: rood is
  hoger, groen lager. *Tot nu toe* telt de maanden op.
- Een * betekent dat die maand niet helemaal gemeten is; een – dat er geen
  gegevens zijn. Maanden van voor je eerste metingen tellen niet mee in het
  verschil, zodat een jaar dat later begon niet "lager" lijkt.

De kosten zijn wat je toen echt betaalde, met het contract van toen. Duurdere
stroom en meer verbruik tellen dus allebei mee: kijk bij *Verbruik* of je
zuiniger bent geworden. Bij *Verwarming* vergelijk je de lopende
afrekenperiode van ista, tot de laatste dag die ista gemeten heeft.

Dezelfde vergelijking staat in het PDF-rapport, onder *Vergelijking eerdere
jaren*.

### Net

**Overig → Netkwaliteit**, alleen bij de slimme meter en kWh-meters: de spanning, de stroomsterkte en het
vermogen per fase per minuut, en de **netgebeurtenissen** die de slimme meter
telt (spanningsdips, -pieken en stroomstoringen, ook die van toen de gateway
uit stond).

### Kosten

![De kosten van een maand per onderdeel, met de kosten per dag](img/handleiding/vk-kosten.png)

Onder **Kosten** staan vier tabbladen: **Overzicht**, **Voorschot**,
**Contracten** en **Scenario's** (zie hoofdstuk 4). Ze horen bij de hele
aansluiting; kies je een tussenstekker of kWh-meter, dan is er alleen
*Overzicht*. Op *Overzicht* zie je wat je verbruik kostte volgens je contracten: totaal, stroom (met hoeveel
energiebelasting), gas, vaste kosten en teruglevering (negatief: dat krijg je
terug, met tot en met 2026 het salderen). Per uur voor één dag, anders per
dag, maand of jaar.

Kies je een tussenstekker of kWh-meter als apparaat, dan zie je alleen wat
**dat apparaat** kostte: zijn afname tegen je stroomprijs, zonder vaste kosten.

**Onvolledig.** Klik op de tegel *Onvolledig* om te zien wat er ontbreekt en
wat je eraan kunt doen:

![Wat ontbreekt er: de kwartieren zonder meting en met een meterafwijking, elk met wat je kunt doen](img/handleiding/vk-onvolledig.png)

Een periode van één dag is een link naar het verbruik van die dag. Vóór de
eerste meting van een apparaat ontbreekt niets: daar staat alleen wanneer de
metingen beginnen. Eerdere kosten zie je na een import uit de HomeWizard
Energy-app.

---

## 4. Contracten, voorschot en vergelijken

Onder **Verbruik en Kosten → Kosten** staan naast *Overzicht* de tabbladen
**Voorschot**, **Contracten** en **Scenario's**. Wisselen tussen de tabbladen
laat je periode en apparaat staan. Heb je een contract of scenario veranderd
maar nog niet opgeslagen, dan staat er een stip bij het tabblad en vraagt de
app of je weg wilt voordat je de wijziging kwijtraakt.

### Contracten

![Een contract in de lijst](img/handleiding/vk-contracten.png)

Een contract heeft een begindatum (elke dag kan) en eventueel een einddatum;
zonder einddatum loopt het tot het volgende contract. Alle bedragen zijn
**inclusief btw**, zoals op je contract of jaarnota.

- **Contract toevoegen** voor een nieuw contract, bijvoorbeeld bij een andere
  leverancier: dat begint een eigen afrekenjaar.
- **Nieuwe periode** bij een tariefwijziging bij dezelfde leverancier: een
  kopie met een nieuwe begindatum, die doorloopt in hetzelfde afrekenjaar en
  hetzelfde voorschot.
- **Bewerken** opent het formulier in plaats van de lijst; *‹ Alle contracten*
  of *Annuleren* brengt je terug zonder op te slaan:

![Het contractformulier: soort, datums, tarieven, vaste kosten en voorschot](img/handleiding/vk-contract-form.png)

| Veld | Wat vul je in |
|---|---|
| Soort | *Dynamisch* (marktprijs + opslag) of *Vast/variabel* (vaste tarieven, eventueel normaal en dal; dal telt zoals je slimme meter het registreert, dus ook op feestdagen) |
| Stroom en gas apart | aanvinken als stroom en gas een ander soort contract of een andere leverancier hebben; je kiest dan per onderdeel de soort en het voorschot |
| Inkoopopslag / tarief | in cent per kWh of m³, inclusief btw |
| Marktprijs stroom | *Per kwartier* of *Per uur*, zoals je leverancier afrekent |
| Energiebelasting | in cent per kWh en per m³, inclusief btw |
| Teruglevering | vergoeding (+) of terugleverkosten (−) in cent per kWh bovenop de marktprijs |
| Vaste kosten per maand | posten zoals leveringskosten en netbeheer; de vermindering energiebelasting als negatief bedrag. Per post kies je of hij bij *Stroom* of *Gas* hoort (geraden uit de naam); dat bepaalt de vaste kosten bij de soorten *Stroom* en *Gas* |
| Voorschot | het maandbedrag en de dag waarop je betaalt; niet aanvinken als je achteraf betaalt (zoals bij Tibber) |
| Verwacht jaarverbruik | optioneel: helpt de prognose als je net begint of iets verandert (warmtepomp, zonnepanelen) |

### Voorschot

![De voorschotkaart: betaald, kosten, stand, verwachte afrekening en advies](img/handleiding/vk-voorschot.png)

Het voorschot hoort bij de afrekenperiode van je contract, niet bij de
periode die je bij *Overzicht* kiest; daarom heeft dit tabblad geen keuze van
de periode. Met een voorschot zie je per afrekenperiode:

- wat je tot nu toe **betaald** hebt en wat het **gekost** heeft, en hoe je
  ervoor staat;
- de **verwachte vaste kosten** en **verbruikskosten** van de hele periode;
- wat je bij de afrekening **verwacht** bij te betalen of terug te krijgen,
  met een marge;
- een **advies** voor het maandbedrag om op nul uit te komen.

De rest van de periode schat de app met het **verwacht jaarverbruik** uit het
contract als je dat invult. Anders volgt hij je verbruik van dezelfde dagen
in de **vorige periode** (de 12 maanden vóór deze afrekenperiode), als daarvan
minstens 90% gemeten of geïmporteerd is; gebruik je tot nu toe stelselmatig
meer of minder, dan houdt hij daar rekening mee. Voor gas en voor de stroom
van een airco met een gekoppelde meter rekent hij met het **weer**: met
normaal weer voor de rest van de periode (het gemiddelde van de laatste 20
jaar, van het KNMI) in plaats van het weer van vorig jaar,
en een zachte winter telt niet als zuiniger stoken. Is er geen van beide, dan
toont de kaart geen prognose maar zegt hij wat er ontbreekt: vul dan het
jaarverbruik in, of importeer je historie (hoofdstuk 10).

Onder de prognose staan de **percentages** waarmee hij rekent, zoals de
marge op je verbruik en, bij een dynamisch contract, op de marktprijzen. Je
ziet of ze berekend zijn uit je metingen, standaard zijn of zelf ingesteld;
met *Aanpassen onder Instellingen* kom je bij de plek waar je ze wijzigt.

### Vergelijken

![Werkelijke kosten per maand naast die van een vast contract](img/handleiding/vk-vergelijken.png)

Wat had je betaald met een ander contract? Op het tabblad **Scenario's** maak je met **Scenario toevoegen** (of
**Mijn contract als startpunt**) maak je een contract zonder datums met andere
tarieven. Per maand zie je je werkelijke kosten naast die van elk scenario,
en onderaan het verschil. Kies boven de tabel de periode: de afgelopen 12
maanden, dit jaar of vorig jaar. Vink je bij een scenario *Rekenen met de
regels van 2027* aan, dan zie je wat dezelfde periode zonder salderen zou
kosten.

Een scenario is een terugblik met je echte verbruik; het telt nooit mee in je
kosten of voorschot.

### Energieadvies

Wanneer draait een apparaat het goedkoopst? Open **Energieadvies** (de tegel op
het dashboard of `#/advies`). Links staan vier onderdelen: **Adviezen**,
**Klimaatadvies**, **Apparaten en profielen** en **Instellingen**. Op de
telefoon kies je eerst het onderdeel; *‹ Energieadvies* brengt je terug.

![Energieadvies: het advies per apparaat voor vandaag of morgen](img/handleiding/advies-adviezen.png)

#### Apparaten en profielen

Voeg per apparaat een profiel toe met **+ Apparaat toevoegen**: kies het soort
apparaat (wasmachine, droger, vaatwasser, airco, boiler of overig) en waar het
op zit.

- **Een eigen meter** (een stekker of kWh-meter waar alleen dit apparaat op
  zit): de app leert dan zelf hoeveel energie een keer draaien kost, hoe lang
  het duurt, hoe vaak en op welke dagen en uren je het meestal gebruikt. Kies je
  een meter met historie, dan zegt het formulier sinds wanneer die meet; na het
  opslaan vult de app de waarden binnen een paar seconden zelf in uit (het
  laatste jaar van) die metingen. De velden in het formulier zijn alleen voor
  een eigen waarde; laat ze leeg om alles uit de metingen te halen. Vink
  *Gedeelde meter* aan als er meer apparaten op dezelfde meter zitten; de app
  gebruikt die meting dan niet en leert het patroon alleen uit je registraties.
- **Geen meter**: vul zelf de energie per keer in (of het vermogen en de duur,
  niet allebei) en eventueel hoe vaak en wanneer. Weet je de energie niet, dan
  laat *Typische waarde tonen* de gangbare bandbreedte voor dat soort apparaat
  zien. Pas als je op *Gebruik als schatting* klikt, rekent de app daarmee; het
  profiel toont die waarde dan als *standaard geschat*, niet als meting.

Bij een airco of andere verwarming of koeling leert de app het verbruik per dag
en hoe dat met de buitentemperatuur meegaat. Daarvoor geeft het geen
verschuifadvies. Heb je de airco ook als plugin gekoppeld, kies dan bij
*Activiteit uit airco-plugin* welk apparaat het is: de app neemt dan de
aan/uit-tijden en of hij verwarmde of koelde uit de airco. Dat zijn tijden,
geen energiemeting. Is er in de plugin een stekker of meter aan de airco
gekoppeld, dan stelt het formulier voor die als energiemeter te gebruiken.
Zonder meter vul je het gemiddelde vermogen in; de app rekent dat maal de
aan-uren uit de airco. Dat blijft een aanname (*opgegeven vermogen*).

![De lijst met apparaten: status, betrouwbaarheid en de voortgang van het leren](img/handleiding/advies-apparaten.png)

Een apparaat dat nog leert, toont hoeveel bruikbare cycli (of gemeten dagen) er
al zijn en hoeveel er minstens nodig zijn. De status zegt waar de waarden
vandaan komen: *Automatisch* (geleerd), *In opbouw*, *Handmatig* of *Gemengd*;
eronder staat hoe zeker ze zijn: *Betrouwbaar*, *Redelijk* of *Aanname* (zonder
meter). *Wordt opnieuw geanalyseerd* betekent dat de app opnieuw begint,
bijvoorbeeld na een andere meter of een ander type, gewijzigde
gebruiksmomenten of *Opnieuw analyseren*; tot de analyse klaar is, toont het
profiel geen oude geleerde waarden.

Kwam een apparaat uit je oude energieadvies, dan staat er soms *Uit oud
profiel overgenomen — controleer* bij. Op het profiel staat dan welke oude
waarden geen vaste plek kregen en waarom. Vul ze onder **Aanpassen** in en sla
op, of kies *Gezien, melding sluiten*.

Het **profiel** van een apparaat laat zien:

- de belangrijkste waarden en een weekpatroon (dag × uur): donkerder is vaker,
  gearceerd betekent *onbekend (niet gemeten)*, iets anders dan *gemeten, geen
  gebruik*. Een rondje is een start die je zelf registreerde zonder meting;
- het verbruik per maand, met een gestreepte staaf voor een maand die niet
  helemaal gemeten is en een stippellijn voor een maand met alleen
  registraties (*geen meting*);
- waarden die alleen uit je registraties komen, zijn een ondergrens: *minstens
  2× per week (alleen uit registraties)*, met *Aanname · laag* als
  betrouwbaarheid. Een registratie bewijst dat je het apparaat gebruikte, niet
  dat je het op andere momenten niet gebruikte;
- bij verwarming en koeling het verbruik per dag naast de buitentemperatuur;
  met een airco-plugin ook per moment of hij verwarmde of koelde, hoeveel uur
  hij per dag en per week aan stond, en de temperatuurrelatie apart voor
  verwarmen en koelen;
- per waarde de herkomst (gemeten, handmatig, standaard) en de betrouwbaarheid.
  Leert de app iets anders dan een vastgezette eigen waarde, dan staat dat
  eronder (*automatisch: …*). **Vastzetten** houdt een waarde vast; **Terug
  naar automatisch** laat de app hem weer leren;
- *Hoe wordt dit berekend?*: welke periode, hoeveel cycli wegvielen door
  meetgaten en welke regel een cyclus afbakent;
- de **gebruiksmomenten**. Bij een gemeten moment kies je *Klopt* of *Klopt
  niet*, *Corrigeren*, of onder ⋯ *Splitsen* en *Samenvoegen met vorige* (als
  ze samen binnen een etmaal vallen). Een samengevoegd moment staat er nog met
  *samengevoegd met …* en telt verder mee in het andere moment. Met
  **Gebruik registreren** voeg je zelf een keer gebruik toe, bijvoorbeeld als
  het apparaat geen meter heeft.

![Het profiel van een apparaat met weekpatroon, maanden en waarden](img/handleiding/advies-profiel.png)

Met ⋯ bovenaan het profiel pauzeer je het leren, laat je de app opnieuw
analyseren of wis je de leerhistorie. Je eigen, vastgezette waarden blijven
daarbij staan, tenzij je bij het wissen *Handmatige waarden en registraties
bewaren* uitvinkt. **Aanpassen** opent het
formulier; daar stel je ook in wanneer het apparaat mag draaien (tot vier
tijdvensters, stille uren, uiterlijk klaar om) en of je een melding wilt.

![Een apparaat aanpassen: soort, meter, waarden en wanneer het mag draaien](img/handleiding/advies-bewerken.png)

#### Adviezen

Kies **Vandaag** of **Morgen**. Voor een weekoverzicht zet je onder
**Energieadvies › Instellingen › Meter en contract** de stroomprijsverwachting
van RuneFlow aan en kies je **Opslaan**. Het ophalen kan een minuut duren.
De bron is gratis voor privégebruik. Voor commercieel gebruik is een
[licentie](https://runeflow.eu/docs/) nodig.

Bij voldoende prijsdekking kies je direct uit vandaag en de zeven
volgende kalenderdagen. De prijsverwachting blijft bruikbaar
tot maximaal zestien uur na aanmaak. Dat is een voorlopige grens van HEW.
De laatste controle kan recenter zijn dan het model. Bij een storing blijft
de vorige versie binnen die grens bruikbaar zolang er uren beschikbaar zijn.

De dagknoppen tonen de gemiddelde afnameprijs in €/kWh over de beschikbare
kwartieren. Open een dag voor het voordeligste volledige klokuur en de
uurprijzen. **Gemengd** betekent dat een deel van de prijzen bevestigd is.
**Voorlopig** betekent dat het advies nog kan veranderen. De band bij een
voorspelling geeft een indicatie van de onzekerheid. Controleer het advies
opnieuw zodra de marktprijzen zijn gepubliceerd. Alleen dan kan een advies
op bevestigde prijzen berusten. Je tijdvensters, stille uren en uiterste
eindtijden blijven gelden. Een dag kiezen geeft geen toestemming om een
apparaat te starten.

Bij **Klimaatadvies** zie je ook de verwarmingstarieven voor de week.
Zonder bekend gastarief of ingestelde aannames ontbreekt de vergelijking.
Het comfortadvies zelf blijft binnen de komende 24 uur. Onder **Kwaliteit
van de voorspellingen** bij Adviezen zie je per dag vooruit de gemiddelde
absolute fout (MAE), de gemiddelde afwijking (bias) en het aantal vergeleken
uren. De dekking geeft aan hoeveel van de meetbare uren een voorspelling
hadden. Al bekende en te laat ontvangen uren vallen erbuiten. Een voorspelling
kan nog wachten op een marktprijs. Ontbreekt na afloop de volledige marktprijs,
dan zie je dat apart. Wacht met conclusies tot er voldoende vergelijkingen zijn.

Elk apparaat dat je volgt staat er altijd,
ook als er niets te verschuiven valt, met:

- **Gebruikelijk**: wanneer je het die dag meestal start (geleerd uit het
  weekpatroon), en wat een run dan kost;
- **Vroegst** (alleen zonder vaste gebruikelijke tijd): het eerste moment dat
  binnen je voorwaarden past, *ter vergelijking*. Dat is geen startadvies;
- **Advies**: wanneer je het het beste start, met de geschatte kosten en de
  **duur**. Het venster omvat de hele run, naar boven afgerond op kwartieren;
  is het langer dan de duur zelf, dan staat er *duurt tot ca. … (ruim
  genomen)*;
- de **conclusie**: *€ 0,17 goedkoper* als verschuiven loont, of *Geen
  verschuiving nodig*. Dan is je gebruikelijke tijd het advies. Zonder vaste
  tijd heet dat *Geen duidelijk goedkoper moment*: je kiest zelf. Is een ander
  moment net iets goedkoper, maar minder dan je minimale besparing, dan zegt
  *Waarom* dat, en blijft niet verschuiven het advies;
- **Waarom**, **Patroon**, **Onzekerheid** en **Bron**: de reden, je
  vaakste moment van de week en de gebruikelijke start op de gekozen dag, de bandbreedte van de besparing en waar de cijfers
  vandaan komen (*verbruik geleerd*, *handmatig* of *geschat*; *tijd geleerd* of
  *geen vaste tijd*).

Is er geen advies, dan staat er waarom, zonder verzonnen tijd of bedrag:

- *Normaal niet op zaterdag*: volgens je weekpatroon gebruik je het apparaat
  die dag niet, dus de app raadt niet aan het aan te zetten;
- *vandaag voorbij* bij Gebruikelijk: je gebruikelijke tijd is al geweest.
  Draai je het vandaag toch nog, dan staat erbij vanaf wanneer (*Nog
  mogelijk*);
- *Voorlopig € … goedkoper*: met de prijzen die al bekend zijn, is een ander
  moment in elk scenario minstens je minimale besparing goedkoper. Dat staat
  als advies, maar het kan nog goedkoper worden zodra alle prijzen van die
  dag bekend zijn (geen melding). Is de besparing niet in elk scenario zeker,
  dan staat het andere moment er alleen bij als *mogelijk goedkoper*;
- *Verschuiven staat uit*: geen advies, maar je gebruikelijke tijd (met de
  kosten als die bekend zijn) blijft zichtbaar;
- *Gebruikelijke tijd valt buiten je voorwaarden* of *Prijs gebruikelijke
  tijd nog onbekend*: dan staat er het vroegst mogelijke moment ter
  vergelijking, met de reden;
- *Prijzen nog niet bekend*: de prijzen voor morgen komen meestal na 13:00.
  Zijn ze maar voor een deel bekend, dan staat bovenaan tot wanneer;
- *Profiel in opbouw* of *Te weinig gegevens*: met de voortgang van het leren;
- *Geen verschuifadvies* bij continu of variabel gebruik, zoals een airco.

![Adviezen op de telefoon: per apparaat gebruikelijk, advies, duur, besparing en waarom](img/handleiding/advies-adviezen-telefoon.png)

- Een advies met **voorlopig** of **scenario** erbij is nog niet zeker.
  Voorlopig betekent dat niet alle prijzen voor een andere start bekend zijn.
  Een scenario betekent dat de kosten afhangen van teruglevering die nog niet
  bekend is; vink onder **Instellingen** *Alleen stroom van het net* aan als
  dat voor je meter geldt, dan worden de bedragen definitief. Op een scenario
  verschuif je niet.
- Een venster dat al begonnen is of na *geldig tot* ligt, wordt niet als
  actueel getoond.
- Met de knoppen onder een advies laat je weten wat je ermee deed
  (*Relevant*, *Niet relevant*, *Gepland*, *Uitgevoerd*).
- Zit het apparaat op een schakelbare stekker, dan maakt
  **Conceptautomatisering** een automatisering die de stekker op het
  adviesmoment aanzet. Die is nog niet opgeslagen: controleer hem eerst. Een
  apparaat start daar alleen van als het klaarstaat en na stroomuitval doorgaat.

Het advies stuurt zelf niets aan: je zet het apparaat zelf aan.

Op het dashboard laat de tegel *Energieadvies* hetzelfde advies kort zien: per
apparaat een regel met de conclusie, de gebruikelijke en de geadviseerde tijd
met de kosten, en hoe betrouwbaar het profiel is. Met **Vandaag** en
**Morgen** wissel je van dag. Volg je meer dan vier apparaten, dan klap je de
rest open onder *Nog … apparaten*. Daaronder staat per klimaatzone het advies
of de prognose.

![De tegel Energieadvies op het dashboard: per apparaat de gebruikelijke en de geadviseerde tijd](img/handleiding/advies-tegel.png)

![De tegel Energieadvies op de telefoon](img/handleiding/advies-tegel-telefoon.png)

Hoeft geen enkel apparaat te verschuiven, dan staan ze er toch allemaal, elk
met zijn eigen conclusie:

![De tegel Energieadvies zonder verschuiving: elk apparaat met zijn tijd en kosten](img/handleiding/advies-tegel-geen-verschuiving.png)

#### Instellingen

- **Leren**: met *Automatisch leren voor nieuwe apparaten met een meter* leert
  een nieuw apparaat met een stekker of kWh-meter vanzelf. Zet je dit uit, dan
  begint een nieuw apparaat met het leren op pauze. Per apparaat pauzeer of
  hervat je het leren via ⋯ op zijn profiel; je eigen, handmatige waarden
  blijven altijd staan.
- **Meldingen**: *Melding bij een advies* is de standaard voor een nieuw
  apparaat (uit, tenzij je hem aanzet), net als de **Minimale besparing**: een
  verschuiving die minder oplevert, wordt niet geadviseerd. Per apparaat pas je
  beide aan onder **Aanpassen**; de lijst *Per apparaat* laat zien wat elk
  apparaat nu heeft. Je krijgt hooguit één melding per apparaat per dag,
  alleen voor een zeker advies, ongeveer twee uur voor de goedkoopste start.
- **Meter en contract**: de P1-meter voor de prijsberekening (alleen nodig bij
  meer dan één) en *Alleen stroom van het net*.
- **Comfort per zone**: de gewenste temperaturen en grenzen van elke
  klimaatzone (zie [Klimaatadvies](#klimaatadvies)).
- **Verwarming**: vergelijk gas met een warmtepomp. Dat is een scenario bij een
  gelijkmatige warmtevraag, geen advies voor vandaag. Je vult daarvoor je eigen
  aannames in.

![Instellingen van Energieadvies: leren en meldingen](img/handleiding/advies-instellingen.png)

#### Klimaatadvies

Hoe warm is een kamer straks, hoe lang duurt opwarmen en kan het goedkoper?
Daarvoor leert de app per **zone** (een ruimte met een temperatuursensor en
de airco, radiator of CV die haar verwarmt of koelt) hoe snel ze opwarmt en
afkoelt. Met de weersverwachting en de stroomprijzen per kwartier maakt hij
daaruit een prognose bij je eigen schema, en waar het loont een advies om
eerder of later te starten. De app stuurt niets aan: je zet de airco of
verwarming zelf aan of past je eigen schema aan.

**Zones.** Onder **Apparaten en profielen** staat onder je apparaten de lijst
*Ruimtes en zones*. De app stelt zones voor uit je koppelingen (een airco met
een kamersensor, een tado-zone, een radiator); met *Overnemen* of **Zone
toevoegen** kies je de naam, de temperatuursensor van de ruimte en de bronnen.
Een gekoppelde externe sensor (bijvoorbeeld tado) gaat voor de eigen sensor
van de airco; de retourlucht van een airco meet tijdens verwarmen te hoog en
geeft geen stellig advies. De CV is één bron voor de hele woning: kies *CV
zonder meting* als je de ketel niet meet (bijvoorbeeld bij collectieve
verwarming); hij telt dan alleen als achtergrondwarmte, zonder kosten. Zijn
twee zones open met elkaar verbonden (trap, open deur), vink dan *Gekoppeld
met een andere zone* aan: het advies blijft dan indicatief.

**Thermisch profiel.** Klik op een zone voor wat de app leerde: hoe snel de
kamer zonder verwarming afkoelt, hoeveel elke bron haar na 30 minuten, 1 uur
en 2 uur opwarmt, de naloop na uitzetten en (alleen met een eigen meter) de
energie per graad en per uur. Per waarde zie je de herkomst (*gemeten*,
*handmatig*, *in opbouw*), de betrouwbaarheid en de spreiding. Zolang er minder
dan vijf bruikbare momenten zijn, staat er hoeveel er al gezien zijn.
**Vastzetten** houdt een waarde vast, **Eigen waarde** vult zelf een aanname
in; met ⋯ pauzeer je het leren, laat je opnieuw analyseren of wis je wat
geleerd is (je eigen waarden blijven staan, tenzij je dat uitvinkt).
*Modelkwaliteit* vergelijkt de prognose met eenvoudige voorspellingen
("gelijk blijven", "zelfde uur gisteren"); waar het model niet beter is,
toont de app geen lijn. *Leerkwaliteit* rekent eerdere prognoses na tegen wat
er werkelijk gemeten is; percentages verschijnen pas na 30 nagerekende
prognoses.

![Het thermisch profiel van een zone: waarden met herkomst en betrouwbaarheid](img/handleiding/advies-zone-profiel.png)

**Comfort.** Onder **Instellingen** › *Comfort per zone* stel je per zone de
gewenste temperatuur per tijdvak in (bijvoorbeeld ma–vr 07:00 20 °C en 22:30
16 °C), de bandbreedte, een nachtminimum, een maximum bij koelen, perioden
dat je weg bent en hoeveel eerder of later een bron mag starten. Zonder
flexibiliteit is er alleen een prognose, geen advies. Met **Voorstel uit mijn
apparaten** stelt de app een schema voor uit wat je airco, radiator of
thermostaat in de laatste 4 weken meestal deed (werkdagen en het weekend apart,
met op hoeveel dagen het zo was; *uit* wordt je nachtminimum). Pas na
**Overnemen** en **Opslaan** wordt het je schema; controleer het eerst, want
de stand van een apparaat is niet altijd wat je wilt. De app verandert je
comfortgrenzen nooit zelf.

![Comfort per zone: tijdvakken, grenzen en flexibiliteit](img/handleiding/advies-comfort.png)

**Het advies.** Onder **Klimaatadvies** kies je de zone. Bovenaan staan de
temperatuur binnen nu (met waar die vandaan komt: een externe kamersensor, de
sensor in het apparaat of de retourlucht van de airco), buiten nu, de volgende
gewenste temperatuur en hoe ver het profiel is. Daaronder:

- **een advies**, bijvoorbeeld *Airco morgen 02:45 aanzetten in plaats van
  04:15*, met het verwachte voordeel en het bedrag in het *conservatieve
  scenario* (trage opwarming, kouder weer). Dat is een scenario, geen kans.
  *Indicatief* betekent dat alleen het middenscenario het doel haalt;
- of **Geen besparingsadvies, wel prognose**: de verwachte temperatuur op het
  doel, de opwarmtijd, de energie en de verwachte kosten met je eigen schema,
  met de reden waarom eerder of later starten niet loont. Wat niet
  betrouwbaar te zeggen is, staat er als *onbekend* met de reden;
- de tabel met de strategieën (je eigen schema, het advies en per soort het
  beste alternatief; *Alle vergeleken startmomenten* toont ze allemaal; de CV
  wordt niet vergeleken zolang zijn gas niet per graad gemeten is), hoe lang
  het advies geldt, het risico en de betrouwbaarheid van het profiel
  (*Betrouwbaarheid redelijk*);
- drie grafieken onder elkaar op dezelfde tijdas: de buitenverwachting, de
  stroomprijs per kwartier (gekleurd waar je eigen schema of het advies
  verwarmt; een negatieve prijs staat onder de lijn van € 0, een onbekende
  blijft leeg; heb je een CV, dan staat erbij waarom de gasprijs er niet in
  staat) en binnen: de verwachte temperatuur met je eigen schema en met het
  advies (gestreept), de band tussen het conservatieve en het gunstige
  scenario, de comfortband op het doel, het nachtminimum en de gemeten
  temperatuur nu (doorgetrokken). Is het model voor de zone nog niet beter
  dan een eenvoudige voorspelling, dan blijft de binnenlijn leeg met de
  reden erbij en is de temperatuur op het doel *onbekend*; de energie en de
  kosten staan er wel.

Rust de energie op een waarde die je zelf invulde (en nog niet op wat de
app leerde), dan staat er *op basis van jouw aanname* bij. Hangen de kosten
af van teruglevering die nog niet bekend is, dan is het advies hoogstens
*indicatief*. Dat geldt ook als de naloop van een bron (een airco die na
het uitzetten nog even doorblaast) samenvalt met een andere bron die aan
staat, zoals de CV: die combinatie heeft de app nooit zo gemeten. Komt de temperatuur van een zone alleen van de retourlucht van
de airco, dan staat er *Geen klimaatadvies mogelijk* met het label *Sensor
niet representatief*: koppel dan een kamersensor.

Bedragen zijn altijd *verwacht*: een verwacht voordeel is geen besparing. Wat
je werkelijk deed en verbruikte, zie je achteraf bij het profiel
(*gerealiseerd* alleen als je het advies volgde en het gemeten is). Is de
weersverwachting niet actueel, dan geeft de app geen klimaatadvies; de andere
adviezen blijven geldig.

![Klimaatadvies: geen besparingsadvies, wel een prognose met energie, kosten en de strategieën](img/handleiding/advies-klimaat.png)

De tegel *Energieadvies* op het dashboard toont per zone een regel met het
advies of de prognose, of dat de app nog leert.

De uitgebreide uitleg staat in de referentie, [HANDLEIDING.md](HANDLEIDING.md)
(sectie *Energieadvies*).

---

## 5. Water en verwarming

### Water

![Waterkosten per maand over een jaar](img/handleiding/vk-water.png)

Kies in het menu *Water* onder *Verbruik* of *Kosten*. Water heeft eigen contracten met dezelfde opbouw:
een tarief en de belasting op leidingwater per m³ (die belasting telt over de
eerste 300 m³ per jaar), vastrecht per maand en een voorschot. Rioolheffing en
waterschapsheffing voeg je toe als vaste post als je ze wilt meetellen.

### Verwarming (ista)

Heb je ista-meters op je radiatoren en een account op mijn.ista.nl, voeg dan
de plugin *ista (verwarming)* toe onder [Instellingen](#10-instellingen). Kies
daarna in het menu *Verwarming* onder *Verbruik* of *Kosten*.

![Verwarmingsverbruik per dag in eenheden, naast vorig jaar en het gebouwgemiddelde](img/handleiding/vk-verwarming-verbruik.png)

- **Verbruik** in *eenheden* (waarop ista afrekent) of in *tikken* (wat de
  meter telde), naast dezelfde dagen vorig jaar en het gebouwgemiddelde. In
  plaats van een apparaat kies je een kamer, of de hele aansluiting (alle
  kamers).
- ista heeft alleen dagstanden die achterlopen; *Vandaag* bestaat hier niet.
  De eerste keer ophalen duurt zo'n half uur; daarna werkt de gateway elke
  ochtend bij. **Nu bijwerken** haalt meteen op.
- De app toont alleen wat ista echt gemeten heeft (*Gemeten t/m …*). Heeft
  ista de radiatoren een paar dagen niet uitgelezen, dan tellen die dagen
  nergens mee: niet bij het verbruik, de kosten, het voorschot, het
  gebouwgemiddelde of op het dashboard. Je hoeft niets te doen: zodra ista de
  echte standen heeft, vult de gateway ze vanzelf aan.

![Verwarmingskosten van de maand met de voorschotkaart van ista](img/handleiding/vk-verwarming-kosten.png)

- **Kosten**: op het tabblad *Contracten* voer je per afrekenperiode (1 juli tot en met 30 juni) een
  verwarmingscontract in met je vloeroppervlak, je voorschot en, zodra je die
  hebt, de getallen van de jaarafrekening. Neem daarbij de totalen van het
  hele complex over (alle woningen samen), niet de prijzen per eenheid of per
  dm²: die rekent de app zelf uit en laat ze in het formulier zien. Daarna
  toont het contract wat je bijbetaalt of terugkrijgt (afrekening min je
  betaalde voorschot), zodat je dat met de afrekening kunt vergelijken. Tot dan
  rekent de app met de prijzen van de vorige afrekening. De voorschotkaart (tabblad *Voorschot*) werkt zoals bij energie.
- **Kosten per kamer**: kies bij *Kamer* een kamer in plaats van *Hele
  aansluiting*. Je ziet dan alleen de verwarmingskosten van die kamer: haar
  eenheden × de prijs per eenheid. Vaste kosten, contracten en voorschot
  horen bij de hele aansluiting en staan daar. Heeft een kamer meer
  radiatoren, dan kies je ze samen (*Woonkamer (2 radiatoren)*) of elk apart
  (*Woonkamer · radiator 2*). Is er voor
  een paar dagen nog geen prijs, dan zie je de eenheden wel en staat er
  *geen prijs per eenheid*.

---

## 6. Meldingen

Een melding stuurt een pushbericht naar je telefoon of computer, ook als de
app dicht is.

### Meldingen aanzetten

![Meldingen aanzetten op dit apparaat](img/handleiding/meld-aanzetten.png)

Klik op elk apparaat waarop je meldingen wilt krijgen op **Meldingen
aanzetten**; er komt meteen een testmelding. Dit werkt alleen als de app via
**https** geopend is (zie
[Overal bereikbaar](../README.md#overal-bereikbaar-en-als-app)), en op een
iPhone alleen vanuit de app op het beginscherm (iOS 16.4 of nieuwer).

### Een melding maken

Begin het makkelijkst met een **voorbeeld**; er staan alleen voorbeelden
waarvoor je de apparaten hebt:

![Voorbeelden van meldingen](img/handleiding/meld-voorbeelden.png)

Of klik op **Nieuwe melding**:

![Het formulier van een melding: als, gedurende, dan](img/handleiding/meld-form.png)

- **Als**: een of meer voorwaarden, die allemaal moeten gelden of waarvan er
  één genoeg is. Een voorwaarde vergelijkt een waarde met een getal of met een
  andere waarde: het vermogen van een apparaat, het verbruik van vandaag, een
  temperatuur, de stroom- of gasprijs (*kaal* of *all-in*), *uren vandaag
  goedkoper*, een tijdvenster, of een apparaat dat offline gaat. Rechts staat
  de waarde van nu.
- **Gedurende**: zo lang moet het onafgebroken gelden; 0 is meteen.
- **Dan**: de pushmelding, met eventueel een eigen tekst.

![Meldingen in de lijst, met hun stand](img/handleiding/meld-lijst.png)

Een melding gaat **één keer** af en pas weer nadat de voorwaarden een keer
niet golden. Zo meldt *Wasmachine klaar* alleen na een wasbeurt en niet de
hele dag dat de wasmachine uit staat. Op de kaart staat de stand (*Klaar om
af te gaan*, *Voorwaarden gelden; wacht tot ze een keer niet gelden*) en
wanneer hij het laatst afging.

---

## 7. Automatisering

Een automatisering doet iets: een tussenstekker aan- of uitzetten, een airco,
tado of Tuya-apparaat bedienen, eventueel met een pushmelding. Ze werkt zoals
een melding (voorwaarden, gedurende), met acties in plaats van alleen een
bericht. Haar pushmelding is kort: de naam van de automatisering en de reden,
zoals *Afgegaan.*, *Bijgeregeld van 21 °C naar 21,5 °C.* of *Gestopt.*

Het scherm werkt zoals Instellingen. Links staat de lijst met een zoekveld en
**+ Nieuwe automatisering**, in twee groepen: *Automatische regels* en
*Handmatige acties*. Bij elke automatisering staat wat ze nu doet, met een
bolletje en in woorden (*Klaar om af te gaan*, *Regelt · 18,9 °C*,
*Uitgeschakeld*). Rechts staat de gekozen automatisering: haar naam, haar
toestand en de schakelaar **Ingeschakeld**; onder **⋯** staan *Kopiëren* en
*Verwijderen*. Een handmatige actie heeft daar ook **Handmatig uitvoeren**,
los van het in- en uitschakelen. Daaronder staan drie tabbladen:

- **Overzicht**: wat de automatisering doet, in gewone zinnen: de
  voorwaarden en hoe lang ze moeten gelden, de acties genummerd in de
  volgorde waarin ze worden uitgevoerd, en wat er gebeurt als de voorwaarden
  niet meer gelden. Bij regelen staan hier doel en marge met − en +, en een
  balk met doel ± marge en de gemeten temperatuur.
- **Bewerken**: het formulier (zie hieronder).
- **Grafiek**: de laatste 24 uur, alleen bij een automatisering die in die
  tijd heeft geregeld.

Op een telefoon zie je eerst de lijst; tik een automatisering aan voor haar
details en ga terug met *‹ Alle automatiseringen*.

![Automatisering: links de lijst, rechts de automatisering die de woonkamer met de airco op temperatuur houdt, met doel en marge](img/handleiding/auto-kaart.png)

**+ Nieuwe automatisering** biedt *Leeg beginnen* en de voorbeelden die bij
je apparaten passen, elk met wat het doet.

Een **nieuwe** automatisering kijkt meteen naar de situatie van dat moment.
Pas je er een aan die al is afgegaan, dan gaat hij niet opnieuw af: een
wachtstap of het regelen loopt gewoon door met de nieuwe instellingen. Een plugin-apparaat bedienen kan pas als je bij die plugin
*Bediening toestaan* hebt aangezet onder [Instellingen](#10-instellingen).

![Het formulier van een automatisering met een wachtstap en regelen](img/handleiding/auto-form.png)

Het formulier heeft vijf kaarten: **Algemeen** (naam, automatisch of
handmatig starten), **Als** (de voorwaarden en hoe lang ze moeten gelden),
**Dan** (de acties, genummerd in hun volgorde: klik een actie open om haar
te wijzigen of verwijder haar met ×),
**Als de voorwaarden niet meer gelden** (bij een handmatige actie: *Bij
uitzetten*) en **Pushmeldingen** (de tekst van het bericht). Wat je typt
blijft staan terwijl de lijst bijwerkt, ook als je naar een ander tabblad
gaat; ga je weg zonder op te slaan, dan vraagt de app het eerst.

- **+ Socket schakelen**, **+ Apparaat bedienen** en **+ Pushmelding**: de
  acties. Ze staan op een vaste plek: eerst de sockets, dan de apparaten en
  als laatste de pushmelding (één per deel). Met de pijltjes wissel je twee
  sockets of twee apparaten van plaats.
- **Als de voorwaarden niet meer gelden**: acties voor daarna, bijvoorbeeld de
  airco weer uit of de CV terug op schema.
- **+ Wachtstap**: wacht tot iets geldt (hooguit een aantal minuten) of een
  vaste tijd, en voer dan de volgende acties uit. Bijvoorbeeld: eerst de CV
  hoger, en als het na 30 minuten nog niet warm genoeg is de airco erbij.
  De acties na een wachtstap staan ingesprongen onder *Daarna*, met hun eigen
  knoppen om er een toe te voegen. Verwijder je de wachtstap, dan gaan die
  acties mee.
  Gelden de voorwaarden tijdens het wachten niet meer en heeft de
  automatisering acties voor dat geval, dan stopt het wachten: de acties
  daarna gaan niet meer af.
- **+ Regelen** (altijd de laatste actie): houdt een meetwaarde (bijvoorbeeld de kamertemperatuur van tado)
  op een **doel ± marge** door de temperatuur van een airco of elektrische
  radiator elke zoveel minuten een stap omhoog of omlaag te zetten. Met
  *apparaat op doel +* vul je in hoeveel hoger het apparaat moet staan dan
  het doel (een airco aan het plafond staat vaak 1 à 2 graden hoger); bij
  *Ondergrens* en *Bovengrens* hoe ver hij onder en boven het doel mag (standaard 2,
  dus bij doel 19 tussen 17 en 21 °C; de afwijking verschuift dat niet).
  Zonder boost begint het apparaat op doel + afwijking (bij doel 19 en +1
  dus op 20 °C). Met **Eerst snel naar het doel** gaat het apparaat bij een te koude
  kamer eerst helemaal omhoog (bij te warm helemaal omlaag) en, zodra de kamer
  bijna op het doel is, naar doel + afwijking; daarna regelt hij in stappen.
  De velden staan in vier groepen: *Gewenste kamertemperatuur* (meetbron,
  doel en marge), *Apparaatinstellingen* (apparaat, correctie, de
  startwaarde en de grenzen die daaruit volgen), *Regelgedrag* (hoe vaak en
  hoe grote stappen, eerst snel naar het doel) en *Stoppen en meldingen*.
  Doel en marge pas je daarna op Overzicht aan met − en +; het bereik schuift
  mee. Pas je tijdens het regelen de automatisering aan (op Overzicht of
  onder Bewerken), dan gaat het regelen gewoon door met de nieuwe waarden; staat de airco dan buiten het nieuwe bereik, dan zet hij
  die bij de volgende controle erbinnen. Op het tabblad *Grafiek* zie je de gemeten temperatuur, de stand van de airco en
  het doel; gekleurd zijn de tijden waarin deze automatisering regelde. De
  grafiek staat alleen bij een automatisering die de laatste 24 uur heeft
  geregeld, niet bij een andere die dezelfde airco gebruikt. Wil je het regelen controleren, zet dan *Pushmelding bij elke
  stap* aan: je krijgt dan een bericht bij elke stap en als het regelen stopt.
  Na elke opdracht aan de airco of tado kijkt de gateway of de nieuwe stand
  is doorgekomen; zo niet, dan probeert hij het nog twee keer. Lukt het dan
  nog niet, dan krijg je een pushmelding.

### Handmatige acties

Kies je in het formulier bij **Starten** *handmatig, vanaf het dashboard*,
dan heeft de automatisering geen voorwaarden: je zet hem zelf aan en uit, met
*Handmatig uitvoeren* onder Automatisering of op een
[dashboardtegel](#dashboardtegel-maken). Zo bedien je
met één schakelaar meerdere apparaten, of laat je de airco de kamer op
temperatuur houden wanneer jij dat wilt. Bijvoorbeeld *Woonkamer warm*: airco
aan en regelen tot de kamer 19 °C is, en **bij uitzetten** de airco weer uit.

- **Aan** doet wat een automatisering doet als ze afgaat: de acties, de
  wachtstap en het regelen. Doel en marge pas je aan met − en + op
  Overzicht; op de tegel alleen het doel. **Uit** voert de acties *bij uitzetten* uit en stopt het regelen.
- Heeft de actie niets bij uitzetten, geen wachtstap en geen regelen
  (bijvoorbeeld *Alles uit*: een paar tussenstekkers uit), dan krijg je een
  knop **Uitvoeren** in plaats van een schakelaar.
- De actie gaat vanzelf uit als er niets meer loopt, bijvoorbeeld als je de
  airco met de afstandsbediening uitzet terwijl hij regelt.
- Een actie moet ingeschakeld zijn om te kunnen starten. Kopieer je een
  automatisering en zet je de kopie op *handmatig*, dan staat ze na opslaan
  meteen ingeschakeld. Staat een actie toch uit, dan zegt de tegel dat; klik
  dan de schakelaar **Ingeschakeld** aan onder Automatisering.
- Stuurt een andere automatisering hetzelfde apparaat, dan geldt wat het
  laatst een opdracht gaf.

**Kopiëren** (onder **⋯**) opent het formulier met een kopie, met de naam
plus *Kopie*. Na opslaan staat de kopie uit, zodat ze niet tegelijk met het
origineel hetzelfde apparaat bestuurt; schakel haar in als ze moet gaan
werken.

Voorbeelden die klaarstaan: *Verwarmen: eerst CV, dan airco*, *Airco: snel
opwarmen, dan op temperatuur houden*, *Goedkoopst
verwarmen: airco of CV*, *Socket aan bij goedkope stroom*, *Teruglevering
opmaken* en *Airco uit als het raam open staat*.

> **Tip.** Een vast tijdschema kan je thermostaat (tado) zelf beter, want dat
> werkt ook als de gateway uit staat. Gebruik automatisering voor wat over
> meerdere apparaten of over prijzen gaat.

---

## 8. Apparaten

![De lijst met apparaten, elk met zijn gegevens en knoppen](img/handleiding/app-lijst.png)

Per apparaat het type, het adres, de API-versie en de firmware, en de knoppen:

- **Naam wijzigen**: de naam die overal in de app staat.
- **Laat knipperen**: het lampje van het apparaat knippert, zodat je ziet welk
  het is.
- **Koppelen**: voor apparaten met de nieuwe API (zie
  [Eerste keer](#1-eerste-keer-openen)).
- **Uitschakelen**: de gateway leest het apparaat niet meer uit; de historie
  blijft.
- **Meterstanden tonen op het dashboard**: zet de tellerstanden per tarief
  (en gas of water) op de kaart van dit apparaat.

Onder de gegevens staat hoe vaak het apparaat de afgelopen 30 dagen **niet
bereikbaar** was en hoe lang samen. Klik erop voor de lijst: wanneer, hoe
lang en met welke foutmelding. Een herstart van de gateway telt niet mee. Bij
plugin-apparaten staat dezelfde regel op hun kaart en onder Instellingen →
Plugins. Alle storingen bij elkaar zie je onder [Berichten](#berichten-het-belletje).

![Toevoegen op IP-adres](img/handleiding/app-toevoegen.png)

**Toevoegen** op IP-adres als een apparaat niet vanzelf gevonden wordt.

Het importeren van historie, de prijsbronnen, de beveiliging, toegang op
afstand en de versie van de gateway staan onder
[Instellingen](#10-instellingen).

---

## 9. Klimaat Plugins

Dit tabblad verschijnt zodra je een plugin-apparaat hebt (zie
[Instellingen](#10-instellingen)): een kaart per tado-kamer,
HomeKit-thermostaat, airco, Tuya-apparaat, thuisbatterij of ista-radiator.

Links staat hetzelfde menu als bij Instellingen en Automatisering: een
zoekveld, **Alle apparaten** en per soort (tado, HomeKit, airco, Tuya, ista)
de apparaten. Bij elk apparaat zie je met een bolletje en een korte tekst
hoe het ervoor staat: groen *Online* met de kamertemperatuur, rood *Offline*
met wanneer het laatst bijgewerkt is, of *Nog geen meting* en
*Uitgeschakeld* met een open bolletje. Kies je een apparaat, dan staat rechts
zijn kaart. **Alle apparaten** (op een computer ook als je nog niets koos)
toont alle kaarten in groepen per soort, met bij elke groep hoeveel
apparaten er zijn en hoeveel daarvan offline zijn. Een kaart is zo hoog als
wat erop staat. Nieuwe metingen komen er vanzelf bij, zonder dat je keuze,
wat je invult of waar je gescrold bent verandert.

![Klimaat Plugins: links het menu per soort, rechts alle kaarten](img/handleiding/klimaat.png)

![Een gekozen airco: de kamertemperatuur, de ingestelde temperatuur, de bediening, de flappen en het verbruik van de gekoppelde tussenstekker](img/handleiding/klimaat-airco.png)

Op een telefoon zie je eerst het menu; tik een apparaat aan en met *‹ Alle
klimaatapparaten* kom je terug (zie [Op je telefoon](#11-op-je-telefoon)).

- **De kop**: de naam, *Online* of *Offline* en, als het apparaat aan en uit
  kan, de schakelaar.
- **Bovenaan** de kamertemperatuur (van de gekoppelde sensor, anders van het
  apparaat zelf), de ingestelde temperatuur en de luchtvochtigheid. Mag je
  bedienen, dan zet je de temperatuur met − en + en bevestig je met
  **Instellen**.
- **De standen** in kleur: oranje voor aan of verwarmen, blauw voor koelen.
  De overige waarden staan eronder in een lijst; wat al bij de bediening
  staat, zie je niet nog eens.
- **De bediening** (alleen als bediening is toegestaan): modus en ventilator.
  Een keuze uit een paar standen (zoals *Schema*, *Handmatig*,
  *Uit* bij tado) is een rij knoppen, een langere lijst is een keuzelijst.
  Een kaart krijgt alleen de bediening die het apparaat kent. Is een waarde
  onbekend, dan staat er *–*; is het apparaat offline, dan is de bediening
  uitgeschakeld. De gateway kijkt of het
  apparaat de nieuwe stand overneemt en probeert het anders nog twee keer.
  Daaronder zie je *Bezig…* of *Lukt nog niet, opnieuw proberen (poging 2
  van 3)…*, en in rood als het niet lukte. Dat geldt ook voor de schakelaar
  van een tussenstekker en voor wat een automatisering bedient; geef je zelf
  een nieuwe opdracht, dan gaat die voor.
- **De flappen** van een airco staan als tekening op de kaart (zie
  [Flapstand](#flapstand)).
- **Meter koppelen**: meet een tussenstekker of kWh-meter dit apparaat, koppel
  hem dan. De tegel toont dan het vermogen, het verbruik en de kosten van
  vandaag. Zitten meerdere apparaten op één groep, kies dan bij elk dezelfde
  meter.
- **Temperatuursensor koppelen** (airco en radiator): kies de kamer van tado
  die deze ruimte meet. De tegel toont dan *Kamer · Woonkamer*, en rapporten,
  automatiseringen en het dashboard gebruiken die temperatuur. Zonder sensor
  is het *Kamer · eigen sensor*: de airco of radiator meet dan zelf, vlak bij
  het apparaat en dus minder betrouwbaar.
- **Historie**: een meetwaarde van de afgelopen 24 uur, naast het vermogen van
  de gekoppelde meter.

![Historie van de ingestelde temperatuur en het vermogen van de gekoppelde meter](img/handleiding/klimaat-historie.png)

### Flapstand

De flappen van een airco zie je als tekening in plaats van als tekst. Links
de flap **boven/onder**, van opzij gezien: de airco aan de muur, de flap en
de stippellijn van de lucht. Rechts de flap **links/rechts**, van bovenaf
gezien: de muur bovenaan, de airco eronder en de lucht de kamer in.
Bovenaan elke tekening staat de stand in woorden.

De flap links/rechts bestaat uit twee groepen lamellen, een linker en een
rechter, en de tekening toont ze allebei met hun eigen luchtstroom. Links en
rechts zijn zoals je ze ziet als je **voor de airco staat** en ernaar kijkt
(zo tekent ook de handleiding van de airco het). Eén stand zet beide groepen
tegelijk; los bedienen kan niet:

| Stand | Linkergroep | Rechtergroep |
|---|---|---|
| Links | links | links |
| Links-midden | links | recht vooruit |
| Midden | recht vooruit | recht vooruit |
| Rechts-midden | recht vooruit | rechts |
| Rechts | rechts | rechts |
| Breed | links | rechts (naar buiten) |
| Smal | naar het midden | naar het midden |

De hoeken in de tekening zijn een indicatie, geen gemeten stand.

![De flap boven/onder op Hoog en de flap links/rechts op Rechts-midden: de linkergroep recht vooruit, de rechtergroep naar rechts](img/handleiding/klimaat-flap.png)

![De flap links/rechts op Links-midden: de linkergroep naar links, de rechtergroep recht vooruit](img/handleiding/klimaat-flap-links-midden.png)

- **Zwaaien**: de flap beweegt heen en weer en het vlak laat zien hoe ver.
  Heb je in je systeem *Beweging beperken* aan, dan staat alleen het vlak er.
- **3D auto**: staat dit aan, dan richt de airco de luchtstroom zelf. De
  tekening toont dan geen vaste flap maar het hele bereik met *auto*, en
  bovenaan *Automatisch*; de stand die de airco het laatst meldde staat er
  apart onder (*laatst gemeld: …*).
- Meldt de airco een stand niet, dan staat er *onbekend* en een vraagteken,
  nooit een stand die hij niet meldde.
- Is de airco **offline** (of komt er geen meting meer), dan staat boven de
  tekening *Offline: laatst bekende flapstand, bijgewerkt …*: wat je ziet is
  de laatste stand die hij meldde, met hoe oud die is. Is er nog nooit een
  meting geweest, dan staat er *Nog geen meting*. Kiezen kan dan niet.

![Met 3D auto aan: het hele bereik als auto, de laatst gemelde stand apart](img/handleiding/klimaat-flap-auto.png)

Mag je bedienen (zie [Instellingen](#10-instellingen)), dan kies je de flap
boven/onder door op een rondje in de tekening te klikken of te tikken; het
gevulde rondje is de stand van nu. Met het toetsenbord ga je met de pijltjes
naar een rondje en kies je met Enter of de spatiebalk; *Zwaaien* is een knop
eronder. De flap links/rechts kies je met de knoppen onder de tekening: elke
knop heeft een plaatje van beide groepen met hun lucht en de naam van de
stand, en de omlijnde knop is de stand van nu. 3D auto is een schakelaar. Tot de airco de
nieuwe stand meldt, blijft de gemelde stand staan en staat de gevraagde
stand gestippeld ernaast (bij links/rechts ook de knop gestippeld omlijnd),
met *gevraagd: …* en *Bezig…* eronder; lukt het
niet, dan zie je dat in rood. Een vaste stand kiezen zet 3D auto uit (Zwaaien
niet); met 3D auto aan kun je daarvoor ook de vaste stand kiezen die de airco
het laatst meldde. Per airco loopt één opdracht tegelijk: tot die klaar is,
wacht de rest van de flapbediening.
Zonder bediening kijk je alleen, en een tegel die alleen kijkt toont nooit
een gevraagde stand, alleen wat de airco meldde.

### Thuisbatterij

Heb je Plug-In Batteries, dan stuur je ze aan via de P1-meter. Koppel de
P1-meter eerst via API v2 (Apparaten → **Koppelen**) en voeg dan bij
Instellingen → Plugins *Thuisbatterij (via P1-meter)* toe. Met *Netwerk
scannen* verschijnt de batterij; zet *Bediening toestaan* aan om de stand
te kunnen kiezen.

![De plugin Thuisbatterij bij Instellingen, met bediening toegestaan](img/handleiding/bat-plugin.png)

De tegel toont wat de batterijen nu doen: de stand, het vermogen (plus is
laden, min is ontladen), de laadtoestand en of laden en ontladen mogen.
Onderaan kies je de **stand**: *Nul op de meter* (laden bij overschot,
ontladen bij verbruik), *Alleen laden*, *Alleen ontladen*, *Stand-by*,
*Volladen* of *Slim (HomeWizard)*.

<p>
<img src="img/handleiding/bat-tegel.png" alt="De thuisbatterij laadt in de stand Alleen laden" width="300">
<img src="img/handleiding/bat-stand.png" alt="Na het kiezen van Alleen ontladen laadt de batterij niet meer" width="300">
</p>

Een automatisering kan de stand ook kiezen. Het voorbeeld *Thuisbatterij
laden bij goedkope stroom* (bij *Nieuwe automatisering*) laat de batterij in de vier goedkoopste uren van
de dag alleen laden en zet hem daarna terug op nul op de meter.

![Automatisering: de thuisbatterij alleen laden in de goedkoopste uren](img/handleiding/bat-automatisering.png)

### Dashboardtegel maken

Met **Dashboardtegel maken** bovenaan (of **Op dashboard** bij een apparaat)
maak je een eigen tegel voor het [dashboard](#eigen-tegels-klimaattegels).

![Een nieuwe dashboardtegel met een waarde](img/handleiding/klimaat-tegel-maken.png)

- **Naam**, **Grootte** (*Smal* of *Breed*) en **Vorm**: *Alleen de waarde*,
  *Lijst* (naam links, waarde rechts), *Raster* (twee kolommen), *Eén grote
  waarde* of *Waarde met lijntje* (het verloop van de laatste uren).
- **+ Waarde**: een meetwaarde, eventueel met de naam van het apparaat, het
  verloop van het laatste uur, de laagste en hoogste van vandaag en waarop het
  apparaat is ingesteld.
- **+ Status**: een stand als label, bijvoorbeeld *Verwarmen · ja*.
- **+ Grafiek**: 1 tot 4 meetwaarden over 6 uur, 24 uur of 7 dagen.
- **+ Bediening**: een knop of keuze van het apparaat. Met **Eigen naam**
  geef je de bediening een eigen tekst (bijvoorbeeld *Airco woonkamer* in
  plaats van *Modus*) en met **Apparaatnaam tonen** komt de naam van het
  apparaat erachter (*Modus · Airco woonkamer*), zodat je ziet waar een knop
  bij hoort. Heb je [handmatige acties](#handmatige-acties), dan staan die in
  dezelfde lijst onder *Acties* (*Kies een apparaat of actie*). Een actie
  krijgt een schakelaar of de knop *Uitvoeren*, met eronder wat hij doet
  (bijvoorbeeld *Regelt: …*) en, als hij regelt, het doel met − en +. De
  marge stel je in bij Automatisering.
- **Ook de flapstand als tekening** (bij een status of bediening van een
  airco, standaard uit): het onderdeel toont dan ook de
  [flaptekening](#flapstand), onder de status of bediening die je koos
  (bijvoorbeeld de ventilator). De flappen en 3D auto staan dan alleen in de
  tekening, niet nog eens als keuzelijst. Wil je alleen de flappen, kies dan
  bij de status of bediening *Geen (alleen de flapstand)*. Bij een bediening
  kies je de stand in de tekening (als je mag bedienen; anders staat eronder
  dat de bediening uit staat), bij een status kijk je alleen. Kies je daarna
  een apparaat zonder flappen of een actie, dan gaat de optie uit en kies je
  weer een status of bediening. Bestaande tegels blijven zoals ze waren.

![Een dashboardtegel met de ventilator en de flapstand als tekening](img/handleiding/dash-flap.png)

- **+ CV-ketel**: de grafiek van [CV-ketel](#cv-ketel) (gas naast de
  warmtevraag van tado) over vandaag (vanaf middernacht), 6 uur, 24 uur of 7
  dagen, met een eigen naam als je wilt. Alleen met een slimme meter met gas en tado.

---

## 10. Instellingen

Instellingen staan in categorieën. Op een computer zie je links het menu
(Energie, Gegevens, Rapportage, Toegang, Applicatie) en rechts de gekozen
instelling. Op de telefoon zie je eerst het overzicht; tik een instelling aan
en met *‹ Alle instellingen* kom je terug. Het zoekveld boven het menu filtert
op naam en op trefwoorden (bijvoorbeeld *wachtwoord*, *mail* of *tado*).

<p>
  <img src="img/handleiding/instellingen-desktop.png" alt="Instellingen op een computer: het menu links, de prognose-instelling rechts" width="720">
  <img src="img/handleiding/instellingen-desktop-donker.png" alt="Dezelfde instelling in het donkere thema" width="720">
</p>
<p>
  <img src="img/handleiding/instellingen-telefoon-overzicht.png" alt="Instellingen op een telefoon: het overzicht met categorieën" width="240">
  <img src="img/handleiding/instellingen-telefoon-sectie.png" alt="Een instelling op een telefoon, met de terugknop boven de kop" width="240">
</p>

**Wijzigingen die nog niet zijn opgeslagen**: heb je een veld gewijzigd en ga je
weg (een andere instelling, een ander tabblad, terug of vooruit in de browser, of
Instellingen zelf), dan vraagt de app of je ze wilt verliezen. Kies *Annuleren*
om op de pagina te blijven. Na *Opslaan* komt die vraag niet meer. Een wijziging
die de app zelf doet (bijvoorbeeld de knop *Automatisch* bij de prognose) telt
ook als wijziging die je nog moet opslaan.

### Historie, prijsbronnen, beveiliging en toegang

**Historie importeren**: exporteer in de HomeWizard Energy-app je gegevens
per 15 minuten (CSV) en kies hier de bestanden. Je ziet eerst een overzicht;
pas na *Importeren* wordt er iets opgeslagen. Wat er al is, wordt nooit
overschreven, dus hetzelfde bestand twee keer importeren kan geen kwaad.
Ontbreken er in een water-export stukken, dan verdeelt de app het verbruik
van dat gat over de kwartieren ervan (geschat); een water-export die je al
eerder importeerde, vult zo alsnog de gaten aan. Bij stroom en gas gebeurt
dat niet. Bij
tussenstekkers en kWh-meters kiest de gateway zelf het apparaat aan de hand
van de tellerstand, of vraagt hij het je.

![Prijsbronnen en toegang op afstand](img/handleiding/app-prijsbronnen.png)

- **Prijsbronnen**: de prijzen komen van EnergyZero en, als reserve, Nord
  Pool; daarvoor is niets nodig. Met een gratis token van ENTSO-E heb je een
  extra, officiële bron.
- **Prognose (geavanceerd)**: de percentages waarmee de prognose van je
  eindafrekening rekent, voor stroom, gas, water en verwarming. Per
  percentage zie je de automatische waarde (berekend uit je metingen of
  standaard) en kun je een eigen waarde invullen; *Automatisch* zet hem
  terug, *Alles automatisch* zet alles terug. Op de kaart *Weer en
  locatie* stel je je eigen locatie in met postcode en huisnummer (alleen de
  afgeronde plek wordt bewaard), kies je het KNMI-weerstation (het dichtst
  bij je huis; standaard De Bilt; één locatie voor de hele app), zet je de
  weercorrectie van gas en airco, de weersverwachting, de waarschuwingen en
  de neerslag van de komende 2 uur (standaard uit) aan of uit, en zie je
  wanneer het weer is ververst (**Nu verversen** haalt meteen een nieuwe
  verwachting op). Staat bij *Daggegevens* het label *sleutel nodig*, vul
  dan een gratis KNMI-sleutel in (zie [Weer](#weer)). Je hoeft hier normaal
  niets te doen.
- **Toegang op afstand**: met *Toegang via Tailscale* open je de app ook
  buiten huis, zonder een poort in je router open te zetten. Met *Tailscale
  Serve* krijgt de app een https-adres in je tailnet (nodig voor installeren
  als app en meldingen): kies de poort en klik **Instellen**; de gateway
  controleert eerst of die poort vrij is.
- **Back-up**: elke nacht maakt de gateway een back-up van je gegevens en
  instellingen. Je ziet hier waar die staat, wanneer de laatste gemaakt is
  en welke bewaard blijven; met *Nu back-up maken* maak je er meteen een.
  Waar de back-ups heen gaan en hoe je er een terugzet, staat in de
  handleiding (*Back-up en terugzetten*). De map waar de back-ups heen
  gaan, kun je hier zelf wijzigen (*Map opslaan*, of *Standaardmap herstellen*).
- **Gateway**: de versie, hoe vaak er wordt uitgelezen en de tijdzone.
- **Beveiliging**: zet een wachtwoord op de app, met sessies per apparaat en
  API-tokens voor andere programma's.

### Rapporten en e-mail

![Een rapport maken en het maandrapport dat elke maand gemaild wordt](img/handleiding/inst-rapporten.png)

**Rapport maken**: kies een periode (*Vorige maand*, *Deze maand tot nu*,
*Vorige week*, *Contractjaar tot nu*, *Dit jaar tot nu*, *Vorig jaar* of
*Eigen periode*) en de
onderdelen, en klik op *PDF downloaden*. Je krijgt een PDF met grafieken en
tabellen, in dezelfde opmaak voor elk onderdeel: de kerncijfers met de
vergelijking met de vorige periode en vorig jaar en de kosten per onderdeel
met hun contract, stroom (met je dagprofiel, sluipverbruik en hoogste
kwartieren), gas, kosten en hun opbouw (met variabele en vaste kosten
apart), water en verwarming (ista), elk met kosten per dag en hun opbouw,
de vergelijking met eerdere jaren per maand, verbruik en kosten per
apparaat (ook per radiator van ista), je thuisbatterij (geladen, ontladen,
rendement en wat het verschuiven opleverde), je klimaatapparaten (de uren dat ze verwarmden en, bij de airco, koelden: bij een radiator gemeten aan zijn stroom, bij tado aan de warmtevraag;
de kamertemperatuur (van de gekoppelde sensor, of anders van het apparaat zelf), de
buitentemperatuur van het KNMI en het
verbruik van de gekoppelde meter), je wat-als-scenario's, de netkwaliteit en als laatste het voorschot en de
prognose. De prognose gaat over wat je verder kiest: kies je stroom en gas,
dan zie je geen prognose van water; kies je alleen verwarming, dan alleen
die van verwarming. Kies je niets anders dan de prognose, dan staat alles
erin. Onderdelen zonder metingen vallen vanzelf weg.

**Automatisch mailen**: met *Gepland rapport toevoegen* kies je een naam,
*elke maand* of *elke week*, wat het rapport laat zien (*over die maand of
week*, *contractjaar tot nu* of *kalenderjaar tot nu*), de ontvangers en de
onderdelen. Een
maandrapport komt op de 2e van de maand om 08:00 over de vorige maand, een
weekrapport op maandag om 08:00 over de vorige week, met de kerncijfers in
de mail en het rapport als PDF in de bijlage. *Nu versturen* stuurt de
laatste periode meteen; *Uitzetten* stopt het rapport zonder het weg te
gooien. Staat *Verwarming* erin en heeft ista de periode nog niet helemaal
gemeten (ista loopt vaak een paar dagen achter), dan komt het rapport toch
op tijd, zonder verwarming. De verwarming volgt in een aparte mail zodra
ista alles gemeten heeft, hooguit 7 dagen later; bij het geplande rapport
zie je tot wanneer. Een rapport met alleen verwarming wacht tot dan.

**E-mail**: daarvoor moet de gateway weten via welke mailserver hij
verstuurt. Vul de server, de beveiliging, je gebruikersnaam, het wachtwoord
en de afzender in en stuur een testmail. Bij Gmail gebruik je een
app-wachtwoord; Outlook.com en Microsoft 365 werken niet. Meer in de
[handleiding](HANDLEIDING.md#rapporten-en-e-mail).

### Tabbladen

![De volgorde van de tabbladen, met een eigen tabblad naast Dashboard](img/handleiding/inst-tabvolgorde.png)

Open *Volgorde aanpassen* en zet de tabbladen in de volgorde die je wilt met ↑ en ↓, bijvoorbeeld een eigen
tabblad *Verwarmen* direct naast *Dashboard*. De volgorde geldt op elke
telefoon en pc; *Standaardvolgorde* zet alles terug.

### Plugins

Naast HomeWizard-apparaten leest de gateway via **plugins** ook andere
apparaten:

| Plugin | Wat | Hoe |
|---|---|---|
| Mitsubishi Heavy (WF-RAC) | airco's met de wifimodule van de Smart M-Air-app | lokaal in je netwerk |
| Tuya / Smart Life | bijvoorbeeld elektrische radiatoren | lokaal; de sleutels haalt de app eenmalig op bij je Tuya IoT-project |
| tado° | kamers van je tado-thermostaat | via de tado-cloud, na eenmalig inloggen |
| ista (verwarming) | verbruik per radiator van mijn.ista.nl | via mijn.ista.nl |

![Een plugin met zijn apparaat en de knoppen Ingeschakeld, Bediening toestaan en Verwijderen](img/handleiding/inst-plugins.png)

1. Kies onder **Plugin toevoegen** het soort en vul in wat gevraagd wordt; de
   uitleg staat onder elk veld.

   ![Plugin toevoegen: tado](img/handleiding/inst-toevoegen.png)

2. Voeg de apparaten toe met **Netwerk scannen** (of *Kamers ophalen*,
   *Radiatoren ophalen*) of **Apparaat handmatig**.
3. **Bediening toestaan** laat de app (en je automatiseringen) het apparaat
   bedienen. Standaard staat dit uit: de app heeft geen login, dus iedereen in
   je netwerk kan dan bedienen. Per apparaat zet je het met *Bedienen* weer
   uit.

### Eigen tabbladen

![Eigen tabbladen voor plugin-apparaten](img/handleiding/inst-tabbladen.png)

Maak tot drie tabbladen met een eigen naam (bijvoorbeeld *Verwarmen*) en kies
per apparaat op welk tabblad het staat. Apparaten zonder eigen tabblad blijven
op *Klimaat Plugins*. Waar het tabblad in de rij staat kies je onder
[Tabbladen](#tabbladen).

---

## 11. Op je telefoon

De app werkt in elke browser en past zich aan de breedte van je scherm aan.
Installeer hem als app op je beginscherm: in Chrome via *App installeren*, in
Safari via *Deel → Zet op beginscherm*. Voor meldingen en voor gebruik buiten
huis heb je https nodig; zie
[Overal bereikbaar](../README.md#overal-bereikbaar-en-als-app).

<p>
  <img src="img/handleiding/tel-dashboard.png" alt="Het dashboard op een telefoon" width="240">
  <img src="img/handleiding/tel-kosten.png" alt="Verbruik en Kosten op een telefoon" width="240">
  <img src="img/handleiding/tel-klimaat.png" alt="Een airco op een telefoon" width="240">
  <img src="img/handleiding/tel-klimaat-menu.png" alt="Het menu van Klimaat Plugins op een telefoon" width="240">
</p>

- De tabbladen lopen door over meerdere regels; op de telefoon scrollen ze mee
  weg met de pagina.
- De periode kies je uit een lijst in plaats van met knoppen.
- Formulieren (contracten, meldingen, automatiseringen) staan onder elkaar.
  Verbruik en Kosten, Automatisering en Instellingen tonen eerst een lijst;
  een tik opent het onderdeel en *‹ …* brengt je terug.

<p>
  <img src="img/handleiding/tel-tegels.png" alt="Eigen tegels op een telefoon" width="240">
  <img src="img/handleiding/tel-instellingen.png" alt="Plugins op een telefoon" width="240">
</p>
