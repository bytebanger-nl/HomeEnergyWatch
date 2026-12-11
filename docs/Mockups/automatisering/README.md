# Automatisering: ontwerpbaseline (#167)

Vastgelegd vóór de implementatie, als referentie voor de vergelijking in de
pull request. De conceptmockups uit de chat met de PO waren niet als
bestanden beschikbaar; deze baseline volgt de goedgekeurde specificatie uit
issue #167.

- `baseline.html`: de baseline zelf, met de kleuren van app.css (licht en
  donker volgen de systeeminstelling).
- `baseline-light.png`, `baseline-dark.png`: dezelfde pagina als afbeelding
  (headless Edge, 1240 px breed; donker met `--force-dark-mode`).

## Wat de baseline vastlegt

| | Ontwerp |
|---|---|
| A. Overzicht (desktop) | Master-detail zoals Instellingen: links *+ Nieuwe automatisering*, zoeken, de groepen *Automatische regels* en *Handmatige acties*, per rij naam en toestand (bolletje met tekst), de gekozen rij gemarkeerd. Rechts naam, toestand, schakelaar *Ingeschakeld*, menu ⋯ (kopiëren, verwijderen) en de tabbladen Overzicht, Bewerken en Grafiek. Overzicht: temperatuurregeling met doel en marge (− en +) en de band doel ± marge met de meting, dan Als, Dan (genummerd, in volgorde) en wat er gebeurt als de voorwaarden niet meer gelden. |
| B. Bewerken | Eén formulier, geen wizard, met de kaarten 1 Algemeen, 2 Als, 3 Dan (genummerd, samenvatting per actie, uitklappen, verplaatsen, verwijderen; regelen altijd als laatste), 4 Als de voorwaarden niet meer gelden (handmatig: Bij uitzetten) en 5 Pushmeldingen; Opslaan en Annuleren onderaan. |
| C. Temperatuurregeling | De velden van regelen in vier groepen: Gewenste kamertemperatuur, Apparaatinstellingen, Regelgedrag, Stoppen en meldingen. |
| D. Mobiel | Lijst → detail → terug (*‹ Alle automatiseringen*), zonder horizontale overflow. |

Inhoud van de voorbeelden: de bestaande template *Verwarmen: eerst CV, dan
airco* (dagelijks 06:30–22:00, tado < 18,5 °C en airco uit; CV naar 19 °C,
wachten tot 19 °C (hooguit 30 min), tado terug naar schema, airco
Verwarmen / aan / 21 °C als drie acties, daarna regelen naar 19 ± 0,2 °C).
