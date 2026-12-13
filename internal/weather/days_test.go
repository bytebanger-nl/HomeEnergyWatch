package weather

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The KNMI Data Platform's daily means (CoverageJSON as documented; values
// made up): a day's timestamp is its end, day D is D+1 00:00 UTC.
func TestKDPDays(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, `{"type":"Coverage","domain":{"axes":{"t":{"values":["2025-11-02T00:00:00Z","2025-11-03T00:00:00Z","2025-11-04T00:00:00Z"]}}},
			"parameters":{"TG":{"unit":{"symbol":{"value":"°C"}}}},"ranges":{"TG":{"values":[11.8,null,-1.5]}}}`)
	}))
	defer srv.Close()
	k := &KDP{BaseURL: srv.URL, Key: func(context.Context) string { return "sleutel" }}
	days, err := k.Days(context.Background(), 260, "2025-11-01", "2025-11-03")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/edr/v1/collections/daily-in-situ-meteorological-observations-validated/locations/0-20000-0-06260" ||
		got.URL.Query().Get("datetime") != "2025-11-02T00:00:00Z/2025-11-04T00:00:00Z" || got.URL.Query().Get("parameter-name") != "TG" {
		t.Fatalf("request %s", got.URL)
	}
	if len(days) != 2 || days[0] != (Day{"2025-11-01", 11.8}) || days[1] != (Day{"2025-11-03", -1.5}) {
		t.Fatalf("%+v", days)
	}
}

// daySim serves the same daily means on the script endpoint and the Data
// Platform, with a switch to make the platform differ or fail and the
// script refuse.
type daySim struct {
	srv           *httptest.Server
	kdpOffset     atomic.Int64 // 0.1 °C added on the platform
	kdpStatus     atomic.Int64
	scriptStatus  atomic.Int64
	kdp, script   atomic.Int64
	authorization atomic.Value
}

func tg(d time.Time) int { return 50 + d.YearDay()%30 }

func newDaySim(t *testing.T) *daySim {
	ds := &daySim{}
	ds.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/edr/") {
			ds.kdp.Add(1)
			ds.authorization.Store(r.Header.Get("Authorization"))
			if st := ds.kdpStatus.Load(); st != 0 {
				w.WriteHeader(int(st))
				return
			}
			span := strings.Split(r.URL.Query().Get("datetime"), "/")
			from, _ := time.Parse(time.RFC3339, span[0])
			to, _ := time.Parse(time.RFC3339, span[1])
			var ts, vs []string
			for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
				ts = append(ts, `"`+d.Format(time.RFC3339)+`"`)
				vs = append(vs, fmt.Sprint(float64(tg(d.AddDate(0, 0, -1))+int(ds.kdpOffset.Load()))/10))
			}
			fmt.Fprintf(w, `{"type":"Coverage","domain":{"axes":{"t":{"values":[%s]}}},"ranges":{"TG":{"values":[%s]}}}`, strings.Join(ts, ","), strings.Join(vs, ","))
			return
		}
		ds.script.Add(1)
		if st := ds.scriptStatus.Load(); st != 0 {
			w.WriteHeader(int(st))
			return
		}
		r.ParseForm()
		from, _ := time.Parse("20060102", r.Form.Get("start"))
		to, _ := time.Parse("20060102", r.Form.Get("end"))
		var rows []string
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			rows = append(rows, fmt.Sprintf(`{"station_code":260,"date":"%sT00:00:00.000Z","TG":%d}`, d.Format(time.DateOnly), tg(d)))
		}
		io.WriteString(w, "["+strings.Join(rows, ",")+"]")
	}))
	t.Cleanup(ds.srv.Close)
	return ds
}

// The migration keeps every stored day as it was (source knmi-script); the
// same day from the Data Platform with the same mean changes nothing,
// another mean replaces it with its source; degree days and normals come
// out the same for the same means.
func TestDaysFromKDP(t *testing.T) {
	ds := newDaySim(t)
	st := openStore(t)
	ctx := context.Background()
	key := ""
	m := &Measured{KDP: &KDP{BaseURL: ds.srv.URL, Key: func(context.Context) string { return key }}, Script: &KNMI{BaseURL: ds.srv.URL}}
	s := &Service{Store: st, Source: m, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Pause: time.Millisecond}
	first := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) // days up to 8 December
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	if err := s.Sync(ctx, first); err != nil {
		t.Fatal(err)
	}
	if ds.kdp.Load() != 0 || ds.script.Load() == 0 {
		t.Fatalf("without key: kdp %d script %d", ds.kdp.Load(), ds.script.Load())
	}
	before, err := s.DegreeDays(ctx, first.AddDate(0, -1, 0), first)
	if err != nil || before == nil {
		t.Fatal(before, err)
	}
	if src, _ := st.WeatherDaySource(ctx, 260, "2026-12-01"); src != SourceKNMIScript {
		t.Fatalf("source %q", src)
	}
	// with a key the platform serves (the recent fetch overlaps the last
	// stored days); the same means leave the rows as they were
	key = "sleutel"
	if err := s.Sync(ctx, now); err != nil {
		t.Fatal(err)
	}
	if ds.kdp.Load() == 0 || ds.authorization.Load() != "sleutel" {
		t.Fatal("platform not asked with the key")
	}
	if src, _ := st.WeatherDaySource(ctx, 260, "2026-12-07"); src != SourceKNMIScript {
		t.Fatalf("overlap: source %q", src)
	}
	if src, _ := st.WeatherDaySource(ctx, 260, "2026-12-10"); src != SourceKDP {
		t.Fatalf("new day: source %q", src)
	}
	s.gen++
	after, _ := s.DegreeDays(ctx, first.AddDate(0, -1, 0), first)
	// the same days give the same degree days (normals to rounding: their
	// sum runs over a map)
	for _, pair := range [][2]map[string]float64{{before.Actual, after.Actual}, {before.Normal, after.Normal}} {
		for k, v := range pair[0] {
			if math.Abs(pair[1][k]-v) > 1e-9 {
				t.Fatalf("degree days of %s changed with the same means: %v, %v", k, v, pair[1][k])
			}
		}
	}
	// a corrected mean replaces the day with its source
	ds.kdpOffset.Store(3)
	if err := s.Sync(ctx, now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if src, _ := st.WeatherDaySource(ctx, 260, "2026-12-10"); src != SourceKDP {
		t.Fatalf("corrected: source %q", src)
	}
	st1, err := s.Status(ctx)
	if err != nil || st1.DayData.Source != SourceKDP || st1.DayData.State != "ok" {
		t.Fatalf("status %+v %v", st1.DayData, err)
	}
}

// A failing platform falls back to the script with the key's problem
// visible; without a key and with the script gone the days need a key.
func TestDaysNeedsKey(t *testing.T) {
	ds := newDaySim(t)
	st := openStore(t)
	ctx := context.Background()
	key := "fout"
	m := &Measured{KDP: &KDP{BaseURL: ds.srv.URL, Key: func(context.Context) string { return key }}, Script: &KNMI{BaseURL: ds.srv.URL}}
	s := &Service{Store: st, Source: m, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Pause: time.Millisecond}
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	ds.kdpStatus.Store(401)
	err := s.Sync(ctx, now)
	s.dayErr, s.dayAt = err, now
	status, _ := s.Status(ctx)
	if err != nil || status.DayData.State != "ok" || status.DayData.KeyError != "sleutel geweigerd (HTTP 401)" || status.DayData.Source != SourceKNMIScript {
		t.Fatalf("fallback %+v %v", status.DayData, err)
	}
	key = ""
	ds.scriptStatus.Store(404)
	err = s.Sync(ctx, now.AddDate(0, 0, 3))
	s.dayErr, s.dayAt = err, now
	status, _ = s.Status(ctx)
	if status.DayData.State != "needs_key" || status.DayData.Error != "KNMI-sleutel nodig" || strings.Contains(fmt.Sprint(status), "fout") {
		t.Fatalf("needs key %+v %v", status.DayData, err)
	}
}

// The key is stored encrypted, never shown, and validated.
func TestKDPKeySetting(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.UseKey(ctx, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC}
	if err := s.SetKDPKey(ctx, "met spatie"); err != ErrBadKey {
		t.Fatal(err)
	}
	if err := s.SetKDPKey(ctx, " eyJ0ZXN0IjoxfQ== "); err != nil {
		t.Fatal(err)
	}
	raw, _ := st.Setting(ctx, kdpKeySetting)
	if !strings.HasPrefix(raw, "enc:v1:") || strings.Contains(raw, "eyJ0") || s.KDPKey(ctx) != "eyJ0ZXN0IjoxfQ==" {
		t.Fatalf("stored %q", raw)
	}
	if err := s.SetKDPKey(ctx, ""); err != nil || s.HasKDPKey(ctx) {
		t.Fatal("not removed", err)
	}
}
