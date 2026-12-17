package prices

import (
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// HourAverage returns the time-weighted average price of the clock hour that
// contains t (hours start on the whole UTC hour, which is a whole local hour
// in every zone with an offset of whole hours). It is only known when the
// prices cover the whole hour, so a supplier's hourly price is never guessed.
func HourAverage(ps []store.MarketPrice, t time.Time) (float64, bool) {
	from := t.Truncate(time.Hour)
	to := from.Add(time.Hour)
	i := sort.Search(len(ps), func(i int) bool { return ps[i].Start.After(from) }) - 1
	if i < 0 {
		i = 0
	}
	var sum float64
	var covered time.Duration
	for ; i < len(ps) && ps[i].Start.Before(to); i++ {
		s, e := ps[i].Start, ps[i].Start.Add(ps[i].Duration)
		if s.Before(from) {
			s = from
		}
		if e.After(to) {
			e = to
		}
		if !e.After(s) {
			continue
		}
		d := e.Sub(s)
		sum += ps[i].Value * float64(d)
		covered += d
	}
	if covered < time.Hour {
		return 0, false
	}
	return sum / float64(covered), true
}
