# Verbruik en Kosten: ontwerpbaseline (#169)

Vastgelegd vóór de implementatie, als referentie voor de vergelijking in de
pull request. Deze baseline volgt de goedgekeurde specificatie uit issue #169
en de vernieuwde schermen Instellingen en Automatisering.

- `baseline.html`: de baseline zelf, met de kleuren van app.css (licht en
  donker volgen de systeeminstelling).
- `baseline-light.png`, `baseline-dark.png`: dezelfde pagina als afbeelding
  (headless Edge, 1240 px breed).

## Wat de baseline vastlegt

| | Ontwerp |
|---|---|
| A. Verbruik (desktop) | Master-detail zoals Instellingen: links de groepen *Verbruik* en *Kosten* (elk Energie, Stroom, Gas, Water, Verwarming, alleen wat de meters hebben) en *Overig* (Netkwaliteit), de gekozen bestemming gemarkeerd. Rechts één kop: titel (*Verbruik · Energie*), het apparaat (of de kamer), PDF; daaronder de periode (Vandaag … Vergelijk), ‹ label › en de contractinfo. |
| B. Kosten · Overzicht | Dezelfde kop met de tabbladen *Overzicht*, *Voorschot*, *Contracten*, *Scenario's*; Overzicht toont de totalen, *Onvolledig* en de grafiek zoals nu. |
| C. Voorschot | Zonder periodekeuze, met de zin dat het voorschot bij de afrekenperiode van het contract hoort; de voorschotkaart zoals nu. |
| D. Contracten | Compacte lijst met *Nieuwe periode*, *Bewerken*, *Verwijderen* en *Contract toevoegen*; de editor vervangt de lijst, met *‹ Alle contracten* en Opslaan/Annuleren onderaan. |
| E. Scenario's | Alleen bij energie: de vergelijkingstabel, de scenario's en *Scenario toevoegen* / *Mijn contract als startpunt*. |
| F. Netkwaliteit | Onder *Overig*, zonder tabbladen en zonder *Vergelijk*. |
| G. Mobiel | Lijst → detail → terug (*‹ Verbruik en Kosten*); apparaat op een eigen regel, periode als keuzelijst, tabbladen zonder horizontale overflow (Verwarming: zonder Scenario's). |

## Vergelijking met de implementatie

De screenshots van de implementatie (desktop en mobiel, licht en donker) staan
bij de pull request. Afwijkingen die bij de vergelijking zijn gevonden en vóór
oplevering hersteld:

| Gevonden | Herstel |
|---|---|
| Mobiel: de apparaatkeuze werd naast de titel afgekapt | apparaat op een eigen regel over de volle breedte, zoals in G |
| Scenario's: geen ruimte tussen de vergelijkingstabel en de eerste scenariokaart | marge onder de vergelijkingskaart |
| Wisselen tussen telefoon- en desktopbreedte laadde de gegevens opnieuw | alleen de markering in het menu wordt bijgewerkt |

Bewuste verschillen met de baseline: geen. De titel krijgt bij het openen van
een bestemming de focus (zoals bij Automatisering), waardoor een
focusrand zichtbaar kan zijn.
