package report

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/compare"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/ista"
)

// Comparison is the running contract period up to the end of the report,
// per month, next to the same dates of the earlier years: the same
// comparison as Vergelijk in the app (package compare).
type Comparison struct {
	Parts []ComparePart
}

// ComparePart is one comparison: the usage or the costs of the P1 meter,
// the water meter or an ista address.
type ComparePart struct {
	Title string
	Res   *compare.Result
}

// comparison collects the comparisons up to the end of the report (or
// today, when the report runs up to now).
func (b *Builder) comparison(ctx context.Context, r *Report, deferHeating bool) (*Comparison, error) {
	if b.Compare == nil {
		return nil, nil
	}
	until := r.To
	if now := b.now(); now.Before(until) {
		until = now
	}
	out := &Comparison{}
	addPart := func(title string, res *compare.Result, err error) error {
		switch {
		case errors.Is(err, compare.ErrUnavailable), errors.Is(err, ista.ErrNoAddress):
			return nil
		case err != nil:
			return err
		}
		if res != nil && !res.Empty && len(res.Years) > 0 && hasValues(res) {
			out.Parts = append(out.Parts, ComparePart{Title: title, Res: res})
		}
		return nil
	}
	for _, m := range []struct {
		kind  homewizard.Kind
		label string
	}{{homewizard.KindP1, "Stroom en gas"}, {homewizard.KindWater, "Water"}} {
		dev, ok := b.device(m.kind)
		if !ok {
			continue
		}
		for _, v := range []struct{ view, title string }{{compare.ViewUsage, m.label + ": verbruik"}, {compare.ViewCosts, m.label + ": kosten"}} {
			res, err := b.Compare.Meter(ctx, dev.ID, m.kind, v.view, until)
			if err := addPart(v.title, res, err); err != nil {
				return nil, err
			}
		}
	}
	if b.Ista != nil && !deferHeating {
		addrs, _ := b.Ista.Addresses(ctx) // no addresses: no heating
		for _, a := range addrs {
			for _, v := range []struct{ view, title string }{{compare.ViewUsage, "Verwarming: verbruik"}, {compare.ViewCosts, "Verwarming: kosten"}} {
				title := v.title
				if len(addrs) > 1 {
					title += " (" + a.Address + ")"
				}
				// ista is a web service with its own troubles: without its
				// comparison the rest of the report still goes out
				if res, err := b.Compare.Heating(ctx, a.Cuid, nil, v.view, until); err == nil {
					_ = addPart(title, res, nil)
				}
			}
		}
	}
	if len(out.Parts) == 0 {
		return nil, nil
	}
	return out, nil
}

func hasValues(res *compare.Result) bool {
	for _, y := range res.Years {
		for _, c := range y.Cells {
			for _, v := range c.Values {
				if v != nil {
					return true
				}
			}
		}
	}
	return false
}

// compareSection draws the comparisons: per part and series a table of
// the months with this year, last year, the average of the years before
// and the change against last year. Costs show their total only.
func (d *doc) compareSection() {
	c := d.r.Comparison
	d.heading("Vergelijking met eerdere jaren", 60)
	d.text("Per maand de lopende contractperiode (bij verwarming de afrekenperiode van ista) tot het eind van dit rapport, " +
		"naast dezelfde dagen in eerdere jaren. Een maand die in de periode begint of eindigt telt in elk jaar dezelfde dagen. " +
		"Gemiddeld is het gemiddelde van de jaren voor vorig jaar, alleen volledige maanden. * = niet volledig gemeten of berekend.")
	for _, p := range c.Parts {
		res := p.Res
		series := res.Series
		if len(series) > 0 && series[0].Unit == "EUR" {
			series = series[:1] // costs: the total
		}
		for si, s := range series {
			title := p.Title
			if len(series) > 1 {
				title += " – " + s.Label
			}
			from, _ := time.Parse(compare.DayLayout, res.From)
			to, _ := time.Parse(compare.DayLayout, res.To)
			d.subheading(title+" ("+dateShort(from)+" "+from.Format("2006")+" – "+dateShort(to)+" "+to.Format("2006")+")", 30)
			cols := []col{{"Maand", 1.4, "L"}, {res.Years[0].Label, 1, "R"}}
			if len(res.Years) > 1 {
				cols = append(cols, col{res.Years[1].Label, 1, "R"})
			}
			if res.Average != nil {
				cols = append(cols, col{"Gemiddeld", 1, "R"})
			}
			if len(res.Years) > 1 {
				cols = append(cols, col{"Verschil", 0.9, "R"})
			}
			value := func(v *float64, complete bool) string {
				if v == nil {
					return "–"
				}
				txt := qty(*v, s.Unit)
				if s.Unit == "EUR" {
					txt = eur(*v)
				}
				if !complete {
					txt += " *"
				}
				return txt
			}
			var rows [][]string
			twice := map[int]int{}
			for _, m := range res.Months {
				twice[m.Month]++
			}
			for i, m := range res.Months {
				name := monthsLong[m.Month-1]
				if twice[m.Month] > 1 {
					name += fmt.Sprintf(" %d", m.Year)
				}
				if m.Partial {
					name += " (deel)"
				}
				row := []string{name, value(res.Years[0].Cells[i].Values[si], res.Years[0].Cells[i].Complete)}
				if len(res.Years) > 1 {
					row = append(row, value(res.Years[1].Cells[i].Values[si], res.Years[1].Cells[i].Complete))
				}
				if res.Average != nil {
					row = append(row, value(res.Average.Cells[i].Values[si], res.Average.Cells[i].Complete))
				}
				if len(res.Years) > 1 {
					row = append(row, pctText(res.Change[i][si]))
				}
				rows = append(rows, row)
			}
			total := []string{"Totaal", value(res.Years[0].Total[si], res.Years[0].Complete)}
			if len(res.Years) > 1 {
				total = append(total, value(res.Years[1].Total[si], res.Years[1].Complete))
			}
			if res.Average != nil {
				total = append(total, value(res.Average.Total[si], res.Average.Complete))
			}
			if len(res.Years) > 1 {
				total = append(total, pctText(res.ChangeTotal[si]))
			}
			rows = append(rows, total)
			d.table(cols, rows, map[int]bool{len(rows) - 1: true})
		}
	}
}

// pctText is a change in percent with its sign: "+12,5 %".
func pctText(v *float64) string {
	if v == nil {
		return "–"
	}
	s := num(*v, 1) + " %"
	if *v > 0 {
		s = "+" + s
	}
	return s
}
