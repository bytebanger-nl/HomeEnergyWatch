package advice

import (
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// R4: an appliance whose learning started over is refused with the reason
// that its profile is analysed again, not that a value is missing.
func TestInsufficientReasonRelearning(t *testing.T) {
	c := appliance.Config{ID: "w", Name: "Wasmachine", Type: appliance.TypeWasher, Flex: appliance.Flex{Shiftable: true}}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	old := &appliance.Profile{Usage: c.Usage, LearnEpoch: 0}
	e := appliance.Resolve(appliance.Appliance{Config: c, Revision: 2, LearnEpoch: 1}, old, 1)
	if e.Status != appliance.StatusRelearning {
		t.Fatalf("status %s, want relearning", e.Status)
	}
	if got, want := insufficientReason(e), "het profiel wordt opnieuw geanalyseerd na een wijziging"; got != want {
		t.Fatalf("reason %q, want %q", got, want)
	}
}
