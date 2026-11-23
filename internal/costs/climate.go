package costs

import (
	"context"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// climateUse is the electricity of the climate devices' meters (air
// conditioners, tado; Calculator.Climate) per day: summed over the meters,
// per quarter hour and in total, for the days every meter measured.
type climateUse struct {
	quarters map[string][]store.Quarter // per local day, ImportKWh summed per quarter hour
	total    map[string]float64
}

// climateDays reads the climate meters' quarter hours of [from, to). A day
// counts when every meter measured it (usableDay with dayMin).
func (c *Calculator) climateDays(ctx context.Context, meters []string, from, to time.Time, dayMin float64) (*climateUse, error) {
	loc := c.loc()
	out := &climateUse{quarters: map[string][]store.Quarter{}, total: map[string]float64{}}
	slots := map[string]map[int64]float64{}
	usableBy := map[string]int{} // day -> meters that measured it
	for _, m := range meters {
		qs, err := c.Store.Quarters(ctx, m, from, to)
		if err != nil {
			return nil, err
		}
		byDay := map[string][]store.Quarter{}
		for _, q := range qs {
			k := q.Start.In(loc).Format(dateLayout)
			byDay[k] = append(byDay[k], q)
		}
		for k, day := range byDay {
			d, _ := time.ParseInLocation(dateLayout, k, loc)
			if !c.usableDay(day, d, dayMin) {
				continue
			}
			usableBy[k]++
			if slots[k] == nil {
				slots[k] = map[int64]float64{}
			}
			for _, q := range c.fillDay(day, d) {
				slots[k][q.Start.Unix()] += val(q.ImportKWh)
			}
		}
	}
	for k, n := range usableBy {
		if n != len(meters) {
			continue
		}
		var qs []store.Quarter
		total := 0.0
		for t, v := range slots[k] {
			kwh := v
			qs = append(qs, store.Quarter{Start: time.Unix(t, 0).UTC(), ImportKWh: &kwh})
			total += v
		}
		sort.Slice(qs, func(i, j int) bool { return qs[i].Start.Before(qs[j].Start) })
		out.quarters[k], out.total[k] = qs, total
	}
	return out, nil
}

// days returns the measured days and their usage, oldest first.
func (u *climateUse) days() ([]string, []float64) {
	days := make([]string, 0, len(u.total))
	for k := range u.total {
		days = append(days, k)
	}
	sort.Strings(days)
	kwh := make([]float64, len(days))
	for i, k := range days {
		kwh[i] = u.total[k]
	}
	return days, kwh
}

// spread divides kWh over the quarter hours of day d like the climate
// devices used it (profile, already on d), or evenly when they used
// nothing.
func spread(kwh float64, profile []store.Quarter, d time.Time) map[int64]float64 {
	out := map[int64]float64{}
	total := 0.0
	for _, q := range profile {
		total += val(q.ImportKWh)
	}
	if total > 0 {
		for _, q := range profile {
			out[q.Start.Unix()] += kwh * val(q.ImportKWh) / total
		}
		return out
	}
	var slots []int64
	for t := d; t.Before(d.AddDate(0, 0, 1)); t = t.Add(15 * time.Minute) {
		slots = append(slots, t.Unix())
	}
	for _, s := range slots {
		out[s] = kwh / float64(len(slots))
	}
	return out
}
