package appliance

import (
	"math/rand/v2"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// ams is the zone of the fixtures (HWLOCAL_TZ of a Dutch gateway).
var ams = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		panic(err)
	}
	return loc
}()

// sim is a meter simulated per minute (W), from which quarter hours and
// minute rows are made; real meter data never goes into the repository.
type sim struct {
	from  time.Time
	watts []float64
}

func newSim(from, to time.Time, standbyW float64) *sim {
	s := &sim{from: from, watts: make([]float64, int(to.Sub(from)/time.Minute))}
	for i := range s.watts {
		s.watts[i] = standbyW
	}
	return s
}

// set puts w on the minutes [start, start+mins).
func (s *sim) set(start time.Time, mins int, w float64) {
	i0 := int(start.Sub(s.from) / time.Minute)
	for i := i0; i < i0+mins && i < len(s.watts); i++ {
		if i >= 0 {
			s.watts[i] = w
		}
	}
}

// wash is a washer programme: heating, then the drum.
func (s *sim) wash(start time.Time, heatMin int, heatW float64, drumMin int, drumW float64) {
	s.set(start, heatMin, heatW)
	s.set(start.Add(time.Duration(heatMin)*time.Minute), drumMin, drumW)
}

// soak is a soak pause of a wash: the drum turns 2 minutes at 40 W every 9
// minutes. Its quarter hours stay under the active threshold of a 1 W
// standby, but there is never a standstill of 10 minutes.
func (s *sim) soak(start time.Time, mins int) {
	for m := 0; m < mins; m++ {
		if m%9 < 2 {
			s.set(start.Add(time.Duration(m)*time.Minute), 1, 40)
		}
	}
}

// quarters are the complete quarter hours of the simulated meter.
func (s *sim) quarters(dev string) []store.Quarter {
	var out []store.Quarter
	per := int(QuarterStep / time.Minute)
	for i := 0; i+per <= len(s.watts); i += per {
		kwh := 0.0
		for _, w := range s.watts[i : i+per] {
			kwh += w / 60 / 1000
		}
		v := kwh
		out = append(out, store.Quarter{DeviceID: dev, Start: s.from.Add(time.Duration(i) * time.Minute).UTC(), ImportKWh: &v,
			Quality: history.QualityComplete, Coverage: 1, Source: store.SourceMeasured})
	}
	return out
}

// minutes are the minute rows of [from, to).
func (s *sim) minutes(dev string, from, to time.Time) []store.Minute {
	var out []store.Minute
	for t := from; t.Before(to); t = t.Add(time.Minute) {
		i := int(t.Sub(s.from) / time.Minute)
		if i < 0 || i >= len(s.watts) {
			continue
		}
		w := s.watts[i]
		out = append(out, store.Minute{DeviceID: dev, Minute: t.UTC(), Samples: 6, RateAvg: &w, Last: t.Add(50 * time.Second)})
	}
	return out
}

// minuteFunc is a DetectInput.Minutes of the simulated meter.
func (s *sim) minuteFunc() func(from, to time.Time) []store.Minute {
	return func(from, to time.Time) []store.Minute { return s.minutes("dev", from, to) }
}

// washerHabit simulates a washer used on Saturday morning and on some
// weekday evenings, with heating of 1-2 kW for 15-30 minutes and a drum of
// 40-60 W for 60-75 minutes (report §7), from from for days days. It
// returns the simulation and the true starts.
func washerHabit(seed uint64, from time.Time, days int) (*sim, []time.Time) {
	r := rand.New(rand.NewPCG(seed, seed^0x5eed))
	to := from.AddDate(0, 0, days)
	s := newSim(from, to, 1)
	var starts []time.Time
	for d := 0; d < days; d++ {
		day := from.AddDate(0, 0, d)
		var at time.Time
		switch wd := weekday(day); {
		case wd == 5:
			at = day.Add(9*time.Hour + time.Duration(r.IntN(4))*15*time.Minute)
		case wd < 5 && r.IntN(5) < 3:
			at = day.Add(19*time.Hour + time.Duration(r.IntN(5))*15*time.Minute)
		default:
			continue
		}
		heat := 15 + r.IntN(16)
		drum := 60 + r.IntN(16)
		s.wash(at, heat, 1000+float64(r.IntN(1000)), drum, 40+float64(r.IntN(21)))
		starts = append(starts, at)
	}
	return s, starts
}
