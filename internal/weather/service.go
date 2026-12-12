package weather

import (
	"context"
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

// Source fetches days of a station (KNMI).
type Source interface {
	Days(ctx context.Context, station int, from, to string) ([]Day, error)
}

// Service keeps the days of the chosen station in the store and serves
// degree days from them. Run fetches what is missing.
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

	kick chan struct{}
	once sync.Once

	mu    sync.Mutex
	cache *Degrees // normals of the last computation, per station and year
	gen   int      // bumped when days were saved
	cgen  int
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

// Kick makes Run fetch now, e.g. after the station changed.
func (s *Service) Kick() {
	select {
	case s.kickCh() <- struct{}{}:
	default:
	}
}

// Run fetches the missing days at start, every 6 hours and after Kick.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	for {
		if s.Enabled != nil && !s.Enabled(ctx) {
			// switched off: nothing to fetch
		} else if err := s.Sync(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.Log.Warn("weergegevens KNMI niet opgehaald", "err", err)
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
		days, err := s.Source.Days(ctx, station, f, t)
		if err != nil {
			return err
		}
		out := make([]store.WeatherDay, len(days))
		for i, d := range days {
			out[i] = store.WeatherDay{Day: d.Date, TempC: d.TempC}
		}
		saved += len(out)
		return s.Store.SaveWeatherDays(ctx, station, out)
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

// Status tells what is stored of the chosen station.
type Status struct {
	Station     int    `json:"station"`
	StationName string `json:"station_name"`
	Days        int    `json:"days"` // stored days of the span
	Last        string `json:"last,omitempty"`
	// Ready: enough years for normal degree days.
	Ready bool `json:"ready"`
}

// Status returns what is stored of the chosen station.
func (s *Service) Status(ctx context.Context) (Status, error) {
	station := s.station(ctx)
	from, to := s.span(time.Now())
	n, last, err := s.Store.WeatherDayCount(ctx, station, from, to)
	if err != nil {
		return Status{}, err
	}
	d, err := s.DegreeDays(ctx, time.Now(), time.Now())
	return Status{Station: station, StationName: StationName(station), Days: n, Last: last, Ready: d != nil}, err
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
