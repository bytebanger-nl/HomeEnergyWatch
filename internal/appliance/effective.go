package appliance

import (
	"math"
	"time"
)

// Value is the effective figure an advice rests on: a range (p10, p50, p90;
// a point for a manual value) with its origin and confidence. Known is false
// when nothing usable is known: no manual or default value and nothing
// learned with at least medium confidence.
type Value struct {
	P10, P50, P90 float64
	Origin        Origin
	Confidence    Confidence
	Known         bool
}

// Progress is how far learning is: usable observations of the needed ones.
type Progress struct {
	Usable int    `json:"usable"`
	Needed int    `json:"needed"`
	Unit   string `json:"unit"` // cycli or dagen
}

// Effective is an appliance as the advice and the screens use it: the
// configuration merged with the published profile, field by field (pinned
// manual > learned with at least medium confidence > manual > accepted
// default > unknown). It holds no measurements.
type Effective struct {
	Config          Config
	Revision        int64 // of the configuration
	ProfileRevision int64
	Info            TypeInfo
	Source          *Source // the meter that measures it now (nil: none)
	Status          string
	Confidence      Confidence
	Progress        *Progress
	AnalysedAt      *time.Time
	UpdatedAt       time.Time
	// Fields are the effective fields in display order.
	Fields []Field
	// Energy (kWh per cycle, or per day for continuous and variable use) and
	// Duration (minutes per cycle) for the advice.
	Energy   Value
	Duration Value
	// Shapes of a learned cycle (nil: unknown, the energy is spread evenly).
	Shapes *Shapes
	// UsualStarts per weekday (minute of the day, -1: none) and the most
	// usual moment; only from a pattern with at least medium confidence.
	UsualStarts [7]int
	Usual       *Usual
	Cycles      int
	Profile     *Profile
}

// fieldOrder is the display order of the fields per usage.
var fieldOrder = map[Usage][]string{
	UsageCycle:      {FieldEnergy, FieldDuration, FieldPerWeek, FieldPower, FieldUsualStart, FieldTemperature},
	UsageContinuous: {FieldKWhPerDay, FieldPower, FieldPerWeek, FieldTemperature},
	UsageVariable:   {FieldKWhPerDay, FieldPower, FieldTemperature},
}

// activityOrder is the display order of the fields of an appliance with an
// activity source (variable use).
var activityOrder = []string{FieldKWhPerDay, FieldPower, FieldActiveHoursDay, FieldActiveHoursWeek, FieldPerWeek, FieldTemperature}

// orderOf is the display order of the fields of a configuration.
func orderOf(c Config) []string {
	if c.Activity != nil {
		return activityOrder
	}
	return fieldOrder[c.Usage]
}

// units of the fields.
var units = map[string]string{
	FieldEnergy: "kWh", FieldDuration: "min", FieldPerWeek: "per_week", FieldPower: "kW",
	FieldKWhPerDay: "kWh/dag", FieldUsualStart: "", FieldTemperature: "",
	FieldActiveHoursDay: "uur/dag", FieldActiveHoursWeek: "uur/week",
}

// Resolve merges an appliance with its published profile (nil: none yet) of
// revision rev. A profile of another learning generation than the
// appliance's (p.LearnEpoch != a.LearnEpoch: learning started over since) is not
// used: the learned values are unknown, the manual and default values
// still apply, and the status is StatusRelearning.
func Resolve(a Appliance, p *Profile, rev int64) Effective {
	relearning := p != nil && p.LearnEpoch != a.LearnEpoch
	if relearning {
		p = nil
	}
	c := a.Config
	info, _ := Info(c.Type)
	e := Effective{Config: c, Revision: a.Revision, ProfileRevision: rev, Info: info, UpdatedAt: a.UpdatedAt, Profile: p}
	for wd := range e.UsualStarts {
		e.UsualStarts[wd] = -1
	}
	if s, ok := a.OpenSource(); ok {
		e.Source = &s
	}
	learned := map[string]Field{}
	if p != nil {
		learned = p.Fields
		at := p.AnalysedAt
		e.AnalysedAt = &at
		e.Cycles = p.Cycles
	}
	energyKey := FieldEnergy
	if c.Usage != UsageCycle {
		energyKey = FieldKWhPerDay
	}
	byKey := map[string]Field{}
	for _, key := range orderOf(c) {
		byKey[key] = resolveField(key, energyKey, c, info, learned[key])
	}
	if f, ok := activityEnergy(c, byKey); ok {
		byKey[energyKey] = f
	}
	for _, key := range orderOf(c) {
		e.Fields = append(e.Fields, byKey[key])
	}
	e.Energy = valueOf(byKey[energyKey], energyKey, c, info, p)
	if c.Usage == UsageCycle {
		e.Duration = valueOf(byKey[FieldDuration], FieldDuration, c, info, p)
		if e.Energy.Known && c.Manual.PowerKW != nil && byKey[energyKey].Origin == OriginManual && e.Duration.Known {
			// power × duration: the energy follows the duration's range
			pw := *c.Manual.PowerKW / 60
			e.Energy.P10, e.Energy.P50, e.Energy.P90 = pw*e.Duration.P10, pw*e.Duration.P50, pw*e.Duration.P90
		}
		if p != nil && p.Shapes != nil && e.Energy.Origin == OriginMeasured {
			e.Shapes = p.Shapes
		}
		if u := byKey[FieldUsualStart]; u.Confidence.AtLeast(ConfidenceMedium) && p != nil {
			e.UsualStarts, e.Usual = p.UsualStarts, p.Usual
		}
	}
	e.Status, e.Confidence = status(byKey, energyKey, c.Usage)
	e.Progress = progress(byKey, energyKey, c.Usage, a, p)
	if relearning {
		// nothing usable is counted until the new analysis is published
		e.Status, e.Progress = StatusRelearning, nil
	}
	return e
}

// activityEnergy is the energy per day of an appliance with an activity
// source and a manual power without a duration: the power × the learned
// hours on per day (with at least medium confidence). It is the user's
// assumption (origin manual), never a measurement, and it applies when no
// learned energy is usable or the energy is pinned; ok false otherwise
// (the energy stays as resolved: unknown without a meter).
func activityEnergy(c Config, byKey map[string]Field) (Field, bool) {
	m := c.Manual
	if c.Activity == nil || m.PowerKW == nil || m.DurationMin != nil || m.EnergyKWh != nil {
		return Field{}, false
	}
	cur := byKey[FieldKWhPerDay]
	pinned := c.pinned(FieldEnergy)
	if cur.Value != nil && cur.Confidence.AtLeast(ConfidenceMedium) && !pinned {
		return Field{}, false
	}
	hours := byKey[FieldActiveHoursDay]
	h, ok := number(hours.Value)
	if !ok || !hours.Confidence.AtLeast(ConfidenceMedium) {
		return Field{}, false
	}
	pw := *m.PowerKW
	f := Field{Key: FieldKWhPerDay, Unit: units[FieldKWhPerDay], Value: round(pw*h, valueDigits), Origin: OriginManual,
		Confidence: ConfidenceNone, Sample: hours.Sample, Period: hours.Period, UpdatedAt: hours.UpdatedAt, Pinned: pinned,
		Detail: map[string]float64{FieldPower: pw, FieldActiveHoursDay: h}}
	if cur.Value != nil {
		f.Candidate = &Candidate{Value: cur.Value, Origin: cur.Origin, Confidence: cur.Confidence}
	}
	return f, true
}

// manualField is the manual value of a field, if the user entered one.
func manualField(key, energyKey string, c Config) (any, bool) {
	m := c.Manual
	switch key {
	case energyKey:
		if m.EnergyKWh != nil {
			return *m.EnergyKWh, true
		}
		if m.PowerKW != nil && m.DurationMin != nil {
			return round(*m.PowerKW*float64(*m.DurationMin)/60, valueDigits), true
		}
	case FieldDuration:
		if m.DurationMin != nil {
			return *m.DurationMin, true
		}
	case FieldPerWeek:
		if m.PerWeek != nil {
			return *m.PerWeek, true
		}
	case FieldPower:
		if m.PowerKW != nil {
			return *m.PowerKW, true
		}
		if m.EnergyKWh != nil && m.DurationMin != nil && energyKey == FieldEnergy {
			return round(*m.EnergyKWh*60/float64(*m.DurationMin), valueDigits), true
		}
	}
	return nil, false
}

// defaultField is the type's band of a field when the user accepted it.
func defaultField(key, energyKey string, c Config, info TypeInfo) (any, *Spread, bool) {
	if !c.UseDefault || info.Band == nil || c.Usage != UsageCycle {
		return nil, nil, false
	}
	b := info.Band
	switch key {
	case energyKey:
		return round((b.KWhMin+b.KWhMax)/2, valueDigits), &Spread{P10: b.KWhMin, P90: b.KWhMax}, true
	case FieldDuration:
		return int(quarterMinutes(float64(b.DurationMinMin+b.DurationMinMax) / 2)),
			&Spread{P10: float64(b.DurationMinMin), P90: float64(b.DurationMinMax)}, true
	}
	return nil, nil, false
}

// pinKey is the pin that holds a field: the energy is pinned as energy_kwh
// in either usage.
func pinKey(key, energyKey string) string {
	if key == energyKey {
		return FieldEnergy
	}
	return key
}

// resolveField picks the value of one field.
func resolveField(key, energyKey string, c Config, info TypeInfo, l Field) Field {
	if l.Key == "" {
		l = Field{Key: key, Unit: units[key], Origin: OriginUnknown, Confidence: ConfidenceNone}
	}
	learnedValue := l.Value != nil
	usable := learnedValue && l.Confidence.AtLeast(ConfidenceMedium)
	candidate := func(f Field, v any) Field {
		if learnedValue && !same(l.Value, v) {
			f.Candidate = &Candidate{Value: l.Value, Origin: l.Origin, Confidence: l.Confidence}
		}
		return f
	}
	// An unpinned manual value is the user's estimate until something
	// better is known: a learned value with at least medium confidence wins
	// over it (the manual value is then the candidate). Pinning
	// makes the user's value win over learning.
	manual, hasManual := manualField(key, energyKey, c)
	pinned := hasManual && c.pinned(pinKey(key, energyKey))
	switch {
	case pinned:
		f := Field{Key: key, Unit: units[key], Value: manual, Origin: OriginManual, Confidence: ConfidenceNone, Pinned: true}
		return candidate(f, manual)
	case usable:
		if hasManual && !same(l.Value, manual) {
			// the user's unpinned estimate stays visible next to what won
			l.Candidate = &Candidate{Value: manual, Origin: OriginManual, Confidence: ConfidenceNone}
		}
		return l
	case hasManual:
		return candidate(Field{Key: key, Unit: units[key], Value: manual, Origin: OriginManual, Confidence: ConfidenceNone}, manual)
	}
	if v, spread, ok := defaultField(key, energyKey, c, info); ok {
		return candidate(Field{Key: key, Unit: units[key], Value: v, Origin: OriginDefault, Confidence: ConfidenceNone, Spread: spread}, v)
	}
	if key == FieldTemperature && c.Usage != UsageVariable {
		return Field{Key: key, Unit: units[key], Origin: OriginUnknown, Confidence: ConfidenceNone}
	}
	return l // learned with low confidence (shown as in opbouw) or unknown
}

// same reports whether a learned and a chosen value are equal.
func same(a, b any) bool {
	fa, oka := number(a)
	fb, okb := number(b)
	if oka && okb {
		return math.Abs(fa-fb) < 1e-9
	}
	return false
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	}
	return 0, false
}

// valueOf turns the chosen field into the range the advice uses.
func valueOf(f Field, key string, c Config, info TypeInfo, p *Profile) Value {
	v := Value{Origin: f.Origin, Confidence: f.Confidence}
	x, ok := number(f.Value)
	if !ok {
		return v
	}
	switch f.Origin {
	case OriginManual:
		v.P10, v.P50, v.P90, v.Known = x, x, x, true
	case OriginDefault:
		v.P10, v.P50, v.P90, v.Known = f.Spread.P10, x, f.Spread.P90, true
	case OriginMeasured, OriginDerived:
		if !f.Confidence.AtLeast(ConfidenceMedium) {
			return v
		}
		v.P10, v.P50, v.P90, v.Known = x, x, x, true
		if f.Spread != nil {
			v.P10, v.P90 = f.Spread.P10, f.Spread.P90
		}
		if p != nil && key == FieldDuration && p.Duration != nil {
			v.P10, v.P50, v.P90 = p.Duration.P10, p.Duration.P50, p.Duration.P90
		}
	}
	return v
}

// status says whether the values that matter are learned, manual or both.
func status(byKey map[string]Field, energyKey string, u Usage) (string, Confidence) {
	keys := []string{energyKey}
	if u == UsageCycle {
		keys = append(keys, FieldDuration)
	}
	learned, manual, open := 0, 0, 0
	conf := ConfidenceHigh
	best := ConfidenceNone
	for _, k := range keys {
		f := byKey[k]
		switch {
		case f.Origin == OriginManual || f.Origin == OriginDefault:
			manual++
		case f.Value != nil && f.Confidence.AtLeast(ConfidenceMedium):
			learned++
			conf = minConfidence(conf, f.Confidence)
		default:
			open++
			if f.Confidence.rank() > best.rank() {
				best = f.Confidence
			}
		}
	}
	switch {
	case learned > 0 && manual > 0:
		return StatusMixed, conf
	case learned > 0 && open == 0:
		return StatusAuto, conf
	case learned > 0:
		return StatusLearning, minConfidence(conf, best)
	case manual > 0:
		return StatusManual, ConfidenceNone
	}
	return StatusLearning, best
}

// progress is how far learning is while a learned value that matters has
// less than medium confidence and there is something to learn from.
func progress(byKey map[string]Field, energyKey string, u Usage, a Appliance, p *Profile) *Progress {
	if _, ok := a.OpenSource(); !ok && a.Config.Activity == nil && (p == nil || p.Cycles == 0) {
		return nil
	}
	if u != UsageCycle {
		f := byKey[energyKey]
		if _, metered := a.OpenSource(); !metered && a.Config.Activity != nil {
			// without a meter only the hours on are learned
			f = byKey[FieldActiveHoursDay]
		}
		if f.Origin != OriginUnknown && f.Confidence.AtLeast(ConfidenceMedium) || f.Origin == OriginManual || f.Origin == OriginDefault {
			return nil
		}
		return &Progress{Usable: f.Sample, Needed: MinDaysMedium, Unit: "dagen"}
	}
	done := true
	for _, k := range []string{FieldEnergy, FieldDuration} {
		f := byKey[k]
		if f.Origin != OriginManual && f.Origin != OriginDefault && !f.Confidence.AtLeast(ConfidenceMedium) {
			done = false
		}
	}
	if done {
		return nil
	}
	usable := 0
	if p != nil {
		usable = p.Cycles
	}
	return &Progress{Usable: usable, Needed: MinCyclesMedium, Unit: "cycli"}
}
