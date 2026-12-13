package thermal

import (
	"context"
	"testing"
)

// After learning starts over (other sources), the episodes of the old
// epoch are neither learned from nor shown, also while the new analysis
// has not reached them yet.
func TestRelearnIgnoresOldEpoch(t *testing.T) {
	w := newWorld(t, fixOpts{days: 14, kTrue: 0.019, riseFirst: 1.6, evenings: true})
	z := w.create(t)
	ctx := context.Background()
	w.svc.Process(ctx)
	before := w.profile(t, z.Config.ID)
	if before.Profile.Counts.Heat < 14 {
		t.Fatalf("counts %+v", before.Profile.Counts)
	}
	c := z.Config
	c.Sources = append(c.Sources, Source{Kind: SourceCV}) // unmeasured central heating: learning starts over
	cur, _ := w.svc.ZoneView(ctx, z.Config.ID)
	if _, err := w.svc.Update(ctx, z.Config.ID, cur.Revision, c); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Step(ctx, z.Config.ID); err != nil { // the first chunk only
		t.Fatal(err)
	}
	p := w.profile(t, z.Config.ID)
	if p.Profile == nil || p.Profile.LearnEpoch != p.LearnEpoch || p.LearnEpoch == before.LearnEpoch {
		t.Fatalf("profile after relearn %+v", p.ZoneView)
	}
	heat := 0
	for _, e := range p.Episodes {
		if e.Epoch != p.LearnEpoch {
			t.Fatalf("old episode shown %+v", e)
		}
		if e.Kind == EpisodeHeat {
			heat++
		}
		if !e.Start.Before(p.AnalysedTo) {
			t.Fatalf("episode after the watermark %+v", e)
		}
	}
	if p.Profile.Counts.Heat != heat || heat >= before.Profile.Counts.Heat {
		t.Fatalf("learned from %d heat episodes, %d of the new epoch (before %d)", p.Profile.Counts.Heat, heat, before.Profile.Counts.Heat)
	}
}
