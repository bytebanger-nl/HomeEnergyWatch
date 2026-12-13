package weather

import (
	"context"
	"maps"
	"strconv"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Refresh of the measured hours (§5.3, §5.4).
const (
	hoursEvery    = 6 * time.Hour
	hoursLookback = 10 * 24 * time.Hour // once a day: KNMI corrects afterwards
	// hoursBackfill is how far back the hours are fetched for a new
	// location: as far as the plugin history the thermal model learns from
	// (HWLOCAL_RETENTION_DAYS, 400 by default).
	hoursBackfill = 400 * 24 * time.Hour
	hoursChunk    = 92 * 24 * time.Hour // one backfill request
	// HoursCap is the daily cap of hour requests to the KNMI: 4 refreshes
	// and a look-back, up to 3 retries.
	HoursCap = 8
	// hoursReserve: backfill only while more requests than this are left
	// today, so the regular refreshes and retries keep theirs.
	hoursReserve = 3
	// modelHours: a forecast run's first hours that are stored as model
	// values in the history (where nothing is measured).
	modelHours = 2 * time.Hour
)

func (s *Service) hoursOn(ctx context.Context) bool {
	if s.Hours == nil {
		return false
	}
	if s.HoursOn != nil {
		return s.HoursOn(ctx)
	}
	return s.ForecastOn == nil || s.ForecastOn(ctx)
}

// runHours fetches the measured hours of the location: since the last
// stored hour (once a day the last 10 days, for corrections); then, while
// the daily cap leaves a reserve, one chunk of a gap inside the stored
// hours (after an outage or a key set late; each gap at most once a day)
// and one chunk of the history before the first stored hour, up to
// hoursBackfill.
func (s *Service) runHours(ctx context.Context, loc Location) error {
	j := &s.live.hours
	j.busy.Lock()
	defer j.busy.Unlock()
	now := s.now()
	to := now.UTC().Truncate(time.Hour)
	today := now.In(s.loc()).Format(time.DateOnly)
	key := loc.MeasureKey()
	first, last, err := s.Store.MeasuredWeatherSpan(ctx, key)
	if err == nil {
		from := to.Add(-hoursLookback)
		s.live.mu.Lock()
		lookedBack := s.live.lookback == key+" "+today
		s.live.mu.Unlock()
		if lookedBack && last.Add(-3*time.Hour).After(from) {
			from = last.Add(-3 * time.Hour)
		}
		err = s.fetchHours(ctx, loc, from, to)
		if err == nil && from.Equal(to.Add(-hoursLookback)) {
			s.live.mu.Lock()
			s.live.lookback = key + " " + today
			s.live.mu.Unlock()
		}
	}
	if ctx.Err() != nil && err != nil {
		return err
	}
	s.finish(ctx, jobHours, j, key, err)
	if err != nil {
		s.Log.Warn("KNMI-uurgegevens niet opgehaald", "station", loc.Station, "err", errText(err))
		return err
	}
	oldest := to.Add(-hoursBackfill)
	if s.HoursBudget.Remaining(ctx) > hoursReserve {
		s.fillGap(ctx, loc, oldest, to, today)
	}
	// the history before the first stored hour, a chunk at a time
	if first, _, err = s.Store.MeasuredWeatherSpan(ctx, key); err == nil && !first.IsZero() && first.After(oldest) &&
		s.HoursBudget.Remaining(ctx) > hoursReserve {
		from := first.Add(-hoursChunk)
		if from.Before(oldest) {
			from = oldest
		}
		if err := s.fetchHours(ctx, loc, from, first); err != nil && ctx.Err() == nil {
			s.Log.Info("KNMI-uurgegevens: eerdere historie niet opgehaald", "station", loc.Station, "err", errText(err))
		}
	}
	s.saveJob(ctx, jobHours)
	return nil
}

// hoursGapMin: shorter gaps between measured hours are left alone (a
// station misses an hour now and then; the look-back covers the last 10
// days).
const hoursGapMin = 6 * time.Hour

// fillGap fetches one chunk (the newest part) of the newest gap in the
// measured hours of [oldest, to-lookback] that is not marked for today. A
// gap the source has nothing for (an outage at the station) or that fails
// is marked, so it is asked at most once a day.
func (s *Service) fillGap(ctx context.Context, loc Location, oldest, to time.Time, today string) {
	key := loc.MeasureKey()
	gaps, err := s.Store.MeasuredWeatherGaps(ctx, key, oldest, to.Add(-hoursLookback), hoursGapMin)
	if err != nil {
		return
	}
	for _, g := range gaps {
		gap := key + " " + strconv.FormatInt(g.After.Unix(), 10)
		s.live.mu.Lock()
		tried := s.live.gaps[gap] == today
		s.live.mu.Unlock()
		if tried {
			continue
		}
		from := g.Before.Add(-time.Hour - hoursChunk)
		if from.Before(g.After) {
			from = g.After
		}
		err := s.fetchHours(ctx, loc, from, g.Before.Add(-time.Hour))
		if err != nil && ctx.Err() == nil {
			s.Log.Info("KNMI-uurgegevens: gat in de historie niet gevuld", "station", loc.Station, "err", errText(err))
		}
		// unchanged: nothing to get there today
		if after, qerr := s.Store.MeasuredWeatherGaps(ctx, key, g.After, g.Before, hoursGapMin); err != nil || (qerr == nil && len(after) == 1 && after[0] == g) {
			s.live.mu.Lock()
			if s.live.gaps == nil {
				s.live.gaps = map[string]string{}
			}
			maps.DeleteFunc(s.live.gaps, func(_, day string) bool { return day != today })
			s.live.gaps[gap] = today
			s.live.mu.Unlock()
		}
		return
	}
}

// fetchHours fetches and stores the measured hours ending in (from, to].
func (s *Service) fetchHours(ctx context.Context, loc Location, from, to time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout+5*time.Second)
	defer cancel()
	obs, err := s.Hours.Hours(ctx, loc.Station, from, to)
	if err != nil {
		return err
	}
	return s.saveObs(ctx, loc.MeasureKey(), obs)
}

// saveObs stores hours of the history (history: a MeasureKey) and reports
// a new or corrected measurement to OnHours under that measurement key.
func (s *Service) saveObs(ctx context.Context, history string, obs []Obs) error {
	now := s.now().UTC()
	rows := make([]store.WeatherHour, len(obs))
	for i, o := range obs {
		rows[i] = store.WeatherHour{At: o.At, TempC: o.TempC, RadWM2: o.RadWM2, WindMS: o.WindMS, RH: o.RH, Origin: o.Origin, Source: o.Source, FetchedAt: now}
	}
	changed, err := s.Store.SaveWeatherHours(ctx, history, rows)
	if err == nil && !changed.IsZero() && s.OnHours != nil {
		s.OnHours(history, changed)
	}
	return err
}

// modelObs returns the first hours of a forecast run as model values for
// the history.
func modelObs(f *Forecast) []Obs {
	var out []Obs
	for _, h := range f.Hours {
		if h.ValidAt.After(f.FetchedAt) || !h.ValidAt.After(f.FetchedAt.Add(-modelHours)) {
			continue
		}
		out = append(out, Obs{At: h.ValidAt, TempC: h.TempC, RadWM2: h.RadWM2, WindMS: h.WindMS, RH: h.RH, Origin: OriginModel, Source: f.Source})
	}
	return out
}

// HoursStatus returns the status of the measured hours of the current
// location. It only reads the store.
func (s *Service) HoursStatus(ctx context.Context) (FeedStatus, error) {
	loc := s.Location(ctx)
	st := FeedStatus{State: "ok"}
	st.Requests, st.Cap = s.HoursBudget.Used(ctx)
	if !s.hoursOn(ctx) {
		st.State = StateOff
		return st, nil
	}
	key := loc.MeasureKey()
	_, last, err := s.Store.MeasuredWeatherSpan(ctx, key)
	if err != nil {
		return st, err
	}
	if !last.IsZero() {
		st.Last = tptr(last)
		if hs, err := s.Store.WeatherHours(ctx, key, last.Add(-time.Hour), last); err == nil && len(hs) > 0 {
			st.Source = hs[len(hs)-1].Source
		}
	}
	s.liveKick()
	s.jobStatus(&st, &s.live.hours, key)
	s.live.mu.Lock()
	noKey := s.live.hours.noKey && s.live.hours.location == key
	s.live.mu.Unlock()
	switch {
	case noKey:
		st.State = "needs_key"
	case st.Error != "":
		st.State = StateError
	case last.IsZero():
		st.Loading = true
	}
	if m, ok := s.Hours.(interface{ KeyError() string }); ok {
		st.KeyError = m.KeyError()
	}
	return st, nil
}

// Observations returns the hours of the history of a location ending in
// (from, to], measured or model (Origin).
func (s *Service) Observations(ctx context.Context, location string, from, to time.Time) ([]Obs, error) {
	return s.ObservationsAsOf(ctx, location, from, to, time.Time{})
}

// ObservationsAsOf returns the hours of Observations that were stored at
// or before asOf (zero: all): what a prognosis made at asOf could have
// read. A KNMI correction overwrites an hour with a later fetch time, so
// the hour drops out of reads as of before it instead of showing a value
// not known then.
func (s *Service) ObservationsAsOf(ctx context.Context, location string, from, to, asOf time.Time) ([]Obs, error) {
	rows, err := s.Store.WeatherHoursAsOf(ctx, MeasureKeyOf(location), from, to, asOf)
	if err != nil {
		return nil, err
	}
	out := make([]Obs, len(rows))
	for i, r := range rows {
		out[i] = Obs{At: r.At, TempC: r.TempC, RadWM2: r.RadWM2, WindMS: r.WindMS, RH: r.RH, Origin: r.Origin, Source: r.Source}
	}
	return out, nil
}
