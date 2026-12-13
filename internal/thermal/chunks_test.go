package thermal

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

// detectStepwise detects like Service.Step does while time passes in
// steps of size: each step from the previous SafeTo (the watermark) up to
// the horizon (at most ChunkDays), reading the room temperatures from
// readBack before it and the sources from plugin.OnLeadIn before that,
// never anything at or after the step's end.
func (f fixture) detectStepwise(from time.Time, size time.Duration, cvUnknown bool) []Episode {
	room := blocks(f.room, SensorRoom)
	var out []Episode
	at := from
	for horizon := from.Add(size); ; horizon = horizon.Add(size) {
		if horizon.After(f.end) {
			horizon = f.end
		}
		to := at.Add(ChunkDays * 24 * time.Hour)
		if to.After(horizon) {
			to = horizon
		}
		lo := at.Add(-readBack)
		var temps []Point
		for _, p := range room {
			if !p.At.Add(-Block/2).Before(lo) && !p.At.Add(Block/2).After(to) {
				temps = append(temps, p)
			}
		}
		src := f.sourceHistory(to)
		cut := func(ss []plugin.Sample) []plugin.Sample {
			var o []plugin.Sample
			for _, s := range ss {
				if !s.T.Before(lo.Add(-plugin.OnLeadIn)) {
					o = append(o, s)
				}
			}
			return o
		}
		src.Raw, src.Mode, src.Setpoints = cut(src.Raw), cut(src.Mode), cut(src.Setpoints)
		src.On = plugin.OnPeriods(src.Raw, src.Mode, to)
		res := Detect(DetectInput{From: at, To: to, Temps: temps, Outdoor: f.obs, Sources: []SourceHistory{src}, CVUnknown: cvUnknown, Loc: f.location()})
		out = append(out, res.Episodes...)
		at = res.SafeTo
		if horizon.Equal(f.end) && to.Equal(f.end) {
			return out
		}
	}
}

func episodeKeys(es []Episode) []string {
	var out []string
	for _, e := range es {
		out = append(out, fmt.Sprintf("%s %s %s %s", e.Kind, e.Source, e.Start.Format(time.RFC3339), e.End.Format(time.RFC3339)))
	}
	return out
}

// Incremental detection with history cut like Step finds what one pass
// over the whole history finds, in every mode and for steps from a
// quarter hour to the backfill's chunk.
func TestDetectStepwiseEqualsWhole(t *testing.T) {
	cv := defaultOpts()
	cv.cvByDay = true
	cool := defaultOpts()
	cool.cool = true
	gap := defaultOpts()
	gap.gapDay, gap.gapFrom, gap.gapTo = 4, 1, 3
	// nights of 25 and 23 hours in the zone's time zone (DST)
	ams, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	dst := func(o fixOpts, start time.Time) fixOpts {
		o.start, o.loc = start, ams
		return o
	}
	autumn, spring := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 26, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		o         fixOpts
		cvUnknown bool
	}{"heat": {defaultOpts(), false}, "cv unknown": {cv, true}, "cool": {cool, false}, "gap": {gap, true},
		"cv unknown, 25 h night": {dst(cv, autumn), true}, "cv unknown, 23 h night": {dst(cv, spring), true},
		"heat, 25 h night": {dst(defaultOpts(), autumn), false}, "heat, 23 h night": {dst(defaultOpts(), spring), false}} {
		c.o.days = 8
		f := genFixture(21, c.o)
		from := f.end.Add(-8*24*time.Hour + 6*time.Hour)
		whole := episodeKeys(f.detect(from, f.end, c.cvUnknown).Episodes)
		if len(whole) == 0 {
			t.Fatalf("%s: no episodes", name)
		}
		passive := 0
		for _, k := range whole {
			if k[:len(EpisodePassive)] == EpisodePassive {
				passive++
			}
		}
		if passive == 0 {
			t.Fatalf("%s: no passive periods", name)
		}
		for _, size := range []time.Duration{15 * time.Minute, 2 * time.Hour, 24 * time.Hour, ChunkDays * 24 * time.Hour} {
			got := episodeKeys(f.detectStepwise(from, size, c.cvUnknown))
			if !reflect.DeepEqual(got, whole) {
				t.Fatalf("%s in steps of %v: %d episodes, whole %d\n%v\n%v", name, size, len(got), len(whole), got, whole)
			}
		}
	}
}
