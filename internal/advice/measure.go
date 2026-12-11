package advice

import (
	"fmt"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Estimate is the energy of one run of a linked device: the median of its
// measured runs. A run is a block of consecutive quarter hours in which the
// device used energy; its energy is the sum of those quarter hours.
type Estimate struct {
	KWhPerRun float64 `json:"kwh_per_run"`
	// Runs: the measured runs the median is taken over.
	Runs int `json:"runs"`
	// RunMinutes: the median length of those runs.
	RunMinutes int `json:"run_minutes"`
	// Coverage: the share of the quarter hours of the window that are measured
	// completely.
	Coverage float64 `json:"coverage"`
	// MeasuredFrom and MeasuredTo: the first and the last quarter hour of the
	// measured runs (not the requested window).
	MeasuredFrom time.Time `json:"measured_from"`
	MeasuredTo   time.Time `json:"measured_to"`
}

// measuredRun is one block of running quarter hours.
type measuredRun struct {
	kwh         float64
	quarters    int
	first, last time.Time
}

// EstimateRun estimates the energy of one run of runMinutes from the measured
// quarter hours qs of [from, to). The window is walked quarter hour by quarter
// hour, so a quarter hour without a row counts as not measured, like an
// incomplete one. Only a run that is closed by a complete quarter hour that is
// not running counts; a run cut by a gap, or still open at the end of the
// window, is discarded, and so is the rest of a run after a gap until the next
// complete quarter hour that is not running. It needs a coverage of MinCoverage
// over the window, at least MinRuns runs, and a median run length within
// RunTolerance quarter hours of runMinutes. The reason is "" when there is an
// estimate, otherwise why there is none.
func EstimateRun(qs []store.Quarter, runMinutes int, from, to time.Time) (Estimate, string) {
	// the grid is the quarter hours inside the window: from is rounded up to one
	from, to = ceilQuarter(from), to.Truncate(ClockStep)
	expected := int(to.Sub(from) / ClockStep)
	if expected <= 0 {
		return Estimate{}, "geen meetperiode"
	}
	byStart := make(map[int64]store.Quarter, len(qs))
	for _, q := range qs {
		byStart[q.Start.Unix()] = q
	}
	var runs []measuredRun
	var run measuredRun
	open := false   // run holds a run in progress, every quarter hour so far complete
	broken := false // a gap cut a run: its rest is not a known run
	complete := 0
	closeRun := func() {
		if open {
			runs = append(runs, run)
		}
		open = false
	}
	for t := from; t.Before(to); t = t.Add(ClockStep) {
		q, ok := byStart[t.Unix()]
		if !ok || q.Quality != history.QualityComplete || q.ImportKWh == nil {
			open, broken = false, true // a run in progress is not known to be complete
			continue
		}
		complete++
		if *q.ImportKWh < ActiveQuarterKWh {
			closeRun()
			broken = false
			continue
		}
		if broken {
			continue
		}
		if !open {
			run = measuredRun{first: t}
			open = true
		}
		run.kwh += *q.ImportKWh
		run.quarters++
		run.last = t
	}
	// a run still open at the end of the window is not closed: not counted
	cov := float64(complete) / float64(expected)
	if cov < MinCoverage {
		return Estimate{}, fmt.Sprintf("te weinig meetgegevens (%d%% van de laatste %d dagen gemeten, minstens %d%%)",
			int(cov*100), MeasureDays, int(MinCoverage*100))
	}
	if len(runs) < MinRuns {
		return Estimate{}, fmt.Sprintf("te weinig gemeten runs (%d, minstens %d)", len(runs), MinRuns)
	}
	energies := make([]float64, len(runs))
	lengths := make([]int, len(runs))
	first, last := runs[0].first, runs[0].last
	for i, r := range runs {
		energies[i], lengths[i] = r.kwh, r.quarters
		first = minTime(first, r.first)
		last = maxTime(last, r.last)
	}
	sort.Float64s(energies)
	sort.Ints(lengths)
	medKWh := energies[len(energies)/2]
	medQuarters := lengths[len(lengths)/2]
	runQuarters := runMinutes / int(ClockStep/time.Minute)
	if d := medQuarters - runQuarters; d < -RunTolerance || d > RunTolerance {
		return Estimate{}, fmt.Sprintf("de gemeten runs duren ongeveer %d minuten, niet de ingestelde looptijd van %d minuten",
			medQuarters*int(ClockStep/time.Minute), runMinutes)
	}
	return Estimate{
		KWhPerRun:    medKWh,
		Runs:         len(runs),
		RunMinutes:   medQuarters * int(ClockStep/time.Minute),
		Coverage:     cov,
		MeasuredFrom: first,
		MeasuredTo:   last.Add(ClockStep),
	}, ""
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
