package compare

import (
	"context"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

var ams = prices.Amsterdam

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, ams) }

func f(v float64) *float64 { return &v }

func TestAnniversary(t *testing.T) {
	end := day(2026, 11, 23)
	cases := []struct{ anchor, want time.Time }{
		{day(2026, 3, 15), day(2026, 3, 15)},   // started this year
		{day(2023, 3, 15), day(2026, 3, 15)},   // multi-year contract: the running contract year
		{day(2025, 12, 1), day(2025, 12, 1)},   // less than a year, crossing 1 January
		{day(2024, 11, 23), day(2025, 11, 23)}, // anniversary today: today is not finished yet
		{day(2026, 11, 22), day(2026, 11, 22)}, // started yesterday: one day
	}
	for _, c := range cases {
		if got := Anniversary(c.anchor, end); !got.Equal(c.want) {
			t.Errorf("Anniversary(%s) = %s, want %s", c.anchor.Format(DayLayout), got.Format(DayLayout), c.want.Format(DayLayout))
		}
	}
}

// TestRunMonths: months cut at the period's edges, the same dates in every
// earlier year, years before the data left out, change and average.
func TestRunMonths(t *testing.T) {
	var seen [][]Span
	fetch := func(_ context.Context, spans []Span) ([]Values, error) {
		seen = append(seen, spans)
		out := make([]Values, len(spans))
		for i, sp := range spans {
			days := sp.To.Sub(sp.From).Hours() / 24
			// year Y: Y-2020 units a day, so each year differs
			out[i] = Values{Values: []*float64{f(math.Round(days) * float64(sp.From.Year()-2020)), f(0)}, Complete: true}
		}
		return out, nil
	}
	spec := Spec{Start: day(2026, 9, 15), End: day(2026, 11, 23), Loc: ams, First: day(2022, 10, 1),
		Series: []Series{{"a", "A", "kWh"}, {"zero", "Nul", "kWh"}}}
	res, err := Run(context.Background(), spec, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "2026-09-15" || res.To != "2026-11-22" {
		t.Errorf("period %s – %s", res.From, res.To)
	}
	if len(res.Months) != 3 || !res.Months[0].Partial || res.Months[1].Partial || !res.Months[2].Partial {
		t.Fatalf("months %+v", res.Months)
	}
	// 2026, 2025, 2024, 2023, 2022 (its period ends after the data starts)
	if len(res.Years) != 5 || res.Years[4].Label != "2022" {
		t.Fatalf("years %d %+v", len(res.Years), res.Years)
	}
	if len(res.Series) != 1 || res.Series[0].Key != "a" {
		t.Errorf("a series of zeros is dropped: %+v", res.Series)
	}
	y25 := res.Years[1]
	if y25.Cells[0].From != "2025-09-15" || y25.Cells[0].To != "2025-09-30" || y25.Cells[2].To != "2025-11-22" {
		t.Errorf("2025 cells %+v", y25.Cells)
	}
	// September: 16 days; November: 22 days
	if got := *res.Years[0].Cells[0].Values[0]; got != 16*6 {
		t.Errorf("Sept 2026 = %v", got)
	}
	if got := *res.Years[0].Cells[2].Values[0]; got != 22*6 {
		t.Errorf("Nov 2026 = %v", got)
	}
	// 2022 starts before the data: September is not complete
	if res.Years[4].Cells[0].Complete || !res.Years[4].Cells[1].Complete {
		t.Errorf("2022 completeness %+v", res.Years[4].Cells)
	}
	// change 2026 against 2025: 6 against 5 a day = +20 %
	if c := res.Change[1][0]; c == nil || *c != 20 {
		t.Errorf("change %v", c)
	}
	if c := res.ChangeTotal[0]; c == nil || *c != 20 {
		t.Errorf("change total %v", c)
	}
	// average of 2024 and 2023 (complete October only for 2022, left out in Sept)
	if res.Average == nil {
		t.Fatal("no average")
	}
	if got := *res.Average.Cells[1].Values[0]; got != 31*float64(4+3+2)/3 {
		t.Errorf("average Oct = %v", got)
	}
	if got := *res.Average.Cells[0].Values[0]; got != 16*float64(4+3)/2 {
		t.Errorf("average Sept = %v (the incomplete 2022 left out)", got)
	}
}

func TestRunNoHistory(t *testing.T) {
	fetch := func(_ context.Context, spans []Span) ([]Values, error) { return make([]Values, len(spans)), nil }
	res, err := Run(context.Background(), Spec{Start: day(2026, 1, 1), End: day(2026, 3, 1), Loc: ams, First: day(2026, 3, 1),
		Series: []Series{{"a", "A", "kWh"}}}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Years) != 1 || res.Average != nil || len(res.Change) != 2 || res.Change[0][0] != nil {
		t.Errorf("%+v", res)
	}
	if res.Years[0].Cells[0].Values[0] != nil || res.Years[0].Complete {
		t.Errorf("no data is unknown, not zero: %+v", res.Years[0])
	}
}

// TestMeters runs usage and costs of a P1 meter on a real store.
func TestMeters(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cs := &costs.Contracts{Store: st}
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, ams)
	calc := &costs.Calculator{Store: st, Contracts: cs, Loc: ams, Now: func() time.Time { return now }}
	for _, c := range []costs.Contract{
		{Name: "Oud", Start: "2024-01-01", End: "2026-02-14", Type: costs.TypeFixed, Electricity: costs.Electricity{RateCt: 20}},
		{Name: "Nieuw", Start: "2026-02-15", Type: costs.TypeFixed, Electricity: costs.Electricity{RateCt: 30}},
	} {
		if _, err := cs.Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	// every quarter of 15 Feb – 3 Mar in 2025 and 2026: 0.1 kWh; 2024 only from 1 March
	var qs []store.Quarter
	for _, y := range []int{2024, 2025, 2026} {
		from := day(y, 2, 15)
		if y == 2024 {
			from = day(y, 3, 1)
		}
		for t := from; t.Before(day(y, 3, 4)); t = t.Add(15 * time.Minute) {
			qs = append(qs, store.Quarter{DeviceID: "p1", Start: t, ImportKWh: f(0.1), GasM3: f(0.01), Quality: "complete", Coverage: 1})
		}
	}
	if err := st.SaveQuarters(ctx, qs); err != nil {
		t.Fatal(err)
	}
	rec := history.NewRecorder(st, slog.New(slog.NewTextHandler(io.Discard, nil)), history.Config{Location: ams})
	m := &Service{Recorder: rec, Energy: calc, Loc: ams}

	res, err := m.Meter(ctx, "p1", homewizard.KindP1, ViewUsage, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "2026-02-15" || res.To != "2026-03-03" {
		t.Fatalf("period %s – %s", res.From, res.To)
	}
	if len(res.Years) != 3 {
		t.Fatalf("years %+v", res.Years)
	}
	keys := []string{}
	for _, s := range res.Series {
		keys = append(keys, s.Key)
	}
	if len(keys) != 2 || keys[0] != "import_kwh" || keys[1] != "gas_m3" {
		t.Errorf("series %v (no export: left out)", keys)
	}
	feb26 := res.Years[0].Cells[0]
	if !feb26.Complete || math.Abs(*feb26.Values[0]-14*96*0.1) > 1e-6 {
		t.Errorf("Feb 2026 %+v", feb26)
	}
	if c := res.Years[2].Cells[0]; c.Complete || c.Values[0] != nil {
		t.Errorf("Feb 2024 has no data: %+v", c)
	}
	if c := res.Years[2].Cells[1]; !c.Complete || math.Abs(*c.Values[0]-3*96*0.1) > 1e-6 {
		t.Errorf("Mar 2024 %+v", c)
	}

	res, err = m.Meter(ctx, "p1", homewizard.KindP1, ViewCosts, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Series[0].Key != "total_eur" {
		t.Fatalf("series %+v", res.Series)
	}
	// the same usage at 30 ct now and 20 ct a year earlier: +50 %
	if c := res.Change[0][0]; c == nil || math.Abs(*c-50) > 0.1 {
		t.Errorf("change Feb %v", c)
	}
	if got := *res.Years[0].Cells[1].Values[0]; math.Abs(got-3*96*0.1*0.30) > 1e-6 {
		t.Errorf("Mar 2026 costs %v", got)
	}
}

// TestTotalsPartialHistory: the total sums the known months; the change of
// the totals only counts the months both years know.
func TestTotalsPartialHistory(t *testing.T) {
	fetch := func(_ context.Context, spans []Span) ([]Values, error) {
		out := make([]Values, len(spans))
		for i, sp := range spans {
			if sp.From.Year() == 2026 && sp.From.Month() < 3 {
				continue // the history of this year starts in March
			}
			out[i] = Values{Values: []*float64{f(10)}, Complete: true}
		}
		return out, nil
	}
	res, err := Run(context.Background(), Spec{Start: day(2026, 1, 1), End: day(2026, 5, 1), Loc: ams, First: day(2020, 1, 1),
		Series: []Series{{"a", "A", "kWh"}}}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if tot := res.Years[0].Total[0]; tot == nil || *tot != 20 || res.Years[0].Complete {
		t.Errorf("2026 total %v complete %v", tot, res.Years[0].Complete)
	}
	if c := res.ChangeTotal[0]; c == nil || *c != 0 {
		t.Errorf("change total %v, want 0 over March and April", c)
	}
}

func TestAddYearsAndLeapDay(t *testing.T) {
	if got := AddYears(day(2028, 2, 29), -1); !got.Equal(day(2027, 2, 28)) {
		t.Errorf("AddYears = %s", got.Format(DayLayout))
	}
	// a contract from 29 February keeps that day in leap years
	if got := Anniversary(day(2024, 2, 29), day(2028, 3, 10)); !got.Equal(day(2028, 2, 29)) {
		t.Errorf("Anniversary = %s", got.Format(DayLayout))
	}
	if got := Anniversary(day(2024, 2, 29), day(2027, 3, 10)); !got.Equal(day(2027, 2, 28)) {
		t.Errorf("Anniversary 2027 = %s", got.Format(DayLayout))
	}
	// a period that starts on 29 February: the year before starts on 28 February
	fetch := func(_ context.Context, spans []Span) ([]Values, error) {
		out := make([]Values, len(spans))
		for i := range spans {
			out[i] = Values{Values: []*float64{f(1)}, Complete: true}
		}
		return out, nil
	}
	res, err := Run(context.Background(), Spec{Start: day(2028, 2, 29), End: day(2028, 3, 10), Loc: ams, First: day(2020, 1, 1),
		Series: []Series{{"a", "A", "kWh"}}}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Years[1].Cells[0]; c.From != "2027-02-28" || c.Values[0] == nil {
		t.Errorf("February 2027 %+v", c)
	}
}

// TestCostsBeforeHistory: months before the history starts are unknown,
// not their fixed costs, and stay out of the change.
func TestCostsBeforeHistory(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cs := &costs.Contracts{Store: st}
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, ams)
	calc := &costs.Calculator{Store: st, Contracts: cs, Loc: ams, Now: func() time.Time { return now }}
	if _, err := cs.Save(ctx, costs.Contract{Name: "Vast", Start: "2024-01-01", Type: costs.TypeFixed,
		Electricity: costs.Electricity{RateCt: 20}, Monthly: []costs.MonthlyCost{{Name: "Vast", EUR: 30}}}); err != nil {
		t.Fatal(err)
	}
	var qs []store.Quarter
	for _, y := range []int{2025, 2026} {
		from := day(y, 3, 1) // the history starts on 1 March 2025; 2026 from March too, same usage
		for t := from; t.Before(day(y, 5, 4)); t = t.Add(15 * time.Minute) {
			qs = append(qs, store.Quarter{DeviceID: "p1", Start: t, ImportKWh: f(0.1), Quality: "complete", Coverage: 1})
		}
	}
	if err := st.SaveQuarters(ctx, qs); err != nil {
		t.Fatal(err)
	}
	rec := history.NewRecorder(st, slog.New(slog.NewTextHandler(io.Discard, nil)), history.Config{Location: ams})
	m := &Service{Recorder: rec, Energy: calc, Loc: ams}
	res, err := m.Meter(ctx, "p1", homewizard.KindP1, ViewCosts, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Basis != "contract" || res.From != "2026-01-01" {
		t.Fatalf("basis %s from %s", res.Basis, res.From)
	}
	for _, i := range []int{0, 1} {
		if v := res.Years[1].Cells[i].Values[0]; v != nil {
			t.Errorf("month %d of 2025 before the history: %v, want unknown", i+1, *v)
		}
	}
	// January and February 2026 have fixed costs only, but 2025 is unknown
	// there: no change; March and April are the same
	if res.Change[0][0] != nil || res.Change[1][0] != nil {
		t.Errorf("change before the history %v %v", res.Change[0][0], res.Change[1][0])
	}
	if c := res.ChangeTotal[0]; c == nil || math.Abs(*c) > 0.1 {
		t.Errorf("change total %v, want 0", c)
	}
}
