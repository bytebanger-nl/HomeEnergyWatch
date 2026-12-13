package weather

import (
	"context"
	"fmt"
	"time"
)

// FeedStatus is the refresh status of one source.
type FeedStatus struct {
	// State: forecast fresh|stale|expired|error|off (see the State
	// constants); hours ok|stale|needs_key|error|off.
	State  string `json:"state"`
	Source string `json:"source,omitempty"`
	Model  string `json:"model,omitempty"`
	// Loading: nothing fetched yet and no attempt failed (the first fetch
	// runs).
	Loading     bool       `json:"loading,omitempty"`
	Revision    int64      `json:"revision,omitempty"`
	FetchedAt   *time.Time `json:"fetched_at,omitempty"`
	LastAttempt *time.Time `json:"last_attempt,omitempty"`
	NextAttempt *time.Time `json:"next_attempt,omitempty"`
	// Error of the last attempt (Dutch, without URLs or keys).
	Error string `json:"error,omitempty"`
	// Last: the last measured hour (hours only); KeyError: why the KNMI
	// Data Platform refused or failed with the key, while the script
	// served instead.
	Last     *time.Time `json:"last,omitempty"`
	KeyError string     `json:"key_error,omitempty"`
	// Requests of today and the daily cap.
	Requests int `json:"requests_today"`
	Cap      int `json:"daily_cap,omitempty"`
	// ManualAt: when "Nu verversen" is possible (forecast only; absent:
	// now); ManualReason why not before.
	ManualAt     *time.Time `json:"manual_at,omitempty"`
	ManualReason string     `json:"manual_reason,omitempty"`
}

func tptr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

// jobStatus fills the attempt fields of a status from a job.
func (s *Service) jobStatus(st *FeedStatus, j *job, location string) {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	if j.location != location {
		return // the attempts were for another location
	}
	st.LastAttempt, st.Error = tptr(j.lastAttempt), j.lastErr
	if !j.next.IsZero() {
		st.NextAttempt = tptr(j.next)
	}
}

// ForecastStatus returns the status of the forecast of the current
// location. It only reads the store.
func (s *Service) ForecastStatus(ctx context.Context) (FeedStatus, error) {
	now := s.now()
	loc := s.Location(ctx)
	r, err := s.Store.LatestWeatherForecast(ctx, loc.Key, time.Time{})
	if err != nil {
		return FeedStatus{}, err
	}
	var f *Forecast
	covers := false
	if r != nil {
		f = toForecast(r)
		h := now.UTC().Truncate(time.Hour)
		hours, err := s.Store.WeatherForecastHours(ctx, r.Revision, h, h.Add(time.Hour))
		if err != nil {
			return FeedStatus{}, err
		}
		covers = len(hours) > 0
	}
	st := FeedStatus{State: forecastState(s.forecastOn(ctx), f, covers, now)}
	st.Requests, st.Cap = s.ForecastBudget.Used(ctx)
	if st.State == StateOff {
		return st, nil
	}
	s.liveKick()
	s.jobStatus(&st, &s.live.forecast, loc.Key)
	if f != nil {
		st.Source, st.Model, st.Revision, st.FetchedAt = f.Source, f.Model, f.Revision, tptr(f.FetchedAt)
	} else {
		st.Loading = st.Error == ""
	}
	if err := s.manualAllowed(ctx, now); err != nil {
		if re, ok := err.(*RefreshError); ok {
			st.ManualAt, st.ManualReason = tptr(re.RetryAt), re.Reason
		}
	}
	return st, nil
}

// View is the weather as GET /api/weather serves it: the last revision of
// the current location, read from the store only.
type View struct {
	// Status is the forecast state (fresh|stale|expired|error|off).
	Status   string     `json:"status"`
	Location Location   `json:"location"`
	Forecast FeedStatus `json:"forecast"`
	Source   string     `json:"source,omitempty"`
	Model    string     `json:"model,omitempty"`
	Revision int64      `json:"revision,omitempty"`
	IssuedAt *time.Time `json:"issued_at,omitempty"`
	// FetchedAt and AgeS: when the forecast was fetched, and how long ago.
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	AgeS      *int64     `json:"age_s,omitempty"`
	// Current: the source's value for now, only while the forecast is
	// fresh (Origin model: Open-Meteo does not measure).
	Current *Current `json:"current"`
	// ExpectedNow: the forecast hour of now while the forecast is stale
	// ("5,8 °C verwacht voor 14:00 volgens de verwachting van 09:12").
	ExpectedNow *Hour `json:"expected_now"`
	// Today: the forecast of today (min/max, sun).
	Today *DayForecast `json:"today"`
	// Hours: 48 hours from the current hour; Days: 7 days from today.
	Hours  []Hour        `json:"hours"`
	Days   []DayForecast `json:"days"`
	Fields []string      `json:"fields"`
	// Alerts: the official warnings (KNMI via MeteoAlarm) and their state.
	Alerts AlertFeed `json:"alerts"`
	// Rain: the rain nowcast per 5 minutes for the next 2 hours.
	Rain        RainView      `json:"rain"`
	Attribution []Attribution `json:"attribution"`
}

// View returns the weather of the current location. It never asks a
// source.
func (s *Service) View(ctx context.Context) (*View, error) {
	now := s.now()
	loc := s.Location(ctx)
	h := now.UTC().Truncate(time.Hour)
	f, err := s.forecastAsOf(ctx, loc.Key, false, time.Time{}, h, h.Add(48*time.Hour))
	if err != nil {
		return nil, err
	}
	st, err := s.ForecastStatus(ctx)
	if err != nil {
		return nil, err
	}
	v := &View{Status: st.State, Location: loc, Forecast: st, Hours: []Hour{}, Days: []DayForecast{}, Fields: []string{}, Attribution: s.Attribution()}
	if v.Alerts, err = s.AlertsView(ctx); err != nil {
		return nil, err
	}
	if v.Rain, err = s.RainView(ctx); err != nil {
		return nil, err
	}
	if f == nil || st.State == StateOff {
		return v, nil
	}
	age := int64(now.Sub(f.FetchedAt) / time.Second)
	v.Source, v.Model, v.Revision, v.IssuedAt, v.FetchedAt, v.AgeS, v.Fields = f.Source, f.Model, f.Revision, tptr(f.IssuedAt), tptr(f.FetchedAt), &age, f.Fields
	if st.State == StateExpired {
		return v, nil
	}
	v.Hours = f.Hours
	today := now.In(s.loc()).Format(time.DateOnly)
	for i, d := range f.Days {
		if d.Date < today {
			continue
		}
		if d.Date == today {
			v.Today = &f.Days[i]
		}
		if len(v.Days) < 7 {
			v.Days = append(v.Days, d)
		}
	}
	switch st.State {
	case StateFresh:
		if f.Current != nil && now.Sub(f.Current.At) <= FreshFor {
			v.Current = f.Current
		}
	case StateStale:
		if len(f.Hours) > 0 && f.Hours[0].ValidAt.Equal(h) {
			v.ExpectedNow = &f.Hours[0]
		}
	}
	return v, nil
}

// Attribution returns the credits of the sources in use.
func (s *Service) Attribution() []Attribution {
	out := []Attribution{}
	for _, src := range []any{s.Forecasts, s.Hours, s.Alerts, s.Rain} {
		if a, ok := src.(attributed); ok && src != nil {
			out = append(out, a.Attribution()...)
		}
	}
	return out
}

// Block is a 2-hour block of the dashboard tile: the forecast at At, the
// precipitation of the two hours after it (sum) and its highest chance.
type Block struct {
	At         time.Time `json:"at"`
	TempC      *float64  `json:"temp_c"`
	Code       *int      `json:"code"`
	PrecipMM   *float64  `json:"precip_mm"`
	PrecipProb *float64  `json:"precip_prob"`
}

// Summary is the compact weather of the SSE snapshot and the "weather"
// event (the dashboard tile): status, now, today, 6 blocks of 2 hours and
// 3 days, of the same revision as GET /api/weather.
type Summary struct {
	Status      string        `json:"status"`
	Location    Location      `json:"location"`
	Loading     bool          `json:"loading,omitempty"`
	Error       string        `json:"error,omitempty"`
	Source      string        `json:"source,omitempty"`
	Model       string        `json:"model,omitempty"`
	Revision    int64         `json:"revision,omitempty"`
	FetchedAt   *time.Time    `json:"fetched_at,omitempty"`
	LastAttempt *time.Time    `json:"last_attempt,omitempty"`
	NextAttempt *time.Time    `json:"next_attempt,omitempty"`
	Current     *Current      `json:"current"`
	ExpectedNow *Hour         `json:"expected_now"`
	Today       *DayForecast  `json:"today"`
	Blocks      []Block       `json:"blocks"`
	Days        []DayForecast `json:"days"`
	Alerts      AlertFeed     `json:"alerts"`
	Rain        RainView      `json:"rain"`
	Attribution []Attribution `json:"attribution"`
}

// Summary returns the compact weather for the dashboard tile.
func (s *Service) Summary(ctx context.Context) (*Summary, error) {
	v, err := s.View(ctx)
	if err != nil {
		return nil, err
	}
	sum := &Summary{Status: v.Status, Location: v.Location, Loading: v.Forecast.Loading, Error: v.Forecast.Error, Source: v.Source, Model: v.Model,
		Revision: v.Revision, FetchedAt: v.FetchedAt, LastAttempt: v.Forecast.LastAttempt, NextAttempt: v.Forecast.NextAttempt,
		Current: v.Current, ExpectedNow: v.ExpectedNow, Today: v.Today, Blocks: blocks(v.Hours, s.now(), s.loc(), 6), Days: v.Days, Alerts: v.Alerts, Rain: v.Rain, Attribution: v.Attribution}
	if len(sum.Days) > 3 {
		sum.Days = sum.Days[:3]
	}
	return sum, nil
}

// blocks returns n blocks of 2 hours, the first at the first even local
// hour after now.
func blocks(hours []Hour, now time.Time, loc *time.Location, n int) []Block {
	out := []Block{}
	// whole hours step by step: on a DST day a local hour is skipped or
	// repeated, so every block starts at an even local hour
	even := func(t time.Time) time.Time {
		for t.In(loc).Hour()%2 == 1 {
			t = t.Add(time.Hour)
		}
		return t
	}
	at := even(now.Truncate(time.Hour).Add(time.Hour))
	byAt := map[int64]Hour{}
	for _, h := range hours {
		byAt[h.ValidAt.Unix()] = h
	}
	for ; len(out) < n; at = even(at.Add(2 * time.Hour)) {
		h, ok := byAt[at.Unix()]
		if !ok {
			break
		}
		b := Block{At: at.UTC(), TempC: h.TempC, Code: h.Code}
		for k := 1; k <= 2; k++ {
			x, ok := byAt[at.Add(time.Duration(k)*time.Hour).Unix()]
			if !ok {
				continue
			}
			if x.PrecipMM != nil {
				sum := *x.PrecipMM
				if b.PrecipMM != nil {
					sum += *b.PrecipMM
				}
				b.PrecipMM = &sum
			}
			if x.PrecipProb != nil && (b.PrecipProb == nil || *x.PrecipProb > *b.PrecipProb) {
				p := *x.PrecipProb
				b.PrecipProb = &p
			}
		}
		out = append(out, b)
	}
	return out
}

// fingerprint is what decides whether the tile changed.
func (s *Summary) fingerprint() string {
	return fmt.Sprintf("%s|%s|%d|%v|%s|%s|%s", s.Status, s.Location.Key, s.Revision, s.Loading, s.Error, s.Alerts.print(), s.Rain.print())
}

// print is the part of the nowcast that decides whether the tile changed:
// its state, its fetch and whether the last attempt failed.
func (r *RainView) print() string {
	at := ""
	if r.FetchedAt != nil {
		at = r.FetchedAt.Format(time.RFC3339)
	}
	return r.State + ":" + at + ":" + r.Refresh.Error
}
