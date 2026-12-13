package weather

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Refresh of the forecast and the limits that protect the source (§5.3).
const (
	forecastEvery     = time.Hour       // HARMONIE runs every hour
	forecastJitter    = 5 * time.Minute // ± around forecastEvery
	FreshFor          = 3 * time.Hour   // a forecast is fresh this long after fetching
	forecastKeep      = 48 * time.Hour  // hours an older revision keeps after its issue
	forecastRetention = 30 * 24 * time.Hour
	manualGap         = 10 * time.Minute // between two manual refreshes
	manualPerDay      = 6
	// ForecastCap is the daily cap of forecast requests (Open-Meteo): 24
	// automatic, up to 6 manual and 6 retries.
	ForecastCap = 36
	// liveWake bounds the sleep of the refresh loop, so a state that
	// changes with time alone (fresh to stale) is published.
	liveWake = 5 * time.Minute
)

// Forecast states (Status.Forecast.State).
const (
	StateFresh   = "fresh"   // fetched at most 3 hours ago
	StateStale   = "stale"   // older: shown with its age, without claiming now
	StateExpired = "expired" // the forecast no longer covers now
	StateError   = "error"   // never fetched for this location
	StateOff     = "off"     // switched off in the forecast settings
)

// liveState is the refresh state of the forecast, hours and warnings.
type liveState struct {
	once sync.Once
	kick chan struct{}

	mu        sync.Mutex
	forecast  job
	hours     job
	alerts    job
	nowcast   job
	lookback  string            // location and local day of the last 10-day look-back
	gaps      map[string]string // gaps in the hours tried, by start, on which local day
	manual    []time.Time       // manual refreshes of today
	published string            // fingerprint of the last OnChange
	seed      sync.Once         // restores the jobs from the store
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) liveKick() chan struct{} {
	s.live.once.Do(func() {
		s.live.kick = make(chan struct{}, 1)
		s.live.forecast.every, s.live.forecast.jitter = forecastEvery, forecastJitter
		s.live.hours.every = hoursEvery
		s.live.alerts.every = alertsEvery
		s.live.nowcast.every, s.live.nowcast.jitter = nowcastEvery, nowcastJitter
	})
	return s.live.kick
}

func (s *Service) forecastOn(ctx context.Context) bool {
	return s.Forecasts != nil && (s.ForecastOn == nil || s.ForecastOn(ctx))
}

// runLive keeps the forecast (and the hours and warnings) up to date: each
// source on its own schedule, one request at a time, with backoff after a
// failure and a hard daily cap.
func (s *Service) runLive(ctx context.Context) {
	kick := s.liveKick()
	for {
		s.runDue(ctx)
		s.publish(ctx)
		wait := liveWake
		if next := s.nextDue(); !next.IsZero() {
			if d := next.Sub(s.now()); d < wait {
				wait = max(d, time.Second)
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-kick:
			timer.Stop()
		}
	}
}

// runDue runs every job whose time came.
func (s *Service) runDue(ctx context.Context) {
	s.seed(ctx)
	loc := s.Location(ctx)
	if s.forecastOn(ctx) {
		s.live.mu.Lock()
		due := s.live.forecast.due(s.now(), loc.Key)
		s.live.mu.Unlock()
		if due {
			s.runForecast(ctx, loc)
		}
	}
	if s.alertsOn(ctx) {
		s.live.mu.Lock()
		due := s.live.alerts.due(s.now(), loc.Key)
		s.live.mu.Unlock()
		if due {
			s.runAlerts(ctx, loc)
		}
	}
	if s.rainOn(ctx) {
		s.live.mu.Lock()
		due := s.live.nowcast.due(s.now(), loc.Key)
		s.live.mu.Unlock()
		if due {
			s.runNowcast(ctx, loc)
		}
	}
	if s.hoursOn(ctx) {
		s.live.mu.Lock()
		due := s.live.hours.due(s.now(), loc.MeasureKey())
		s.live.mu.Unlock()
		if due {
			s.runHours(ctx, loc)
		}
	}
}

// nextDue returns the earliest next run of the jobs.
func (s *Service) nextDue() time.Time {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	next := s.live.forecast.next
	for _, h := range []time.Time{s.live.hours.next, s.live.alerts.next, s.live.nowcast.next} {
		if !h.IsZero() && (next.IsZero() || h.Before(next)) {
			next = h
		}
	}
	return next
}

// runForecast fetches and stores a forecast and records the attempt.
func (s *Service) runForecast(ctx context.Context, loc Location) error {
	j := &s.live.forecast
	j.busy.Lock()
	defer j.busy.Unlock()
	err := s.fetchForecast(ctx, loc)
	if ctx.Err() != nil && err != nil {
		return err
	}
	s.finish(ctx, jobForecast, j, loc.Key, err)
	if err != nil {
		s.Log.Warn("weersverwachting niet opgehaald", "station", loc.Station, "err", err)
	}
	s.publish(ctx)
	return err
}

// fetchForecast fetches a forecast and stores it as a new revision.
func (s *Service) fetchForecast(ctx context.Context, loc Location) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout+5*time.Second)
	defer cancel()
	f, err := s.Forecasts.Forecast(ctx, loc, s.loc())
	if err != nil {
		return err
	}
	now := s.now()
	f.Location, f.IssuedAt, f.FetchedAt = loc.Key, now.UTC().Truncate(time.Second), now.UTC().Truncate(time.Second)
	rev, err := s.saveForecast(ctx, f)
	if err != nil {
		return err
	}
	f.Revision = rev
	return s.afterForecast(ctx, f)
}

// afterForecast stores the first hours of a new revision in the history as
// model values, where nothing is measured.
func (s *Service) afterForecast(ctx context.Context, f *Forecast) error {
	return s.saveObs(ctx, MeasureKeyOf(f.Location), modelObs(f))
}

func (s *Service) saveForecast(ctx context.Context, f *Forecast) (int64, error) {
	fields, _ := json.Marshal(f.Fields)
	days, _ := json.Marshal(f.Days)
	cur := ""
	if f.Current != nil {
		b, _ := json.Marshal(f.Current)
		cur = string(b)
	}
	hours := make([]store.WeatherForecastHour, len(f.Hours))
	for i, h := range f.Hours {
		hours[i] = store.WeatherForecastHour(h)
	}
	return s.Store.SaveWeatherForecast(ctx, store.WeatherForecast{Location: f.Location, Source: f.Source, Model: f.Model,
		IssuedAt: f.IssuedAt, FetchedAt: f.FetchedAt, Fields: string(fields), Current: cur, Days: string(days)},
		hours, forecastKeep, f.FetchedAt.Add(-forecastRetention))
}

// RefreshError is why a manual refresh was refused: too soon after the
// last one, too many today, or the daily cap; RetryAt is when it can.
type RefreshError struct {
	Reason  string
	RetryAt time.Time
}

func (e *RefreshError) Error() string { return e.Reason }

// ErrForecastOff: the forecast is switched off.
var ErrForecastOff = errors.New("de weersverwachting staat uit")

// Refresh fetches the forecast, the warnings and the rain nowcast now
// ("Nu verversen"). It counts toward the daily caps and is refused within
// 10 minutes of the previous one, after 6 today, at the daily cap and
// while the forecast waits after a failure (backoff, Retry-After). The
// warnings and the nowcast are only asked when they are not waiting after
// a failure themselves.
func (s *Service) Refresh(ctx context.Context) error {
	if !s.forecastOn(ctx) {
		return ErrForecastOff
	}
	s.seed(ctx)
	now := s.now()
	if err := s.reserveManual(ctx, now); err != nil {
		return err
	}
	err := s.runForecast(ctx, s.Location(ctx))
	if errors.Is(err, ErrDailyCap) {
		return &RefreshError{Reason: "daglimiet bereikt, weer mogelijk om 00:00", RetryAt: midnightAfter(now, s.loc())}
	}
	s.refreshExtra(ctx)
	return err
}

// refreshExtra refreshes what a manual refresh refreshes besides the
// forecast: the warnings and the rain nowcast, each unless it waits after
// a failure.
func (s *Service) refreshExtra(ctx context.Context) {
	loc := s.Location(ctx)
	waiting := func(j *job) bool {
		s.live.mu.Lock()
		defer s.live.mu.Unlock()
		return j.backingOff(s.now())
	}
	if s.alertsOn(ctx) && !waiting(&s.live.alerts) {
		s.runAlerts(ctx, loc)
	}
	if s.rainOn(ctx) && !waiting(&s.live.nowcast) {
		s.runNowcast(ctx, loc)
	}
}

// reserveManual checks the limits of a manual refresh and counts it, in
// one step, so two refreshes at the same moment cannot both pass.
func (s *Service) reserveManual(ctx context.Context, now time.Time) error {
	remaining := s.ForecastBudget.Remaining(ctx)
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	if err := s.manualCheck(now, remaining); err != nil {
		return err
	}
	s.live.manual = append(s.live.manual, now)
	return nil
}

// manualAllowed tells whether a manual refresh would be allowed now.
func (s *Service) manualAllowed(ctx context.Context, now time.Time) error {
	remaining := s.ForecastBudget.Remaining(ctx)
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	return s.manualCheck(now, remaining)
}

// manualCheck checks the limits of a manual refresh; s.live.mu is held.
func (s *Service) manualCheck(now time.Time, remaining int) error {
	today := now.In(s.loc()).Format(time.DateOnly)
	s.live.manual = slices.DeleteFunc(s.live.manual, func(t time.Time) bool { return t.In(s.loc()).Format(time.DateOnly) != today })
	manual := s.live.manual
	tomorrow := midnightAfter(now, s.loc())
	at := func(t time.Time) string { return t.In(s.loc()).Format("15:04") }
	if n := len(manual); n > 0 && now.Sub(manual[n-1]) < manualGap {
		next := manual[n-1].Add(manualGap)
		return &RefreshError{Reason: "net ververst; weer mogelijk om " + at(next), RetryAt: next}
	}
	if len(manual) >= manualPerDay {
		return &RefreshError{Reason: "vandaag al 6 keer ververst; weer mogelijk om 00:00", RetryAt: tomorrow}
	}
	if remaining <= 0 {
		return &RefreshError{Reason: "daglimiet bereikt, weer mogelijk om 00:00", RetryAt: tomorrow}
	}
	if j := &s.live.forecast; j.backingOff(now) {
		return &RefreshError{Reason: "de weerbron gaf net een fout; weer mogelijk om " + at(j.next), RetryAt: j.next}
	}
	return nil
}

func midnightAfter(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, loc)
}

// toForecast turns a stored revision into a Forecast (without hours).
func toForecast(r *store.WeatherForecast) *Forecast {
	f := &Forecast{Revision: r.Revision, Location: r.Location, Source: r.Source, Model: r.Model, IssuedAt: r.IssuedAt, FetchedAt: r.FetchedAt}
	_ = json.Unmarshal([]byte(r.Fields), &f.Fields)
	_ = json.Unmarshal([]byte(r.Days), &f.Days)
	if r.Current != "" {
		var c Current
		if json.Unmarshal([]byte(r.Current), &c) == nil {
			f.Current = &c
		}
	}
	if f.Fields == nil {
		f.Fields = []string{}
	}
	if f.Days == nil {
		f.Days = []DayForecast{}
	}
	return f
}

// forecastAsOf loads the last revision of a location known at asOf (zero:
// the last one) with its hours valid in [from, to); nil when none.
// forecastAsOf reads the revision of a forecast location (Key) or, with
// source, of the measurement source of location (any of its points).
func (s *Service) forecastAsOf(ctx context.Context, location string, source bool, asOf, from, to time.Time) (*Forecast, error) {
	var r *store.WeatherForecast
	var err error
	if source {
		r, err = s.Store.LatestWeatherForecastOf(ctx, MeasureKeyOf(location), asOf)
	} else {
		r, err = s.Store.LatestWeatherForecast(ctx, location, asOf)
	}
	if err != nil || r == nil {
		return nil, err
	}
	f := toForecast(r)
	hours, err := s.Store.WeatherForecastHours(ctx, r.Revision, from, to)
	if err != nil {
		return nil, err
	}
	f.Hours = make([]Hour, len(hours))
	for i, h := range hours {
		f.Hours[i] = Hour(h)
	}
	return f, nil
}

var (
	minTime = time.Unix(0, 0)
	maxTime = time.Unix(1<<40, 0)
)

// Latest returns the last forecast of the current location with all its
// hours; nil when none was fetched. It only reads the store.
func (s *Service) Latest(ctx context.Context) (*Forecast, error) {
	return s.forecastAsOf(ctx, s.Location(ctx).Key, false, time.Time{}, minTime, maxTime)
}

// forecastState returns the state of a forecast at now.
func forecastState(on bool, f *Forecast, coversNow bool, now time.Time) string {
	switch {
	case !on:
		return StateOff
	case f == nil:
		return StateError
	case !coversNow:
		return StateExpired
	case now.Sub(f.FetchedAt) > FreshFor:
		return StateStale
	default:
		return StateFresh
	}
}

// publish calls OnChange when what the PWA shows changed: a new revision,
// another state, new warnings.
func (s *Service) publish(ctx context.Context) {
	if s.OnChange == nil {
		return
	}
	sum, err := s.Summary(ctx)
	if err != nil {
		return
	}
	fp := sum.fingerprint()
	s.live.mu.Lock()
	changed := fp != s.live.published
	s.live.published = fp
	s.live.mu.Unlock()
	if changed {
		s.OnChange()
	}
}
