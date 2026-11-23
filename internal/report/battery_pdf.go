package report

func (d *doc) battery() {
	d.heading("Thuisbatterij", 70)
	for _, u := range d.r.Battery.List {
		if len(d.r.Battery.List) > 1 {
			d.subheading(u.Name, 60)
		}
		list := []kpi{
			{label: "Geladen", value: qty(u.ChargedKWh, "kWh")},
			{label: "Ontladen", value: qty(u.DischargedKWh, "kWh")},
		}
		// the efficiency only means something when the charge level hardly
		// changed against what went through: over a few days discharging
		// a full battery can be more than was charged
		if u.ChargedKWh >= 1 && u.DischargedKWh > 0 && u.DischargedKWh <= u.ChargedKWh {
			list = append(list, kpi{label: "Rendement", value: num(u.DischargedKWh/u.ChargedKWh*100, 0) + "%",
				subs: []sub{{text: qty(u.LossKWh(), "kWh") + " verschil", color: cText2}}})
		} else {
			list = append(list, kpi{label: "Verschil", value: qty(u.LossKWh(), "kWh"),
				subs: []sub{{text: "geladen min ontladen", color: cText2}}})
		}
		if u.SocAvg != nil {
			list = append(list, kpi{label: "Laadtoestand gemiddeld", value: num(*u.SocAvg, 0) + "%",
				subs: []sub{{text: "van " + num(*u.SocMin, 0) + " tot " + num(*u.SocMax, 0) + "%", color: cText2}}})
		}
		if v := u.Value; v != nil && (v.ChargeEUR != 0 || v.DischargeEUR != 0) {
			k := kpi{label: "Opbrengst", value: eur(v.ResultEUR())}
			if v.ChargedKWh > 0 && v.DischargedKWh > 0 {
				k.subs = append(k.subs, sub{text: "laden " + eur(v.ChargeEUR/v.ChargedKWh) + " · ontladen " + eur(v.DischargeEUR/v.DischargedKWh) + " per kWh", color: cText2})
			}
			list = append(list, k)
		}
		d.tiles(list)
		if len(u.Buckets) > 1 {
			charged, discharged := make([]float64, len(u.Buckets)), make([]float64, len(u.Buckets))
			for i, b := range u.Buckets {
				charged[i], discharged[i] = b.ImportKWh, -b.ExportKWh
			}
			d.subheading("Per "+d.bucketWord()+" (kWh)", 58)
			d.barChart(barChart{labels: d.labels(u.Buckets), height: 58, unit: "kWh",
				series: []series{{"Geladen", cImport, charged}, {"Ontladen", cExport, discharged}}})
		}
		note := "Het verschil tussen laden en ontladen is wat de batterij verliest (omzetten, eigen verbruik), plus een andere laadtoestand aan het eind dan aan het begin."
		if v := u.Value; v != nil && (v.ChargeEUR != 0 || v.DischargeEUR != 0) {
			note += " Opbrengst: elke ontladen kWh tegen de kWh-prijs van dat kwartier (stroom die je niet hoefde te kopen), min elke geladen kWh tegen die van zijn kwartier; incl. energiebelasting en btw, zonder vaste kosten en zonder saldering."
			if v.UnpricedKWh > 0.005 {
				note += " " + qty(v.UnpricedKWh, "kWh") + " viel in kwartieren zonder contract of marktprijs en telt niet mee."
			}
		}
		if u.SocAvg == nil {
			note += " De laadtoestand is voor deze periode niet meer bewaard (minuutdata)."
		}
		d.note(note)
	}
}
