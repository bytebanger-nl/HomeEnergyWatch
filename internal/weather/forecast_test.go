package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Open-Meteo's answer (recorded, cut to 6 hours and 2 days; one gap in the
// precipitation chance and no radiation at all) becomes a Forecast with
// unknown values left nil, and the request carries only the rounded
// station coordinates.
func TestOpenMeteoContract(t *testing.T) {
	body, err := os.ReadFile("testdata/openmeteo-forecast.json")
	if err != nil {
		t.Fatal(err)
	}
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Write(body)
	}))
	defer srv.Close()
	om := &OpenMeteo{BaseURL: srv.URL, HTTP: (&Budget{Cap: 5}).Client()}
	f, err := om.Forecast(context.Background(), StationLocation(260), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	q := got.URL.Query()
	for k, want := range map[string]string{"latitude": "52.1", "longitude": "5.2", "models": "knmi_seamless", "timezone": "UTC",
		"timeformat": "unixtime", "wind_speed_unit": "ms", "forecast_days": "8"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	if got.URL.Path != "/v1/forecast" || !strings.Contains(q.Get("hourly"), "precipitation_probability") || !strings.HasPrefix(got.Header.Get("User-Agent"), "hwlocal") {
		t.Errorf("request %s %v %q", got.URL.Path, q, got.Header.Get("User-Agent"))
	}
	if len(f.Hours) != 6 || len(f.Days) != 2 || f.Source != SourceOpenMeteo || f.Model != "knmi_seamless" {
		t.Fatalf("%d hours, %d days, %s %s", len(f.Hours), len(f.Days), f.Source, f.Model)
	}
	h := f.Hours[2]
	if !h.ValidAt.Equal(time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)) || h.TempC == nil || h.PrecipProb != nil || h.RadWM2 != nil || h.Code == nil {
		t.Fatalf("hour %+v", h)
	}
	if f.Days[0].Date != "2026-12-12" || f.Days[1].MaxC == nil || *f.Days[1].MaxC != 9 || f.Days[0].Sunrise == nil {
		t.Fatalf("days %+v", f.Days)
	}
	if f.Current == nil || f.Current.Origin != OriginModel || f.Current.TempC == nil || *f.Current.TempC != 5 {
		t.Fatalf("current %+v", f.Current)
	}
	if strings.Contains(strings.Join(f.Fields, ","), "rad_wm2") || !strings.Contains(strings.Join(f.Fields, ","), "precip_prob") {
		t.Fatalf("fields %v", f.Fields)
	}
	// an unknown value is null in the JSON, never 0
	b, _ := json.Marshal(f.Hours[2])
	if !strings.Contains(string(b), `"precip_prob":null`) || !strings.Contains(string(b), `"rad_wm2":null`) {
		t.Fatalf("json %s", b)
	}
}

// omSim serves synthetic Open-Meteo forecasts (hours from start, in tz)
// and counts the requests.
type omSim struct {
	srv      *httptest.Server
	requests atomic.Int64
	status   atomic.Int64 // answer with this status instead (0: 200)
	start    time.Time
	hours    int
	lastLat  atomic.Value
}

func newOMSim(t *testing.T, start time.Time, hours int) *omSim {
	s := &omSim{start: start, hours: hours}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.lastLat.Store(r.URL.Query().Get("latitude") + "," + r.URL.Query().Get("longitude"))
		if st := s.status.Load(); st != 0 {
			if st == 429 {
				w.Header().Set("Retry-After", "7200")
			}
			w.WriteHeader(int(st))
			return
		}
		tz, err := time.LoadLocation(r.URL.Query().Get("timezone"))
		if err != nil {
			tz = time.UTC
		}
		io.WriteString(w, omBody(s.start, s.hours, tz))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// omBody is an Open-Meteo answer of n hours from start: temperature 10 + i
// tenths, no humidity; the days are the local days of tz.
func omBody(start time.Time, n int, tz *time.Location) string {
	var times, temps, precip []string
	for i := 0; i < n; i++ {
		times = append(times, fmt.Sprint(start.Add(time.Duration(i)*time.Hour).Unix()))
		temps = append(temps, fmt.Sprintf("%.1f", 10+float64(i)/10))
		precip = append(precip, "0.1")
	}
	var days, mins []string
	end := start.Add(time.Duration(n) * time.Hour)
	for d := time.Date(start.In(tz).Year(), start.In(tz).Month(), start.In(tz).Day(), 0, 0, 0, 0, tz); d.Before(end); d = time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, tz) {
		days = append(days, fmt.Sprint(d.Unix()))
		mins = append(mins, "1.5")
	}
	return fmt.Sprintf(`{"current":{"time":%d,"interval":900,"temperature_2m":9.5,"relative_humidity_2m":null},
		"hourly":{"time":[%s],"temperature_2m":[%s],"precipitation":[%s]},
		"daily":{"time":[%s],"temperature_2m_min":[%s]}}`, start.Unix(), strings.Join(times, ","), strings.Join(temps, ","), strings.Join(precip, ","),
		strings.Join(days, ","), strings.Join(mins, ","))
}

type testClock struct{ t time.Time }

func (c *testClock) now() time.Time      { return c.t }
func (c *testClock) add(d time.Duration) { c.t = c.t.Add(d) }
func openStore(t *testing.T) *store.Store {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// liveService is a weather service on a fake clock with the Open-Meteo
// simulator and its daily cap.
func liveService(t *testing.T, st *store.Store, sim *omSim, clock *testClock, station *int) *Service {
	b := &Budget{Name: "openmeteo", Cap: ForecastCap, Store: st, Loc: time.UTC, Now: clock.now}
	return &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now,
		Station:   func(context.Context) int { return *station },
		Forecasts: &OpenMeteo{BaseURL: sim.srv.URL, HTTP: b.Client()}, ForecastBudget: b}
}

// The forecast is fresh after a fetch, stale after 3 hours (then the
// forecast hour of now replaces "now"), expired once it no longer covers
// now, an error before the first fetch and off when switched off; reading
// it never asks the source, also not after a restart.
func TestForecastStates(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 12, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0.Truncate(time.Hour), 24)
	station := 260
	s := liveService(t, st, sim, clock, &station)
	ctx := context.Background()

	v, err := s.View(ctx)
	if err != nil || v.Status != StateError || !v.Forecast.Loading || v.Current != nil || len(v.Hours) != 0 {
		t.Fatalf("before: %+v %v", v, err)
	}
	s.runDue(ctx)
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("%d requests", n)
	}
	v, _ = s.View(ctx)
	if v.Status != StateFresh || v.Current == nil || *v.Current.TempC != 9.5 || v.Current.RH != nil || len(v.Hours) != 24 || v.Revision == 0 || v.Today == nil {
		t.Fatalf("fresh: %+v", v)
	}
	if v.Forecast.Requests != 1 || v.Forecast.Cap != ForecastCap || v.Forecast.NextAttempt == nil || v.Forecast.NextAttempt.Sub(t0) < 55*time.Minute {
		t.Fatalf("status %+v", v.Forecast)
	}
	// reading the view, the summary and the status asks nothing
	s.Summary(ctx)
	s.Status(ctx)
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("reading asked the source: %d requests", n)
	}

	clock.add(3*time.Hour + time.Minute)
	v, _ = s.View(ctx)
	if v.Status != StateStale || v.Current != nil || v.ExpectedNow == nil || !v.ExpectedNow.ValidAt.Equal(clock.t.Truncate(time.Hour)) || *v.AgeS != int64((3*time.Hour+time.Minute)/time.Second) {
		t.Fatalf("stale: %+v", v)
	}
	// a restart shows the last revision with its age
	s2 := liveService(t, st, sim, clock, &station)
	if v2, _ := s2.View(ctx); v2.Status != StateStale || v2.Revision != v.Revision {
		t.Fatalf("after restart: %+v", v2)
	}
	clock.add(21 * time.Hour)
	if v, _ = s.View(ctx); v.Status != StateExpired || len(v.Hours) != 0 || v.Current != nil || v.ExpectedNow != nil || v.FetchedAt == nil {
		t.Fatalf("expired: %+v", v)
	}
	s.ForecastOn = func(context.Context) bool { return false }
	if v, _ = s.View(ctx); v.Status != StateOff {
		t.Fatalf("off: %+v", v)
	}
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("%d requests", n)
	}
}

// After a failure the next attempt waits 5, 10, 20 and then 60 minutes, or
// the source's Retry-After when that is longer; a success resets it.
func TestForecastBackoff(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 24)
	station := 260
	s := liveService(t, st, sim, clock, &station)
	ctx := context.Background()
	sim.status.Store(503)
	for _, want := range []time.Duration{5, 10, 20, 60, 60} {
		s.runDue(ctx)
		st, _ := s.ForecastStatus(ctx)
		if st.State != StateError || st.Loading || st.Error != "de weerbron antwoordde met HTTP 503" || !st.NextAttempt.Equal(clock.t.Add(want*time.Minute)) {
			t.Fatalf("after failure: %+v, want next in %v", st, want*time.Minute)
		}
		s.runDue(ctx) // not due yet: no request
		clock.t = *st.NextAttempt
	}
	if n := sim.requests.Load(); n != 5 {
		t.Fatalf("%d requests", n)
	}
	sim.status.Store(429)
	s.runDue(ctx)
	if st, _ := s.ForecastStatus(ctx); !st.NextAttempt.Equal(clock.t.Add(2*time.Hour)) || !strings.Contains(st.Error, "429") {
		t.Fatalf("429: %+v", st)
	}
	clock.add(2 * time.Hour)
	sim.status.Store(0)
	s.runDue(ctx)
	if st, _ := s.ForecastStatus(ctx); st.State != StateFresh || st.Error != "" || st.NextAttempt.Sub(clock.t) < 55*time.Minute {
		t.Fatalf("recovered: %+v", st)
	}
	// offline: the source refuses the connection
	sim.srv.Close()
	clock.add(2 * time.Hour)
	s.runDue(ctx)
	if st, _ := s.ForecastStatus(ctx); st.State != StateFresh || st.Error != "de weerbron is niet bereikbaar" {
		t.Fatalf("offline: %+v", st)
	}
}

func TestErrText(t *testing.T) {
	for err, want := range map[error]string{
		context.DeadlineExceeded:                            "geen antwoord (time-out na 20 s)",
		fmt.Errorf("x: %w", ErrDailyCap):                    "daglimiet bereikt",
		&HTTPError{Source: "kdp", Status: 401}:              "sleutel geweigerd (HTTP 401)",
		errors.New("open-meteo: verwachting zonder uren"):   "onverwacht antwoord van de weerbron",
		&HTTPError{Source: "open-meteo", Status: 500}:       "de weerbron antwoordde met HTTP 500",
		&HTTPError{Source: "x", Status: 429, RetryAfter: 1}: "te veel verzoeken (HTTP 429)",
	} {
		if got := errText(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
	if d := retryAfter("120", time.Now()); d != 2*time.Minute {
		t.Fatalf("retry-after %v", d)
	}
}

// The daily cap counts every request (automatic and manual) per local day,
// survives a restart, and a manual refresh is refused within 10 minutes of
// the previous one, after 6 a day and at the cap.
func TestDailyCapAndManualRefresh(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 48)
	station := 260
	s := liveService(t, st, sim, clock, &station)
	ctx := context.Background()
	for i := 0; i < manualPerDay; i++ {
		if err := s.Refresh(ctx); err != nil {
			t.Fatalf("refresh %d: %v", i, err)
		}
		var re *RefreshError
		if err := s.Refresh(ctx); !errors.As(err, &re) || !re.RetryAt.Equal(clock.t.Add(manualGap)) {
			t.Fatalf("refresh within 10 minutes: %v", err)
		}
		clock.add(manualGap)
	}
	var re *RefreshError
	if err := s.Refresh(ctx); !errors.As(err, &re) || !strings.Contains(re.Reason, "6 keer") {
		t.Fatalf("7th manual refresh: %v", err)
	}
	if st, _ := s.ForecastStatus(ctx); st.ManualAt == nil || st.ManualReason == "" || st.Requests != manualPerDay {
		t.Fatalf("status %+v", st)
	}
	// automatic fetches up to the cap; then nothing is sent until the next day
	for i := 0; i < 40; i++ {
		station = 260 + (i%2)*20 // a location change makes it due at once
		s.runDue(ctx)
	}
	if n := sim.requests.Load(); n != ForecastCap {
		t.Fatalf("%d requests, cap %d", n, ForecastCap)
	}
	fs, _ := s.ForecastStatus(ctx)
	if fs.Error != "daglimiet bereikt" || !fs.NextAttempt.Equal(time.Date(2026, 12, 13, 0, 1, 0, 0, time.UTC)) {
		t.Fatalf("at the cap: %+v", fs)
	}
	// a new service on the same store (a restart) keeps the count
	b := &Budget{Name: "openmeteo", Cap: ForecastCap, Store: st, Loc: time.UTC, Now: clock.now}
	if err := b.Take(ctx); !errors.Is(err, ErrDailyCap) {
		t.Fatalf("after restart: %v", err)
	}
	clock.t = time.Date(2026, 12, 13, 0, 1, 0, 0, time.UTC)
	if err := b.Take(ctx); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

// Another station is another location: it is fetched at once with its own
// rounded coordinates and key; the forecasts of the old one stay stored.
func TestLocationChange(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 24)
	station := 260
	s := liveService(t, st, sim, clock, &station)
	ctx := context.Background()
	s.runDue(ctx)
	station = 280
	s.runDue(ctx)
	if n := sim.requests.Load(); n != 2 || sim.lastLat.Load() != "53.1,6.6" {
		t.Fatalf("%d requests, last %v", n, sim.lastLat.Load())
	}
	f, _ := s.Latest(ctx)
	if f == nil || f.Location != "knmi:280" {
		t.Fatalf("latest %+v", f)
	}
	if old, _ := st.LatestWeatherForecast(ctx, "knmi:260", time.Time{}); old == nil || old.Revision >= f.Revision {
		t.Fatalf("old location %+v", old)
	}
}

// An older revision keeps 48 hours after its issue (for measuring the
// forecast error), the latest keeps all; revisions older than 30 days go.
func TestForecastRetention(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 0)
	station := 260
	s := liveService(t, st, sim, clock, &station)
	ctx := context.Background()
	save := func() int64 {
		var hours []Hour
		for i := 0; i < 7*24; i++ {
			hours = append(hours, Hour{ValidAt: clock.t.Add(time.Duration(i) * time.Hour), TempC: fptr(5)})
		}
		rev, err := s.saveForecast(ctx, &Forecast{Location: "knmi:260", Source: SourceOpenMeteo, IssuedAt: clock.t, FetchedAt: clock.t, Hours: hours})
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
	first := save()
	clock.add(time.Hour)
	second := save()
	h1, _ := st.WeatherForecastHours(ctx, first, minTime, maxTime)
	h2, _ := st.WeatherForecastHours(ctx, second, minTime, maxTime)
	if len(h1) != 49 || len(h2) != 7*24 {
		t.Fatalf("hours %d %d", len(h1), len(h2))
	}
	clock.add(31 * 24 * time.Hour)
	third := save()
	if r, _ := st.WeatherForecastRevisions(ctx, "knmi:260", minTime, maxTime); len(r) != 1 || r[0].Revision != third || third <= second {
		t.Fatalf("revisions %+v", r)
	}
}

// Local days follow HWLOCAL_TZ: the DST days have 23 and 25 hours, and the
// blocks of the tile are whole local hours.
func TestForecastDSTDays(t *testing.T) {
	ams, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skip("no tz data")
	}
	for _, c := range []struct {
		day   string
		hours int
	}{{"2026-03-29", 23}, {"2026-10-25", 25}} {
		d, _ := time.ParseInLocation(time.DateOnly, c.day, ams)
		var r omResponse
		if err := json.Unmarshal([]byte(omBody(d.UTC(), 72, ams)), &r); err != nil {
			t.Fatal(err)
		}
		f, err := (&OpenMeteo{}).parse(&r, ams)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, h := range f.Hours {
			if h.ValidAt.In(ams).Format(time.DateOnly) == c.day {
				n++
			}
		}
		if n != c.hours || f.Days[0].Date != c.day || f.Days[1].Date <= c.day {
			t.Fatalf("%s: %d hours, days %+v", c.day, n, f.Days)
		}
		b := blocks(f.Hours, d.Add(30*time.Minute), ams, 6)
		if len(b) != 6 || b[0].At.In(ams).Hour()%2 != 0 || b[0].PrecipMM == nil || *b[0].PrecipMM != 0.2 {
			t.Fatalf("%s blocks %+v", c.day, b)
		}
	}
}

// OnChange follows a new revision and a change of state, not every loop.
func TestForecastPublish(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 24)
	station := 260
	s := liveService(t, st, sim, clock, &station)
	n := 0
	s.OnChange = func() { n++ }
	ctx := context.Background()
	s.publish(ctx)
	s.runDue(ctx)
	s.publish(ctx)
	clock.add(3*time.Hour + time.Second)
	s.publish(ctx)
	s.publish(ctx)
	if n != 3 {
		t.Fatalf("%d changes, want 3 (initial, new revision, stale)", n)
	}
}
