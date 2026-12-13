package thermal

import (
	"context"
	"testing"
)

// Coupling compares this zone's passive periods with those of the other
// zones' current learning only: after the other zone starts over, its old
// periods no longer suggest a coupling.
func TestCouplingCurrentEpochOnly(t *testing.T) {
	w := newWorld(t, fixOpts{days: 14, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	ctx := context.Background()
	a := w.create(t)
	b, err := w.svc.Create(ctx, Config{Name: "Zolder", Sensor: "room", Sources: []Source{aircoSrc}})
	if err != nil {
		t.Fatal(err)
	}
	w.svc.Process(ctx)
	now := w.now
	rows, err := w.svc.Store.ThermalEpisodes(ctx, a.Config.ID, now.Add(-BaseWindow), now)
	if err != nil {
		t.Fatal(err)
	}
	eps := fromStore(rows)
	got, err := w.svc.coupling(ctx, a.Config.ID, eps, now)
	if err != nil || len(got) != 1 || got[0] != b.Config.ID {
		t.Fatalf("coupling before %v %v", got, err)
	}
	cur, _ := w.svc.ZoneView(ctx, b.Config.ID)
	c := cur.Config
	c.Sources = append(c.Sources, Source{Kind: SourceCV}) // b starts learning over
	if _, err := w.svc.Update(ctx, b.Config.ID, cur.Revision, c); err != nil {
		t.Fatal(err)
	}
	if got, err := w.svc.coupling(ctx, a.Config.ID, eps, now); err != nil || len(got) != 0 {
		t.Fatalf("coupled on the other zone's old epoch: %v %v", got, err)
	}
}
