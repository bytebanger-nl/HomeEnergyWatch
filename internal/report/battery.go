package report

import (
	"context"
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
)

// Battery is the home batteries over the period.
type Battery struct {
	List []BatteryUsage
}

// BatteryUsage is one battery: what it charged and discharged, its charge
// level, and what charging cost against what discharging was worth.
type BatteryUsage struct {
	Name          string
	ChargedKWh    float64
	DischargedKWh float64
	// Buckets: charged (ImportKWh) and discharged (ExportKWh) per day or
	// month of the report.
	Buckets []costs.Bucket
	// Charge level from the minute data (nil when none is kept for the
	// period, see HWLOCAL_RETENTION_DAYS).
	SocMin, SocAvg, SocMax *float64
	Value                  *costs.BatteryValue
}

// LossKWh is what was charged but not discharged (losses plus a change of
// charge level).
func (u BatteryUsage) LossKWh() float64 { return u.ChargedKWh - u.DischargedKWh }

func (b *Builder) battery(ctx context.Context, r *Report) (*Battery, error) {
	if b.Devices == nil {
		return nil, nil
	}
	out := &Battery{}
	for _, dev := range b.Devices() {
		if dev.Kind != homewizard.KindBattery {
			continue
		}
		qs, err := b.Store.Quarters(ctx, dev.ID, r.From, r.To)
		if err != nil {
			return nil, err
		}
		u := BatteryUsage{Name: dev.Name}
		starts := bucketStarts(r)
		u.Buckets = make([]costs.Bucket, len(starts))
		for i, s := range starts {
			u.Buckets[i].Start = s
		}
		i := 0
		for _, q := range qs {
			for i+1 < len(starts) && !q.Start.Before(starts[i+1]) {
				i++
			}
			in, ex := val(q.ImportKWh), val(q.ExportKWh)
			u.ChargedKWh += in
			u.DischargedKWh += ex
			if len(u.Buckets) > 0 {
				u.Buckets[i].ImportKWh += in
				u.Buckets[i].ExportKWh += ex
			}
		}
		if u.ChargedKWh < 0.005 && u.DischargedKWh < 0.005 {
			continue
		}
		mins, err := b.Store.Minutes(ctx, dev.ID, r.From, r.To)
		if err != nil {
			return nil, err
		}
		lo, hi, sum, n := math.Inf(1), math.Inf(-1), 0.0, 0
		for _, m := range mins {
			if m.SocPct == nil {
				continue
			}
			v := *m.SocPct
			lo, hi, sum, n = math.Min(lo, v), math.Max(hi, v), sum+v, n+1
		}
		if n > 0 {
			avg := sum / float64(n)
			u.SocMin, u.SocAvg, u.SocMax = &lo, &avg, &hi
		}
		if b.Costs != nil {
			if u.Value, err = b.Costs.Battery(ctx, dev.ID, r.From, r.To); err != nil {
				return nil, err
			}
		}
		out.List = append(out.List, u)
	}
	if len(out.List) == 0 {
		return nil, nil
	}
	return out, nil
}

// bucketStarts returns the starts of the report's days or months.
func bucketStarts(r *Report) []time.Time {
	var out []time.Time
	for t := r.From.In(r.Loc); t.Before(r.To); {
		out = append(out, t)
		if r.Bucket == costs.BucketMonth {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, r.Loc)
		} else {
			t = t.AddDate(0, 0, 1)
		}
	}
	return out
}
