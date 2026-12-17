package prices

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func TestRuneFlowSchema(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	const data = `{"type":"forecast","provider":"wholesale","zone":"NL","unit":"kWh","currency":"EUR","generated_at":"2026-01-01T11:00:00Z","model_version":"v","rates":[
 {"start":"2026-01-01T13:00:00Z","end":"2026-01-01T14:00:00Z","is_actual":true,"value":1},
 {"start":"2026-01-01T14:00:00Z","end":"2026-01-01T15:00:00Z","is_actual":false,"value":null},
 {"start":"2026-01-01T15:00:00Z","end":"2026-01-01T16:00:00Z","value":2},
 {"start":"2026-01-01T16:00:00Z","end":"2026-01-01T17:00:00Z","is_actual":false,"value":-0.1}]}`
	r, err := parseTariff([]byte(data), now)
	if err != nil || len(r.Confirmed) != 1 || len(r.Hours) != 1 || r.Hours[0].Value != -.1 || !r.Fresh(now) || r.Fresh(now.Add(5*time.Hour)) {
		t.Fatalf("%+v %v", r, err)
	}
	for a, b := range map[string]string{"NL": "DE", "kWh": "MWh", "wholesale": "retail", "17:00": "16:15", "2026-01-01T11": "2027-01-01T11"} {
		if _, err := parseTariff([]byte(strings.ReplaceAll(data, a, b)), now); err == nil {
			t.Fatal(a)
		}
	}
	const csv = "start,end,price_eur_kwh,is_actual,prediction_eur_kwh,lower_eur_kwh,upper_eur_kwh\n2026-01-01T16:00:00Z,2026-01-01T17:00:00Z,-0.1,false,,-0.2,0.01"
	r.bounds(strings.NewReader(strings.ReplaceAll(csv, "-0.1", "0.1")))
	if r.Hours[0].Band != nil {
		t.Fatal("mismatched estimate")
	}
	r.bounds(strings.NewReader(csv))
	if r.Hours[0].Band == nil || *r.Hours[0].Band != [2]float64{-.2, .01} {
		t.Fatal("missing band")
	}
}

func TestRuneFlowArchiveAndDST(t *testing.T) {
	for _, tc := range []struct {
		month  time.Month
		day, n int
	}{{3, 29, 23}, {10, 25, 25}} {
		ctx := context.Background()
		st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		start := time.Date(2026, tc.month, tc.day, 0, 0, 0, 0, Amsterdam)
		gen := start.Add(-14 * time.Hour)
		r := Release{Confirmed: []int64{}, Generated: gen, Fetched: gen.Add(time.Minute), Model: "1"}
		for i := range tc.n {
			r.Hours = append(r.Hours, ForecastHour{Start: start.Add(time.Duration(i) * time.Hour), Value: .10})
		}
		save := func() {
			b, _ := json.Marshal(r)
			if err := st.SaveRuneFlow(ctx, r.Generated, r.Fetched, gen.Format("2006-01-02"), b); err != nil {
				t.Fatal(err)
			}
		}
		save()
		r.Hours[0].Value = 2
		save() // same issue must not change
		r.Generated = gen.Add(time.Hour)
		r.Fetched = r.Generated.Add(time.Minute)
		r.Model = "2"
		save()
		var actual []store.MarketPrice
		for i, v := range []float64{100, 100, 100, 180, 90, 90, 90} {
			actual = append(actual, store.MarketPrice{Start: start.Add(time.Duration(i) * 15 * time.Minute), Duration: 15 * time.Minute, Value: v})
		}
		if err := st.SavePrices(ctx, Market, actual); err != nil {
			t.Fatal(err)
		}
		s := RuneFlow{Store: st}
		out, err := s.load(ctx, start.AddDate(0, 0, 1))
		q := out.Quality[0]
		if err != nil || out.Release.Model != "2" || q.Count != 1 || q.Expected != tc.n || math.Abs(q.Bias+.02) > 1e-8 || math.Abs(q.MAE-.02) > 1e-8 || out.Quality[1].MissingForecast != 24 || q.MissingReference != tc.n-1 {
			t.Fatalf("%v %+v", err, out)
		}
	}
}

func TestRuneFlowLive(t *testing.T) {
	if os.Getenv("HEW_TEST_RUNEFLOW") != "1" {
		t.Skip("opt in to live RuneFlow requests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	st, err := store.Open(filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := RuneFlow{Store: st}
	now := time.Now()
	if err := s.update(ctx, now, nil); err != nil {
		t.Fatal(err)
	}
	o, err := s.load(ctx, time.Now())
	if err != nil || !o.Release.Fresh(now) {
		t.Fatalf("unavailable %v", err)
	}
	r := o.Release
	for i, q := range o.Quality {
		t.Logf("D+%d %+v", i+1, q)
		sameDay := o.Release.Generated.In(Amsterdam).YearDay() == o.Release.Fetched.In(Amsterdam).YearDay()
		if q.Count != 0 || (sameDay && q.Expected+q.Excluded < 23) || q.Expected != q.Pending+q.MissingForecast {
			t.Fatal(q)
		}
	}
	bands := 0
	for _, h := range r.Hours {
		if h.Band != nil {
			bands++
		}
	}
	t.Logf("NL EUR/kWh generated %v model %s, %d forecast hours (%d bands), first %v last %v in %v", r.Generated, r.Model, len(r.Hours), bands, r.Hours[0].Start, r.Hours[len(r.Hours)-1].Start, time.Since(now))
	cancel()
	if s.update(ctx, now, r) == nil {
		t.Fatal("cancelled request succeeded")
	}
	cached, err := s.load(t.Context(), now)
	if err != nil || !cached.Release.Generated.Equal(r.Generated) {
		t.Fatal("lost cache after failure")
	}
}

type tariffTransport func(*http.Request) (*http.Response, error)

func (f tariffTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRuneFlowRefresh(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "refresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC().Truncate(time.Minute)
	first := now.Add(-12*time.Hour - 2*time.Minute)
	gen := first
	down := false
	start := now.Truncate(time.Hour).Add(24 * time.Hour)
	if err := st.SavePrices(t.Context(), Market, []store.MarketPrice{{Start: start, Duration: 15 * time.Minute, Value: 120}}); err != nil {
		t.Fatal(err)
	}
	s := RuneFlow{Store: st, HTTP: &http.Client{Transport: tariffTransport(func(req *http.Request) (*http.Response, error) {
		status := 200
		if down || strings.HasSuffix(req.URL.Path, "csv") {
			status = 503
		}
		b, _ := json.Marshal(map[string]any{"type": "forecast", "provider": "wholesale", "zone": "NL", "unit": "kWh", "currency": "EUR", "generated_at": gen, "model_version": "v", "rates": []any{map[string]any{"start": start, "end": start.Add(time.Hour), "is_actual": false, "value": .12}}})
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})}}
	poll := func(want bool) *Release {
		t.Helper()
		ok := s.check(t.Context(), now, s.Snapshot())
		o := s.Snapshot()
		if ok != want || o.Failed == want || o.Checked == nil || o.Release == nil {
			t.Fatalf("%+v", o)
		}
		return o.Release
	}
	r := poll(true)
	if !r.Fresh(now) || len(r.Confirmed) != 1 || r.Confirmed[0] != start.Unix() {
		t.Fatal(r)
	}
	if again := poll(true); !again.Fetched.Equal(r.Fetched) || !again.Expires().Equal(first.Add(16*time.Hour)) {
		t.Fatal(again)
	}
	down = true
	cached := poll(false)
	if !cached.Fresh(first.Add(16*time.Hour-time.Second)) || cached.Fresh(first.Add(16*time.Hour)) {
		t.Fatal("expiry")
	}
	down = false
	gen = now
	if next := poll(true); !next.Generated.Equal(now) || !next.Fresh(first.Add(16*time.Hour)) {
		t.Fatal(next)
	}
	gen = first
	if !poll(false).Generated.Equal(now) {
		t.Fatal("rollback")
	}
}

func TestRuneFlowPublication(t *testing.T) {
	noon := time.Date(2026, 6, 9, 12, 0, 0, 0, Amsterdam)
	start := noon.Add(12 * time.Hour)
	r := Release{Generated: noon.Add(-4 * time.Hour), Confirmed: []int64{start.Unix()}}
	for i := range 7 {
		for h := range 3 {
			r.Hours = append(r.Hours, ForecastHour{Start: start.AddDate(0, 0, i).Add(time.Duration(h) * time.Hour), Value: .10})
		}
	}
	actual := []store.MarketPrice{{Start: start, Duration: time.Hour, Value: 999}, {Start: start.Add(time.Hour), Duration: time.Hour, Value: 80}}
	measure := func(at time.Time) Outlook {
		var o Outlook
		r.Fetched = at
		o.measure(&r, actual, start.AddDate(0, 0, 1))
		return o
	}
	o := measure(noon.Add(-time.Second))
	if q := o.Quality[0]; q.Count != 1 || q.Excluded != 1 || q.Expected != 23 || q.MissingForecast != 21 || q.MissingReference != 1 || math.Abs(q.Bias-.02) > 1e-8 {
		t.Fatal(q)
	}
	for _, at := range []time.Time{noon, noon.Add(2 * time.Hour)} {
		o = measure(at)
		if q := o.Quality[0]; q.Excluded != 24 || q.Expected != 0 || q.Count != 0 || q.MissingForecast != 0 {
			t.Fatal(q)
		}
		for _, q := range o.Quality[1:] {
			if q.Expected != 24 || q.Pending != 3 || q.MissingForecast != 21 || q.Count != 0 {
				t.Fatal(q)
			}
		}
	}
	r.Confirmed = nil
	if measure(noon.Add(-time.Minute)).Quality[0].Expected != 0 {
		t.Fatal("legacy")
	}
}

func TestRuneFlowScoresPerHorizon(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "scores.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	issued := time.Date(2026, 12, 28, 8, 0, 0, 0, Amsterdam)
	r := Release{Generated: issued, Fetched: issued.Add(time.Minute), Confirmed: []int64{}}
	var refs []store.MarketPrice
	for i := 1; i <= 7; i++ {
		day := issued.AddDate(0, 0, i)
		for j, delta := range []float64{float64(i) * .01, -.01} {
			at := day.Add(time.Duration(j) * time.Hour)
			r.Hours = append(r.Hours, ForecastHour{Start: at, Value: .10 + delta})
			refs = append(refs, store.MarketPrice{Start: at, Duration: time.Hour, Value: 100})
		}
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRuneFlow(t.Context(), issued, r.Fetched, issued.Format(time.DateOnly), b); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePrices(t.Context(), Market, refs); err != nil {
		t.Fatal(err)
	}
	s := RuneFlow{Store: st}
	out, err := s.load(t.Context(), issued.AddDate(0, 0, 8))
	if err != nil {
		t.Fatal(err)
	}
	for i, q := range out.Quality {
		if q.Expected != 24 || q.Count != 2 || q.MissingForecast != 22 || math.Abs(q.MAE-float64(i+2)*.005) > 1e-8 || math.Abs(q.Bias-float64(i)*.005) > 1e-8 {
			t.Fatalf("D+%d %+v", i+1, q)
		}
	}
}
