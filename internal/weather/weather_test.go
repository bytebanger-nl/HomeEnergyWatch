package weather

import (
	"context"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func TestDegreeDays(t *testing.T) {
	for _, c := range []struct {
		m    time.Month
		t    float64
		want float64
	}{
		{time.January, 3, 16.5}, // 15 × 1.1
		{time.March, 8, 10},
		{time.July, 10, 6.4}, // 8 × 0.8
		{time.July, 21, 0},
		{time.December, 18, 0},
	} {
		if got := DegreeDays(c.m, c.t); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%v %v: %v, want %v", c.m, c.t, got, c.want)
		}
	}
}

// Normals are the mean per calendar day over the years, smoothed: a single
// cold day of one year spreads over the weeks around it, and the window
// wraps around the turn of the year.
func TestNormals(t *testing.T) {
	days := map[string]float64{}
	for y := 2010; y < 2012; y++ {
		for d := time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == y; d = d.AddDate(0, 0, 1) {
			days[d.Format(time.DateOnly)] = 10
		}
	}
	days["2010-06-15"] = 10 + 2*15 // one outlier: the mean of that day is 25
	n := normals(days)
	if len(n) != 366 {
		t.Fatalf("%d calendar days", len(n))
	}
	if math.Abs(n["06-15"]-(10+15.0/15)) > 1e-9 || math.Abs(n["06-08"]-(10+15.0/15)) > 1e-9 || n["06-07"] != 10 {
		t.Fatalf("smoothing: %v %v %v", n["06-15"], n["06-08"], n["06-07"])
	}
	if n["01-01"] != 10 || n["12-31"] != 10 || n["02-29"] != 10 {
		t.Fatalf("turn of the year: %v %v %v", n["01-01"], n["12-31"], n["02-29"])
	}
}

func TestKNMIDays(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/klimatologie/daggegevens" {
			http.NotFound(w, r)
			return
		}
		r.ParseForm()
		if r.Form.Get("stns") != "260" || r.Form.Get("start") != "20251101" || r.Form.Get("end") != "20251103" || r.Form.Get("vars") != "TG" || r.Form.Get("fmt") != "json" {
			t.Errorf("form %v", r.Form)
		}
		io.WriteString(w, `[{"station_code":260,"date":"2025-11-01T00:00:00.000Z","TG":118},
			{"station_code":260,"date":"2025-11-02T00:00:00.000Z","TG":null},
			{"station_code":260,"date":"2025-11-03T00:00:00.000Z","TG":-15}]`)
	}))
	defer srv.Close()
	days, err := (&KNMI{BaseURL: srv.URL}).Days(context.Background(), 260, "2025-11-01", "2025-11-03")
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0] != (Day{"2025-11-01", 11.8}) || days[1] != (Day{"2025-11-03", -1.5}) {
		t.Fatalf("%+v", days)
	}
}

// fakeSource serves 10 °C for every day and counts the requests.
type fakeSource struct {
	calls [][2]string
}

func (f *fakeSource) Days(_ context.Context, _ int, from, to string) ([]Day, error) {
	f.calls = append(f.calls, [2]string{from, to})
	var out []Day
	d, _ := time.Parse(time.DateOnly, from)
	e, _ := time.Parse(time.DateOnly, to)
	for ; !d.After(e); d = d.AddDate(0, 0, 1) {
		out = append(out, Day{d.Format(time.DateOnly), 10})
	}
	return out, nil
}

// Sync fetches every missing year once, and later only the recent days;
// degree days come with normals once enough years are stored.
func TestServiceSync(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &fakeSource{}
	s := &Service{Store: st, Source: src, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Pause: time.Nanosecond}
	ctx := context.Background()
	if dd, err := s.DegreeDays(ctx, time.Now().AddDate(0, 0, -7), time.Now()); err != nil || dd != nil {
		t.Fatalf("before a sync: %+v %v", dd, err)
	}
	now := time.Now()
	if err := s.Sync(ctx, now); err != nil {
		t.Fatal(err)
	}
	if len(src.calls) != NormalYears+2 {
		t.Fatalf("%d requests: %v", len(src.calls), src.calls)
	}
	if last := src.calls[0][1]; last != now.AddDate(0, 0, -1).Format(time.DateOnly) {
		t.Fatalf("first request up to %s", last)
	}
	src.calls = nil
	if err := s.Sync(ctx, now.AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	if len(src.calls) != 1 || src.calls[0][1] != now.AddDate(0, 0, 1).Format(time.DateOnly) {
		t.Fatalf("later: %v", src.calls)
	}
	dd, err := s.DegreeDays(ctx, now.AddDate(0, 0, -7), now)
	if err != nil || dd == nil {
		t.Fatalf("%+v %v", dd, err)
	}
	yesterday := now.AddDate(0, 0, -1)
	if h, ok := dd.Actual[yesterday.Format(time.DateOnly)]; !ok || math.Abs(h-DegreeDays(yesterday.Month(), 10)) > 1e-9 {
		t.Fatalf("actual %v %v", h, ok)
	}
	if len(dd.Normal) != 366 || len(dd.CoolNormal) != 366 || dd.NormalTo != now.Year()-1 || dd.NormalFrom != now.Year()-NormalYears || dd.StationName != "De Bilt" {
		t.Fatalf("normals %d %d-%d %q", len(dd.Normal), dd.NormalFrom, dd.NormalTo, dd.StationName)
	}
	if h, ok := dd.Expected(now.AddDate(0, 1, 0).Format(time.DateOnly)); !ok || h <= 0 {
		t.Fatalf("expected %v %v", h, ok)
	}
}
