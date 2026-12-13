package thermal

import (
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// Learning windows and evidence (§5.4; the numbers are start values, to be
// revised by the prospective validation).
const (
	// RecentWindow and BaseWindow: the 28-day median wins over the 90-day
	// one (weighted with HalfLife) when they differ more than 2 IQR
	// (behaviour changed).
	RecentWindow = 28 * 24 * time.Hour
	BaseWindow   = 90 * 24 * time.Hour
	HalfLife     = 28 * 24 * time.Hour
	// changeIQR: how many IQR of the base window the recent median must
	// differ to count as changed behaviour.
	changeIQR = 2.0
	// MinEvidence and HighEvidence: observations for "redelijk" and "hoog".
	MinEvidence  = 5
	HighEvidence = 15
	// spreadMedium and spreadHigh: IQR / median for "redelijk" and "hoog".
	spreadMedium = 0.5
	spreadHigh   = 0.3
	// riseErrMedium and riseErrHigh: the forward-tested error of the rise
	// after 2 h (°C) for "redelijk" and "hoog".
	riseErrMedium = 0.5
	riseErrHigh   = 0.35
	// afterrunMedium and afterrunHigh: the IQR (°C) of the after-run for
	// "redelijk" and "hoog" (a ratio is meaningless around 0).
	afterrunMedium = 0.3
	afterrunHigh   = 0.15
	// afterKWhIQRMedium and afterKWhIQRHigh: the IQR (kWh) of the
	// after-run energy for "redelijk" and "hoog".
	afterKWhIQRMedium = 0.05
	afterKWhIQRHigh   = 0.02
	// minHighClasses: "hoog" for a rise needs episodes in this many outdoor
	// classes.
	minHighClasses = 2
)

// Outdoor classes of the rise (°C at the start).
var outdoorClasses = []struct {
	Key    string
	Lo, Hi float64
}{
	{"le0", math.Inf(-1), 0}, {"0-5", 0, 5}, {"5-10", 5, 10}, {"gt10", 10, math.Inf(1)},
}

// Classes of the distance to the setpoint (setpoint - inside at the start, °C).
var gapClasses = []struct {
	Key    string
	Lo, Hi float64
}{
	{"le1", math.Inf(-1), 1}, {"1-3", 1, 3}, {"gt3", 3, math.Inf(1)},
}

// outdoorClass is the class of an outdoor temperature.
func outdoorClass(t float64) string {
	for _, c := range outdoorClasses {
		if t > c.Lo && t <= c.Hi || (math.IsInf(c.Lo, -1) && t <= c.Hi) {
			return c.Key
		}
	}
	return outdoorClasses[len(outdoorClasses)-1].Key
}

func gapClass(d float64) string {
	for _, c := range gapClasses {
		if d > c.Lo && d <= c.Hi || (math.IsInf(c.Lo, -1) && d <= c.Hi) {
			return c.Key
		}
	}
	return gapClasses[len(gapClasses)-1].Key
}

// Energy and cost capabilities of a source (§5.3c).
const (
	EnergyMetered  = "metered"   // kWh from its own meter
	EnergyManual   = "manual"    // kWh from the user's own value: an assumption
	EnergyHouseGas = "house_gas" // gas of the whole house via the boiler split, never per zone
	EnergyUnknown  = "unknown"
	CostRun        = "run"       // priced as a run: costs.PriceSet.Run
	CostHouseGas   = "gas_house" // costs.PriceSet.Gas on house level
	CostNone       = "none"      // no amount without energy
)

// Capability is what a source can be used for, with the evidence (§5.3c):
// the response (rise) with its confidence, the energy and how it is priced.
// Without a meter no amount, without delivered heat no COP.
type Capability struct {
	Response appliance.Confidence `json:"response"`
	Energy   string               `json:"energy"`
	Cost     string               `json:"cost"`
	// Prognosis: the source can be part of a prognosis (its response is
	// at least "redelijk" or set by hand).
	Prognosis bool `json:"prognosis"`
	// Metered: the source has its own meter.
	Metered bool   `json:"metered"`
	Note    string `json:"note,omitempty"`
}

// ClassStat is the rise after an hour in one class.
type ClassStat struct {
	Class string  `json:"class"`
	N     int     `json:"n"`
	Med   float64 `json:"med"`
	P10   float64 `json:"p10"`
	P90   float64 `json:"p90"`
}

// SourceProfile is what was learned of one source in one mode.
type SourceProfile struct {
	Source   Source `json:"source"`
	Key      string `json:"key"`
	Mode     string `json:"mode"`
	Episodes int    `json:"episodes"`
	// Fields: the rises after 30/60/120 min, the after-run and, with a
	// meter, the energy per °C and per hour on.
	Fields    []appliance.Field `json:"fields"`
	ByOutdoor []ClassStat       `json:"by_outdoor"`
	ByGap     []ClassStat       `json:"by_gap"`
	// KWhShape is the median energy per quarter hour from switching on
	// (nil without a meter).
	KWhShape   []float64  `json:"kwh_shape"`
	Capability Capability `json:"capability"`
}

// field returns a field of the source by name.
func (s SourceProfile) field(name string) (appliance.Field, bool) {
	key := SourceField(s.Key, s.Mode, name)
	for _, f := range s.Fields {
		if f.Key == key {
			return f, true
		}
	}
	return appliance.Field{}, false
}

// SensorState is the zone's sensor as the profile judges it.
type SensorState struct {
	Device         string `json:"device"`
	Class          string `json:"class"`
	Representative bool   `json:"representative"`
	Note           string `json:"note,omitempty"`
}

// Counts are the episodes the profile was learned from.
type Counts struct {
	Passive int `json:"passive"`
	Heat    int `json:"heat"`
	Cool    int `json:"cool"`
}

// Profile is the published response profile of a zone.
type Profile struct {
	Epoch          int64       `json:"epoch"`
	LearnEpoch     int64       `json:"learn_epoch"`
	ConfigRevision int64       `json:"config_revision"`
	AnalysedAt     time.Time   `json:"analysed_at"`
	Location       string      `json:"location"`
	Sensor         SensorState `json:"sensor"`
	// K is the passive loss coefficient (1/h).
	K         appliance.Field   `json:"k"`
	CVUnknown bool              `json:"cv_unknown"`
	Sources   []SourceProfile   `json:"sources"`
	Counts    Counts            `json:"counts"`
	Period    *appliance.Period `json:"period"`
	Backtest  *Backtest         `json:"backtest"`
	// Behaviour lists the fields whose recent 28 days differ from the 90
	// days (the recent ones won).
	Behaviour []string `json:"behaviour"`
	// Seasonal: at least 12 months of data (seasonal fields only then;
	// none yet).
	Seasonal bool `json:"seasonal"`
	// CouplingSuggested are zones that cooled passively at the same time
	// with a similar k (a proposal; the user sets CoupledWith).
	CouplingSuggested []string `json:"coupling_suggested"`
}

// LearnInput is what a zone is learned from.
type LearnInput struct {
	Now      time.Time
	Episodes []Episode
	Sources  []Source
	// Metered: per source key, whether it has a meter of its own.
	Metered map[string]bool
	Sensor  SensorState
	// Backtest is the rolling backtest (BacktestEpisodes and the horizons);
	// its rise errors set the confidence of the rises.
	Backtest  *Backtest
	CVUnknown bool
}

// timed is a value with its time.
type timed struct {
	t time.Time
	v float64
}

// windowed picks the distribution of a value (§5.4): the 90 days weighted
// with HalfLife, or the recent 28 days when they differ more than 2 IQR
// (changed reports that).
func windowed(vs []timed, now time.Time) (s *Stat, changed bool, period *appliance.Period) {
	var base, recent []wv
	var first, last time.Time
	for _, x := range vs {
		age := now.Sub(x.t)
		if age > BaseWindow || age < 0 {
			continue
		}
		base = append(base, wv{x.v, math.Pow(0.5, float64(age)/float64(HalfLife))})
		if age <= RecentWindow {
			recent = append(recent, wv{x.v, 1})
		}
		if first.IsZero() || x.t.Before(first) {
			first = x.t
		}
		if x.t.After(last) {
			last = x.t
		}
	}
	b := stat(base)
	if b == nil {
		return nil, false, nil
	}
	period = &appliance.Period{From: first, To: last}
	if r := stat(recent); r != nil && r.N >= MinEvidence && b.N > r.N && math.Abs(r.Med-b.Med) > changeIQR*b.IQR() {
		return r, true, period
	}
	return b, false, period
}

// newField makes a learned field of a distribution.
func newField(key, unit string, s *Stat, conf appliance.Confidence, period *appliance.Period, now time.Time) appliance.Field {
	f := appliance.Field{Key: key, Unit: unit, Origin: appliance.OriginUnknown, Confidence: appliance.ConfidenceNone}
	if s == nil {
		return f
	}
	at := now
	f.Value, f.Origin, f.Confidence, f.Sample, f.Period, f.UpdatedAt = s.Med, appliance.OriginMeasured, conf, s.N, period, &at
	f.Spread = &appliance.Spread{P10: s.P10, P90: s.P90}
	f.Detail = map[string]float64{"p25": s.P25, "p75": s.P75}
	return f
}

// spreadConfidence is the confidence of a value by its evidence and spread
// (the k and the energy per °C of the table in §5.4).
func spreadConfidence(s *Stat) appliance.Confidence {
	switch {
	case s == nil:
		return appliance.ConfidenceNone
	case s.N >= HighEvidence && s.spreadRatio() <= spreadHigh:
		return appliance.ConfidenceHigh
	case s.N >= MinEvidence && s.spreadRatio() <= spreadMedium:
		return appliance.ConfidenceMedium
	}
	return appliance.ConfidenceLow
}

// afterKWhConfidence is the confidence of the after-run energy: by its
// spread, or by its absolute IQR (a ratio is meaningless around 0 kWh).
func afterKWhConfidence(s *Stat) appliance.Confidence {
	c := spreadConfidence(s)
	if s == nil || c.AtLeast(appliance.ConfidenceMedium) {
		return c
	}
	switch {
	case s.N >= HighEvidence && s.IQR() <= afterKWhIQRHigh:
		return appliance.ConfidenceHigh
	case s.N >= MinEvidence && s.IQR() <= afterKWhIQRMedium:
		return appliance.ConfidenceMedium
	}
	return c
}

// capConfidence lowers c to at most limit.
func capConfidence(c, limit appliance.Confidence) appliance.Confidence {
	if c.AtLeast(limit) {
		return limit
	}
	return c
}

// sensorCap is the highest confidence the zone's sensor allows.
func sensorCap(s SensorState) appliance.Confidence {
	switch s.Class {
	case SensorReturnAir:
		return appliance.ConfidenceLow
	case SensorInDevice:
		return appliance.ConfidenceMedium
	}
	return appliance.ConfidenceHigh
}

// usable reports whether an episode may be learned from for a source
// (another measured heat source at the same time spoils a rise).
func usable(e Episode) bool {
	for _, l := range e.Labels {
		if l == LabelCVActive || l == LabelReturnAir {
			return false
		}
	}
	return true
}

// Learn learns a zone's profile from its episodes (pure). Values come
// from the 90 days (or the recent 28 on changed behaviour); the confidence
// follows §5.4: k by evidence and spread, a rise by evidence, outdoor
// classes and the forward-tested error after 2 h, the energy per °C by
// evidence and spread; a sensor in a device allows at most "redelijk",
// return air at most "in opbouw".
func Learn(in LearnInput) Profile {
	p := Profile{Sensor: in.Sensor, CVUnknown: in.CVUnknown, Backtest: in.Backtest, Behaviour: []string{}, Sources: []SourceProfile{},
		CouplingSuggested: []string{}}
	limit := sensorCap(in.Sensor)
	var ks []timed
	var first, last time.Time
	for _, e := range in.Episodes {
		if in.Now.Sub(e.Start) > BaseWindow {
			continue
		}
		if first.IsZero() || e.Start.Before(first) {
			first = e.Start
		}
		if e.End.After(last) {
			last = e.End
		}
		switch e.Kind {
		case EpisodePassive:
			p.Counts.Passive++
			if e.K != nil && usable(e) {
				ks = append(ks, timed{e.Start, *e.K})
			}
		case EpisodeHeat:
			p.Counts.Heat++
		case EpisodeCool:
			p.Counts.Cool++
		}
	}
	if !first.IsZero() {
		p.Period = &appliance.Period{From: first, To: last}
		p.Seasonal = last.Sub(first) >= 365*24*time.Hour
	}
	s, changed, period := windowed(ks, in.Now)
	p.K = newField(FieldK, "1/u", s, capConfidence(spreadConfidence(s), limit), period, in.Now)
	if changed {
		p.Behaviour = append(p.Behaviour, FieldK)
	}
	for _, src := range in.Sources {
		modes := []string{ModeHeat}
		if src.Kind == SourceAirco {
			modes = append(modes, ModeCool)
		}
		for _, mode := range modes {
			sp := learnSource(in, src, mode, limit, &p)
			if sp.Episodes > 0 || mode == ModeHeat {
				p.Sources = append(p.Sources, sp)
			}
		}
	}
	return p
}

// learnSource learns one source in one mode.
func learnSource(in LearnInput, src Source, mode string, limit appliance.Confidence, p *Profile) SourceProfile {
	key := src.Key()
	kind := EpisodeHeat
	if mode == ModeCool {
		kind = EpisodeCool
	}
	sp := SourceProfile{Source: src, Key: key, Mode: mode, ByOutdoor: []ClassStat{}, ByGap: []ClassStat{}}
	var rises [3][]timed
	var after, afterKWh, perC, perH []timed
	byOut, byGap := map[string][]float64{}, map[string][]float64{}
	classes := map[string]bool{}
	var shapes [][]float64
	for _, e := range in.Episodes {
		if e.Source != key || e.Kind != kind || in.Now.Sub(e.Start) > BaseWindow {
			continue
		}
		sp.Episodes++
		if !usable(e) {
			continue
		}
		for i, r := range e.Rise {
			if r != nil {
				rises[i] = append(rises[i], timed{e.Start, *r})
			}
		}
		if r := e.Rise[1]; r != nil {
			if e.TOut != nil {
				c := outdoorClass(*e.TOut)
				byOut[c] = append(byOut[c], *r)
				classes[c] = true
			}
			if e.Setpoint != nil {
				d := *e.Setpoint - e.TStart
				if mode == ModeCool {
					d = -d
				}
				c := gapClass(d)
				byGap[c] = append(byGap[c], *r)
			}
		}
		if e.Afterrun != nil {
			after = append(after, timed{e.Start, *e.Afterrun})
		}
		if e.AfterKWh != nil {
			afterKWh = append(afterKWh, timed{e.Start, *e.AfterKWh})
		}
		if e.KWh != nil {
			hours := e.End.Sub(e.Start).Hours()
			if hours > 0 {
				perH = append(perH, timed{e.Start, *e.KWh / hours})
			}
			if d := math.Abs(e.TEnd - e.TStart); d >= 0.2 {
				perC = append(perC, timed{e.Start, *e.KWh / d})
			}
		}
		if len(e.KWhQ) > 0 {
			shapes = append(shapes, e.KWhQ)
		}
	}
	// the confidence of the rises: evidence, outdoor classes and the
	// forward-tested error after 2 h
	riseConf := func(n int) appliance.Confidence {
		bt := in.Backtest.rise(key, mode)
		switch {
		case n == 0:
			return appliance.ConfidenceNone
		case n < MinEvidence || bt == nil || bt.N == 0:
			return appliance.ConfidenceLow
		case n >= HighEvidence && len(classes) >= minHighClasses && bt.MAE <= riseErrHigh:
			return appliance.ConfidenceHigh
		case bt.MAE <= riseErrMedium:
			return appliance.ConfidenceMedium
		}
		return appliance.ConfidenceLow
	}
	names := []string{FieldRise30, FieldRise60, FieldRise120}
	var conf appliance.Confidence
	for i, name := range names {
		s, changed, period := windowed(rises[i], in.Now)
		n := 0
		if s != nil {
			n = s.N
		}
		c := capConfidence(riseConf(len(rises[2])), limit)
		if i == 1 {
			conf = c
		}
		if n == 0 {
			c = appliance.ConfidenceNone
		}
		f := newField(SourceField(key, mode, name), "°C", s, c, period, in.Now)
		sp.Fields = append(sp.Fields, f)
		if changed {
			p.Behaviour = append(p.Behaviour, f.Key)
		}
	}
	s, _, period := windowed(after, in.Now)
	ac := appliance.ConfidenceNone
	if s != nil {
		switch {
		case s.N >= HighEvidence && s.IQR() <= afterrunHigh:
			ac = appliance.ConfidenceHigh
		case s.N >= MinEvidence && s.IQR() <= afterrunMedium:
			ac = appliance.ConfidenceMedium
		default:
			ac = appliance.ConfidenceLow
		}
	}
	sp.Fields = append(sp.Fields, newField(SourceField(key, mode, FieldAfterrun), "°C", s, capConfidence(ac, limit), period, in.Now))
	s, _, period = windowed(perC, in.Now)
	sp.Fields = append(sp.Fields, newField(SourceField(key, mode, FieldKWhPerC), "kWh/°C", s, capConfidence(spreadConfidence(s), limit), period, in.Now))
	s, _, period = windowed(perH, in.Now)
	sp.Fields = append(sp.Fields, newField(SourceField(key, mode, FieldKWhPerH), "kWh/u", s, spreadConfidence(s), period, in.Now))
	s, _, period = windowed(afterKWh, in.Now)
	sp.Fields = append(sp.Fields, newField(SourceField(key, mode, FieldAfterKWh), "kWh", s, afterKWhConfidence(s), period, in.Now))
	for _, c := range outdoorClasses {
		if st := stat(equal(byOut[c.Key])); st != nil {
			sp.ByOutdoor = append(sp.ByOutdoor, ClassStat{Class: c.Key, N: st.N, Med: st.Med, P10: st.P10, P90: st.P90})
		}
	}
	for _, c := range gapClasses {
		if st := stat(equal(byGap[c.Key])); st != nil {
			sp.ByGap = append(sp.ByGap, ClassStat{Class: c.Key, N: st.N, Med: st.Med, P10: st.P10, P90: st.P90})
		}
	}
	if len(shapes) > 0 {
		for j := 0; j < ShapeQuarters; j++ {
			var col []float64
			for _, sh := range shapes {
				if j < len(sh) {
					col = append(col, sh[j])
				}
			}
			if len(col) == 0 {
				break
			}
			sp.KWhShape = append(sp.KWhShape, round(median(col), 4))
		}
	}
	sp.Capability = capability(src, conf, in.Metered[key], sp)
	return sp
}

// capability says what a source can be used for (§5.3c).
func capability(src Source, response appliance.Confidence, metered bool, sp SourceProfile) Capability {
	c := Capability{Response: response, Energy: EnergyUnknown, Cost: CostNone, Prognosis: response.AtLeast(appliance.ConfidenceMedium),
		Metered: metered && src.Kind != SourceCV}
	switch {
	case src.Kind == SourceCV && src.DeviceID == "":
		c.Note = "CV onbekend: alleen achtergrondwarmte, geen vergelijking"
		c.Prognosis = false
	case src.Kind == SourceCV:
		c.Energy, c.Cost = EnergyHouseGas, CostHouseGas
		c.Note = "Gas via de ketelsplitsing, alleen op woningniveau; nooit per zone opgeteld"
	case metered:
		if f, ok := sp.field(FieldKWhPerH); ok && f.Value != nil {
			c.Energy, c.Cost = EnergyMetered, CostRun
		} else {
			c.Note = "Meter gekoppeld, nog geen energie per uur geleerd"
		}
	default:
		c.Note = "Geen meter: alleen prognose en opwarmtijd, geen bedrag"
	}
	return c
}

// Effective applies the user's values to a published profile (nil: none)
// for this configuration, field by field: pinned manual > learned with at
// least "redelijk" > manual > unknown. A learned value that loses is kept
// as Candidate; a learned value below "redelijk" without a manual one
// leaves the field unknown (Value nil) with the learned one as Candidate,
// so nothing rests on too little evidence. The stored profile is never
// changed: a re-analysis cannot overwrite a manual value.
func Effective(p *Profile, c Config) *Profile {
	if p == nil {
		return nil
	}
	out := *p
	out.K = effectiveField(p.K, c)
	out.Sources = make([]SourceProfile, len(p.Sources))
	for i, sp := range p.Sources {
		sp.Fields = append([]appliance.Field(nil), sp.Fields...)
		for j, f := range sp.Fields {
			sp.Fields[j] = effectiveField(f, c)
		}
		if f, ok := sp.field(FieldRise60); ok && f.Origin == appliance.OriginManual {
			sp.Capability.Prognosis = true
		}
		// the user's own energy per hour wins: amounts rest on that assumption
		if f, ok := sp.field(FieldKWhPerH); ok && f.Origin == appliance.OriginManual && sp.Source.Kind != SourceCV {
			sp.Capability.Energy, sp.Capability.Cost = EnergyManual, CostRun
			sp.Capability.Note = "Energie per uur uit je eigen waarde (aanname)"
			if !sp.Capability.Metered {
				sp.Capability.Note += "; geen eigen meter"
			}
		}
		out.Sources[i] = sp
	}
	return &out
}

func effectiveField(f appliance.Field, c Config) appliance.Field {
	learned := f
	mv, manual := c.Manual[f.Key]
	pinned := c.pinned(f.Key)
	asCandidate := func() *appliance.Candidate {
		if learned.Value == nil {
			return nil
		}
		return &appliance.Candidate{Value: learned.Value, Origin: learned.Origin, Confidence: learned.Confidence}
	}
	switch {
	case manual && pinned:
		return appliance.Field{Key: f.Key, Unit: f.Unit, Value: mv, Origin: appliance.OriginManual, Confidence: appliance.ConfidenceNone,
			Pinned: true, Candidate: asCandidate()}
	case learned.Value != nil && learned.Confidence.AtLeast(appliance.ConfidenceMedium):
		if manual {
			f.Candidate = &appliance.Candidate{Value: mv, Origin: appliance.OriginManual, Confidence: appliance.ConfidenceNone}
		}
		return f
	case manual:
		return appliance.Field{Key: f.Key, Unit: f.Unit, Value: mv, Origin: appliance.OriginManual, Confidence: appliance.ConfidenceNone,
			Candidate: asCandidate()}
	}
	f.Candidate = asCandidate()
	f.Value, f.Spread, f.Detail = nil, nil, nil
	if f.Origin != appliance.OriginUnknown {
		f.Origin = appliance.OriginUnknown
	}
	return f
}

// sortEpisodes orders episodes by start.
func sortEpisodes(es []Episode) {
	sort.SliceStable(es, func(i, j int) bool { return es[i].Start.Before(es[j].Start) })
}
