package thermal

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// IndoorMaxAge: a room temperature older than this is not "now": no
// prognosis without a recent one (§5.5).
const IndoorMaxAge = 30 * time.Minute

// ErrAfterAsOf is returned by an as-of history for a read after its moment.
var ErrAfterAsOf = errors.New("thermal: read after as-of")

// Indoor is the zone's room temperature at a moment.
type Indoor struct {
	Value float64   `json:"value"`
	At    time.Time `json:"at"`
	Class string    `json:"class"`
}

// SourceState is what a source did at a moment: on (in Mode, for On) or
// off (OffFor since a run, -1 when longer ago than the after-run or not
// known), and its setpoint then.
type SourceState struct {
	Key      string        `json:"key"`
	Mode     string        `json:"mode"`
	Known    bool          `json:"known"`
	On       bool          `json:"on"`
	OnFor    time.Duration `json:"on_for"`
	OffFor   time.Duration `json:"off_for"`
	Setpoint *float64      `json:"setpoint"`
}

// History is the read port of a zone's measured history. A prognosis built
// as of a moment reads it through AsOfHistory, which refuses every read
// after that moment; the backtest reads the same way, so neither sees the
// future.
type History interface {
	// Indoor is the last room temperature at or before at (a block that
	// ended by then), nil when none is IndoorMaxAge recent.
	Indoor(ctx context.Context, at time.Time) (*Indoor, error)
	// Temp is the room temperature at t (nil: unknown), from blocks that
	// ended by then.
	Temp(ctx context.Context, at time.Time) (*float64, error)
	// States are the sources' states at a moment.
	States(ctx context.Context, at time.Time) ([]SourceState, error)
}

// zoneData is a zone's history in a window, read once.
type zoneData struct {
	temps   []Point
	outdoor []weather.Obs
	sources []SourceHistory
}

// memHistory is a History on data in memory, cut at limit (zero: none):
// nothing after limit is ever read, and a read after it fails.
type memHistory struct {
	temps   series
	sources []SourceHistory
	limit   time.Time
}

func newMemHistory(d zoneData) *memHistory {
	return &memHistory{temps: tempSeries(append([]Point(nil), d.temps...)), sources: d.sources}
}

// AsOfHistory returns h cut at asOf: a read after asOf fails with
// ErrAfterAsOf, and what it returns uses nothing measured after asOf.
func AsOfHistory(h History, asOf time.Time) History {
	if m, ok := h.(*memHistory); ok {
		c := *m
		if c.limit.IsZero() || asOf.Before(c.limit) {
			c.limit = asOf
		}
		return &c
	}
	return &gated{h: h, asOf: asOf}
}

// gated refuses reads after asOf of another History.
type gated struct {
	h    History
	asOf time.Time
}

func (g *gated) check(at time.Time) error {
	if at.After(g.asOf) {
		return fmt.Errorf("%w: %s after %s", ErrAfterAsOf, at.UTC().Format(time.RFC3339), g.asOf.UTC().Format(time.RFC3339))
	}
	return nil
}

func (g *gated) Indoor(ctx context.Context, at time.Time) (*Indoor, error) {
	if err := g.check(at); err != nil {
		return nil, err
	}
	return g.h.Indoor(ctx, at)
}

func (g *gated) Temp(ctx context.Context, at time.Time) (*float64, error) {
	if err := g.check(at); err != nil {
		return nil, err
	}
	return g.h.Temp(ctx, at)
}

func (g *gated) States(ctx context.Context, at time.Time) ([]SourceState, error) {
	if err := g.check(at); err != nil {
		return nil, err
	}
	return g.h.States(ctx, at)
}

func (m *memHistory) check(at time.Time) error {
	if !m.limit.IsZero() && at.After(m.limit) {
		return fmt.Errorf("%w: %s after %s", ErrAfterAsOf, at.UTC().Format(time.RFC3339), m.limit.UTC().Format(time.RFC3339))
	}
	return nil
}

// ended reports whether the block of p was over at t.
func ended(p Point, t time.Time) bool { return !p.end().After(t) }

func (m *memHistory) Indoor(_ context.Context, at time.Time) (*Indoor, error) {
	if err := m.check(at); err != nil {
		return nil, err
	}
	pts := m.temps.pts
	i := sort.Search(len(pts), func(i int) bool { return !ended(pts[i], at) })
	if i == 0 {
		return nil, nil
	}
	p := pts[i-1]
	end := p.end()
	if at.Sub(end) > IndoorMaxAge {
		return nil, nil
	}
	return &Indoor{Value: round(p.V, 2), At: end, Class: p.Class}, nil
}

func (m *memHistory) Temp(_ context.Context, at time.Time) (*float64, error) {
	if err := m.check(at); err != nil {
		return nil, err
	}
	limit := at
	if !m.limit.IsZero() && m.limit.Before(limit) {
		limit = m.limit
	}
	// only blocks that ended by the limit: cut the series there
	pts := m.temps.pts
	i := sort.Search(len(pts), func(i int) bool { return !ended(pts[i], limit) })
	s := m.temps
	s.pts = pts[:i]
	v, ok := s.value(at)
	if !ok {
		return nil, nil
	}
	return fptr(round(v, 2)), nil
}

func (m *memHistory) States(_ context.Context, at time.Time) ([]SourceState, error) {
	if err := m.check(at); err != nil {
		return nil, err
	}
	out := make([]SourceState, 0, len(m.sources))
	for _, s := range m.sources {
		out = append(out, stateAt(s, at))
	}
	return out, nil
}

// StateWindow is how far back a source's state at a moment is read: the
// same window for a prognosis and for the backtest, so both decide on/off
// alike and neither sees a sample after the moment.
const StateWindow = 6 * time.Hour

// window returns the samples in [lo, at].
func window(ss []plugin.Sample, lo, at time.Time) []plugin.Sample {
	i := sort.Search(len(ss), func(i int) bool { return !ss[i].T.Before(lo) })
	j := sort.Search(len(ss), func(i int) bool { return ss[i].T.After(at) })
	if i >= j {
		return nil
	}
	return ss[i:j]
}

// stateAt is a source's state at a moment, from its samples in the
// StateWindow up to that moment only (plugin.OnPeriods on them): known
// while the last sample is not older than the gap rule allows.
func stateAt(s SourceHistory, at time.Time) SourceState {
	st := SourceState{Key: s.Source.Key(), Mode: ModeHeat, OffFor: -1}
	st.Setpoint = setpointAt(s.Setpoints, at)
	if !s.Has {
		return st
	}
	lo := at.Add(-StateWindow)
	var on []plugin.Sample
	if s.Source.Kind == SourceRadiator {
		on = plugin.MeterOn(window(s.Rates, lo, at))
	} else {
		on = window(s.Raw, lo, at)
	}
	if len(on) == 0 {
		return st
	}
	to := at.Add(time.Nanosecond)
	h := plugin.OnPeriods(on, window(s.Mode, lo, at), to)
	if len(h.Spans) == 0 {
		return st
	}
	spans := h.Spans
	i := len(spans) - 1
	sp := spans[i]
	if !sp.To.Equal(to) {
		return st // the last sample is older than the gap: unknown
	}
	st.Known, st.On = true, sp.On
	if s.Source.Kind == SourceAirco && sp.Mode == plugin.ModeCool {
		st.Mode = ModeCool
	}
	j := i
	for j > 0 && spans[j-1].On == sp.On && spans[j-1].To.Equal(spans[j].From) {
		j--
	}
	if sp.On {
		st.OnFor = at.Sub(spans[j].From)
	} else if j > 0 && spans[j-1].On && spans[j-1].To.Equal(spans[j].From) {
		if d := at.Sub(spans[j].From); d <= AfterrunWindow {
			st.OffFor = d
		}
	}
	return st
}

// reader reads a zone's history from the store.
type reader struct {
	st      Store
	weather weather.Reader
	devices map[string]Device
}

// readZone reads a zone's history in [from, to): the room temperature
// blocks of its sensor periods (the return air dropped where a room sensor
// counts), the outdoor hours of its location and the sources' on/off
// histories (plugin.OnPeriods, read from plugin.OnLeadIn before from) with
// their meters and setpoints.
func (r reader) readZone(ctx context.Context, z Zone, from, to time.Time) (zoneData, error) {
	var d zoneData
	cls := zoneSensorClass(z, r.devices)
	for _, sp := range z.Sensors {
		lo, hi := maxTime(from, sp.From), to
		if !sp.To.IsZero() && sp.To.Before(hi) {
			hi = sp.To
		}
		if !hi.After(lo) {
			continue
		}
		pts, err := r.readTemps(ctx, sp.DeviceID, lo, hi, cls)
		if err != nil {
			return d, err
		}
		d.temps = append(d.temps, pts...)
	}
	if r.weather != nil && z.Config.Location != "" {
		obs, err := r.weather.Observations(ctx, z.Config.Location, from.Add(-outdoorGap), to.Add(outdoorGap))
		if err != nil {
			return d, err
		}
		d.outdoor = obs
	}
	for _, src := range z.Config.Sources {
		h, err := r.readSource(ctx, src, from.Add(-plugin.OnLeadIn), to)
		if err != nil {
			return d, err
		}
		d.sources = append(d.sources, h)
	}
	return d, nil
}

// zoneSensorClass is the class of the zone's current sensor.
func zoneSensorClass(z Zone, devices map[string]Device) string {
	if d, ok := devices[z.Config.Sensor]; ok {
		return d.SensorClass()
	}
	return SensorRoom
}

// readTemps reads the room temperature of a sensor device in [from, to)
// as 5-minute blocks on the clock. A device with an external sensor stores
// "room" with "room_own" beside it (1: the device's own sensor), and the
// room temperature precedence holds within a block too: the mean of its
// external readings when it has any, else of its own readings (with the
// device's own class). The return air of an air conditioner is dropped
// when the zone's sensor is a room sensor (it is only used when there is
// nothing else). A block cut off by to ends at its last reading (End), so
// a prognosis as of to sees the current, unfinished block.
func (r reader) readTemps(ctx context.Context, id string, from, to time.Time, zoneClass string) ([]Point, error) {
	rs, err := r.roomSamples(ctx, id, from, to)
	if err != nil {
		return nil, err
	}
	type acc struct {
		ext, own   float64
		nExt, nOwn int
		last       time.Time
	}
	blocks := map[int64]*acc{}
	var keys []int64
	for _, s := range rs {
		k := s.At.Truncate(Block).Unix()
		a := blocks[k]
		if a == nil {
			a = &acc{}
			blocks[k] = a
			keys = append(keys, k)
		}
		if s.Own {
			a.own += s.V
			a.nOwn++
		} else {
			a.ext += s.V
			a.nExt++
		}
		a.last = s.At
	}
	dev, ok := r.devices[id]
	external, ownCls := SensorRoom, SensorInDevice
	if ok {
		ownCls = dev.ownClass()
		if !dev.LinkSensor {
			external = ownCls
		}
	}
	out := make([]Point, 0, len(keys))
	for _, k := range keys {
		a := blocks[k]
		start := time.Unix(k, 0).UTC()
		p := Point{At: start.Add(Block / 2), Class: external}
		if a.nExt > 0 {
			p.V = a.ext / float64(a.nExt)
		} else {
			p.V, p.Class = a.own/float64(a.nOwn), ownCls
		}
		if p.Class == SensorReturnAir && zoneClass != SensorReturnAir {
			continue
		}
		if end := start.Add(Block); end.After(to) {
			p.End = a.last
		}
		out = append(out, p)
	}
	return out, nil
}

// roomSample is one stored room temperature of a device: Own when it came
// from the device's own sensor.
type roomSample struct {
	At  time.Time
	V   float64
	Own bool
}

// roomSamples reads a device's room temperatures in [from, to), oldest
// first, with their origin.
func (r reader) roomSamples(ctx context.Context, id string, from, to time.Time) ([]roomSample, error) {
	dev, ok := r.devices[id]
	metric := plugin.RoomMetric
	if ok && dev.RoomMetric != "" {
		metric = dev.RoomMetric
	}
	vals, err := r.st.PluginSamples(ctx, id, metric, from, to)
	if err != nil {
		return nil, err
	}
	own := map[int64]bool{}
	allOwn := ok && !dev.LinkSensor // a device without a link only has its own sensor
	if ok && dev.OwnMetric != "" {
		flags, err := r.st.PluginSamples(ctx, id, dev.OwnMetric, from, to)
		if err != nil {
			return nil, err
		}
		for _, f := range flags {
			own[f.T.UnixMilli()] = f.Value > 0.5
		}
	}
	out := make([]roomSample, len(vals))
	for i, v := range vals {
		out[i] = roomSample{At: v.T, V: v.Value, Own: allOwn || own[v.T.UnixMilli()]}
	}
	return out, nil
}

// readSource reads a source's on/off history in [from, to): an air
// conditioner's on and mode metrics, a radiator's meter (plugin.MeterOn),
// the central heating's demand (> 0 is on); with the meter's quarter hours
// and the setpoints.
func (r reader) readSource(ctx context.Context, src Source, from, to time.Time) (SourceHistory, error) {
	h := SourceHistory{Source: src}
	dev, ok := r.devices[src.DeviceID]
	if src.DeviceID == "" || !ok {
		return h, nil
	}
	samples := func(metric string) ([]plugin.Sample, error) {
		if metric == "" {
			return nil, nil
		}
		rows, err := r.st.PluginSamples(ctx, src.DeviceID, metric, from, to)
		if err != nil {
			return nil, err
		}
		out := make([]plugin.Sample, len(rows))
		for i, x := range rows {
			out[i] = plugin.Sample{T: x.T, V: x.Value}
		}
		return out, nil
	}
	var on []plugin.Sample
	var err error
	switch src.Kind {
	case SourceAirco:
		if on, err = samples(dev.OnMetric); err != nil {
			return h, err
		}
		if h.Mode, err = samples(dev.ModeMetric); err != nil {
			return h, err
		}
		h.Raw = on
	case SourceRadiator:
		if dev.Meter != "" {
			mins, err := r.st.Minutes(ctx, dev.Meter, from, to)
			if err != nil {
				return h, err
			}
			rates := make([]plugin.Sample, 0, len(mins))
			for _, m := range mins {
				if m.RateAvg != nil {
					rates = append(rates, plugin.Sample{T: m.Minute, V: *m.RateAvg})
				}
			}
			h.Rates = rates
			on = plugin.MeterOn(rates)
		}
	case SourceCV:
		d, err := samples(dev.DemandMetric)
		if err != nil {
			return h, err
		}
		on = make([]plugin.Sample, len(d))
		for i, x := range d {
			on[i] = plugin.Sample{T: x.T}
			if x.V > 0 {
				on[i].V = 1
			}
		}
		h.Raw = on
	}
	if len(on) > 0 {
		h.Has = true
		h.On = plugin.OnPeriods(on, h.Mode, to)
	}
	if dev.Meter != "" && src.Kind != SourceCV {
		h.Metered = true
		if h.Quarters, err = r.st.Quarters(ctx, dev.Meter, from, to); err != nil {
			return h, err
		}
	}
	if h.Setpoints, err = samples(dev.SetpointMetric); err != nil {
		return h, err
	}
	return h, nil
}

// fromStore converts the stored episodes.
func fromStore(rows []store.ThermalEpisode) []Episode {
	out := make([]Episode, 0, len(rows))
	for _, r := range rows {
		e := Episode{Kind: r.Kind, Source: r.Source, Start: r.Start, End: r.End, TStart: r.TStart, TEnd: r.TEnd, TOut: r.TOut,
			KWh: r.KWh, Quality: r.Quality, Epoch: r.Epoch}
		_ = unmarshal(r.Detail, &e.Detail)
		out = append(out, e)
	}
	return out
}

// toStore converts episodes for the store.
func toStore(zone string, es []Episode, epoch int64) []store.ThermalEpisode {
	out := make([]store.ThermalEpisode, 0, len(es))
	for _, e := range es {
		out = append(out, store.ThermalEpisode{ZoneID: zone, Kind: e.Kind, Source: e.Source, Start: e.Start, End: e.End,
			TStart: e.TStart, TEnd: e.TEnd, TOut: e.TOut, KWh: e.KWh, Quality: e.Quality, Epoch: epoch, Detail: marshal(e.Detail)})
	}
	return out
}
