package thermal

import (
	"math"
	"sort"
)

func abs(v float64) float64 { return math.Abs(v) }
func ln(v float64) float64  { return math.Log(v) }

// wv is a value with its weight.
type wv struct{ v, w float64 }

// Stat is the distribution of a learned value: median, p10/p25/p75/p90 and
// the number of observations.
type Stat struct {
	Med float64 `json:"med"`
	P10 float64 `json:"p10"`
	P25 float64 `json:"p25"`
	P75 float64 `json:"p75"`
	P90 float64 `json:"p90"`
	N   int     `json:"n"`
}

// IQR is p75 - p25.
func (s Stat) IQR() float64 { return s.P75 - s.P25 }

// spreadRatio is IQR / |median| (+Inf for a median of 0).
func (s Stat) spreadRatio() float64 {
	if s.Med == 0 {
		return math.Inf(1)
	}
	return s.IQR() / math.Abs(s.Med)
}

// stat computes the weighted distribution of vs; nil when empty.
func stat(vs []wv) *Stat {
	if len(vs) == 0 {
		return nil
	}
	s := append([]wv(nil), vs...)
	sort.Slice(s, func(i, j int) bool { return s[i].v < s[j].v })
	total := 0.0
	for _, x := range s {
		total += x.w
	}
	q := func(p float64) float64 {
		if total <= 0 {
			return s[len(s)/2].v
		}
		// the weighted quantile with midpoint interpolation
		cum := 0.0
		prevPos, prevV := 0.0, s[0].v
		for i, x := range s {
			pos := (cum + x.w/2) / total
			if pos >= p {
				if i == 0 {
					return x.v
				}
				f := (p - prevPos) / (pos - prevPos)
				return prevV + f*(x.v-prevV)
			}
			cum += x.w
			prevPos, prevV = pos, x.v
		}
		return s[len(s)-1].v
	}
	return &Stat{Med: round(q(0.5), 4), P10: round(q(0.1), 4), P25: round(q(0.25), 4), P75: round(q(0.75), 4), P90: round(q(0.9), 4), N: len(s)}
}

// equal weights every value 1.
func equal(vs []float64) []wv {
	out := make([]wv, len(vs))
	for i, v := range vs {
		out[i] = wv{v, 1}
	}
	return out
}

// median of plain values (0 for none).
func median(vs []float64) float64 {
	if s := stat(equal(vs)); s != nil {
		return s.Med
	}
	return 0
}

// quantile of plain values (0 for none).
func quantile(vs []float64, p float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	s := append([]float64(nil), vs...)
	sort.Float64s(s)
	i := int(math.Ceil(p*float64(len(s)))) - 1
	return s[max(0, min(len(s)-1, i))]
}
