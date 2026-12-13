package thermal

import (
	"context"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// backfilledWeather stores every observation at stored: what a strict
// (operational) reader asks for as of an earlier moment is not there yet.
type backfilledWeather struct {
	*fakeWeather
	stored time.Time
}

func (w backfilledWeather) ObservationsAsOf(ctx context.Context, location string, from, to, asOf time.Time) ([]weather.Obs, error) {
	if asOf.Before(w.stored) {
		return nil, nil
	}
	return w.Observations(ctx, location, from, to)
}

// Measured outdoor hours fetched later (a backfill) count for the model
// backtest, which judges the model, but never for an operational prognosis
// as of before they were stored.
func TestBackfilledObservations(t *testing.T) {
	f := genFixture(12, fixOpts{days: 10, step: time.Minute, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	res := f.detect(fixStart.Add(6*time.Hour), f.end, false)
	p := Learn(LearnInput{Now: f.end, Episodes: res.Episodes, Sources: []Source{aircoSrc}, Sensor: SensorState{Class: SensorRoom, Representative: true}})
	m := modelOf(&p, false, MinEvidence)
	if m.K == nil {
		t.Fatal("no model")
	}
	hist := newMemHistory(zoneData{temps: blocks(f.room, SensorRoom), outdoor: f.obs, sources: []SourceHistory{f.sourceHistory(f.end)}})
	wx := backfilledWeather{fakeWeather: newFakeWeather(f.obs), stored: f.end.Add(time.Hour)}
	loc := wx.loc.Key
	o := fixStart.Add(6*24*time.Hour + 7*time.Hour)
	bt, err := backtestPath(context.Background(), AsOfHistory(hist, o), wx, loc, o, m, 24*time.Hour)
	if err != nil || bt == nil || bt.outdoor != OutdoorPersistence {
		t.Fatalf("backtest without the backfilled hours: %+v %v", bt, err)
	}
	in, err := BuildInputs(context.Background(), hist, wx, loc, o, o.Add(24*time.Hour), m)
	if err != nil || in.Outdoor != nil || in.OutdoorSource != "" {
		t.Fatalf("operational prognosis saw backfilled hours: %q %v", in.OutdoorSource, err)
	}
	// once stored, the operational reader sees them too
	wx.stored = o
	if in, err := BuildInputs(context.Background(), hist, wx, loc, o, o.Add(24*time.Hour), m); err != nil || in.OutdoorSource != OutdoorPersistence {
		t.Fatalf("stored in time: %q %v", in.OutdoorSource, err)
	}
}
