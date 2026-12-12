package appliance

import (
	"sort"
	"time"
)

// Rules of moments and re-detection (report §4.3a, SA R3).
const (
	// Proximity: a registration this close to another event of the
	// appliance is the same moment of use.
	Proximity = 15 * time.Minute
	// CarryOverlap: a new cycle takes over the judgement of a stored one it
	// overlaps by at least this share of the shorter of the two.
	CarryOverlap = 0.5
)

// Moment is one use of an appliance: a cluster of events that overlap, or
// that lie less than Proximity apart when one is a registration. Its start,
// end and energy come from the member with the highest precedence that has
// them: corrected > confirmed > measured (or activity) > registered.
type Moment struct {
	Start, End time.Time
	KWh        *float64
	// Kind is the precedence of the member the times come from: corrected,
	// confirmed, measured (also for an activity moment) or registered.
	Kind string
	// KWhKind is the kind of the member the energy comes from ("" without).
	KWhKind string
	// Measured: an observation (a measured cycle or an activity period) is
	// part of the moment.
	Measured bool
	// Shape of the measured cycle the moment rests on (nil without).
	Shape []float64
	// Mode of the activity period the moment rests on ("" without).
	Mode string
	IDs  []string
}

// precedence orders the kinds of an event: a higher value wins.
func precedence(e Event) (int, string) {
	switch {
	case e.UserState == StateCorrected:
		return 4, StateCorrected
	case e.UserState == StateConfirmed:
		return 3, StateConfirmed
	case observed(e.Origin):
		return 2, EventMeasured
	}
	return 1, EventRegistered
}

// Moments clusters events into moments of use. Rejected events and events
// merged into another count nowhere; each moment counts once.
func Moments(events []Event) []Moment {
	var evs []Event
	for _, e := range events {
		if e.UserState == StateRejected || e.MergedInto != "" {
			continue
		}
		evs = append(evs, e)
	}
	sort.SliceStable(evs, func(i, j int) bool {
		si, _, _ := evs[i].Effective()
		sj, _, _ := evs[j].Effective()
		return si.Before(sj)
	})
	var out []Moment
	var cluster []Event
	var end, regEnd time.Time
	flush := func() {
		if len(cluster) > 0 {
			out = append(out, momentOf(cluster))
		}
		cluster, end, regEnd = nil, time.Time{}, time.Time{}
	}
	for _, e := range evs {
		s, en, _ := e.Effective()
		join := len(cluster) > 0 && (s.Before(end) ||
			(e.Origin == EventRegistered && s.Sub(end) < Proximity) ||
			(!regEnd.IsZero() && s.Sub(regEnd) < Proximity))
		if !join {
			flush()
		}
		cluster = append(cluster, e)
		if en.After(end) {
			end = en
		}
		if e.Origin == EventRegistered && en.After(regEnd) {
			regEnd = en
		}
	}
	flush()
	return out
}

// momentOf takes each field from the member with the highest precedence that
// has it.
func momentOf(cluster []Event) Moment {
	var m Moment
	bestTime, bestKWh := 0, 0
	for _, e := range cluster {
		p, kind := precedence(e)
		s, en, kwh := e.Effective()
		m.IDs = append(m.IDs, e.ID)
		if e.Origin == EventMeasured {
			if m.Shape == nil || p > bestTime {
				m.Shape = e.Shape
			}
		}
		if observed(e.Origin) {
			m.Measured = true
			if m.Mode == "" || p > bestTime {
				m.Mode = e.Mode
			}
		}
		if p > bestTime {
			bestTime, m.Start, m.End, m.Kind = p, s, en, kind
		}
		if kwh != nil && p > bestKWh {
			bestKWh, m.KWh, m.KWhKind = p, kwh, kind
			if e.Origin == EventRegistered {
				m.KWhKind = EventRegistered // the user's figure, never a measurement
			}
		}
	}
	return m
}

// overlapShare is the overlap of [a0, a1) and [b0, b1) as a share of the
// shorter of the two.
func overlapShare(a0, a1, b0, b1 time.Time) float64 {
	lo, hi := a0, a1
	if b0.After(lo) {
		lo = b0
	}
	if b1.Before(hi) {
		hi = b1
	}
	if !hi.After(lo) {
		return 0
	}
	short := min(a1.Sub(a0), b1.Sub(b0))
	if short <= 0 {
		return 0
	}
	return float64(hi.Sub(lo)) / float64(short)
}

// overlapBoth is the overlap of [a0, a1) and [b0, b1) as a share of the
// longer of the two: at least CarryOverlap means each covers the other for
// at least that share.
func overlapBoth(a0, a1, b0, b1 time.Time) float64 {
	long := max(a1.Sub(a0), b1.Sub(b0))
	if long <= 0 {
		return 0
	}
	return overlapShare(a0, a1, b0, b1) * float64(min(a1.Sub(a0), b1.Sub(b0))) / float64(long)
}

// sameMeasurement reports whether a stored event holds exactly what a
// detection measured.
func sameMeasurement(o, n Event) bool {
	if !o.Start.Equal(n.Start) || !o.End.Equal(n.End) || o.Quality != n.Quality || o.DeviceID != n.DeviceID || o.Mode != n.Mode ||
		(o.KWh == nil) != (n.KWh == nil) || (o.KWh != nil && *o.KWh != *n.KWh) || len(o.Shape) != len(n.Shape) {
		return false
	}
	for i := range o.Shape {
		if o.Shape[i] != n.Shape[i] {
			return false
		}
	}
	return true
}

// sticky reports whether a stored measured event is held by the user's
// judgement: corrected, rejected or merged. A new detection never replaces
// it; a cycle detected on the same spot is absorbed into it.
func sticky(e Event) bool {
	return e.UserState == StateCorrected || e.UserState == StateRejected || e.MergedInto != ""
}

// Reconcile merges a new detection with the stored measured events of the
// same range. A new cycle that matches (same start, or CarryOverlap) a
// sticky event is absorbed into it, so a rejected cycle stays rejected and a
// correction keeps its values. Otherwise it updates the stored event it
// matches best (same start first), keeping its id and a confirmation;
// without a match it becomes a new event (newID). Stored events no detection
// matches are removed, unless the user judged them: those stay as orphans.
func Reconcile(old, detected []Event, newID func() string) (upsert []Event, remove []string) {
	old = append([]Event(nil), old...)
	taken := make([]bool, len(old))
	matched := make([]bool, len(old))
	assign := make([]int, len(detected))
	for i := range assign {
		assign[i] = -1
	}
	absorbed := make([]bool, len(detected))
	// a sticky event absorbs only a cycle that is essentially the same: each
	// covers at least CarryOverlap of the other (on the user's span or on
	// what was measured), so a long cycle around a rejected blip is never
	// swallowed by it
	similar := func(n Event, o Event) bool {
		s, e, _ := o.Effective()
		// a split part keeps the measured span of the whole cycle
		return overlapBoth(n.Start, n.End, s, e) >= CarryOverlap ||
			overlapBoth(n.Start, n.End, o.Start, o.End) >= CarryOverlap
	}
	for i, n := range detected {
		for k, o := range old {
			if sticky(o) && similar(n, o) {
				absorbed[i] = true
				matched[k] = true
			}
		}
	}
	// a different cycle on the start of a sticky event (at most one stored
	// event per start) takes that event over: a rejection or merge was about
	// what was measured there before, so it is lifted; a correction stays
	for i, n := range detected {
		if absorbed[i] {
			continue
		}
		for k, o := range old {
			if !taken[k] && sticky(o) && n.Start.Equal(o.Start) {
				o.Start, o.End, o.KWh, o.Shape, o.Quality, o.DeviceID, o.Mode = n.Start, n.End, n.KWh, n.Shape, n.Quality, n.DeviceID, n.Mode
				if o.UserState == StateRejected {
					o.UserState = StateNone
				}
				o.MergedInto, o.Orphan = "", false
				old[k] = o
				taken[k], absorbed[i], matched[k] = true, true, true
				upsert = append(upsert, o)
				break
			}
		}
	}
	// same start first, then the best overlap
	for i, n := range detected {
		if absorbed[i] {
			continue
		}
		for k, o := range old {
			if !taken[k] && !sticky(o) && n.Start.Equal(o.Start) {
				assign[i], taken[k] = k, true
				break
			}
		}
	}
	for i, n := range detected {
		if absorbed[i] || assign[i] >= 0 {
			continue
		}
		best, share := -1, 0.0
		for k, o := range old {
			if taken[k] || sticky(o) {
				continue
			}
			if s := overlapShare(n.Start, n.End, o.Start, o.End); s >= CarryOverlap && s > share {
				best, share = k, s
			}
		}
		if best >= 0 {
			assign[i], taken[best] = best, true
		}
	}
	for i, n := range detected {
		switch {
		case absorbed[i]:
		case assign[i] >= 0:
			o := old[assign[i]]
			if sameMeasurement(o, n) && !o.Orphan {
				continue // detected as stored: nothing to write
			}
			o.Start, o.End, o.KWh, o.Shape, o.Quality, o.DeviceID, o.Mode = n.Start, n.End, n.KWh, n.Shape, n.Quality, n.DeviceID, n.Mode
			o.Orphan = false
			upsert = append(upsert, o)
		default:
			n.ID = newID()
			n.UserState = StateNone
			upsert = append(upsert, n)
		}
	}
	for k, o := range old {
		switch {
		case taken[k]:
		case sticky(o):
			if o.Orphan == matched[k] { // state changes: orphan exactly when unmatched
				o.Orphan = !matched[k]
				upsert = append(upsert, o)
			}
		case o.UserState == StateConfirmed:
			if !o.Orphan {
				o.Orphan = true
				upsert = append(upsert, o)
			}
		default:
			remove = append(remove, o.ID)
		}
	}
	return upsert, remove
}
