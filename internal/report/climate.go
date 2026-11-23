package report

import (
	"context"
	"math"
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

// ClimateUsage is one climate device: how long it heated, its setpoint, its
// heating demand and the room temperature, from the plugin's history (kept
// like the minute data), and the electricity of the HomeWizard meter linked
// to it. The room temperature comes from an external sensor (tado) or else
// the device's own (unreliable, but better than none); an air conditioner's
// outdoor sensor is never used.
type ClimateUsage struct {
	Name   string
	Plugin string // the plugin instance's name
	// Hours it heated (or cooled), counted as its type says (HeatHours):
	// the hours an air conditioner was on, the hours a radiator's meter drew
	// power, the hours tado had heating demand; nil when it cannot be
	// counted (e.g. a radiator without a meter).
	Hours     *float64
	HeatHours string
	// An air conditioner: CoolHours, the hours it was on in a cooling mode;
	// UnknownHours, the hours it was on before its mode was kept in the
	// history (counted neither as heating nor as cooling).
	CoolHours, UnknownHours *float64
	// SetpointC: the mean setpoint while it heated; DemandPct: tado's mean
	// heating demand; RoomC: the mean room temperature. nil when not known.
	RoomC, SetpointC, DemandPct *float64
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

// Metric keys of the history when a device's roles are not known (the
// report on its own, without the gateway's last readings), and of history
// from before the room temperature had a value of its own.
var defaultRoles = map[string][]string{
	plugin.RoleOn:       {"power"},
	plugin.RoleSetpoint: {"preset", "target"},
	plugin.RoleDemand:   {"heating"},
	plugin.RoleRoom:     {"temp", ownRoomMetric},
}

const ownRoomMetric = "indoor"

// a radiator heats while its meter draws more than this share of the most
// it drew in the period, and at least meterMinW
const (
	meterHeatShare = 0.2
	meterMinW      = 10
)

func (b *Builder) climate(ctx context.Context, r *Report) (*Climate, error) {
	instances, err := b.Store.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	pluginName, pluginType := map[string]string{}, map[string]string{}
	for _, p := range instances {
		if p.Type != hwbattery.PluginType { // the battery has a section of its own
			pluginName[p.ID], pluginType[p.ID] = p.Name, p.Type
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
		if info, ok := plugin.Info(pluginType[pd.PluginID]); ok {
			u.HeatHours = info.HeatHours
		}
		var roles map[string]string
		if b.PluginRoles != nil {
			roles = b.PluginRoles(pd.ID)
		}
		if err := b.climateHistory(ctx, r, pd.ID, meters[pd.ID], roles, &u); err != nil {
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

// climateHistory fills the hours it heated, the mean setpoint while it
// heated, the heating demand and the room temperature, per hour from the
// plugin device's samples (and for HeatMeter from its meter's minutes).
// roles are the metric keys of the device's roles (Manager.Roles); missing
// ones fall back on defaultRoles.
func (b *Builder) climateHistory(ctx context.Context, r *Report, id, meter string, roles map[string]string, u *ClimateUsage) error {
	keys := func(role string) []string {
		var out []string
		if k := roles[role]; k != "" {
			out = append(out, k)
		}
		return append(out, defaultRoles[role]...)
	}
	note := func(t time.Time) {
		if u.From.IsZero() || t.Before(u.From) {
			u.From = t
		}
	}
	// series returns a metric per hour (unix -> mean), nil without samples
	series := func(metric string) (map[int64]float64, error) {
		ps, err := b.Store.PluginSeries(ctx, id, metric, r.From, r.To, time.Hour)
		if err != nil || len(ps) == 0 {
			return nil, err
		}
		m := make(map[int64]float64, len(ps))
		for _, p := range ps {
			m[p.T.Unix()] = p.Avg
			note(p.T)
		}
		return m, nil
	}
	// share returns per hour the part of the samples above min
	share := func(metric string, min float64) (map[int64]float64, error) {
		ps, err := b.Store.PluginShareAbove(ctx, id, metric, min, r.From, r.To, time.Hour)
		if err != nil || len(ps) == 0 {
			return nil, err
		}
		m := make(map[int64]float64, len(ps))
		for _, p := range ps {
			m[p.T.Unix()] = p.Avg
		}
		return m, nil
	}
	first := func(list []string, get func(string) (map[int64]float64, error)) (map[int64]float64, string, error) {
		for _, k := range list {
			m, err := get(k)
			if err != nil || m != nil {
				return m, k, err
			}
		}
		return nil, "", nil
	}
	seriesOf := func(k string) (map[int64]float64, error) { return series(k) }

	// the share of each hour it heated
	var heating, setWeight map[int64]float64
	var err error
	switch u.HeatHours {
	case plugin.HeatOn:
		// on, split by its mode: heating, cooling, or not known
		var onKey string
		if _, onKey, err = first(keys(plugin.RoleOn), func(k string) (map[int64]float64, error) { return share(k, 0.5) }); err != nil || onKey == "" {
			break
		}
		heat, cool := 1.0, -1.0
		var unknown, cooling map[int64]float64
		if heating, err = b.shareWith(ctx, r, id, onKey, plugin.ModeMetric, &heat); err != nil {
			break
		}
		if cooling, err = b.shareWith(ctx, r, id, onKey, plugin.ModeMetric, &cool); err != nil {
			break
		}
		if unknown, err = b.shareWith(ctx, r, id, onKey, plugin.ModeMetric, nil); err != nil {
			break
		}
		u.CoolHours = sum(cooling)
		if h := sum(unknown); h != nil && *h > 0 {
			u.UnknownHours = h
		}
		// the setpoint while it heated, or was on in an unknown mode
		setWeight = map[int64]float64{}
		for t, v := range heating {
			setWeight[t] += v
		}
		for t, v := range unknown {
			setWeight[t] += v
		}
	case plugin.HeatDemand:
		heating, _, err = first(keys(plugin.RoleDemand), func(k string) (map[int64]float64, error) { return share(k, 0) })
	case plugin.HeatMeter:
		if meter != "" {
			heating, err = b.meterHeating(ctx, r, meter)
		}
	}
	if err != nil {
		return err
	}
	u.Hours = sum(heating)
	if setWeight == nil {
		setWeight = heating
	}

	set, _, err := first(keys(plugin.RoleSetpoint), seriesOf)
	if err != nil {
		return err
	}
	u.SetpointC = weightedMean(set, setWeight)
	if u.HeatHours == plugin.HeatDemand {
		demand, _, err := first(keys(plugin.RoleDemand), seriesOf)
		if err != nil {
			return err
		}
		u.DemandPct = weightedMean(demand, nil)
	}

	// the room: the device's room value (linked sensor, else its own), or
	// its own sensor for history from before that value
	room, roomKey, err := first(append([]string{plugin.RoomMetric}, keys(plugin.RoleRoom)...), seriesOf)
	if err != nil {
		return err
	}
	u.RoomC = weightedMean(room, nil)
	switch {
	case roomKey == plugin.RoomMetric:
		own, err := series(plugin.RoomOwnMetric)
		if err != nil {
			return err
		}
		if s := weightedMean(own, nil); s != nil && *s >= 0.5 {
			u.RoomOwn = true // mostly the device's own sensor
		}
	case roomKey != "" && roomKey != "temp":
		u.RoomOwn = u.HeatHours != plugin.HeatDemand // a device's own sensor; tado is an external one
	}
	if !u.From.IsZero() {
		u.From = u.From.In(r.Loc)
	}
	return nil
}

// meterHeating returns per hour the part of the minutes in which a meter
// drew power to heat: more than meterHeatShare of the most it drew in the
// period, and at least meterMinW. nil without minute data.
func (b *Builder) meterHeating(ctx context.Context, r *Report, meter string) (map[int64]float64, error) {
	mins, err := b.Store.Minutes(ctx, meter, r.From, r.To)
	if err != nil {
		return nil, err
	}
	peak := 0.0
	for _, m := range mins {
		if m.RateAvg != nil {
			peak = math.Max(peak, *m.RateAvg)
		}
	}
	if peak == 0 {
		return nil, nil
	}
	limit := math.Max(meterMinW, meterHeatShare*peak)
	out := map[int64]float64{} // hour -> part of it heated
	for _, m := range mins {
		if m.RateAvg != nil && *m.RateAvg > limit {
			h := r.From.Unix() + (m.Minute.Unix()-r.From.Unix())/3600*3600
			out[h] += 1.0 / 60
		}
	}
	return out, nil
}

// shareWith returns per hour the part of the samples of metric (above 0.5:
// on) taken with withMetric at value with (nil: without it).
func (b *Builder) shareWith(ctx context.Context, r *Report, id, metric, withMetric string, with *float64) (map[int64]float64, error) {
	ps, err := b.Store.PluginShareWith(ctx, id, metric, 0.5, withMetric, with, r.From, r.To, time.Hour)
	if err != nil {
		return nil, err
	}
	m := make(map[int64]float64, len(ps))
	for _, p := range ps {
		m[p.T.Unix()] = p.Avg
	}
	return m, nil
}

// sum adds the hours of a map of parts per hour; nil for a nil map.
func sum(m map[int64]float64) *float64 {
	if m == nil {
		return nil
	}
	h := 0.0
	for _, v := range m {
		h += v
	}
	return &h
}

// weightedMean is the mean of v per hour, weighted by w per hour (nil: all
// hours count the same); nil when nothing counts.
func weightedMean(v, w map[int64]float64) *float64 {
	sum, n := 0.0, 0.0
	for t, x := range v {
		wt := 1.0
		if w != nil {
			wt = w[t]
		}
		sum += x * wt
		n += wt
	}
	if n == 0 {
		return nil
	}
	avg := sum / n
	return &avg
}
