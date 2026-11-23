package report

import (
	"context"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin/hwbattery"
)

// Climate is the climate devices of the plugins (air conditioners, tado,
// radiators) over the period.
type Climate struct {
	List []ClimateUsage
	// Incomplete: the costs of a meter could not all be calculated.
	Incomplete bool
	// OutdoorC: the mean outdoor temperature of the period from the KNMI
	// (OutdoorStation), never from an air conditioner's own sensor; nil
	// without weather data.
	OutdoorC       *float64
	OutdoorStation string
}

// ClimateUsage is one climate device: how long it was on, its setpoint and
// the room temperature, from the plugin's history (kept like the minute
// data), and the electricity of the HomeWizard meter linked to it. The room
// temperature comes from an external sensor (tado) or else the device's own
// (an air conditioner's indoor sensor: unreliable, but better than none);
// an air conditioner's outdoor sensor is never used.
type ClimateUsage struct {
	Name   string
	Plugin string // the plugin instance's name
	// OnHours: hours switched on; nil when the device reports no on/off.
	OnHours *float64
	// Averages over the hours with data; nil when not reported.
	RoomC, SetpointC *float64
	// RoomOwn: RoomC is the device's own sensor, not an external one.
	RoomOwn bool
	// From: the first hour with plugin data in the period (zero: none);
	// later than the report's start when the history does not go back
	// that far.
	From time.Time
	// The linked meter: its name, usage and cost. SharedMeter: the meter
	// also measures other climate devices, so its usage is theirs too.
	Meter       string
	MeterKWh    *float64
	MeterEUR    *float64
	SharedMeter bool
}

// metrics of the climate plugins, in order of preference: the room
// temperature an air conditioner or radiator uses (plugin.RoomMetric: its
// linked sensor, else its own), tado's own, or for history from before
// RoomMetric an air conditioner's indoor sensor (ownRoomMetric)
var (
	roomMetrics     = []string{plugin.RoomMetric, "temp", ownRoomMetric}
	setpointMetrics = []string{"preset", "target"} // the setpoint, averaged while on
)

const ownRoomMetric = "indoor"

func (b *Builder) climate(ctx context.Context, r *Report) (*Climate, error) {
	instances, err := b.Store.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	pluginName := map[string]string{}
	for _, p := range instances {
		if p.Type != hwbattery.PluginType { // the battery has a section of its own
			pluginName[p.ID] = p.Name
		}
	}
	devices, err := b.Store.AllPluginDevices(ctx)
	if err != nil {
		return nil, err
	}
	meters, err := b.Store.PluginMeters(ctx)
	if err != nil {
		return nil, err
	}
	perMeter := map[string]int{}
	for _, m := range meters {
		perMeter[m]++
	}
	meterName := map[string]string{}
	if b.Devices != nil {
		for _, d := range b.Devices() {
			meterName[d.ID] = d.Name
		}
	}
	out := &Climate{}
	usage := map[string]*costs.Result{} // per meter
	for _, pd := range devices {
		name, ok := pluginName[pd.PluginID]
		if !ok {
			continue
		}
		u := ClimateUsage{Name: pd.Name, Plugin: name}
		if err := b.climateHistory(ctx, r, pd.ID, &u); err != nil {
			return nil, err
		}
		if m, ok := meters[pd.ID]; ok && b.Costs != nil {
			res := usage[m]
			if res == nil {
				if res, err = b.Costs.Usage(ctx, m, r.From, r.To, costs.BucketMonth); err != nil {
					return nil, err
				}
				usage[m] = res
			}
			kwh, cost := res.Total.ImportKWh, res.Total.TotalEUR
			u.Meter, u.MeterKWh, u.MeterEUR, u.SharedMeter = meterName[m], &kwh, &cost, perMeter[m] > 1
			if !res.Total.Complete {
				out.Incomplete = true
			}
		}
		if u.From.IsZero() && (u.MeterKWh == nil || *u.MeterKWh < 0.005) {
			continue // nothing measured in the period
		}
		out.List = append(out.List, u)
	}
	if len(out.List) == 0 {
		return nil, nil
	}
	if b.Weather != nil {
		if out.OutdoorC, out.OutdoorStation, err = b.Weather.MeanTemp(ctx, r.From, r.To); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out.List, func(i, j int) bool { return out.List[i].Name < out.List[j].Name })
	return out, nil
}

// climateHistory fills the hours on and the mean temperatures from the
// plugin device's samples, averaged per hour.
func (b *Builder) climateHistory(ctx context.Context, r *Report, id string, u *ClimateUsage) error {
	series := func(metric string) (map[int64]float64, error) {
		ps, err := b.Store.PluginSeries(ctx, id, metric, r.From, r.To, time.Hour)
		if err != nil || len(ps) == 0 {
			return nil, err
		}
		m := make(map[int64]float64, len(ps))
		for _, p := range ps {
			m[p.T.Unix()] = p.Avg
			if u.From.IsZero() || p.T.Before(u.From) {
				u.From = p.T
			}
		}
		return m, nil
	}
	first := func(keys []string) (map[int64]float64, string, error) {
		for _, k := range keys {
			m, err := series(k)
			if err != nil || m != nil {
				return m, k, err
			}
		}
		return nil, "", nil
	}
	mean := func(m map[int64]float64, keep func(int64) bool) *float64 {
		sum, n := 0.0, 0
		for t, v := range m {
			if keep == nil || keep(t) {
				sum += v
				n++
			}
		}
		if n == 0 {
			return nil
		}
		avg := sum / float64(n)
		return &avg
	}
	power, err := series("power")
	if err != nil {
		return err
	}
	if power != nil {
		h := 0.0
		for _, v := range power {
			h += v // the share of the hour it was on
		}
		u.OnHours = &h
	}
	room, roomKey, err := first(roomMetrics)
	if err != nil {
		return err
	}
	set, _, err := first(setpointMetrics)
	if err != nil {
		return err
	}
	u.RoomC, u.RoomOwn = mean(room, nil), roomKey == ownRoomMetric
	if roomKey == plugin.RoomMetric {
		// mostly from the device's own sensor (no external one, or it was
		// offline)
		own, err := series(plugin.RoomOwnMetric)
		if err != nil {
			return err
		}
		if share := mean(own, nil); share != nil && *share >= 0.5 {
			u.RoomOwn = true
		}
	}
	u.SetpointC = mean(set, func(t int64) bool { return power == nil || power[t] >= 0.5 })
	if !u.From.IsZero() {
		u.From = u.From.In(r.Loc)
	}
	return nil
}
