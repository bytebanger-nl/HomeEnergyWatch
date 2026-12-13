package thermal

import (
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// Step is the time step of a prognosis: a quarter hour, the resolution of
// the meters and the prices.
const Step = 15 * time.Minute

// Range is a learned value as a prognosis uses it: median and p10/p90 (a
// manual value is a point).
type Range struct {
	Med float64 `json:"med"`
	P10 float64 `json:"p10"`
	P90 float64 `json:"p90"`
}

// SourceModel is what a prognosis knows of one source in one mode.
type SourceModel struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Mode     string `json:"mode"`
	DeviceID string `json:"device_id"`
	// Rise after 30/60/120 min (nil: unknown; the 60 min one is needed).
	Rise [3]*Range `json:"rise"`
	// ByOutdoor: the rise after an hour per outdoor class (enough
	// evidence only), to scale the curve.
	ByOutdoor map[string]float64 `json:"by_outdoor,omitempty"`
	Afterrun  *float64           `json:"afterrun"`
	// KWhShape per quarter hour from switching on, KWhPerH after it (nil:
	// no energy known: no amount).
	KWhShape []float64 `json:"kwh_shape,omitempty"`
	KWhPerH  *float64  `json:"kwh_per_h"`
	// KWhPerC is the energy per degree of rise (nil: not known); the
	// advice settles a colder end state with it.
	KWhPerC *float64 `json:"kwh_per_c"`
	// AfterKWh is the energy of the after-run window after switching off
	// (nil: not known; the after-run's energy is then unknown).
	AfterKWh *float64 `json:"after_kwh"`
	// Origins says per field (FieldRise60, FieldKWhPerH, ...) where the
	// value comes from (ValueLearned, ValueManual, ValuePinned); Metered:
	// the source has its own meter.
	Origins map[string]string `json:"origins"`
	Metered bool              `json:"metered"`
}

// Where a model value comes from.
const (
	ValueLearned = "learned" // learned from the history
	ValueManual  = "manual"  // the user's own value: an assumption
	ValuePinned  = "pinned"  // the user's own value, pinned over what is learned
)

// valueOrigin is where the value of an effective field comes from.
func valueOrigin(f appliance.Field) string {
	switch {
	case f.Pinned:
		return ValuePinned
	case f.Origin == appliance.OriginManual:
		return ValueManual
	}
	return ValueLearned
}

// Origin is where a field's value comes from ("" without a value).
func (m SourceModel) Origin(field string) string { return m.Origins[field] }

// EnergyOrigin is where the source's energy comes from: the user's own
// value when any energy number it rests on is one (pinned first), else
// learned; "" when its energy is not known.
func (m SourceModel) EnergyOrigin() string {
	if m.KWhPerH == nil {
		return ""
	}
	out := ValueLearned
	for _, f := range []string{FieldKWhPerH, FieldAfterKWh, FieldKWhPerC} {
		switch m.Origins[f] {
		case ValuePinned:
			return ValuePinned
		case ValueManual:
			out = ValueManual
		}
	}
	return out
}

// usable reports whether the source can be simulated (a rise after an
// hour is known).
func (m SourceModel) usable() bool { return m.Rise[1] != nil }

// Model is the frozen set of numbers a prognosis runs on, taken from a
// profile: no store, no clock.
type Model struct {
	K *Range `json:"k"`
	// KOrigin is where K comes from (ValueLearned, ...).
	KOrigin string        `json:"k_origin,omitempty"`
	Sources []SourceModel `json:"sources"`
	// SensorClass and Representative: the zone's sensor.
	SensorClass    string `json:"sensor_class"`
	Representative bool   `json:"representative"`
	// Coupled: the zone is coupled to another (wider band).
	Coupled bool `json:"coupled"`
	// Horizons is the rolling backtest per horizon: whether the model is
	// shown there and the band scale.
	Horizons []HorizonQuality `json:"horizons"`
}

// source finds the model of a source in a mode.
func (m Model) source(key, mode string) (SourceModel, bool) {
	for _, s := range m.Sources {
		if s.Key == key && s.Mode == mode {
			return s, true
		}
	}
	return SourceModel{}, false
}

// rangeOf reads a field as a range; nil when it has no value.
func rangeOf(f appliance.Field, minN int) *Range {
	v, ok := f.Value.(float64)
	if !ok {
		return nil
	}
	if f.Origin == appliance.OriginMeasured && f.Sample < minN {
		return nil
	}
	r := &Range{Med: v, P10: v, P90: v}
	if f.Spread != nil && f.Origin == appliance.OriginMeasured {
		r.P10, r.P90 = f.Spread.P10, f.Spread.P90
	}
	return r
}

// ModelOf takes the numbers of an effective profile (Effective): only
// values that are known there (learned with at least "redelijk", or set by
// hand). coupled: the zone is coupled to another.
func ModelOf(p *Profile, coupled bool) Model {
	return modelOf(p, coupled, 0)
}

// modelOf builds a model; minN > 0 takes learned values with at least that
// many observations whatever their confidence (the backtest judges the
// model itself, before any confidence exists).
func modelOf(p *Profile, coupled bool, minN int) Model {
	m := Model{Coupled: coupled, Sources: []SourceModel{}}
	if p == nil {
		return m
	}
	m.SensorClass, m.Representative = p.Sensor.Class, p.Sensor.Representative
	if m.K = rangeOf(p.K, minN); m.K != nil {
		m.KOrigin = valueOrigin(p.K)
	}
	if p.Backtest != nil {
		m.Horizons = p.Backtest.Horizons
	}
	for _, sp := range p.Sources {
		s := SourceModel{Key: sp.Key, Kind: sp.Source.Kind, Mode: sp.Mode, DeviceID: sp.Source.DeviceID, Metered: sp.Capability.Metered,
			Origins: map[string]string{}}
		for _, name := range []string{FieldRise30, FieldRise60, FieldRise120, FieldAfterrun, FieldKWhPerH, FieldKWhPerC, FieldAfterKWh} {
			if f, ok := sp.field(name); ok && rangeOf(f, minN) != nil {
				s.Origins[name] = valueOrigin(f)
			}
		}
		for i, name := range []string{FieldRise30, FieldRise60, FieldRise120} {
			if f, ok := sp.field(name); ok {
				s.Rise[i] = rangeOf(f, minN)
			}
		}
		if f, ok := sp.field(FieldAfterrun); ok {
			if r := rangeOf(f, minN); r != nil {
				s.Afterrun = fptr(r.Med)
			}
		}
		if f, ok := sp.field(FieldKWhPerH); ok {
			if r := rangeOf(f, minN); r != nil {
				s.KWhPerH = fptr(r.Med)
				if f.Origin == appliance.OriginMeasured {
					s.KWhShape = sp.KWhShape // the measured shape goes with the measured value only
				}
			}
		}
		if f, ok := sp.field(FieldKWhPerC); ok {
			if r := rangeOf(f, minN); r != nil {
				s.KWhPerC = fptr(r.Med)
			}
		}
		if f, ok := sp.field(FieldAfterKWh); ok {
			if r := rangeOf(f, minN); r != nil {
				s.AfterKWh = fptr(r.Med)
			}
		}
		for _, c := range sp.ByOutdoor {
			if c.N >= MinEvidence {
				if s.ByOutdoor == nil {
					s.ByOutdoor = map[string]float64{}
				}
				s.ByOutdoor[c.Class] = c.Med
			}
		}
		m.Sources = append(m.Sources, s)
	}
	return m
}

// Scenario names.
const (
	ScenarioMedian       = "median"
	ScenarioConservative = "conservative"
	ScenarioFavourable   = "favourable"
)

// PlanStep is one quarter hour of a plan: the sources on in it (none:
// all off) with their mode and setpoint.
type PlanStep struct {
	At time.Time `json:"at"`
	On []PlanUse `json:"on"`
}

// PlanUse is one source on in a plan step.
type PlanUse struct {
	Source   string   `json:"source"`
	Mode     string   `json:"mode"`
	Setpoint *float64 `json:"setpoint"`
}

// simIn is what one simulated path runs on.
type simIn struct {
	model   Model
	t0      float64
	steps   []PlanStep // one per quarter hour, step i covering [At, At+Step)
	first   time.Duration
	outdoor []float64 // per step: the outdoor temperature of the scenario
	// since: per source, how long it was on before the first step (0: off)
	since    map[string]time.Duration
	offSince map[string]time.Duration
	scenario string
}

// pick returns the value of a range for a scenario: the median, or the
// side that is unfavourable (conservative) or favourable for the goal.
func pick(r Range, scenario string, slowIsLow bool) float64 {
	switch scenario {
	case ScenarioConservative:
		if slowIsLow {
			return r.P10
		}
		return r.P90
	case ScenarioFavourable:
		if slowIsLow {
			return r.P90
		}
		return r.P10
	}
	return r.Med
}

// riseRate is the change per hour of a source that has been on for tau:
// the learned curve (0-30, 30-60, 60-120 min, then the last rate), scaled
// to the outdoor class when that class has enough evidence.
func riseRate(s SourceModel, tau time.Duration, scenario string, tout float64) float64 {
	slowIsLow := s.Mode != ModeCool // heating: a smaller rise is slower
	val := func(i int) (float64, bool) {
		if s.Rise[i] == nil {
			return 0, false
		}
		return pick(*s.Rise[i], scenario, slowIsLow), true
	}
	r60, _ := val(1)
	r30, ok30 := val(0)
	if !ok30 {
		r30 = r60 / 2
	}
	r120, ok120 := val(2)
	var rate float64
	switch {
	case tau < 30*time.Minute:
		rate = r30 / 0.5
	case tau < time.Hour:
		rate = (r60 - r30) / 0.5
	case ok120:
		rate = r120 - r60
	default:
		rate = (r60 - r30) / 0.5
	}
	if s.Rise[1] != nil && s.Rise[1].Med != 0 {
		if c, ok := s.ByOutdoor[outdoorClass(tout)]; ok {
			rate *= c / s.Rise[1].Med
		}
	}
	return rate
}

// simulate runs one path of a plan: per quarter hour the temperature at
// its end and the energy in it (nil when a source on has no energy known).
// Passive: T <- T - k (T - Tout) dt; a source on: its learned (net) rise,
// held at the setpoint; for an hour after switching off its after-run.
// A source on uses its learned energy for the share of its full effect the
// step needs (duty): all of it while it heats up, while it holds the
// setpoint only what makes up for the loss, so holding longer costs the
// extra loss and no more. In the after-run window it uses its learned
// after-run energy. A source still in its after-run window while another
// one is on was never observed that way (the after-run is learned with
// every source off): its after-run energy still counts, and overlap says
// the path rests on it, so an advice on it is at most indicative.
func simulate(in simIn) (temps []float64, kwh []*float64, overlap bool) {
	// a larger k is unfavourable both ways: more loss when heating, more
	// gain from outside when cooling
	k := pick(*in.model.K, in.scenario, false)
	t := in.t0
	since := map[string]time.Duration{}
	for key, d := range in.since {
		since[key] = d
	}
	offSince := map[string]time.Duration{}
	for key, d := range in.offSince {
		offSince[key] = d
	}
	for i, st := range in.steps {
		dt := Step
		if i == 0 && in.first > 0 {
			dt = in.first
		}
		h := dt.Hours()
		tout := in.outdoor[i]
		passive := t - k*(t-tout)*h
		on := map[string]PlanUse{}
		for _, u := range st.On {
			on[u.Source+"/"+u.Mode] = u
		}
		next, active, known := t, false, true
		electric := false // a source with electric energy is on
		energy := 0.0
		withOthers := false // a source before this one in the step is on
		for _, s := range in.model.Sources {
			key := s.Key + "/" + s.Mode
			u, isOn := on[key]
			if !isOn {
				if since[key] > 0 {
					offSince[key] = 0
				}
				since[key] = 0
				continue
			}
			active = true
			without := passive // the step without this source
			if withOthers {
				without = next
			}
			withOthers = true
			full := next + riseRate(s, since[key], in.scenario, tout)*h
			x := full
			if u.Setpoint != nil {
				sp := *u.Setpoint
				switch {
				case s.Mode == ModeCool && next <= sp:
					x = minF(without, sp) // idles below its setpoint (keeps what the others did)
				case s.Mode == ModeCool:
					x = maxF(x, sp)
				case next >= sp:
					x = maxF(without, sp) // idles above its setpoint (keeps what the others did)
				default:
					x = minF(x, sp)
				}
			}
			next = x
			duty := 1.0
			if d := full - without; math.Abs(d) > 1e-9 {
				duty = math.Max(0, math.Min(1, (x-without)/d))
			}
			if s.Kind != SourceCV {
				electric = true
			}
			if q := s.energy(since[key]); q != nil {
				energy += *q * duty * h / Step.Hours()
			} else if s.Kind != SourceCV {
				known = false // the CV burns gas (house level): not in this energy
			}
			since[key] += dt
			delete(offSince, key)
		}
		if !active {
			next = passive
			for _, s := range in.model.Sources {
				key := s.Key + "/" + s.Mode
				d, ok := offSince[key]
				if !ok {
					continue
				}
				if d < AfterrunWindow && s.Afterrun != nil {
					next = t + *s.Afterrun*h/AfterrunWindow.Hours() // the after-run is the net change
				}
				switch {
				case d >= AfterrunWindow:
				case s.AfterKWh != nil:
					energy += *s.AfterKWh * min(dt, AfterrunWindow-d).Hours() / AfterrunWindow.Hours()
				case s.KWhPerH != nil:
					known = false // its after-run energy is not learned: unknown, not 0
				}
				offSince[key] = d + dt
			}
		}
		if active {
			// sources in their after-run next to one that is on
			for _, s := range in.model.Sources {
				key := s.Key + "/" + s.Mode
				if _, isOn := on[key]; isOn {
					continue
				}
				d, ok := offSince[key]
				if !ok || d >= AfterrunWindow {
					continue
				}
				overlap = true
				switch {
				case s.AfterKWh != nil:
					energy += *s.AfterKWh * min(dt, AfterrunWindow-d).Hours() / AfterrunWindow.Hours()
				case s.KWhPerH != nil:
					known = false
				}
				offSince[key] = d + dt
			}
		}
		if active && !electric {
			known = false // only the CV heats: its gas is counted house-wide, not here
		}
		t = next
		temps = append(temps, round(t, 3))
		if known {
			kwh = append(kwh, fptr(round(energy, 4)))
		} else {
			kwh = append(kwh, nil)
		}
	}
	return temps, kwh, overlap
}

// energy is the energy of a full quarter hour of a source on for tau
// (nil: unknown).
func (s SourceModel) energy(tau time.Duration) *float64 {
	j := int(tau / Step)
	if j < len(s.KWhShape) {
		return fptr(s.KWhShape[j])
	}
	if s.KWhPerH != nil {
		return fptr(*s.KWhPerH * Step.Hours())
	}
	return nil
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
