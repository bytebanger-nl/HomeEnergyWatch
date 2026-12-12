package main

import (
	"testing"
	"time"
)

func TestMHIScheduleAt(t *testing.T) {
	at := func(s string) time.Time {
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, mhiScheduleZone)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	cases := []struct {
		when string
		on   bool
		mode mhiMode
	}{
		{"2026-12-14 06:29", false, 0}, // Monday
		{"2026-12-14 06:30", true, mhiHeat},
		{"2026-12-14 08:44", true, mhiHeat},
		{"2026-12-14 08:45", false, 0},
		{"2026-12-14 12:00", false, 0},
		{"2026-12-18 22:29", true, mhiHeat}, // Friday
		{"2026-12-18 22:30", false, 0},
		{"2026-12-19 06:30", false, 0}, // Saturday: no weekday runs
		{"2026-12-19 08:20", true, mhiHeat},
		{"2026-12-19 08:40", false, 0},
		{"2026-12-20 13:00", true, mhiCool}, // Sunday
		{"2026-12-20 15:59", true, mhiCool},
		{"2026-12-20 16:00", false, 0},
		{"2026-12-15 14:00", false, 0}, // Tuesday: no cooling
		// DST start (Sunday 29 March 2026, 02:00 -> 03:00) and end (Sunday 25 October)
		{"2026-03-29 08:10", true, mhiHeat},
		{"2026-03-29 13:30", true, mhiCool},
		{"2026-10-25 08:39", true, mhiHeat},
		{"2026-10-25 16:00", false, 0},
		{"2026-03-30 06:30", true, mhiHeat}, // Monday after the switch
	}
	for _, c := range cases {
		on, mode := mhiScheduleAt(at(c.when))
		if on != c.on || mode != c.mode {
			t.Errorf("%s: on %v mode %d, want on %v mode %d", c.when, on, mode, c.on, c.mode)
		}
	}
	// the zone is applied: 13:30 local on the DST day is 11:30 UTC
	if on, mode := mhiScheduleAt(time.Date(2026, 3, 29, 11, 30, 0, 0, time.UTC)); !on || mode != mhiCool {
		t.Errorf("UTC instant not converted: on %v mode %d", on, mode)
	}
}

func TestMHIScheduleRuns(t *testing.T) {
	// several runs a week, every mode, one under an hour
	modes := map[mhiMode]bool{}
	runs, short := 0, false
	for _, p := range mhiSchedule {
		runs += len(p.days)
		modes[p.mode] = true
		short = short || p.to-p.from < 60
	}
	if runs < 5 || !modes[mhiHeat] || !modes[mhiCool] || !short {
		t.Errorf("runs %d, modes %v, short run %v", runs, modes, short)
	}
}

func TestMHISetScheduled(t *testing.T) {
	u := newMHIUnit(newRoom(testRoom))
	u.setScheduled(true, mhiHeat)
	if !u.on() || !u.heating() {
		t.Fatalf("heat: on %v heating %v", u.on(), u.heating())
	}
	if _, ac := u.room.Heating(); !ac {
		t.Error("room not heated by the unit")
	}
	u.setScheduled(true, mhiCool)
	if !u.on() || u.heating() || mhiMode(u.content[2]&60) != mhiCool {
		t.Fatalf("cool: on %v mode bits %d", u.on(), u.content[2]&60)
	}
	u.setScheduled(false, 0)
	if u.on() || mhiMode(u.content[2]&60) != mhiCool {
		t.Fatalf("off: on %v mode bits %d (mode should be kept)", u.on(), u.content[2]&60)
	}
}
