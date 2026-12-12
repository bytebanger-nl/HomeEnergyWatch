package appliance

import "testing"

func intp(v int) *int { return &v }

// a learned profile with energy at confidence c
func profileWith(c Confidence, energy float64) *Profile {
	return &Profile{Usage: UsageCycle, Cycles: 20, Fields: map[string]Field{
		FieldEnergy:   {Key: FieldEnergy, Value: energy, Origin: OriginMeasured, Confidence: c, Spread: &Spread{P10: energy * 0.8, P90: energy * 1.2}},
		FieldDuration: {Key: FieldDuration, Value: 90, Origin: OriginMeasured, Confidence: c},
	}}
}

func TestEffectivePrecedence(t *testing.T) {
	base := Config{Name: "W", Type: TypeWasher, Usage: UsageCycle}
	manual := base
	manual.Manual = Manual{EnergyKWh: kwh(1.0), DurationMin: intp(120)}
	pinned := manual
	pinned.Pinned = []string{FieldEnergy}
	def := base
	def.UseDefault = true
	for _, c := range []struct {
		name   string
		cfg    Config
		p      *Profile
		origin Origin
		value  float64
		cand   bool
		known  bool
	}{
		{"pinned manual wins over learned high", pinned, profileWith(ConfidenceHigh, 0.7), OriginManual, 1.0, true, true},
		// SF1: the differing manual value stays visible as the candidate
		{"learned medium wins over unpinned manual", manual, profileWith(ConfidenceMedium, 0.7), OriginMeasured, 0.7, true, true},
		{"learned equal to manual needs no candidate", manual, profileWith(ConfidenceMedium, 1.0), OriginMeasured, 1.0, false, true},
		{"unpinned manual wins over learned low", manual, profileWith(ConfidenceLow, 0.7), OriginManual, 1.0, true, true},
		{"accepted default over learned low", def, profileWith(ConfidenceLow, 0.7), OriginDefault, 0.85, true, true},
		{"learned low alone is not usable", base, profileWith(ConfidenceLow, 0.7), OriginMeasured, 0.7, false, false},
		{"nothing is unknown", base, nil, OriginUnknown, 0, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := Resolve(Appliance{Config: c.cfg, Revision: 1}, c.p, 1)
			f := e.Fields[0]
			if f.Key != FieldEnergy || f.Origin != c.origin || (f.Candidate != nil) != c.cand || e.Energy.Known != c.known {
				t.Fatalf("field %+v candidate %+v value %+v", f, f.Candidate, e.Energy)
			}
			if f.Origin == OriginMeasured && f.Candidate != nil && (f.Candidate.Origin != OriginManual || f.Candidate.Value != 1.0) {
				t.Fatalf("candidate of a learned value %+v", f.Candidate)
			}
			if c.known && !near(e.Energy.P50, c.value, 1e-9) {
				t.Fatalf("energy %v, want %v", e.Energy.P50, c.value)
			}
		})
	}
}

// Power over a duration gives the energy; its range follows the duration.
func TestEffectivePowerTimesDuration(t *testing.T) {
	c := Config{Name: "Boiler", Type: TypeOther, Usage: UsageCycle, Manual: Manual{PowerKW: kwh(2), DurationMin: intp(60)}}
	e := Resolve(Appliance{Config: c, Revision: 1}, nil, 0)
	if !e.Energy.Known || e.Energy.P50 != 2 || e.Duration.P50 != 60 || e.Status != StatusManual {
		t.Fatalf("energy %+v duration %+v status %s", e.Energy, e.Duration, e.Status)
	}
}

// Status: learned and manual together are mixed.
func TestEffectiveStatus(t *testing.T) {
	c := Config{Name: "W", Type: TypeWasher, Usage: UsageCycle, Manual: Manual{DurationMin: intp(120)}, Pinned: []string{FieldDuration}}
	p := profileWith(ConfidenceHigh, 0.7)
	if e := Resolve(Appliance{Config: c, Revision: 1}, p, 1); e.Status != StatusMixed {
		t.Fatalf("status %s, want mixed", e.Status)
	}
	if e := Resolve(Appliance{Config: Config{Name: "W", Type: TypeWasher, Usage: UsageCycle}, Revision: 1}, p, 1); e.Status != StatusAuto || e.Confidence != ConfidenceHigh {
		t.Fatalf("status %s %s, want auto high", e.Status, e.Confidence)
	}
}

// R4: a profile of another learning generation than the appliance's is not
// used: its learned values are unknown, the manual values still apply and
// the status is relearning; of the same generation it is used.
func TestEffectiveRelearning(t *testing.T) {
	c := Config{Name: "W", Type: TypeWasher, Usage: UsageCycle, Manual: Manual{DurationMin: intp(120)}}
	p := profileWith(ConfidenceHigh, 0.7)
	p.LearnEpoch = 1
	e := Resolve(Appliance{Config: c, Revision: 2, LearnEpoch: 2}, p, 1)
	if e.Status != StatusRelearning || e.Profile != nil || e.Progress != nil || e.Energy.Known || e.Fields[0].Value != nil {
		t.Fatalf("old generation used: status %s energy %+v field %+v", e.Status, e.Energy, e.Fields[0])
	}
	if !e.Duration.Known || e.Duration.Origin != OriginManual || e.Duration.P50 != 120 || e.Fields[1].Candidate != nil {
		t.Fatalf("manual duration %+v field %+v", e.Duration, e.Fields[1])
	}
	if e := Resolve(Appliance{Config: c, Revision: 2, LearnEpoch: 1}, p, 1); e.Status != StatusAuto || !e.Energy.Known || e.Profile == nil {
		t.Fatalf("current generation: status %s energy %+v", e.Status, e.Energy)
	}
}

// The list entry carries the lower bound of per_week and names the
// activity source.
func TestSummaryBoundAndActivityName(t *testing.T) {
	e := Effective{Config: Config{ID: "x", Name: "Airco", Type: TypeAirco, Activity: &ActivityRef{PluginDeviceID: "ac"}},
		Fields: []Field{{Key: FieldPerWeek, Value: 2.0, Origin: OriginDerived, Confidence: ConfidenceLow, Bound: BoundMin}}}
	s := Summarise(e, nil, func(id string) (string, bool) { return "Airco woonkamer", id == "ac" })
	if s.Summary.PerWeek == nil || *s.Summary.PerWeek != 2 || s.Summary.PerWeekBound != BoundMin {
		t.Fatalf("per week %v bound %q", s.Summary.PerWeek, s.Summary.PerWeekBound)
	}
	if s.Activity == nil || s.Activity.PluginDeviceID != "ac" || s.Activity.Name != "Airco woonkamer" {
		t.Fatalf("activity %+v", s.Activity)
	}
	e.Fields[0].Bound = ""
	e.Config.Activity = nil
	if s := Summarise(e, nil, nil); s.Summary.PerWeekBound != "" || s.Activity != nil {
		t.Fatalf("without bound or activity: %+v", s)
	}
}
