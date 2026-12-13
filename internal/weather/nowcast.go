package weather

import (
	"math"
	"time"
)

// The rain nowcast: the expected precipitation per 5 minutes for the next
// 2 hours at the location. Two units, never mixed up: the intensity in mm
// per hour (what the radar gives) and the amount in mm that falls in the
// 5 minutes of a slot (the intensity / 12). An unknown slot (the source
// did not give it, or the nowcast is too old) is nil, never 0: unknown is
// never dry.
const (
	// SlotLen is the length of one slot of the nowcast.
	SlotLen = 5 * time.Minute
	// NowcastSlots is the horizon in slots: 2 hours.
	NowcastSlots = 24
	// RainThreshold is the intensity (mm/h) from which a slot counts as
	// rain; below it (drizzle a radar barely sees) it counts as dry.
	RainThreshold = 0.1
	// NowcastFreshFor: a nowcast is fresh this long after fetching, then
	// stale (shown with its age) until NowcastExpireAfter, then expired
	// (unknown).
	NowcastFreshFor    = 15 * time.Minute
	NowcastExpireAfter = 30 * time.Minute
)

// RainSlot is one slot of the nowcast: the 5 minutes from At (UTC).
// MMH is the intensity (mm/h), MM the amount in these 5 minutes (mm); both
// nil when unknown.
type RainSlot struct {
	At  time.Time `json:"at"`
	MMH *float64  `json:"mm_h"`
	MM  *float64  `json:"mm"`
}

// NewRainSlot returns the slot at at with an intensity (nil: unknown) and
// the amount that follows from it.
func NewRainSlot(at time.Time, mmh *float64) RainSlot {
	s := RainSlot{At: at.UTC()}
	if mmh != nil && !math.IsNaN(*mmh) && *mmh >= 0 {
		v := *mmh
		s.MMH = &v
		s.MM = fptr(math.Round(AmountMM(v)*1e4) / 1e4)
	}
	return s
}

// AmountMM is the amount (mm) that falls in one slot at an intensity
// (mm/h): the intensity / 12.
func AmountMM(mmh float64) float64 { return mmh * SlotLen.Hours() }

// Nowcast is one fetched nowcast: the slots the source gave (unknown ones
// nil), oldest first, for the location Location.
type Nowcast struct {
	Location  string     `json:"location"`
	Source    string     `json:"source"`
	FetchedAt time.Time  `json:"fetched_at"`
	Slots     []RainSlot `json:"slots"`
}

// Kinds of a rain period.
const (
	RainKindRain    = "rain"
	RainKindDry     = "dry"
	RainKindUnknown = "unknown"
)

// RainPeriod is a run of slots of one kind: a shower (rain), a dry period
// or a stretch nobody knows (unknown). End is the end of its last slot.
// MM and MaxMMH are the amount and highest intensity of a shower.
type RainPeriod struct {
	Kind   string    `json:"kind"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	MM     *float64  `json:"mm,omitempty"`
	MaxMMH *float64  `json:"max_mm_h,omitempty"`
}

// RainOutlook is the nowcast seen from a moment: the slots from the one
// that holds now up to the end of what the nowcast covers (2 hours from
// the slot it was fetched in, so the window shrinks as the nowcast ages),
// and what follows from them. Without a nowcast it is 2 hours of unknown
// slots.
type RainOutlook struct {
	Slots []RainSlot `json:"slots"`
	// Until is the end of the window (the end of its last slot).
	Until   time.Time    `json:"until"`
	Periods []RainPeriod `json:"periods"`
	// Complete: every slot of the window is known.
	Complete bool `json:"complete"`
	// RainNow: whether it rains in the slot of now (nil: unknown).
	RainNow *bool `json:"rain_now"`
	// NextRain: the start of the first shower after the slot of now (nil:
	// none in the known slots).
	NextRain *time.Time `json:"next_rain"`
	// RainUntil: while it rains now, the end of that shower when a known
	// dry slot follows it (nil: not raining, or the end lies beyond the
	// horizon or in unknown slots).
	RainUntil *time.Time `json:"rain_until"`
	// TotalMM: the amount of the known slots (a lower bound when not
	// Complete; nil when no slot is known). MaxMMH: the highest known
	// intensity.
	TotalMM *float64 `json:"total_mm"`
	MaxMMH  *float64 `json:"max_mm_h"`
}

// slotKind is the kind of one slot.
func slotKind(s RainSlot) string {
	switch {
	case s.MMH == nil:
		return RainKindUnknown
	case *s.MMH >= RainThreshold:
		return RainKindRain
	default:
		return RainKindDry
	}
}

// Outlook returns the outlook of a nowcast from now: the slots from the
// slot that holds now up to NowcastSlots slots after the slot the nowcast
// starts in (its fetch, or its first slot), known where the nowcast has
// them; a slot it lacks inside that window is unknown, also when the
// answer was cut short. A nil nowcast, or one that no longer covers now,
// gives NowcastSlots unknown slots.
func Outlook(n *Nowcast, now time.Time) RainOutlook {
	start := now.UTC().Truncate(SlotLen)
	end := start.Add(NowcastSlots * SlotLen)
	byAt := map[int64]RainSlot{}
	if n != nil && len(n.Slots) > 0 {
		base := n.FetchedAt
		if base.IsZero() {
			base = n.Slots[0].At
		}
		if e := base.UTC().Truncate(SlotLen).Add(NowcastSlots * SlotLen); e.After(start) && e.Before(end) {
			end = e
		}
		for _, s := range n.Slots {
			byAt[s.At.UTC().Truncate(SlotLen).Unix()] = s
		}
	}
	o := RainOutlook{Slots: make([]RainSlot, 0, NowcastSlots), Periods: []RainPeriod{}, Complete: true, Until: end}
	total, known := 0.0, false
	for at := start; at.Before(end); at = at.Add(SlotLen) {
		s, ok := byAt[at.Unix()]
		if !ok {
			s = RainSlot{}
		}
		s = NewRainSlot(at, s.MMH)
		o.Slots = append(o.Slots, s)
		if s.MMH == nil {
			o.Complete = false
		} else {
			total, known = total+*s.MM, true
			if o.MaxMMH == nil || *s.MMH > *o.MaxMMH {
				o.MaxMMH = fptr(*s.MMH)
			}
		}
		kind := slotKind(s)
		end := at.Add(SlotLen)
		if k := len(o.Periods); k > 0 && o.Periods[k-1].Kind == kind {
			p := &o.Periods[k-1]
			p.End = end
			if kind == RainKindRain {
				*p.MM += *s.MM
				if *s.MMH > *p.MaxMMH {
					*p.MaxMMH = *s.MMH
				}
			}
			continue
		}
		p := RainPeriod{Kind: kind, Start: at, End: end}
		if kind == RainKindRain {
			p.MM, p.MaxMMH = fptr(*s.MM), fptr(*s.MMH)
		}
		o.Periods = append(o.Periods, p)
	}
	if known {
		o.TotalMM = fptr(round3(total))
	}
	for i := range o.Periods {
		if p := &o.Periods[i]; p.MM != nil {
			*p.MM = round3(*p.MM)
		}
	}
	first := o.Periods[0]
	if first.Kind != RainKindUnknown {
		raining := first.Kind == RainKindRain
		o.RainNow = &raining
		if raining && len(o.Periods) > 1 && o.Periods[1].Kind == RainKindDry {
			o.RainUntil = tptr(first.End)
		}
	}
	for _, p := range o.Periods[1:] {
		if p.Kind == RainKindRain {
			o.NextRain = tptr(p.Start)
			break
		}
	}
	return o
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
