package thermal

import (
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// The model says where each value comes from: the user's own values are
// manual or pinned, learned ones learned; a manual energy per hour drops
// the measured shape, and the profile then prices on that assumption
// (capability "manual") whether or not a meter is linked.
func TestModelOrigins(t *testing.T) {
	src := Source{Kind: SourceAirco, DeviceID: "ac"}
	key := src.Key()
	fk := func(name string) string { return SourceField(key, ModeHeat, name) }
	learned := func(name string, v float64) appliance.Field {
		return appliance.Field{Key: fk(name), Value: v, Origin: appliance.OriginMeasured, Confidence: appliance.ConfidenceHigh, Sample: 20,
			Spread: &appliance.Spread{P10: v - 0.2, P90: v + 0.2}}
	}
	p := &Profile{K: appliance.Field{Key: FieldK, Origin: appliance.OriginUnknown}, Sources: []SourceProfile{{Source: src, Key: key, Mode: ModeHeat,
		Fields:     []appliance.Field{learned(FieldRise60, 1.5), {Key: fk(FieldKWhPerH), Origin: appliance.OriginUnknown}},
		KWhShape:   []float64{0.4, 0.3},
		Capability: capability(src, appliance.ConfidenceHigh, false, SourceProfile{})}}}
	c := Config{Manual: map[string]float64{FieldK: 0.03, fk(FieldKWhPerH): 1.2}, Pinned: []string{FieldK}}
	m := ModelOf(Effective(p, c), false)
	s := m.Sources[0]
	if m.KOrigin != ValuePinned || s.Origin(FieldRise60) != ValueLearned || s.Origin(FieldKWhPerH) != ValueManual || s.EnergyOrigin() != ValueManual {
		t.Fatalf("origins k %q %+v energy %q", m.KOrigin, s.Origins, s.EnergyOrigin())
	}
	if s.KWhShape != nil || s.Metered || *s.KWhPerH != 1.2 || m.K.P10 != m.K.P90 {
		t.Fatalf("model %+v k %+v", s, m.K)
	}
	if cp := Effective(p, c).Sources[0].Capability; cp.Energy != EnergyManual || cp.Cost != CostRun || cp.Metered {
		t.Fatalf("capability %+v", cp)
	}
	// without the user's value: no energy, no amount, nothing "learned" about it
	m = ModelOf(Effective(p, Config{}), false)
	if s := m.Sources[0]; s.KWhPerH != nil || s.EnergyOrigin() != "" || s.Origin(FieldKWhPerH) != "" || m.KOrigin != "" {
		t.Fatalf("unknown energy %+v", s)
	}
}
