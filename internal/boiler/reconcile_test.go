package boiler

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
)

// The boiler's gas per 5-minute step and the costs' gas per quarter hour are
// two reads of the same counter: over a settled period their sums must agree
// (issue #144: boiler and costs reconcile where they cover the same data).
func TestBoilerGasReconcilesWithQuarterHours(t *testing.T) {
	litres := []float64{0, 30, 0, 0, 150, 100, 100, 0, 40, 0, 0, 0}
	mins := meter(litres)
	for i := range mins {
		mins[i].Samples = 1 // a minute with a reading
		mins[i].Last = mins[i].Minute
	}
	svc := &Service{Store: &fakeStore{minutes: mins}, Now: func() time.Time { return day.Add(time.Hour) }}
	res, err := svc.View(context.Background(), "p1", day, day.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	boilerL := res.Summary.HeatingL + res.Summary.WaterL + res.Summary.UnknownL

	var quarterM3 float64
	for _, q := range history.ComputeQuarters("p1", mins, day, day.Add(time.Hour), 15*time.Minute) {
		if q.GasM3 != nil {
			quarterM3 += *q.GasM3
		}
	}
	if math.Abs(boilerL-quarterM3*1000) > 0.5 {
		t.Fatalf("boiler %.1f L, quarter hours %.1f L", boilerL, quarterM3*1000)
	}
}
