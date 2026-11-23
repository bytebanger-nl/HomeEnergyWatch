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
	late, shared, own, unknown := false, false, false, false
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
		heated := opt(u.Hours, 0, " u")
		if u.UnknownHours != nil {
			heated += " †"
			unknown = true
		}
		demand := opt(u.DemandPct, 0, "%")
		if u.DemandPct != nil && *u.DemandPct > 0 && *u.DemandPct < 0.5 {
			demand = "< 1%" // a little, not none
		}
		rows = append(rows, []string{name, heated, opt(u.CoolHours, 0, " u"), demand, room, opt(u.SetpointC, 1, " °C"), meter, cost})
	}
	d.table([]col{{"Apparaat", 0.22, "L"}, {"Verwarmd", 0.11, "R"}, {"Gekoeld", 0.1, "R"}, {"Vraag", 0.08, "R"}, {"Kamer", 0.12, "R"}, {"Ingesteld", 0.12, "R"}, {"Stroom", 0.13, "R"}, {"Kosten", 0.12, "R"}}, rows, nil)
	note := "Verwarmd en gekoeld: bij een airco de uren dat hij aan stond in de stand verwarmen of koelen (drogen, ventileren en automatisch tellen bij geen van beide); bij een radiator de uren dat zijn meter stroom trok om te verwarmen (boven 20% van het hoogste vermogen in de periode, minstens 10 W; zonder meter onbekend); bij tado de uren met warmtevraag. Vraag: de gemiddelde warmtevraag van tado. Kamer: gemiddeld over de uren met metingen; ingesteld: gemiddeld over de uren dat het apparaat verwarmde. Stroom en kosten: van de HomeWizard-meter die je aan het apparaat koppelde (onder Instellingen bij Plugins), geprijsd als bij Per apparaat."
	if c.OutdoorC != nil {
		note += " Buiten was het gemiddeld " + num(*c.OutdoorC, 1) + " °C (KNMI, " + c.OutdoorStation + ")."
	}
	if late {
		note += " ¹ De gegevens van de plugin gaan niet tot het begin van de periode terug (ze worden bewaard als de minuutdata)."
	}
	if shared {
		note += " ² Deze meter meet ook een ander apparaat in de lijst; het verbruik is van allemaal samen."
	}
	if unknown {
		for _, u := range c.List {
			if u.UnknownHours != nil {
				note += " † " + u.Name + ": daarnaast " + num(*u.UnknownHours, 0) + " u aan van voordat de stand bewaard werd; die tellen niet als verwarmen of koelen."
			}
		}
	}
	if own {
		note += " ³ Meestal van de eigen sensor van het apparaat, die vlak bij het apparaat meet en minder betrouwbaar is dan een losse sensor; koppel een kamer van tado als temperatuursensor (Klimaat, bij het apparaat)."
	}
	if c.Incomplete {
		note += " Niet alle kosten konden worden berekend."
	}
	d.note(note)
}
