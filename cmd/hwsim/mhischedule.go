package main

import (
	"log"
	"time"
	_ "time/tzdata" // Europe/Amsterdam on machines without a zoneinfo database
)

// An opt-in daily schedule for the simulated MHI unit (-mhi-schedule), so
// the gateway's plugin history shows the unit running without anyone
// switching it. The schedule follows the room's clock (room.Clock, faster
// with -speed) in Europe/Amsterdam and is fixed: no randomness, so a week
// always looks the same. The unit is only switched at a schedule boundary:
// a write by the gateway in between stands until the next boundary.

// mhiMode is the receive half's mode bits (content[2] & 60), as the mhi
// plugin decodes them.
type mhiMode byte

const (
	mhiCool mhiMode = 8
	mhiHeat mhiMode = 16
)

// mhiPeriod is one run: on the given weekdays from..to (minutes after local
// midnight, to exclusive) in the given mode.
type mhiPeriod struct {
	days     []time.Weekday
	from, to int
	mode     mhiMode
}

func hm(h, m int) int { return h*60 + m }

var (
	weekdays = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}
	weekend  = []time.Weekday{time.Saturday, time.Sunday}

	// mhiSchedule: two heating runs on weekdays, a short heating run (40
	// minutes) and a cooling run on weekend days; 14 runs a week.
	mhiSchedule = []mhiPeriod{
		{days: weekdays, from: hm(6, 30), to: hm(8, 45), mode: mhiHeat},
		{days: weekdays, from: hm(17, 0), to: hm(22, 30), mode: mhiHeat},
		{days: weekend, from: hm(8, 0), to: hm(8, 40), mode: mhiHeat},
		{days: weekend, from: hm(13, 0), to: hm(16, 0), mode: mhiCool},
	}

	mhiScheduleZone = mustZone("Europe/Amsterdam")
)

// mhiScheduleTick is how often (clock time) the schedule is checked.
const mhiScheduleTick = time.Second

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		log.Fatal(err)
	}
	return loc
}

// mhiScheduleAt reports whether the schedule has the unit on at t, and in
// which mode.
func mhiScheduleAt(t time.Time) (on bool, mode mhiMode) {
	t = t.In(mhiScheduleZone)
	minute := t.Hour()*60 + t.Minute()
	for _, p := range mhiSchedule {
		for _, d := range p.days {
			if d == t.Weekday() && minute >= p.from && minute < p.to {
				return true, p.mode
			}
		}
	}
	return false, 0
}

// setScheduled switches the unit to the schedule's state; the mode is kept
// when it switches off.
func (u *mhiUnit) setScheduled(on bool, mode mhiMode) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.content[2] &^= 3
	if on {
		u.content[2] |= 1
		u.content[2] = u.content[2]&^60 | byte(mode)
	}
	u.toRoom()
	power, what := "uit", ""
	if on {
		power, what = "aan", " koelen"
		if mode == mhiHeat {
			what = " verwarmen"
		}
	}
	log.Printf("MHI      schema: %s%s", power, what)
}

// runSchedule applies the schedule now and then at every boundary, by the
// clock it is given (the room's). It never returns.
func (u *mhiUnit) runSchedule(clock func() time.Time) {
	on, mode := mhiScheduleAt(clock())
	u.setScheduled(on, mode)
	for range time.Tick(mhiScheduleTick) {
		nOn, nMode := mhiScheduleAt(clock())
		if nOn != on || nMode != mode {
			on, mode = nOn, nMode
			u.setScheduled(on, mode)
		}
	}
}
