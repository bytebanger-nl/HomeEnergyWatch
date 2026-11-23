// Package compare sets the running period next to the same period of every
// earlier year, per calendar month: "Vergelijk" in Verbruik en Kosten and
// the comparison in the PDF report. The period runs from the start of the
// current contract (or ista settlement period, or 1 January without one)
// up to and including yesterday; each earlier year covers the same dates,
// so a month that is under way is compared up to the same day. The values
// come from the same queries as the rest of the app (see sources.go).
package compare

import (
	"context"
	"math"
	"time"
)

// MaxYears is the most years one comparison shows, the running one included.
const MaxYears = 20

// DayLayout is the date format of the result.
const DayLayout = "2006-01-02"

// Series is one quantity that is compared, e.g. gas or the total costs.
type Series struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit"` // kWh, m³, EUR or ista's unit
}

// Month is one column of the comparison: a calendar month, cut at the
// edges of the period. Partial is set when the period starts after its
// first day or ends before its last day.
type Month struct {
	Month   int  `json:"month"` // 1–12
	Year    int  `json:"year"`  // of the running period, to tell apart a month that occurs twice
	Partial bool `json:"partial"`
}

// Cell is one month of one year: a value per series (in the order of
// Result.Series; nil is unknown) and whether every quarter hour or day of
// it was measured and priced.
type Cell struct {
	From     string     `json:"from"`
	To       string     `json:"to"` // inclusive
	Values   []*float64 `json:"values"`
	Complete bool       `json:"complete"`
	// early: the month starts before the history does; its value (if any)
	// covers only part of it, so it is left out of changes and averages
	early bool
}

// Year is the period in one year.
type Year struct {
	Label string `json:"label"` // "2026", or "2025/26" when the period crosses 1 January
	From  string `json:"from"`
	To    string `json:"to"` // inclusive
	Cells []Cell `json:"cells"`
	// Total is the sum of the known months per series (nil when none is
	// known); Complete when every month is complete.
	Total    []*float64 `json:"total"`
	Complete bool       `json:"complete"`
}

// Result is a comparison. Years are newest first: the running period,
// then the year before it, and so on. Average is the mean of the complete
// months of the years before the previous one (nil with fewer than two
// such years); Change is per month and series the running year against the
// previous one in percent (nil when either is unknown or the previous is 0),
// ChangeTotal the same over the months known in both years.
type Result struct {
	From        string       `json:"from"`
	To          string       `json:"to"` // inclusive
	Series      []Series     `json:"series"`
	Months      []Month      `json:"months"`
	Years       []Year       `json:"years"`
	Average     *Year        `json:"average"`
	Change      [][]*float64 `json:"change"`
	ChangeTotal []*float64   `json:"change_total"`
	// Basis is where the period starts: "contract" (the running contract
	// year), "year" (1 January: no contract on yesterday) or "ista" (the
	// running settlement period).
	Basis string `json:"basis"`
	// Empty: the period has no days (heating that ista has not measured yet).
	Empty bool `json:"empty"`
}

// Spec is what to compare.
type Spec struct {
	// Start and End are the running period [Start, End): midnights in Loc.
	Start, End time.Time
	Loc        *time.Location
	// First is where the data starts: earlier years whose period ends
	// before it are left out, a month before it is unknown and a month
	// that starts before it is never complete.
	First  time.Time
	Series []Series
	Basis  string
}

// Fetch returns, for the months of one year (spans in time order, each
// within the year's period), a value per series and whether it is
// complete. A span may be empty (From == To); it gets nil values.
type Fetch func(ctx context.Context, spans []Span) ([]Values, error)

// Span is a period [From, To).
type Span struct{ From, To time.Time }

// Values is what Fetch returns for one span.
type Values struct {
	Values   []*float64
	Complete bool
}

// Run builds the comparison.
func Run(ctx context.Context, spec Spec, fetch Fetch) (*Result, error) {
	loc := spec.Loc
	if loc == nil {
		loc = time.Local
	}
	start, end := spec.Start.In(loc), spec.End.In(loc)
	res := &Result{From: start.Format(DayLayout), Series: spec.Series, Basis: spec.Basis}
	if !end.After(start) {
		res.To = res.From
		res.Empty = true
		res.Years, res.Months, res.Change, res.ChangeTotal = []Year{}, []Month{}, [][]*float64{}, []*float64{}
		return res, nil
	}
	res.To = end.AddDate(0, 0, -1).Format(DayLayout)
	first := monthStart(start)
	n := 0
	for m := first; m.Before(end); m = m.AddDate(0, 1, 0) {
		n++
	}
	for i := range n {
		ms := first.AddDate(0, i, 0)
		res.Months = append(res.Months, Month{Month: int(ms.Month()), Year: ms.Year(),
			Partial: (i == 0 && !start.Equal(ms)) || (i == n-1 && !end.Equal(ms.AddDate(0, 1, 0)))})
	}

	for k := 0; k < MaxYears; k++ {
		ys, ye := AddYears(start, -k), AddYears(end, -k)
		if k > 0 && !ye.After(spec.First) {
			break
		}
		spans := make([]Span, n)
		mfirst := AddYears(first, -k)
		for i := range n {
			ms, me := mfirst.AddDate(0, i, 0), mfirst.AddDate(0, i+1, 0)
			from, to := later(ms, ys), earlier(me, ye)
			if to.Before(from) {
				to = from
			}
			spans[i] = Span{from, to}
		}
		vals, err := fetch(ctx, spans)
		if err != nil {
			return nil, err
		}
		y := Year{Label: yearLabel(ys, ye.AddDate(0, 0, -1)), From: ys.Format(DayLayout),
			To: ye.AddDate(0, 0, -1).Format(DayLayout), Complete: true}
		for i, sp := range spans {
			c := Cell{From: sp.From.Format(DayLayout), To: sp.To.AddDate(0, 0, -1).Format(DayLayout),
				Values: make([]*float64, len(spec.Series))}
			c.early = sp.From.Before(spec.First)
			// before the history starts nothing is known: not even fixed
			// costs, which a calculator would still charge
			if sp.To.After(sp.From) && sp.To.After(spec.First) && i < len(vals) {
				copy(c.Values, vals[i].Values)
				c.Complete = vals[i].Complete && !c.early
			}
			if !sp.To.After(sp.From) {
				c.To = c.From
			}
			y.Complete = y.Complete && c.Complete
			y.Cells = append(y.Cells, c)
		}
		y.Total = sumCells(y.Cells, len(spec.Series))
		res.Years = append(res.Years, y)
	}
	res.Series, res.Years = dropEmpty(res.Series, res.Years)
	res.Average = average(res.Years, len(res.Series), n)
	res.Change, res.ChangeTotal = change(res.Years, len(res.Series), n)
	return res, nil
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// yearLabel names a period by its year, or by both years when it crosses
// 1 January ("2025/26").
func yearLabel(from, last time.Time) string {
	if from.Year() == last.Year() {
		return from.Format("2006")
	}
	return from.Format("2006") + "/" + last.Format("06")
}

func sumCells(cells []Cell, ns int) []*float64 {
	out := make([]*float64, ns)
	for s := range ns {
		sum, ok := 0.0, false
		for _, c := range cells {
			if c.Values[s] != nil {
				sum += *c.Values[s]
				ok = true
			}
		}
		if ok {
			out[s] = round(sum)
		}
	}
	return out
}

// dropEmpty leaves out the series without any value other than 0 (no gas,
// no export without solar panels) and the oldest years without any value.
func dropEmpty(series []Series, years []Year) ([]Series, []Year) {
	var keep []int
	for s := range series {
		used := false
		for _, y := range years {
			for _, c := range y.Cells {
				if v := c.Values[s]; v != nil && *v != 0 {
					used = true
				}
			}
		}
		if used {
			keep = append(keep, s)
		}
	}
	if len(keep) == 0 && len(series) > 0 {
		keep = []int{0} // keep one series, so an empty table still says what it is
	}
	pick := func(vs []*float64) []*float64 {
		out := make([]*float64, len(keep))
		for i, s := range keep {
			out[i] = vs[s]
		}
		return out
	}
	outS := make([]Series, len(keep))
	for i, s := range keep {
		outS[i] = series[s]
	}
	for yi := range years {
		for ci := range years[yi].Cells {
			years[yi].Cells[ci].Values = pick(years[yi].Cells[ci].Values)
		}
		years[yi].Total = pick(years[yi].Total)
	}
	// the oldest years without any value: no data there (yet)
	last := len(years)
	for last > 1 && !hasValue(years[last-1]) {
		last--
	}
	return outS, years[:last]
}

func hasValue(y Year) bool {
	for _, c := range y.Cells {
		for _, v := range c.Values {
			if v != nil {
				return true
			}
		}
	}
	return false
}

// average is the mean per month of the complete cells of years[2:], when
// there are at least two of them.
func average(years []Year, ns, n int) *Year {
	if len(years) < 4 { // one older year is that year itself, already shown
		return nil
	}
	older := years[2:]
	avg := &Year{Label: "Gemiddeld", From: older[len(older)-1].From, To: older[0].To, Complete: true}
	for i := range n {
		c := Cell{From: older[len(older)-1].Cells[i].From, To: older[0].Cells[i].To, Values: make([]*float64, ns), Complete: true}
		for s := range ns {
			sum, cnt := 0.0, 0
			for _, y := range older {
				if y.Cells[i].Complete && !y.Cells[i].early && y.Cells[i].Values[s] != nil {
					sum += *y.Cells[i].Values[s]
					cnt++
				}
			}
			if cnt > 0 {
				c.Values[s] = round(sum / float64(cnt))
			} else {
				c.Complete = false
			}
		}
		avg.Complete = avg.Complete && c.Complete
		avg.Cells = append(avg.Cells, c)
	}
	avg.Total = sumCells(avg.Cells, ns)
	return avg
}

// change is the running year against the previous one, in percent.
func change(years []Year, ns, n int) ([][]*float64, []*float64) {
	out := make([][]*float64, n)
	total := make([]*float64, ns)
	for i := range out {
		out[i] = make([]*float64, ns)
	}
	if len(years) < 2 {
		return out, total
	}
	cur, prev := years[0], years[1]
	// a month that starts before the history of either year is only part
	// of that month: no change
	comparable := func(i int) bool { return !cur.Cells[i].early && !prev.Cells[i].early }
	for i := range n {
		if !comparable(i) {
			continue
		}
		for s := range ns {
			out[i][s] = pct(cur.Cells[i].Values[s], prev.Cells[i].Values[s])
		}
	}
	for s := range ns {
		// over the months both years know, so a year whose history starts
		// later is not "lower"
		var a, b float64
		both := false
		for i := range n {
			if x, y := cur.Cells[i].Values[s], prev.Cells[i].Values[s]; x != nil && y != nil && comparable(i) {
				a += *x
				b += *y
				both = true
			}
		}
		if both {
			total[s] = pct(&a, &b)
		}
	}
	return out, total
}

func pct(cur, prev *float64) *float64 {
	if cur == nil || prev == nil || *prev == 0 {
		return nil
	}
	v := math.Round((*cur-*prev)/math.Abs(*prev)*1000) / 10
	return &v
}

func round(v float64) *float64 {
	r := math.Round(v*1e4) / 1e4
	return &r
}

// AddYears shifts a local midnight by k years; 29 February becomes
// 28 February in a year without it (time.AddDate would make it 1 March).
func AddYears(t time.Time, k int) time.Time {
	y := t.Year() + k
	d := t.Day()
	if last := time.Date(y, t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day(); d > last {
		d = last
	}
	return time.Date(y, t.Month(), d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

// Anniversary returns the last date on the day and month of anchor that
// is before end (midnights in the same location): the start of the
// running contract year. A contract that started less than a year ago
// starts its own period; on its very first day (nothing finished yet) the
// year before it is shown. Each anniversary is counted from anchor itself,
// so a contract from 29 February keeps that day in leap years.
func Anniversary(anchor, end time.Time) time.Time {
	k := end.Year() - anchor.Year() + 1
	for !AddYears(anchor, k).Before(end) {
		k--
	}
	return AddYears(anchor, k)
}
