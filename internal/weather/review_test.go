package weather

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// A JSON fallback older than the last successful check is never used
// again: 05:30 the Atom feed fails and the JSON feed serves, 06:00 the Atom
// feed shows a warning, 06:15 it fails again and the JSON feed may not be
// fetched yet; the warning of 06:00 stays and the check time does not go
// back.
func TestAlertsStaleFallback(t *testing.T) {
	ma := newMASim(t)
	t0 := time.Date(2026, 12, 7, 5, 30, 0, 0, time.UTC) // the recorded fog warning is current
	clock := &testClock{t0}
	s := alertService(t, ma, clock)
	ctx := context.Background()
	ma.atomStatus.Store(500)
	s.runDue(ctx)
	if f, _ := s.AlertsView(ctx); f.State != AlertsActive || f.Alerts[0].Event != "Matige Mist" {
		t.Fatalf("05:30: %+v", f)
	}
	ma.atomStatus.Store(0)
	yellow := alertMsg{id: "nl.1", status: "Actual", scope: "Public", msgType: "Alert", severity: "Moderate", level: "2; yellow; Moderate",
		areaDesc: "Utrecht", polygon: utrechtSquare, onset: t0, expires: t0.Add(6 * time.Hour)}
	ma.set(yellow)
	clock.add(30 * time.Minute)
	s.runDue(ctx)
	ma.atomStatus.Store(500)
	clock.add(alertsEvery)
	s.runDue(ctx)
	f, _ := s.AlertsView(ctx)
	if f.State != AlertsActive || len(f.Alerts) != 1 || f.Alerts[0].ID != "nl.1" || !f.CheckedAt.Equal(t0.Add(30*time.Minute)) || f.Refresh.Error == "" {
		t.Fatalf("06:15: %+v", f)
	}
	if n := ma.jsonCalls.Load(); n != 1 {
		t.Fatalf("JSON feed %d times", n)
	}
}

// A full CAP message that fails is asked again after an hour at the
// earliest, and only once the Atom feed changed; the warning comes from
// the Atom entry meanwhile.
func TestCAPFailureCached(t *testing.T) {
	ma := newMASim(t)
	t0 := time.Date(2026, 12, 12, 6, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	s := alertService(t, ma, clock)
	ctx := context.Background()
	ma.capStatus.Store(500)
	ma.set(alertMsg{id: "nl.1", status: "Actual", scope: "Public", msgType: "Alert", severity: "Moderate", level: "2; yellow; Moderate",
		areaDesc: "Utrecht", polygon: utrechtSquare, onset: t0, expires: t0.Add(6 * time.Hour)})
	for i := 0; i < 4; i++ {
		s.runDue(ctx)
		clock.add(alertsEvery)
	}
	if n := ma.capCalls.Load(); n != 1 {
		t.Fatalf("%d CAP requests within the hour", n)
	}
	if f, _ := s.AlertsView(ctx); f.State != AlertsActive || f.Alerts[0].Level != 2 {
		t.Fatalf("%+v", f)
	}
	ma.capStatus.Store(0)
	s.runDue(ctx)
	if n := ma.capCalls.Load(); n != 1 {
		t.Fatalf("%d CAP requests after an hour without a new feed", n)
	}
	m := alertMsg{id: "nl.1", status: "Actual", scope: "Public", msgType: "Alert", severity: "Moderate", level: "2; yellow; Moderate",
		areaDesc: "Utrecht", polygon: utrechtSquare, onset: t0, expires: t0.Add(7 * time.Hour)}
	ma.set(m)
	clock.add(alertsEvery)
	s.runDue(ctx)
	if n := ma.capCalls.Load(); n != 2 {
		t.Fatalf("%d CAP requests after an hour and a new feed", n)
	}
	if f, _ := s.AlertsView(ctx); f.Alerts[0].Event != "Mist" {
		t.Fatalf("full message not used: %+v", f.Alerts[0])
	}
}

// Parallel manual refreshes: only one passes. A refresh while the forecast
// waits after a failure (Retry-After) is refused until then, and the
// warnings are not asked while they wait.
func TestManualRefreshLimits(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 48)
	station := DefaultStation
	s := liveService(t, st, sim, clock, &station)
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var re *RefreshError
			if err := s.Refresh(ctx); !errors.As(err, &re) {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if passed != 1 || sim.requests.Load() != 1 {
		t.Fatalf("%d refreshes passed, %d requests", passed, sim.requests.Load())
	}
	// 429 with Retry-After 2 h: the next manual refresh waits for it
	sim.status.Store(429)
	clock.add(manualGap)
	if err := s.Refresh(ctx); err == nil {
		t.Fatal("refresh against a 429 passed")
	}
	clock.add(manualGap)
	var re *RefreshError
	if err := s.Refresh(ctx); !errors.As(err, &re) || re.RetryAt.Sub(clock.t) < time.Hour {
		t.Fatalf("refresh during Retry-After: %v", err)
	}
	if n := sim.requests.Load(); n != 2 {
		t.Fatalf("%d requests", n)
	}
	// warnings waiting after a failure are not asked by a manual refresh
	sim.status.Store(0)
	ma := newMASim(t)
	ma.atomStatus.Store(500)
	ma.jsonStatus.Store(500)
	ab := &Budget{Name: "meteoalarm", Cap: AlertsCap, Store: st, Loc: time.UTC, Now: clock.now}
	s.Alerts, s.AlertsBudget = &MeteoAlarm{BaseURL: ma.srv.URL, HTTP: ab.Client(), Now: clock.now}, ab
	s.runAlerts(ctx, s.Location(ctx))
	calls := ma.atomCalls.Load()
	clock.add(2 * time.Hour)
	s.live.mu.Lock()
	s.live.alerts.next = clock.t.Add(time.Hour) // a long Retry-After
	s.live.mu.Unlock()
	if err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if ma.atomCalls.Load() != calls {
		t.Fatal("warnings asked during their backoff")
	}
}

// The daily cap reached between the check and the request is a refused
// refresh, not a failed one.
func TestRefreshCapRace(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 48)
	station := DefaultStation
	s := liveService(t, st, sim, clock, &station)
	// the requests take from a budget that is already used up
	full := &Budget{Name: "other", Cap: 0, Now: clock.now}
	s.Forecasts = &OpenMeteo{BaseURL: sim.srv.URL, HTTP: full.Client()}
	var re *RefreshError
	if err := s.Refresh(context.Background()); !errors.As(err, &re) || !re.RetryAt.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("%v", err)
	}
}

// A restart neither asks a source again before its time nor ignores a
// Retry-After; without stored job state the time of the stored forecast
// counts.
func TestJobsPersist(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	sim := newOMSim(t, t0, 48)
	station := DefaultStation
	ctx := context.Background()
	liveService(t, st, sim, clock, &station).runDue(ctx)
	clock.add(10 * time.Minute)
	liveService(t, st, sim, clock, &station).runDue(ctx) // restarted
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("%d requests after a restart", n)
	}
	// without stored job state (an update): the stored forecast counts
	if err := st.SaveSetting(ctx, jobKey(jobForecast), ""); err != nil {
		t.Fatal(err)
	}
	liveService(t, st, sim, clock, &station).runDue(ctx)
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("%d requests after an update", n)
	}
	// a Retry-After of 2 hours outlives a restart
	sim.status.Store(429)
	clock.add(time.Hour)
	liveService(t, st, sim, clock, &station).runDue(ctx)
	if n := sim.requests.Load(); n != 2 {
		t.Fatalf("%d requests", n)
	}
	sim.status.Store(0)
	for i := 0; i < 3; i++ {
		clock.add(30 * time.Minute)
		liveService(t, st, sim, clock, &station).runDue(ctx)
	}
	if n := sim.requests.Load(); n != 2 {
		t.Fatalf("%d requests during Retry-After", n)
	}
	clock.add(31 * time.Minute)
	liveService(t, st, sim, clock, &station).runDue(ctx)
	if n := sim.requests.Load(); n != 3 {
		t.Fatalf("%d requests after Retry-After", n)
	}
}

// A gap of more than 10 days inside the stored hours is filled, a chunk
// at a time and each gap at most once a day, within the cap.
func TestHoursGapFill(t *testing.T) {
	ks := newKNMISim(t)
	t0 := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	clock := &testClock{t0}
	key := "k"
	s := hoursService(t, ks, clock, &key)
	ctx := context.Background()
	to := t0.Truncate(time.Hour)
	loc := s.Location(ctx).Key
	var obs []Obs
	for _, span := range [][2]time.Duration{{-400 * 24 * time.Hour, -300 * 24 * time.Hour}, {-100 * 24 * time.Hour, -10 * 24 * time.Hour}} {
		for at := to.Add(span[0]); !at.After(to.Add(span[1])); at = at.Add(time.Hour) {
			obs = append(obs, Obs{At: at, TempC: fptr(1), Origin: OriginMeasured, Source: SourceKDP})
		}
	}
	clock.add(-hoursEvery) // stored at the last refresh, 6 hours ago
	if err := s.saveObs(ctx, loc, obs); err != nil {
		t.Fatal(err)
	}
	clock.add(hoursEvery)
	gaps := func() []store.HourGap {
		g, err := s.Store.MeasuredWeatherGaps(ctx, loc, to.Add(-hoursBackfill), to, hoursGapMin)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if g := gaps(); len(g) != 1 {
		t.Fatalf("gaps before %v", g)
	}
	s.runDue(ctx)
	g := gaps()
	if len(g) != 1 || !g[0].Before.Equal(to.Add(-100*24*time.Hour-hoursChunk)) {
		t.Fatalf("after the first chunk %v", g)
	}
	// the rest (200 days in all) in the next runs, within the cap
	for i := 0; i < 8 && len(gaps()) > 0; i++ {
		clock.add(hoursEvery)
		s.runDue(ctx)
		if used, _ := s.HoursBudget.Used(ctx); used > HoursCap {
			t.Fatalf("%d requests", used)
		}
	}
	if g := gaps(); len(g) != 0 {
		t.Fatalf("gaps left %v", g)
	}
	if used, _ := s.HoursBudget.Used(ctx); used > HoursCap {
		t.Fatalf("%d requests", used)
	}
}

// A gap the source has nothing for is asked at most once a day.
func TestHoursGapOutage(t *testing.T) {
	ks := newKNMISim(t)
	t0 := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	clock := &testClock{t0}
	key := "k"
	s := hoursService(t, ks, clock, &key)
	ctx := context.Background()
	to := t0.Truncate(time.Hour)
	loc := s.Location(ctx).Key
	var obs []Obs
	for _, span := range [][2]time.Duration{{-400 * 24 * time.Hour, -300 * 24 * time.Hour}, {-280 * 24 * time.Hour, -10 * 24 * time.Hour}} {
		for at := to.Add(span[0]); !at.After(to.Add(span[1])); at = at.Add(time.Hour) {
			obs = append(obs, Obs{At: at, TempC: fptr(1), Origin: OriginMeasured, Source: SourceKDP})
		}
	}
	clock.add(-hoursEvery)
	if err := s.saveObs(ctx, loc, obs); err != nil {
		t.Fatal(err)
	}
	clock.add(hoursEvery)
	ks.emptyBefore.Store(to.Add(-11 * 24 * time.Hour).Unix()) // the station measured nothing then
	s.runDue(ctx)
	calls := ks.kdpCalls.Load()
	for i := 0; i < 2; i++ {
		clock.add(hoursEvery)
		s.runDue(ctx)
	}
	if n := ks.kdpCalls.Load() - calls; n != 2 {
		t.Fatalf("%d requests in two runs (only the regular ones)", n)
	}
}

// Reads as of a moment only see hours stored by then; a correction moves
// the hour out of reads as of before it.
func TestObservationsAsOf(t *testing.T) {
	st := openStore(t)
	t1 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	clock := &testClock{t1}
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now}
	ctx := context.Background()
	hour := t1.Add(-26 * time.Hour)
	if err := s.saveObs(ctx, "knmi:260", []Obs{{At: hour, TempC: fptr(4), Origin: OriginMeasured, Source: SourceKDP}}); err != nil {
		t.Fatal(err)
	}
	read := func(asOf time.Time) []Obs {
		obs, err := AsOf(s, asOf).Observations(ctx, "knmi:260", hour.Add(-time.Hour), hour)
		if err != nil {
			t.Fatal(err)
		}
		return obs
	}
	if len(read(t1.Add(-time.Minute))) != 0 || len(read(t1)) != 1 {
		t.Fatal("hour seen before it was stored")
	}
	clock.add(24 * time.Hour)
	if err := s.saveObs(ctx, "knmi:260", []Obs{{At: hour, TempC: fptr(4.3), Origin: OriginMeasured, Source: SourceKDP}}); err != nil {
		t.Fatal(err)
	}
	if len(read(t1)) != 0 {
		t.Fatal("the corrected value is seen as of before the correction")
	}
	if o := read(clock.t); len(o) != 1 || *o[0].TempC != 4.3 {
		t.Fatalf("%+v", o)
	}
	if all, _ := s.Observations(ctx, "knmi:260", hour.Add(-time.Hour), hour); len(all) != 1 {
		t.Fatal("plain read")
	}
}

// The model-backtest mode reads observations stored later (a backfill)
// but nothing after as-of; forecasts and forecast errors stay strict.
func TestObservedAsOf(t *testing.T) {
	st := openStore(t)
	t1 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	clock := &testClock{t1}
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now}
	ctx := context.Background()
	asOf := t1.Add(-30 * 24 * time.Hour) // a month back, backfilled now
	hour := asOf.Add(-time.Hour)
	if err := s.saveObs(ctx, "knmi:260", []Obs{{At: hour, TempC: fptr(4), Origin: OriginMeasured, Source: SourceKDP},
		{At: asOf.Add(time.Hour), TempC: fptr(5), Origin: OriginMeasured, Source: SourceKDP}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.saveForecast(ctx, &Forecast{Location: "knmi:260", Source: SourceOpenMeteo, IssuedAt: t1, FetchedAt: t1,
		Hours: []Hour{{ValidAt: t1, TempC: fptr(1)}}}); err != nil {
		t.Fatal(err)
	}
	strict, observed := AsOf(s, asOf), ObservedAsOf(s, asOf)
	if o, err := strict.Observations(ctx, "knmi:260", hour.Add(-time.Hour), asOf); err != nil || len(o) != 0 {
		t.Fatalf("strict: %v %v", o, err)
	}
	o, err := observed.Observations(ctx, "knmi:260", hour.Add(-time.Hour), asOf)
	if err != nil || len(o) != 1 || *o[0].TempC != 4 {
		t.Fatalf("observed: %v %v", o, err)
	}
	if _, err := observed.Observations(ctx, "knmi:260", hour, asOf.Add(time.Hour)); !errors.Is(err, ErrAfterAsOf) {
		t.Fatalf("observed after as-of: %v", err)
	}
	if f, err := observed.ForecastAsOf(ctx, "knmi:260", time.Time{}); err != nil || f != nil {
		t.Fatalf("observed sees a later forecast: %v %v", f, err)
	}
	if _, err := observed.ForecastErrors(ctx, "knmi:260", asOf.Add(time.Hour), time.Hour); !errors.Is(err, ErrAfterAsOf) {
		t.Fatalf("observed forecast errors after as-of: %v", err)
	}
}
