package advice

import (
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

type ForecastInfo struct {
	Expires *time.Time `json:"expires_at,omitempty"`
	prices.Outlook
	Generated *time.Time `json:"generated_at,omitempty"`
	Fetched   *time.Time `json:"fetched_at,omitempty"`
	Model     string     `json:"model,omitempty"`
	Until     *time.Time `json:"until,omitempty"`
	Stale     bool       `json:"stale"`
}

func NewForecastInfo(o prices.Outlook, now time.Time) *ForecastInfo {
	f := &ForecastInfo{Outlook: o}
	if r := o.Release; r != nil && len(r.Hours) > 0 {
		expiry := r.Expires()
		f.Expires = &expiry
		end := r.Hours[len(r.Hours)-1].Start.Add(time.Hour)
		f.Generated, f.Fetched, f.Model, f.Until, f.Stale = &r.Generated, &r.Fetched, r.Model, &end, !r.Fresh(now)
	}
	return f
}

type PriceHour struct {
	Start    time.Time   `json:"start"`
	Average  *float64    `json:"average,omitempty"`
	Forecast int         `json:"forecast"`
	Band     *[2]float64 `json:"band,omitempty"`
}

type PriceDay struct {
	Hours    []PriceHour `json:"hours,omitempty"`
	Day      string      `json:"day"`
	Total    int         `json:"total"`
	Known    int         `json:"known"`
	Forecast int         `json:"forecast"`
	Average  *float64    `json:"average,omitempty"`
	Cheapest *Window     `json:"cheapest,omitempty"`
	Band     *[2]float64 `json:"band,omitempty"`
	Gas      *float64    `json:"gas,omitempty"`
	Heating  *Heating    `json:"heating,omitempty"`
}

// priceDays describes the remaining local day. A cheap hour is a complete
// clock hour, independent of the appliance-specific feasible windows.
func priceDays(days []time.Time, qs []costs.QuarterPrice, set costs.PriceSet, h *HeatingAssumptions) []PriceDay {
	var out []PriceDay
	for _, d := range days {
		end := d.AddDate(0, 0, 1)
		p := PriceDay{Day: d.Format("2006-01-02")}
		var sum float64
		for i, q := range qs {
			if q.Start.Before(d) || !q.Start.Before(end) {
				continue
			}
			p.Total++
			if q.Known {
				p.Known++
				sum += q.ImportEUR
				if q.Forecast {
					p.Forecast++
				}
			}
			if q.Start.Minute() != 0 || i+4 > len(qs) {
				continue
			}
			hour := PriceHour{Start: q.Start}
			var avg float64
			complete := true
			for _, part := range qs[i : i+4] {
				complete = complete && part.Known
				avg += part.ImportEUR / 4
				if part.Forecast {
					hour.Forecast++
				}
			}
			if complete {
				hour.Average = &avg
				hour.Band = q.Band
				if p.Cheapest == nil || avg < p.Cheapest.EUR {
					p.Cheapest = &Window{Start: q.Start, End: q.Start.Add(time.Hour), EUR: avg}
					p.Band = q.Band
				}
			}
			p.Hours = append(p.Hours, hour)
		}
		if p.Known > 0 {
			v := sum / float64(p.Known)
			p.Average = &v
		}
		gasStart := time.Date(d.Year(), d.Month(), d.Day(), 6, 0, 0, 0, d.Location())
		if g, ok := set.Gas(gasStart); ok {
			p.Gas = &g
		}
		if !d.Before(set.From) && h != nil && p.Known == p.Total && p.Total > 0 && p.Gas != nil {
			p.Heating, _ = heating(set, *h, d, end)
		}
		out = append(out, p)
	}
	return out
}
