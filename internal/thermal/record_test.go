package thermal

import (
	"context"
	"testing"
	"time"
)

// A forecast is recorded with the configuration it was made with: when
// the zone changed between the inputs and the record, it is not recorded
// (its targets and the user's values would be the new ones).
func TestRecordSkipsChangedConfig(t *testing.T) {
	w, z := learnedWorld(t)
	ctx := context.Background()
	w.now = fixStart.Add(11*24*time.Hour + 3*time.Hour)
	p, in, err := w.svc.Forecast(ctx, z.Config.ID, w.now, w.now.Add(PrognosisHorizon), nil, "")
	if err != nil || p.Gate != GateOK {
		t.Fatalf("forecast %v %v", p.GateReason, err)
	}
	cur, err := w.svc.ZoneView(ctx, z.Config.ID)
	if err != nil {
		t.Fatal(err)
	}
	if in.ConfigRevision != cur.Revision {
		t.Fatalf("inputs revision %d, zone %d", in.ConfigRevision, cur.Revision)
	}
	c := cur.Config
	c.Comfort.BandC += 0.5
	if _, err := w.svc.Update(ctx, z.Config.ID, cur.Revision, c); err != nil {
		t.Fatal(err)
	}
	if id, ok, err := w.svc.Record(ctx, KindPrognosis, "", p, in, Verdict{}); err != nil || ok || id != 0 {
		t.Fatalf("recorded after a change: %d %v %v", id, ok, err)
	}
	p, in, _ = w.svc.Forecast(ctx, z.Config.ID, w.now, w.now.Add(PrognosisHorizon), nil, "")
	if _, ok, err := w.svc.Record(ctx, KindPrognosis, "", p, in, Verdict{}); err != nil || !ok {
		t.Fatalf("not recorded with the current configuration: %v %v", ok, err)
	}
}
