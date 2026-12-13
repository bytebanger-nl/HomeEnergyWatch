package plugin

import (
	"reflect"
	"testing"
	"time"
)

// onStep is the poll interval of the simulated device.
const onStep = 4 * time.Minute

var onT0 = time.Date(2027, 3, 3, 6, 0, 0, 0, time.UTC)

// at is the time of sample i.
func at(i int) time.Time { return onT0.Add(time.Duration(i) * onStep) }

// onSeries makes one sample per character every onStep: '1' on, '0' off,
// '.' no sample (a gap).
func onSeries(s string) []Sample {
	var out []Sample
	for i, c := range s {
		switch c {
		case '1':
			out = append(out, Sample{T: at(i), V: 1})
		case '0':
			out = append(out, Sample{T: at(i), V: 0})
		}
	}
	return out
}

// periodTimes lists the periods as [From, To).
func periodTimes(h OnHistory) [][2]time.Time {
	var out [][2]time.Time
	for _, p := range h.Periods {
		out = append(out, [2]time.Time{p.From, p.To})
	}
	return out
}

func TestOnPeriodsRunsAndGaps(t *testing.T) {
	// a run; a run with two missing samples inside (3 spacings, not more
	// than the gap of 3 × spacing: bridged); a run, a gap of 4 missing
	// samples (5 spacings) and a run
	h := OnPeriods(onSeries("0011100011..11001111....1111000"), nil, at(31))
	if h.Spacing != onStep {
		t.Fatalf("spacing %s, want %s", h.Spacing, onStep)
	}
	want := [][2]time.Time{{at(2), at(5)}, {at(8), at(14)}, {at(16), at(20)}, {at(24), at(28)}}
	if got := periodTimes(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("periods %v, want %v", got, want)
	}
	// the gap: the sample before it stands for one spacing and the gap is
	// not in any span
	for _, s := range h.Spans {
		if s.From.Before(at(24)) && s.To.After(at(21)) {
			t.Fatalf("span %v-%v covers the gap", s.From, s.To)
		}
	}
	for _, p := range h.Periods {
		if p.Leading || p.Running {
			t.Fatalf("period %+v leading or running", p)
		}
		for _, s := range h.Spans[p.First:p.End] {
			if !s.On {
				t.Fatalf("period %+v holds an off span", p)
			}
		}
	}
}

func TestOnPeriodsEnd(t *testing.T) {
	// still on at to: the last sample stands until to while the next is
	// not due yet (within the gap), and the period is running
	h := OnPeriods(onSeries("0001111"), nil, at(8))
	if len(h.Periods) != 1 || !h.Periods[0].Running || !h.Periods[0].To.Equal(at(8)) {
		t.Fatalf("periods %+v, want one running to %v", h.Periods, at(8))
	}
	// the source stopped reporting: the last sample stands for one spacing
	// and the period ended
	h = OnPeriods(onSeries("0001111"), nil, at(20))
	if len(h.Periods) != 1 || h.Periods[0].Running || !h.Periods[0].To.Equal(at(7)) {
		t.Fatalf("periods %+v, want one ended at %v", h.Periods, at(7))
	}
	// samples at or after to are not read
	h = OnPeriods(onSeries("00011110000"), nil, at(5))
	if len(h.Spans) != 5 || len(h.Periods) != 1 || !h.Periods[0].Running || !h.Periods[0].To.Equal(at(5)) {
		t.Fatalf("spans %d periods %+v, want 5 spans and a run on at to", len(h.Spans), h.Periods)
	}
}

func TestOnPeriodsBlipsAndLeading(t *testing.T) {
	// a single sample on between offs is noise and counts as off; a single
	// sample on at to may grow and is kept; a run from the first sample is
	// leading (its start is unknown)
	h := OnPeriods(onSeries("11100100001"), nil, at(11))
	if len(h.Periods) != 2 {
		t.Fatalf("periods %+v, want 2", h.Periods)
	}
	if p := h.Periods[0]; !p.Leading || p.Running || !p.From.Equal(at(0)) {
		t.Fatalf("first %+v, want leading from the first sample", p)
	}
	if p := h.Periods[1]; p.Leading || !p.Running || !p.From.Equal(at(10)) || p.End-p.First != 1 {
		t.Fatalf("last %+v, want the single running sample", p)
	}
	if h.Spans[5].On {
		t.Fatal("the blip is still on")
	}
	// a blip before a gap is noise too
	if h := OnPeriods(onSeries("0010....000"), nil, at(11)); len(h.Periods) != 0 {
		t.Fatalf("periods %+v, want none", h.Periods)
	}
}

func TestOnPeriodsFallbackSpacing(t *testing.T) {
	if h := OnPeriods(nil, nil, onT0); len(h.Spans) != 0 || len(h.Periods) != 0 || h.Spacing != OnFallbackSpacing {
		t.Fatalf("empty history: %+v", h)
	}
	// one sample: it stands until to when to is within the gap, as
	// FallbackSpacing tells
	h := OnPeriods([]Sample{{T: onT0, V: 1}}, nil, onT0.Add(OnGapFactor*OnFallbackSpacing))
	if h.Spacing != OnFallbackSpacing || len(h.Spans) != 1 || !h.Spans[0].To.Equal(onT0.Add(OnGapFactor*OnFallbackSpacing)) {
		t.Fatalf("one sample: %+v", h)
	}
	h = OnPeriods([]Sample{{T: onT0, V: 1}}, nil, onT0.Add(time.Hour))
	if !h.Spans[0].To.Equal(onT0.Add(OnFallbackSpacing)) {
		t.Fatalf("one old sample: %+v", h.Spans)
	}
}

func TestOnPeriodsMode(t *testing.T) {
	on := onSeries("0111111110")
	// mode samples at the same times as the on samples (one poll stores
	// both), except at 8; heat while off, mostly cool while on
	vals := []float64{1, -1, -1, 1, 0.2, -1, 1, 1, 9, 1}
	var mode []Sample
	for i, v := range vals {
		if i == 8 {
			continue
		}
		mode = append(mode, Sample{T: at(i), V: v})
	}
	h := OnPeriods(on, mode, at(12))
	if len(h.Periods) != 1 {
		t.Fatalf("periods %+v", h.Periods)
	}
	p := h.Periods[0]
	run := h.Spans[p.First:p.End]
	if run[0].Mode != ModeCool || run[3].Mode != ModeOther || run[7].Mode != "" {
		t.Fatalf("span modes %+v", run)
	}
	// cool 3, heat 3, other 1: heat wins a tie
	if m := MajorityMode(run, p.From, p.To); m != ModeHeat {
		t.Fatalf("mode %q, want heat on a tie", m)
	}
	// a part of the period: only spans that start in it count
	if m := MajorityMode(run, at(1), at(3)); m != ModeCool {
		t.Fatalf("mode of the first part %q, want cool", m)
	}
	if m := MajorityMode(run, at(8), at(9)); m != "" {
		t.Fatalf("mode without mode samples %q, want none", m)
	}
}

func TestModeOf(t *testing.T) {
	for v, want := range map[float64]string{1: ModeHeat, 0.51: ModeHeat, 0.5: ModeOther, 0: ModeOther, -0.5: ModeOther, -1: ModeCool} {
		if got := ModeOf(v); got != want {
			t.Errorf("ModeOf(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestOnPeriodsPure(t *testing.T) {
	on := onSeries("0011100011..11001111....1111000")
	keep := append([]Sample(nil), on...)
	a, b := OnPeriods(on, nil, at(31)), OnPeriods(on, nil, at(31))
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(on, keep) {
		t.Fatal("OnPeriods is not pure")
	}
}
