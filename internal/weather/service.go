package weather

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// NormalYears is the number of whole years the normal degree days are the
// mean of: recent enough to follow the warming climate, long enough to
// average out single winters.
const NormalYears = 20

// minNormalYears: with fewer years stored there are no normals (yet).
const minNormalYears = 10

// Service is the one owner of the weather in HEW. It keeps the days of the
// chosen station in the store and serves degree days from them, and it
// fetches the forecast for the station's location, its measured hours and
// the official warnings on one schedule with backoff and a daily cap per
// source. Screens, the advice and the thermal model
// only read what it stored (View, Summary, Latest, the Reader port); none
// of them asks a source.
type Service struct {
	Store  *store.Store
	Source Source
	Log    *slog.Logger
	Loc    *time.Location
	// Station returns the chosen station; nil or 0 is DefaultStation.
	Station func(ctx context.Context) int
	// Enabled reports whether degree days are used at all; when not, nothing
	// is fetched (nil: always).
	Enabled func(ctx context.Context) bool
	// Pause between requests while fetching the years before (default 2 s).
	Pause time.Duration

	// Forecasts is the forecast source (Open-Meteo), with its daily cap;
	// nil: no forecast.
	Forecasts      ForecastSource
	ForecastBudget *Budget
	// ForecastOn reports whether the forecast is fetched (the forecast
	// setting weather_forecast; nil: always).
	ForecastOn func(ctx context.Context) bool
	// Hours is the source of the measured hours (KNMI: the Data Platform
	// with a key, else the script), with its daily cap; nil: no hours.
	Hours       HourSource
	HoursBudget *Budget
	// HoursOn reports whether the hours are fetched (nil: when the forecast
	// is on; the thermal model adds "or a thermal zone exists").
	HoursOn func(ctx context.Context) bool
	// OnHours is called after a measured hour was stored for the first
	// time or corrected (location: its measurement source, a MeasureKey;
	// from: the first such hour), so a learner can analyse again from there.
	OnHours func(location string, from time.Time)
	// Alerts is the source of the official warnings (MeteoAlarm), with its
	// daily cap; nil: no warnings. AlertsOn reports whether they are fetched
	// (the forecast setting weather_alerts; nil: always).
	Alerts       AlertSource
	AlertsBudget *Budget
	AlertsOn     func(ctx context.Context) bool
	// Rain is the source of the rain nowcast (Buienradar), with its daily
	// cap; nil: no nowcast. RainOn reports whether it is fetched (the
	// forecast setting weather_nowcast; nil: always).
	Rain       RainSource
	RainBudget *Budget
	RainOn     func(ctx context.Context) bool
	// Geocoder looks up the place of a postcode (PDOK) for SetPlace; nil:
	// no lookup.
	Geocoder Geocoder
	// OnChange is called when what the dashboard tile shows changed: a new
	// revision, another state (SSE event "weather").
	OnChange func()
	// Now is the clock of the refresh and the states (nil: time.Now).
	Now func() time.Time

	live liveState

	placeMu     sync.Mutex
	placeLoaded bool
	placeSet    bool
	placeAt     Point // the stored place, rounded

	kick chan struct{}
	once sync.Once

	mu     sync.Mutex
	dayErr error     // the last Sync's error
	dayAt  time.Time // when the last Sync ended
	cache  *Degrees  // normals of the last computation, per station and year
	gen    int       // bumped when days were saved
	cgen   int
}

func (s *Service) station(ctx context.Context) int {
	if s.Station != nil {
		if id := s.Station(ctx); id != 0 {
			return id
		}
	}
	return DefaultStation
}

func (s *Service) loc() *time.Location {
	if s.Loc != nil {
		return s.Loc
	}
	return time.Local
}

func (s *Service) kickCh() chan struct{} {
	s.once.Do(func() { s.kick = make(chan struct{}, 1) })
	return s.kick
}

// Kick makes Run check now, e.g. after the station or a setting changed:
// the days are fetched, and a source whose location changed is asked
// again.
func (s *Service) Kick() {
	select {
	case s.kickCh() <- struct{}{}:
	default:
	}
	select {
	case s.liveKick() <- struct{}{}:
	default:
	}
}

// Run fetches the missing days at start, every 6 hours and after Kick, and
// keeps the forecast up to date beside it (runLive).
func (s *Service) Run(ctx context.Context) {
	go s.runLive(ctx)
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	for {
		if s.Enabled != nil && !s.Enabled(ctx) {
			// switched off: nothing to fetch
		} else if err := s.Sync(ctx, time.Now()); ctx.Err() == nil {
			s.mu.Lock()
			s.dayErr, s.dayAt = err, time.Now()
			s.mu.Unlock()
			if err != nil {
				s.Log.Warn("weergegevens KNMI niet opgehaald", "err", errText(err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.kickCh():
		}
	}
}

// span returns the days a Sync keeps: from 1 January NormalYears+1 years
// back (the normals plus the previous forecast period) up to yesterday.
func (s *Service) span(now time.Time) (from, to string) {
	n := now.In(s.loc())
	return time.Date(n.Year()-NormalYears-1, 1, 1, 0, 0, 0, 0, s.loc()).Format(time.DateOnly),
		n.AddDate(0, 0, -1).Format(time.DateOnly)
}

// Sync fetches the days of the station that are not stored yet: the recent
// days since the last stored one, and every year of the span that is not
// (almost) complete, newest first.
func (s *Service) Sync(ctx context.Context, now time.Time) error {
	station := s.station(ctx)
	from, to := s.span(now)
	_, last, err := s.Store.WeatherDayCount(ctx, station, from, to)
	if err != nil {
		return err
	}
	saved := 0
	save := func(f, t string) error {
		var days []Day
		src := SourceKNMIScript
		var err error
		if ds, ok := s.Source.(daysFrom); ok {
			days, src, err = ds.DaysFrom(ctx, station, f, t)
		} else {
			days, err = s.Source.Days(ctx, station, f, t)
		}
		if err != nil {
			return err
		}
		out := make([]store.WeatherDay, len(days))
		for i, d := range days {
			out[i] = store.WeatherDay{Day: d.Date, TempC: d.TempC}
		}
		saved += len(out)
		return s.Store.SaveWeatherDaysFrom(ctx, station, src, out)
	}
	// the recent days: KNMI publishes a day a day or two later, and may
	// still correct the last ones
	if last != "" && last < to {
		l, _ := time.ParseInLocation(time.DateOnly, last, s.loc())
		if err := save(l.AddDate(0, 0, -3).Format(time.DateOnly), to); err != nil {
			return err
		}
	}
	pause := s.Pause
	if pause == 0 {
		pause = 2 * time.Second
	}
	first, _ := time.ParseInLocation(time.DateOnly, from, s.loc())
	fetched := false
	for y := now.In(s.loc()).Year(); y >= first.Year(); y-- {
		yf := time.Date(y, 1, 1, 0, 0, 0, 0, s.loc()).Format(time.DateOnly)
		yt := time.Date(y, 12, 31, 0, 0, 0, 0, s.loc()).Format(time.DateOnly)
		if yt > to {
			yt = to
		}
		if yf > yt {
			continue
		}
		n, _, err := s.Store.WeatherDayCount(ctx, station, yf, yt)
		if err != nil {
			return err
		}
		want := daysBetween(yf, yt)
		if n >= want-3 { // a station may miss a day now and then
			continue
		}
		if fetched {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause):
			}
		}
		fetched = true
		if err := save(yf, yt); err != nil {
			return err
		}
	}
	if saved > 0 {
		s.mu.Lock()
		s.gen++
		s.mu.Unlock()
		s.Log.Info("weergegevens KNMI bijgewerkt", "station", station, "dagen", saved)
	}
	return nil
}

// daysFrom is a day source that tells which source served the days.
type daysFrom interface {
	DaysFrom(ctx context.Context, station int, from, to string) ([]Day, string, error)
}

func daysBetween(from, to string) int {
	f, _ := time.Parse(time.DateOnly, from)
	t, _ := time.Parse(time.DateOnly, to)
	return int(t.Sub(f).Hours()/24+0.5) + 1
}

// DegreeDays returns the degree days of the chosen station for the days of
// [from, to) that are measured, with the normals of the NormalYears whole
// years before the current one. It returns nil when too few years are
// stored for normals (the first fetch has not run, or KNMI is not
// reachable).
func (s *Service) DegreeDays(ctx context.Context, from, to time.Time) (*Degrees, error) {
	if s == nil {
		return nil, nil
	}
	station := s.station(ctx)
	year := time.Now().In(s.loc()).Year()
	s.mu.Lock()
	cached := s.cache
	if cached != nil && (cached.Station != station || cached.NormalTo != year-1 || s.cgen != s.gen) {
		cached = nil
	}
	gen := s.gen
	s.mu.Unlock()
	if cached == nil {
		nf, nt := year-NormalYears, year-1
		days, err := s.Store.WeatherDays(ctx, station, time.Date(nf, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), time.Date(nt, 12, 31, 0, 0, 0, 0, time.UTC).Format(time.DateOnly))
		if err != nil {
			return nil, err
		}
		years := map[string]bool{}
		dd := make(map[string]float64, len(days))
		cool := make(map[string]float64, len(days))
		for _, d := range days {
			years[d.Day[:4]] = true
			dd[d.Day] = degreeDaysOf(d)
			cool[d.Day] = CoolingDegreeDays(d.TempC)
		}
		if len(years) < minNormalYears {
			return nil, nil
		}
		cached = &Degrees{Station: station, StationName: StationName(station), Normal: normals(dd), CoolNormal: normals(cool), NormalFrom: nf, NormalTo: nt}
		s.mu.Lock()
		s.cache, s.cgen = cached, gen
		s.mu.Unlock()
	}
	loc := s.loc()
	days, err := s.Store.WeatherDays(ctx, station, from.In(loc).Format(time.DateOnly), to.In(loc).Add(-time.Nanosecond).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	out := *cached
	out.Actual = make(map[string]float64, len(days))
	out.CoolActual = make(map[string]float64, len(days))
	for _, d := range days {
		out.Actual[d.Day] = degreeDaysOf(d)
		out.CoolActual[d.Day] = CoolingDegreeDays(d.TempC)
		out.Last = d.Day
	}
	return &out, nil
}

func degreeDaysOf(d store.WeatherDay) float64 {
	t, err := time.Parse(time.DateOnly, d.Day)
	if err != nil {
		return 0
	}
	return DegreeDays(t.Month(), d.TempC)
}

// Status tells what is stored of the chosen station and how the weather
// sources are doing (Instellingen › Prognose).
type Status struct {
	Station     int    `json:"station"`
	StationName string `json:"station_name"`
	Days        int    `json:"days"` // stored days of the span
	Last        string `json:"last,omitempty"`
	// Ready: enough years for normal degree days.
	Ready bool `json:"ready"`
	// Location: where the forecast is asked for (the station, or the
	// user's place, rounded).
	Location Location `json:"location"`
	// Forecast: the refresh status of the forecast; Hours: of the measured
	// hours.
	Forecast FeedStatus `json:"forecast"`
	Hours    FeedStatus `json:"hours"`
	DayData  DayStatus  `json:"day_data"`
	// Alerts: the refresh status of the warnings; Nowcast: of the rain
	// nowcast.
	Alerts  FeedStatus `json:"alerts"`
	Nowcast FeedStatus `json:"nowcast"`
	// Suggested: with a place set, the station nearest to it.
	Suggested   *Nearest      `json:"suggested_station,omitempty"`
	Attribution []Attribution `json:"attribution"`
}

// DayStatus tells how fetching the daily means goes: State ok, needs_key
// (the KNMI script stopped and no key is set), error or off; Source of the
// last stored day; KeyError: why the KNMI Data Platform failed with the
// key while the script served instead.
type DayStatus struct {
	State     string     `json:"state"`
	Source    string     `json:"source,omitempty"`
	Last      string     `json:"last,omitempty"`
	Error     string     `json:"error,omitempty"`
	KeyError  string     `json:"key_error,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// dayStatus returns the status of the daily means.
func (s *Service) dayStatus(ctx context.Context, station int, last string) (DayStatus, error) {
	st := DayStatus{State: "ok", Last: last}
	if s.Enabled != nil && !s.Enabled(ctx) {
		st.State = StateOff
	}
	if last != "" {
		src, err := s.Store.WeatherDaySource(ctx, station, last)
		if err != nil {
			return st, err
		}
		st.Source = src
	}
	s.mu.Lock()
	err, at := s.dayErr, s.dayAt
	s.mu.Unlock()
	if !at.IsZero() {
		st.CheckedAt = tptr(at)
	}
	if st.State != StateOff && err != nil {
		st.State, st.Error = StateError, errText(err)
		if errors.Is(err, ErrNoKey) {
			st.State = "needs_key"
		}
	}
	if m, ok := s.Source.(interface{ KeyError() string }); ok {
		st.KeyError = m.KeyError()
	}
	return st, nil
}

// Status returns what is stored of the chosen station and the status of
// the sources. It only reads the store.
func (s *Service) Status(ctx context.Context) (Status, error) {
	station := s.station(ctx)
	from, to := s.span(time.Now())
	n, last, err := s.Store.WeatherDayCount(ctx, station, from, to)
	if err != nil {
		return Status{}, err
	}
	d, err := s.DegreeDays(ctx, time.Now(), time.Now())
	if err != nil {
		return Status{}, err
	}
	st := Status{Station: station, StationName: StationName(station), Days: n, Last: last, Ready: d != nil, Location: s.Location(ctx), Attribution: s.Attribution()}
	if st.Forecast, err = s.ForecastStatus(ctx); err != nil {
		return st, err
	}
	if st.Hours, err = s.HoursStatus(ctx); err != nil {
		return st, err
	}
	if st.DayData, err = s.dayStatus(ctx, station, last); err != nil {
		return st, err
	}
	ps := s.PlaceStatus(ctx)
	st.Suggested = ps.Suggested
	r, err := s.RainView(ctx)
	if err != nil {
		return st, err
	}
	st.Nowcast = r.Refresh
	a, err := s.AlertsView(ctx)
	st.Alerts = a.Refresh
	return st, err
}

// DailyMeans returns the daily mean temperature of the chosen station per
// local day (YYYY-MM-DD) for the stored days of [from, to).
func (s *Service) DailyMeans(ctx context.Context, from, to time.Time) (map[string]float64, error) {
	out := map[string]float64{}
	if s == nil {
		return out, nil
	}
	loc := s.loc()
	days, err := s.Store.WeatherDays(ctx, s.station(ctx), from.In(loc).Format(time.DateOnly), to.In(loc).Add(-time.Nanosecond).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	for _, d := range days {
		out[d.Day] = d.TempC
	}
	return out, nil
}

// MeanTemp returns the mean of the daily mean temperatures of the chosen
// station over the days of [from, to) that are stored, with the station's
// name; nil when none are stored.
func (s *Service) MeanTemp(ctx context.Context, from, to time.Time) (*float64, string, error) {
	if s == nil {
		return nil, "", nil
	}
	station := s.station(ctx)
	loc := s.loc()
	days, err := s.Store.WeatherDays(ctx, station, from.In(loc).Format(time.DateOnly), to.In(loc).Add(-time.Nanosecond).Format(time.DateOnly))
	if err != nil || len(days) == 0 {
		return nil, StationName(station), err
	}
	sum := 0.0
	for _, d := range days {
		sum += d.TempC
	}
	avg := sum / float64(len(days))
	return &avg, StationName(station), nil
}
