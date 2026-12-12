package advice

import (
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
)

// effective is an appliance of 1 kWh per run with the duration quantiles
// p10, p50 and p90 (minutes), no pattern and no shape.
func effective(p10, p50, p90 float64) appliance.Effective {
	e := appliance.Effective{
		Energy:   appliance.Value{P10: 1, P50: 1, P90: 1, Known: true},
		Duration: appliance.Value{P10: p10, P50: p50, P90: p90, Known: true},
	}
	for i := range e.UsualStarts {
		e.UsualStarts[i] = noUsual
	}
	return e
}

// descending is n quarter-hour market prices that fall by one step per
// quarter hour: the latest run that fits is the cheapest.
func descending(n int) []float64 {
	const top, step = 400.0, 10.0
	out := make([]float64, n)
	for i := range out {
		out[i] = top - step*float64(i)
	}
	return out
}

// R3: a run length is rounded up to whole quarter hours, at least one, and
// float noise does not add a quarter hour.
func TestRunQuartersRoundUp(t *testing.T) {
	for _, c := range []struct {
		minutes float64
		want    int
	}{
		{0.5, 1}, {1, 1}, {15, 1}, {16, 2}, {50, 4}, {60, 4}, {60.0000001, 4}, {61, 5}, {1440, 96},
	} {
		if got := jobOf(effective(c.minutes, c.minutes, c.minutes), DefaultMinSaving).Quarters; got != [3]int{c.want, c.want, c.want} {
			t.Errorf("%v min: %v quarters, want %d", c.minutes, got, c.want)
		}
	}
	if got := jobOf(effective(15, 50, 61), DefaultMinSaving).Quarters; got != [3]int{1, 4, 5} {
		t.Errorf("quantiles 15/50/61: %v, want [1 4 5]", got)
	}
	if got := JobOf(Profile{Name: "J", DurationMin: 50, EnergyKWh: 1}).Quarters; got != [3]int{4, 4, 4} {
		t.Errorf("manual profile of 50 min: %v, want 4 quarters", got)
	}
}

// R3: feasibility uses the rounded-up p90 length against the deadline, the
// quiet hours, the windows, the maximum delay and the known prices, also on
// a day crossing midnight and on the DST days (92 and 100 quarter hours).
// The prices fall over time, so the best run is the latest one that fits.
func TestRunLengthBoundaries(t *testing.T) {
	june := day(2027, 6, 10)
	from := june.Add(-2 * time.Hour) // 22:00 the evening before
	const known, unknownTail = 20, 4
	values := append(descending(known), make([]float64, unknownTail)...)
	for i := known; i < len(values); i++ {
		values[i] = unknown // prices known until 03:00
	}
	set := world(t, from, values...)
	hour := time.Hour
	delay := hour
	for _, c := range []struct {
		name          string
		p10, p50, p90 float64
		tweak         func(*Job)
		day           time.Time
		want          time.Duration // best start after the day's 00:00
	}{
		{"50 min ends exactly at the deadline", 50, 50, 50, func(j *Job) { j.Deadline = "02:00" }, june, hour},
		{"61 min needs five quarter hours", 61, 61, 61, func(j *Job) { j.Deadline = "02:00" }, june, 45 * time.Minute},
		{"15 min is one quarter hour", 15, 15, 15, func(j *Job) { j.Deadline = "02:00" }, june, 105 * time.Minute},
		{"1 min is one quarter hour", 1, 1, 1, func(j *Job) { j.Deadline = "02:00" }, june, 105 * time.Minute},
		{"p90 above p50 decides", 30, 45, 61, func(j *Job) { j.Deadline = "02:00" }, june, 45 * time.Minute},
		{"run may not reach into the quiet hours", 50, 50, 50, func(j *Job) { j.QuietFrom, j.QuietUntil = "02:00", "06:00" }, june, hour},
		{"run stays inside its window", 50, 50, 50, func(j *Job) {
			j.Windows = []appliance.ClockWindow{{From: "00:00", Until: "02:00"}}
		}, june, hour},
		{"deadline 00:00 is the end of the day", 50, 50, 50, func(j *Job) { j.Deadline = "00:00" }, from.Add(-22 * time.Hour), 23 * hour},
		{"maximum delay after the reference", 50, 50, 50, func(j *Job) { j.MaxDelay = &delay }, june, hour},
		{"no run ends past the known prices", 50, 50, 50, func(*Job) {}, june, 2 * hour},
	} {
		j := jobOf(effective(c.p10, c.p50, c.p90), DefaultMinSaving)
		c.tweak(&j)
		got := Plan(j, set, []time.Time{c.day}, from, ams).Days[0]
		if got.Best == nil || !got.Best.Start.Equal(c.day.Add(c.want)) {
			t.Errorf("%s: best %+v, want a start at %v", c.name, got.Best, c.day.Add(c.want).In(ams).Format("15:04"))
		}
	}

	// DST: the length is real time over the quarter hours of the day
	for _, c := range []struct {
		name     string
		day      time.Time
		deadline string
		want     time.Duration // real time after 00:00
	}{
		{"spring (92 quarter hours)", day(2027, 3, 28), "04:00", 2 * hour},   // 03:00 CEST, ends 04:00
		{"autumn (100 quarter hours)", day(2027, 10, 31), "03:00", 3 * hour}, // the second 02:00, ends 03:00 CET
	} {
		set := world(t, c.day, descending(6*int(hour/costs.SlotStep))...)
		j := jobOf(effective(50, 50, 50), DefaultMinSaving)
		j.Deadline = c.deadline
		got := Plan(j, set, []time.Time{c.day}, c.day, ams).Days[0]
		if got.Best == nil || !got.Best.Start.Equal(c.day.Add(c.want)) || got.Best.End.After(dayDeadline(c.day, c.deadline, ams)) {
			t.Errorf("%s: best %+v, want a start %v after midnight", c.name, got.Best, c.want)
		}
	}
}
