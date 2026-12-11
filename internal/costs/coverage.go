package costs

import (
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
)

// run follows the quarter hours of one volume in order and tracks how far
// they are measured in a row: through is the end of the unbroken run from the
// start of the bucket. A quarter hour that is missing, estimated, anomalous or
// not counted ends the run for that volume only.
type run struct {
	open    bool      // the run is unbroken so far
	next    time.Time // the quarter hour that must come next
	through time.Time // end of the run; zero while nothing is measured
	// latest is the end of the latest quarter hour that has a value, whatever
	// its quality or what came before it; zero while there is none
	latest time.Time
}

// step takes the next quarter hour: ok when it is measured and settled (it
// extends the run), priced when it has a value (it moves latest).
func (r *run) step(start time.Time, ok, priced bool) {
	if end := start.Add(history.QuarterDuration); priced && end.After(r.latest) {
		r.latest = end
	}
	if !r.open || start.Before(r.next) {
		return
	}
	if !ok || !start.Equal(r.next) {
		r.open = false
		return
	}
	r.next = start.Add(history.QuarterDuration)
	r.through = r.next
}

// coverage holds the runs of the main volume (import, or water) and of gas
// for one bucket. Each meter has its own run: a missing gas quarter hour ends
// the gas run and leaves the import run as it is.
type coverage struct {
	from    time.Time // start of the bucket: where a run without data ends
	primary run
	gas     run
}

// newCoverage starts both runs at start. When the history starts after start
// (first), nothing before it was measured, so neither run starts: the bucket
// is processed up to its start, not up to the history's start.
func newCoverage(start, first time.Time) coverage {
	c := coverage{from: start, primary: run{open: true, next: start}, gas: run{open: true, next: start}}
	if first.After(start) {
		c.primary.open, c.gas.open = false, false
	}
	return c
}

// step is called for each quarter hour of the bucket in order, with whether
// the main volume and the gas of that quarter hour are measured and settled
// (primary, gas) and whether they have a value at all (hasPrimary, hasGas).
func (c *coverage) step(start time.Time, primary, gas, hasPrimary, hasGas bool) {
	c.primary.step(start, primary, hasPrimary)
	c.gas.step(start, gas, hasGas)
}

// latest returns the end of the latest quarter hour with a value of the main
// volume and of gas; zero when there is none (see Bucket.ProcessedTo).
func (c coverage) latest() (primary, gas time.Time) {
	return c.primary.latest, c.gas.latest
}

// ends returns Through of the main volume and of gas: the end of each run, or
// the start of the bucket when nothing is measured in it.
func (c coverage) ends() (primary, gas time.Time) {
	return orFrom(c.primary.through, c.from), orFrom(c.gas.through, c.from)
}

func orFrom(through, from time.Time) time.Time {
	if through.IsZero() {
		return from
	}
	return through
}
