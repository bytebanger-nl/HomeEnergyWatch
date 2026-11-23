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
	late, shared := false, false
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
		rows = append(rows, []string{name, opt(u.OnHours, 0, " u"), opt(u.RoomC, 1, " °C"), opt(u.SetpointC, 1, " °C"), opt(u.OutdoorC, 1, " °C"), meter, cost})
	}
	d.table([]col{{"Apparaat", 0.25, "L"}, {"Aan", 0.1, "R"}, {"Kamer", 0.13, "R"}, {"Ingesteld", 0.13, "R"}, {"Buiten", 0.12, "R"}, {"Stroom", 0.14, "R"}, {"Kosten", 0.13, "R"}}, rows, nil)
	note := "Aan: de uren dat het apparaat aan stond. Kamer en buiten: gemiddeld over de uren met metingen; ingesteld: gemiddeld terwijl het aan stond. Stroom en kosten: van de HomeWizard-meter die je aan het apparaat koppelde (onder Instellingen bij Plugins), geprijsd als bij Per apparaat."
	if late {
		note += " ¹ De gegevens van de plugin gaan niet tot het begin van de periode terug (ze worden bewaard als de minuutdata)."
	}
	if shared {
		note += " ² Deze meter meet ook een ander apparaat in de lijst; het verbruik is van allemaal samen."
	}
	if c.Incomplete {
		note += " Niet alle kosten konden worden berekend."
	}
	d.note(note)
}
