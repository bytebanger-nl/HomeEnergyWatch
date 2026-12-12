package store

import (
	"context"
	"testing"
	"time"
)

func TestPluginSampleReads(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	if err := st.SavePlugin(ctx, PluginInstance{ID: "mhi", Type: "mhi", Name: "MHI", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePluginDevice(ctx, PluginDevice{ID: "ac", PluginID: "mhi", Name: "Airco", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.LatestPluginSample(ctx, "ac", "power"); err != nil || ok {
		t.Fatalf("latest of nothing: %v %v", ok, err)
	}
	at := time.Date(2027, 5, 3, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := st.AddPluginSamples(ctx, "ac", at.Add(time.Duration(i)*4*time.Minute), []PluginSample{{Metric: "power", Value: float64(i % 2)}, {Metric: "mode_heat_cool", Value: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.PluginSamples(ctx, "ac", "power", at.Add(time.Minute), at.Add(time.Hour))
	if err != nil || len(got) != 2 || !got[0].T.Equal(at.Add(4*time.Minute)) || got[0].Value != 1 || got[1].Value != 0 {
		t.Fatalf("samples %v %+v", err, got)
	}
	first, ok1, err1 := st.FirstPluginSample(ctx, "ac", "power")
	last, ok2, err2 := st.LatestPluginSample(ctx, "ac", "power")
	if err1 != nil || err2 != nil || !ok1 || !ok2 || !first.Equal(at) || !last.Equal(at.Add(8*time.Minute)) {
		t.Fatalf("bounds %s %s", first, last)
	}
}

// The mode of an activity moment and the metered minutes of a day are
// stored; a coverage row without metered minutes reads as nil (those of the
// meter, as before migration 33); a reset drops the activity moments.
func TestActivityEventsAndMeteredCoverage(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	row := applianceRow("a", "Airco", at)
	if err := st.CreateAppliance(ctx, row, &at, 1); err != nil {
		t.Fatal(err)
	}
	var metered [24]int
	metered[18] = 45
	ev := ApplianceEvent{ID: "e1", ApplianceID: "a", Origin: "activity", Start: at.Add(18 * time.Hour), End: at.Add(20 * time.Hour),
		DeviceID: "ac", UserState: "none", CreatedAt: at, Mode: "heat"}
	reg := ApplianceEvent{ID: "r1", ApplianceID: "a", Origin: "registered", Start: at.Add(8 * time.Hour), End: at.Add(9 * time.Hour),
		UserState: "none", CreatedAt: at}
	if _, err := st.PublishAnalysis(ctx, Publication{ApplianceID: "a", Upsert: []ApplianceEvent{ev, reg}, AnalysedTo: at.Add(24 * time.Hour),
		Profile: "{}", AnalysedAt: at, Coverage: []ApplianceCoverage{{Day: "2027-05-03", Metered: &metered}, {Day: "2027-05-04"}}}); err != nil {
		t.Fatal(err)
	}
	got, err := st.ApplianceEvent(ctx, "a", "e1")
	if err != nil || got.Mode != "heat" {
		t.Fatalf("event %v %+v", err, got)
	}
	cov, err := st.ApplianceCoverage(ctx, "a", "2027-05-03", "2027-05-04")
	if err != nil || len(cov) != 2 || cov[0].Metered == nil || cov[0].Metered[18] != 45 || cov[1].Metered != nil {
		t.Fatalf("coverage %v %+v", err, cov)
	}
	row.Revision = 2
	if _, err := st.ResetLearning(ctx, row, 1, false); err != nil {
		t.Fatal(err)
	}
	evs, err := st.ApplianceEvents(ctx, "a", at, at.AddDate(0, 0, 1))
	if err != nil || len(evs) != 1 || evs[0].ID != "r1" {
		t.Fatalf("after a reset %v %+v, want the registration only", err, evs)
	}
}
