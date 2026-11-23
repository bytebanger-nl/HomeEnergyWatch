package report

import "time"

func (d *doc) climate() {
	c := d.r.Climate
	d.heading("Klimaat", 40)
	opt := func(p *float64, dec int, unit string) string {
		if p == nil {
			return "–"
		}
		return num(*p, dec) + unit
	}
	var rows [][]string
	late, shared, own := false, false, false
	for _, u := range c.List {
		name := u.Name
		if !u.From.IsZero() && u.From.After(d.r.From.Add(24*time.Hour)) {
			name += " ¹"
			late = true
		}
		meter := "–"
		if u.MeterKWh != nil {
			meter = qty(*u.MeterKWh, "kWh")
			if u.SharedMeter {
				meter += " ²"
				shared = true
			}
		}
		cost := "–"
		if u.MeterEUR != nil {
			cost = eur(*u.MeterEUR)
		}
		room := opt(u.RoomC, 1, " °C")
		if u.RoomC != nil && u.RoomOwn {
			room += " ³"
			own = true
		}
		rows = append(rows, []string{name, opt(u.OnHours, 0, " u"), room, opt(u.SetpointC, 1, " °C"), meter, cost})
	}
	d.table([]col{{"Apparaat", 0.3, "L"}, {"Aan", 0.12, "R"}, {"Kamer", 0.14, "R"}, {"Ingesteld", 0.14, "R"}, {"Stroom", 0.16, "R"}, {"Kosten", 0.14, "R"}}, rows, nil)
	note := "Aan: de uren dat het apparaat aan stond. Kamer: gemiddeld over de uren met metingen; ingesteld: gemiddeld terwijl het aan stond. Stroom en kosten: van de HomeWizard-meter die je aan het apparaat koppelde (onder Instellingen bij Plugins), geprijsd als bij Per apparaat."
	if c.OutdoorC != nil {
		note += " Buiten was het gemiddeld " + num(*c.OutdoorC, 1) + " °C (KNMI, " + c.OutdoorStation + ")."
	}
	if late {
		note += " ¹ De gegevens van de plugin gaan niet tot het begin van de periode terug (ze worden bewaard als de minuutdata)."
	}
	if shared {
		note += " ² Deze meter meet ook een ander apparaat in de lijst; het verbruik is van allemaal samen."
	}
	if own {
		note += " ³ Meestal van de eigen sensor van het apparaat, die vlak bij het apparaat meet en minder betrouwbaar is dan een losse sensor; koppel een kamer van tado als temperatuursensor (Klimaat, bij het apparaat)."
	}
	if c.Incomplete {
		note += " Niet alle kosten konden worden berekend."
	}
	d.note(note)
}
