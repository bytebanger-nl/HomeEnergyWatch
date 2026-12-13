package thermal

import (
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Block is the resolution of the room temperature: the mean of the samples
// in 5 minutes (the grid of the research, §2.1).
const Block = 5 * time.Minute

// minGap: two known blocks further apart than this (or 3 × their usual
// spacing, when that is more) have a gap between them: unknown, never
// interpolated.
const minGap = 15 * time.Minute

// outdoorGap: two hourly outdoor values further apart than this have a gap.
const outdoorGap = 3 * time.Hour

// Point is one value of a series at At.
type Point struct {
	At time.Time `json:"at"`
	V  float64   `json:"v"`
	// Class is the sensor class of a room temperature (SensorRoom, ...);
	// Origin the origin of an outdoor value (measured, model).
	Class string `json:"class,omitempty"`
	// End is when a room temperature block that was cut off by the end of
	// a read ends (its last reading); zero: the whole block.
	End time.Time `json:"-"`
}

// end is when the block of a room temperature ends.
func (p Point) end() time.Time {
	if !p.End.IsZero() {
		return p.End
	}
	return p.At.Add(Block / 2)
}

// series is a sorted list of points with the rule when two of them may be
// interpolated: a value is known within near of a point, or between two
// points at most gap apart (linear).
type series struct {
	pts  []Point
	near time.Duration
	gap  time.Duration
}

// tempSeries makes the room temperature series of block means (At: the
// middle of the block).
func tempSeries(pts []Point) series {
	sort.Slice(pts, func(i, j int) bool { return pts[i].At.Before(pts[j].At) })
	gap := minGap
	if len(pts) > 2 {
		d := make([]time.Duration, 0, len(pts)-1)
		for i := 1; i < len(pts); i++ {
			d = append(d, pts[i].At.Sub(pts[i-1].At))
		}
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		if g := 3 * d[len(d)/2]; g > gap {
			gap = g
		}
	}
	return series{pts: pts, near: Block / 2, gap: gap}
}

// outdoorSeries makes the hourly outdoor temperature series of the stored
// hours (the temperature is the value at the end of the hour).
func outdoorSeries(obs []weather.Obs) series {
	pts := make([]Point, 0, len(obs))
	for _, o := range obs {
		if o.TempC != nil {
			pts = append(pts, Point{At: o.At, V: *o.TempC, Class: o.Origin})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].At.Before(pts[j].At) })
	return series{pts: pts, near: time.Minute, gap: outdoorGap}
}

// at returns the value at t (false: unknown) and the class of the nearest
// point.
func (s series) at(t time.Time) (float64, string, bool) {
	i := sort.Search(len(s.pts), func(i int) bool { return s.pts[i].At.After(t) })
	var prev, next *Point
	if i > 0 {
		prev = &s.pts[i-1]
	}
	if i < len(s.pts) {
		next = &s.pts[i]
	}
	switch {
	case prev != nil && t.Sub(prev.At) <= s.near:
		return prev.V, prev.Class, true
	case next != nil && next.At.Sub(t) <= s.near:
		return next.V, next.Class, true
	case prev != nil && next != nil && next.At.Sub(prev.At) <= s.gap:
		f := float64(t.Sub(prev.At)) / float64(next.At.Sub(prev.At))
		cls := prev.Class
		if f > 0.5 {
			cls = next.Class
		}
		return prev.V + f*(next.V-prev.V), cls, true
	}
	return 0, "", false
}

// value is at without the class.
func (s series) value(t time.Time) (float64, bool) {
	v, _, ok := s.at(t)
	return v, ok
}

// mean3 is the mean of the blocks before, at and after t: the start and end
// temperature of an episode (§4.1). false when one of them is unknown.
func (s series) mean3(t time.Time) (float64, bool) {
	sum := 0.0
	for _, d := range []time.Duration{-Block, 0, Block} {
		v, ok := s.value(t.Add(d))
		if !ok {
			return 0, false
		}
		sum += v
	}
	return sum / 3, true
}

// known reports whether every step of [a, b] is known.
func (s series) known(a, b time.Time, step time.Duration) bool {
	for t := a; !t.After(b); t = t.Add(step) {
		if _, ok := s.value(t); !ok {
			return false
		}
	}
	return true
}

// mean is the mean of the values at every step of [a, b]; false when one
// is unknown. model: one of them was a model value (outdoor).
func (s series) mean(a, b time.Time, step time.Duration) (v float64, model bool, ok bool) {
	n := 0
	for t := a; !t.After(b); t = t.Add(step) {
		x, cls, ok := s.at(t)
		if !ok {
			return 0, false, false
		}
		v += x
		model = model || cls == weather.OriginModel
		n++
	}
	if n == 0 {
		return 0, false, false
	}
	return v / float64(n), model, true
}

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

func fptr(v float64) *float64 { return &v }

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
