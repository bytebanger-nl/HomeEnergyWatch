# Weer en klimaatadvies: ontwerpschetsen (#181, fase 1)

Schetsen bij het onderzoeksrapport [`docs/onderzoek/181-weer-en-thermisch-klimaatadvies.md`](../../onderzoek/181-weer-en-thermisch-klimaatadvies.md), ter goedkeuring vóór de implementatie.

- `ontwerp.html`: de schetsen zelf, met de kleurtokens van `web/static/app.css`. Licht of donker volgt de systeeminstelling; onder 640 px volgt de pagina het mobiele patroon (lijst → detail, gestapelde grafieken, gestapelde tabellen).
- `ontwerp-desktop-light.png`, `ontwerp-desktop-dark.png`: dezelfde pagina als afbeelding (headless Edge, 1240 px breed).
- `ontwerp-mobile-light.png`, `ontwerp-mobile-dark.png`: idem op 390 px breed (geen horizontale overflow gemeten).

| | Inhoud |
|---|---|
| A | Dashboardtegel Weer, **standaard zichtbaar** en te verbergen via de bestaande dashboardindeling, in vier toestanden: normaal (met officiële waarschuwing), eerste keer laden, verouderd/offline (waarschuwingen onbekend), fout; bronvermelding altijd zichtbaar |
| B | Weerdetails (`#/weer`): actueel, 48 uur (temperatuur, neerslag in mm, neerslagkans apart, wind met stoten), 7 dagen, zon op/onder, officiële waarschuwing (KNMI via MeteoAlarm), bron |
| B2 | Waarschuwingsblok in drie gescheiden toestanden: actief, geen waarschuwingen (alleen na een geslaagde controle), onbekend |
| C | Bestaande tegel Energieadvies met klimaatregels: advies, leren, verwachting verouderd |
| D | Energieadvies › Klimaatadvies: kamerkeuze en kengetallen, adviescard met referentie en alternatief, "Waarom dit advies?", drie panelen op één tijdas (buiten, stroomprijs met de opwarmkwartieren per strategie, binnen per strategie met band, comfortband en nachtminimum); de getallen sluiten (kWh × prijs = kosten, beide strategieën halen het doel en eindigen gelijk), "verwacht voordeel" met conservatief scenario (geen percentages), toestand "Geen besparingsadvies, wel prognose" (binnentemperatuur, opwarmtijd, energie, verwachte kosten), "geen advies"-toestand |
| E | Thermische profielen: zones van de woning en het profiel van één kamer (sensor, bronnen, kengetallen, herkomst en betrouwbaarheid, modelkwaliteit tegen eenvoudige voorspelling, leerkwaliteit: prognoses achteraf nagerekend met alleen gemeten waarden voor wat werkelijk is gedaan, acties) |
| F | F1: Energieadvies › Instellingen › Comfort per zone (schema, nachtminimum, flexibiliteit, bronnen, zonekoppeling). F2: de bestaande Instellingen › Prognose met station, weercorrectie, weersverwachting aan/uit, verversen met dagplafond, KNMI-sleutel met status van de daggegevens (script stopt in 2027), waarschuwingen aan/uit (één locatie voor heel HEW) |

Alle waarden, ruimtes en het station in de schetsen zijn fictief en wijken bewust af van de meetresultaten in het rapport. Wind staat overal in km/u (Beaufort tussen haakjes).
