package thermal

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

func kinds(es []Episode) map[string]int {
	out := map[string]int{}
	for _, e := range es {
		out[e.Kind]++
	}
	return out
}

func TestDetectPassiveAndHeating(t *testing.T) {
	f := genFixture(1, defaultOpts())
	res := f.detect(fixStart.Add(6*time.Hour), f.end, false)
	n := kinds(res.Episodes)
	if n[EpisodePassive] < 15 || n[EpisodeHeat] < 20 || n[EpisodeCool] != 0 {
		t.Fatalf("episodes %v", n)
	}
	var ks, r60 []float64
	for _, e := range res.Episodes {
		if e.Kind == EpisodePassive {
			if e.K == nil || e.Hours < PassiveMin.Hours() || e.Hours > PassiveMax.Hours() || e.TOut == nil || e.KWh != nil {
				t.Fatalf("passive %+v", e)
			}
			if math.Abs(e.TStart-*e.TOut) < PassiveMinDelta {
				t.Fatalf("passive with a small difference %+v", e)
			}
			ks = append(ks, *e.K)
			continue
		}
		if e.Source != aircoSrc.Key() || e.Rise[1] == nil || e.KWh == nil || len(e.KWhQ) != ShapeQuarters || e.Setpoint == nil {
			t.Fatalf("heat %+v", e)
		}
		// 1 kW for the run, standby beside it
		if want := e.End.Sub(e.Start).Hours(); math.Abs(*e.KWh-want) > 0.05*want+0.02 {
			t.Fatalf("kwh %.3f for %.2f h", *e.KWh, want)
		}
		r60 = append(r60, *e.Rise[1])
	}
	// k is learned from real passive periods: near the fixture's 0.019 ± 20 %
	if k := median(ks); k < 0.014 || k > 0.023 {
		t.Fatalf("k %.4f", k)
	}
	if r := median(r60); r < 1.3 || r > 1.7 {
		t.Fatalf("rise after an hour %.2f", r)
	}
}

// A re-analysis gives what the incremental steps gave: detection over the
// whole history equals detection in chunks that each continue from the
// previous one's SafeTo.
func TestDetectChunksEqualWhole(t *testing.T) {
	f := genFixture(2, defaultOpts())
	from := fixStart.Add(6 * time.Hour)
	whole := f.detect(from, f.end, false)
	var chunks []Episode
	at := from
	for _, to := range []time.Time{fixStart.Add(4*24*time.Hour + 7*time.Hour), fixStart.Add(9*24*time.Hour + 19*time.Hour), fixStart.Add(15 * 24 * time.Hour), f.end} {
		res := f.detect(at, to, false)
		chunks = append(chunks, res.Episodes...)
		at = res.SafeTo
	}
	if len(chunks) != len(whole.Episodes) {
		t.Fatalf("chunks %d, whole %d", len(chunks), len(whole.Episodes))
	}
	for i := range chunks {
		if !reflect.DeepEqual(chunks[i], whole.Episodes[i]) {
			t.Fatalf("episode %d differs:\n%+v\n%+v", i, chunks[i], whole.Episodes[i])
		}
	}
}

// A run still on at the end is not final: the watermark stops at its start.
func TestDetectRunningNotFinal(t *testing.T) {
	f := genFixture(3, defaultOpts())
	to := fixStart.Add(2*24*time.Hour + 7*time.Hour) // during the 06:30 run
	res := f.detect(fixStart.Add(6*time.Hour), to, false)
	start := fixStart.Add(2*24*time.Hour + 6*time.Hour + 30*time.Minute)
	if !res.SafeTo.Equal(start) {
		t.Fatalf("safe to %v, want %v", res.SafeTo, start)
	}
	for _, e := range res.Episodes {
		if !e.Start.Before(start) {
			t.Fatalf("episode after the safe point %+v", e)
		}
	}
}

// A gap in the sensor breaks an episode: what happened then is unknown,
// not zero.
func TestDetectGapBreaksPassive(t *testing.T) {
	o := defaultOpts()
	o.gapDay, o.gapFrom, o.gapTo = 4, 10, 12 // inside the passive period 08:45-14:45
	f := genFixture(4, o)
	res := f.detect(fixStart.Add(6*time.Hour), f.end, false)
	day := fixStart.Add(4 * 24 * time.Hour)
	gapFrom, gapTo := day.Add(10*time.Hour), day.Add(12*time.Hour)
	passiveOnDay := 0
	for _, e := range res.Episodes {
		if e.Start.Before(gapTo) && gapFrom.Before(e.End) {
			t.Fatalf("episode across the gap %+v", e)
		}
		if e.Kind == EpisodePassive && !e.Start.Before(day.Add(8*time.Hour)) && e.Start.Before(day.Add(15*time.Hour)) {
			passiveOnDay++
		}
	}
	if passiveOnDay != 0 {
		t.Fatalf("%d passive periods around the gap", passiveOnDay)
	}
}

// With unmeasured central heating passive periods are only at night and
// labelled; the air conditioner's runs are labelled too.
func TestDetectCVUnknownNightOnly(t *testing.T) {
	o := defaultOpts()
	o.cvByDay = true
	f := genFixture(5, o)
	res := f.detect(fixStart.Add(6*time.Hour), f.end, true)
	n := 0
	for _, e := range res.Episodes {
		if !hasLabel(e, LabelCVUnknown) {
			t.Fatalf("not labelled %+v", e)
		}
		if e.Kind != EpisodePassive {
			continue
		}
		n++
		if e.Start.Hour() < NightFrom || e.End.Hour() > NightTo || (e.End.Hour() == NightTo && e.End.Minute() > 0) {
			t.Fatalf("passive outside the night %+v", e)
		}
	}
	if n == 0 {
		t.Fatal("no night periods")
	}
}

func hasLabel(e Episode, l string) bool {
	for _, x := range e.Labels {
		if x == l {
			return true
		}
	}
	return false
}

// Cooling is learned apart from heating.
func TestDetectCooling(t *testing.T) {
	o := defaultOpts()
	o.cool = true
	f := genFixture(6, o)
	res := f.detect(fixStart.Add(6*time.Hour), f.end, false)
	n := kinds(res.Episodes)
	if n[EpisodeCool] < 15 || n[EpisodeHeat] != 0 {
		t.Fatalf("episodes %v", n)
	}
	for _, e := range res.Episodes {
		if e.Kind == EpisodeCool && (e.Rise[1] == nil || *e.Rise[1] >= 0) {
			t.Fatalf("cool %+v", e)
		}
	}
}

// Without a meter there is no energy: never from the P1 or a guess.
func TestDetectNoMeterNoEnergy(t *testing.T) {
	o := defaultOpts()
	o.noMeter = true
	f := genFixture(7, o)
	for _, e := range f.detect(fixStart.Add(6*time.Hour), f.end, false).Episodes {
		if e.KWh != nil || e.KWhQ != nil {
			t.Fatalf("energy without a meter %+v", e)
		}
	}
}

// The return air of an air conditioner is labelled; a measured central
// heating that heated at the same time spoils a run's rise (labelled,
// not learned from).
func TestDetectLabels(t *testing.T) {
	f := genFixture(8, defaultOpts())
	ra := Detect(DetectInput{From: fixStart.Add(6 * time.Hour), To: f.end, Temps: blocks(f.returnAir, SensorReturnAir), Outdoor: f.obs,
		Sources: []SourceHistory{f.sourceHistory(f.end)}, Loc: time.UTC})
	if len(ra.Episodes) == 0 {
		t.Fatal("no episodes on return air")
	}
	for _, e := range ra.Episodes {
		if !hasLabel(e, LabelReturnAir) || usable(e) {
			t.Fatalf("return air not labelled %+v", e)
		}
	}
	// the central heating's demand on 06:00-09:00 every day
	cv := Source{Kind: SourceCV, DeviceID: "tado"}
	var demand []plugin.Sample
	for ts := fixStart; ts.Before(f.end); ts = ts.Add(5 * time.Minute) {
		v := 0.0
		if ts.Hour() >= 6 && ts.Hour() < 9 {
			v = 1
		}
		demand = append(demand, plugin.Sample{T: ts, V: v})
	}
	cvh := SourceHistory{Source: cv, Has: true, Raw: demand, On: plugin.OnPeriods(demand, nil, f.end)}
	res := Detect(DetectInput{From: fixStart.Add(6 * time.Hour), To: f.end, Temps: blocks(f.room, SensorRoom), Outdoor: f.obs,
		Sources: []SourceHistory{f.sourceHistory(f.end), cvh}, Loc: time.UTC})
	labelled, cvRuns := 0, 0
	for _, e := range res.Episodes {
		switch {
		case e.Source == aircoSrc.Key() && e.Start.Hour() == 6:
			if !hasLabel(e, LabelCVActive) || usable(e) {
				t.Fatalf("airco with cv not labelled %+v", e)
			}
			labelled++
		case e.Source == cv.Key():
			cvRuns++
			if e.KWh != nil {
				t.Fatalf("energy for the central heating %+v", e)
			}
		}
	}
	if labelled == 0 || cvRuns == 0 {
		t.Fatalf("labelled %d, cv runs %d", labelled, cvRuns)
	}
}
