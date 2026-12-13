package weather

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// A Retry-After of days waits at most a day, also as an HTTP date and as
// a number too large for a Duration.
func TestRetryAfterCapped(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	for _, v := range []string{"259200", "99999999999999999", now.Add(72 * time.Hour).Format(http.TimeFormat)} {
		if d := retryAfter(v, now); d != maxWait {
			t.Fatalf("%s: %v", v, d)
		}
	}
	if d := retryAfter("7200", now); d != 2*time.Hour {
		t.Fatal(d)
	}
	var j job
	j.every = time.Hour
	j.done(now, "knmi:260", &HTTPError{Source: "x", Status: 429, RetryAfter: 72 * time.Hour}, time.UTC)
	if j.next.After(now.Add(maxWait)) {
		t.Fatalf("next %v", j.next)
	}
}

// A stored next run far ahead is brought back to a day from now; a state
// from the future (the clock went back) is ignored, so the job runs.
// A first caller whose context is cancelled still restores the jobs.
func TestRestoreClamp(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	station := DefaultStation
	s := liveService(t, st, newOMSim(t, t0, 48), clock, &station)
	save := func(name string, js jobState) {
		t.Helper()
		if err := st.SaveSetting(context.Background(), jobKey(name), string(must(json.Marshal(js)))); err != nil {
			t.Fatal(err)
		}
	}
	save(jobForecast, jobState{Next: t0.Add(30 * 24 * time.Hour), Failures: 3, LastAttempt: t0.Add(-time.Hour)})
	save(jobAlerts, jobState{Next: t0.Add(2 * time.Hour), Failures: 1, LastAttempt: t0.Add(48 * time.Hour)})
	save(jobHours, jobState{Next: t0.Add(2 * time.Hour), Failures: 1, LastAttempt: t0.Add(-time.Minute)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.seed(ctx)
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	if !s.live.forecast.next.Equal(t0.Add(maxWait)) || s.live.forecast.failures != 3 {
		t.Fatalf("forecast %+v", s.live.forecast.state())
	}
	if !s.live.alerts.next.IsZero() || s.live.alerts.failures != 0 {
		t.Fatalf("future state used: %+v", s.live.alerts.state())
	}
	if !s.live.hours.next.Equal(t0.Add(2*time.Hour)) || s.live.hours.failures != 1 {
		t.Fatalf("not restored after a cancelled caller: %+v", s.live.hours.state())
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Two warnings whose full CAP message stays dead, a feed that changes
// every hour, a restart and six manual refreshes: the CAP messages are
// asked after 0, 1, 5 and 17 hours (backoff 1, 4, 12 h, then daily), so
// the day stays well within AlertsCap.
func TestCAPBackoffWithinCap(t *testing.T) {
	ma := newMASim(t)
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	s := alertService(t, ma, clock)
	s.Alerts.(*MeteoAlarm).State = s.Store
	ctx := context.Background()
	ma.capStatus.Store(500)
	msg := func(id string) alertMsg {
		return alertMsg{id: id, status: "Actual", scope: "Public", msgType: "Alert", severity: "Moderate", level: "2; yellow; Moderate",
			areaDesc: "Utrecht", polygon: utrechtSquare, onset: t0, expires: t0.Add(48 * time.Hour)}
	}
	a, b := msg("nl.1"), msg("nl.2")
	const step = 5 * time.Minute
	for i := 0; clock.t.Before(t0.Add(24*time.Hour - step)); i++ {
		if clock.t.Minute() == 0 { // the feed changes every hour
			if clock.t.Hour()%2 == 0 {
				ma.set(a, b)
			} else {
				ma.set(b, a)
			}
		}
		if i == 150 { // a restart: a new MeteoAlarm, the failures from the settings
			s.Alerts = &MeteoAlarm{BaseURL: ma.srv.URL, HTTP: s.AlertsBudget.Client(), Now: clock.now, State: s.Store}
		}
		s.runDue(ctx)
		if i >= 40 && i < 52 && i%2 == 0 { // manual refreshes, 10 minutes apart
			s.refreshExtra(ctx)
		}
		clock.add(step)
	}
	if n := ma.capCalls.Load(); n != 8 {
		t.Fatalf("%d CAP requests, want 4 per message", n)
	}
	used, _ := s.AlertsBudget.Used(ctx)
	if reserve := AlertsCap - used; reserve < 10 {
		t.Fatalf("%d of %d requests used", used, AlertsCap)
	}
	if f, _ := s.AlertsView(ctx); f.State != AlertsActive || len(f.Alerts) != 2 {
		t.Fatalf("%+v", f)
	}
}
