package plugin

import (
	"reflect"
	"testing"
	"time"
)

// A minute is on when the meter drew more than MeterOnW, whatever else is
// in the period read; a meter that drew nothing was off (not unknown).
func TestMeterOn(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(i int, v float64) Sample { return Sample{T: t0.Add(time.Duration(i) * time.Minute), V: v} }
	rates := []Sample{at(0, 0), at(1, 3), at(2, 400), at(3, 1800), at(4, 60), at(5, 40)}
	want := []float64{0, 0, 1, 1, 1, 0}
	got := MeterOn(rates)
	for i := range want {
		if got[i].V != want[i] || !got[i].T.Equal(rates[i].T) {
			t.Fatalf("minute %d: %+v", i, got[i])
		}
	}
	// the same minutes read in another period give the same answer
	if part := MeterOn(rates[2:5]); !reflect.DeepEqual(part, got[2:5]) {
		t.Fatalf("depends on the period: %+v", part)
	}
	zero := MeterOn([]Sample{at(0, 0), at(1, 0)})
	if len(zero) != 2 || zero[0].V != 0 || zero[1].V != 0 {
		t.Fatalf("zero draw %+v", zero)
	}
}
