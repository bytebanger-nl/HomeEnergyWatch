package weather

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"time"
)

// backoff is the wait after the 1st, 2nd, 3rd and later failure in a row
// (§5.3); a longer Retry-After of the source wins.
var backoff = []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 60 * time.Minute}

// job is the refresh schedule of one source: when it runs next, and how
// its last attempts went. Its fields are guarded by Service.live.mu; busy
// keeps it to one request at a time.
type job struct {
	every  time.Duration
	jitter time.Duration // ± around every

	busy sync.Mutex

	next        time.Time
	failures    int
	lastAttempt time.Time
	lastSuccess time.Time
	lastErr     string
	capped      bool   // the daily cap was reached; next is the next local day
	noKey       bool   // the last attempt needs a key (ErrNoKey)
	location    string // location of the last attempt
}

// due reports whether the job should run: never run, its time came, or
// the location changed since its last attempt.
func (j *job) due(now time.Time, location string) bool {
	return j.lastAttempt.IsZero() || !now.Before(j.next) || j.location != location
}

// done records an attempt.
func (j *job) done(now time.Time, location string, err error, loc *time.Location) {
	j.lastAttempt, j.location = now, location
	j.capped, j.noKey = false, errors.Is(err, ErrNoKey)
	switch {
	case err == nil:
		j.failures, j.lastErr, j.lastSuccess = 0, "", now
		d := j.every
		if j.jitter > 0 {
			d += time.Duration(rand.Int64N(int64(2*j.jitter))) - j.jitter
		}
		j.next = now.Add(d)
	case errors.Is(err, ErrDailyCap):
		j.capped, j.lastErr = true, errText(err)
		y, m, d := now.In(loc).Date()
		j.next = time.Date(y, m, d+1, 0, 1, 0, 0, loc)
	default:
		j.failures++
		j.lastErr = errText(err)
		wait := backoff[min(j.failures, len(backoff))-1]
		var he *HTTPError
		if errors.As(err, &he) && he.RetryAfter > wait {
			wait = min(he.RetryAfter, maxWait)
		}
		j.next = now.Add(wait)
	}
}

// errText describes a failed request for the user, without URLs or keys.
func errText(err error) string {
	var he *HTTPError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrDailyCap):
		return "daglimiet bereikt"
	case errors.Is(err, ErrNoKey):
		return "KNMI-sleutel nodig"
	case errors.As(err, &he):
		switch {
		case he.Status == 401 || he.Status == 403:
			return "sleutel geweigerd (HTTP " + strconv.Itoa(he.Status) + ")"
		case he.Status == 429:
			return "te veel verzoeken (HTTP 429)"
		default:
			return "de weerbron antwoordde met HTTP " + strconv.Itoa(he.Status)
		}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "geen antwoord (time-out na 20 s)"
	case errors.As(err, &ne):
		return "de weerbron is niet bereikbaar"
	default:
		return "onverwacht antwoord van de weerbron"
	}
}

// The jobs by name, as their state is stored.
const (
	jobForecast = "forecast"
	jobHours    = "hours"
	jobAlerts   = "alerts"
	jobNowcast  = "nowcast"
)

// jobState is the stored state of a job, so a restart neither asks a
// source again right away nor ignores a backoff or Retry-After.
type jobState struct {
	Location    string    `json:"location"`
	Next        time.Time `json:"next"`
	Failures    int       `json:"failures,omitempty"`
	LastAttempt time.Time `json:"last_attempt"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	LastErr     string    `json:"last_err,omitempty"`
	Capped      bool      `json:"capped,omitempty"`
	NoKey       bool      `json:"no_key,omitempty"`
	// hours only: the last 10-day look-back and the gaps tried per day
	Lookback string            `json:"lookback,omitempty"`
	Gaps     map[string]string `json:"gaps,omitempty"`
}

func (j *job) state() jobState {
	return jobState{Location: j.location, Next: j.next, Failures: j.failures, LastAttempt: j.lastAttempt, LastSuccess: j.lastSuccess,
		LastErr: j.lastErr, Capped: j.capped, NoKey: j.noKey}
}

// maxWait bounds every wait of a job: a Retry-After of days, or a stored
// next run far ahead (a clock that was wrong), never stops a source for
// longer than a day.
const maxWait = 24 * time.Hour

// restore takes over a stored state, with its next run at most maxWait
// from now. A state from the future (the clock went back) is ignored, so
// the job runs.
func (j *job) restore(st jobState, now time.Time) bool {
	if st.LastAttempt.After(now) {
		return false
	}
	if limit := now.Add(maxWait); st.Next.After(limit) {
		st.Next = limit
	}
	j.location, j.next, j.failures, j.lastAttempt, j.lastSuccess = st.Location, st.Next, st.Failures, st.LastAttempt, st.LastSuccess
	j.lastErr, j.capped, j.noKey = st.LastErr, st.Capped, st.NoKey
	return true
}

// backingOff reports whether the job waits after a failure or the daily
// cap.
func (j *job) backingOff(now time.Time) bool {
	return (j.failures > 0 || j.capped) && now.Before(j.next)
}

func jobKey(name string) string { return "weather_job_" + name }

func (s *Service) jobs() map[string]*job {
	return map[string]*job{jobForecast: &s.live.forecast, jobHours: &s.live.hours, jobAlerts: &s.live.alerts, jobNowcast: &s.live.nowcast}
}

// finish records an attempt of a job and stores its state.
func (s *Service) finish(ctx context.Context, name string, j *job, location string, err error) {
	s.live.mu.Lock()
	j.done(s.now(), location, err, s.loc())
	s.live.mu.Unlock()
	s.saveJob(ctx, name)
}

// saveJob stores the state of a job.
func (s *Service) saveJob(ctx context.Context, name string) {
	s.live.mu.Lock()
	st := s.jobs()[name].state()
	if name == jobHours {
		st.Lookback = s.live.lookback
		st.Gaps = maps.Clone(s.live.gaps)
	}
	s.live.mu.Unlock()
	b, _ := json.Marshal(st)
	if err := s.Store.SaveSetting(context.WithoutCancel(ctx), jobKey(name), string(b)); err != nil {
		s.Log.Warn("weer: status niet bewaard", "job", name, "err", err)
	}
}

// seed restores the jobs once, from their stored state or, without one
// (the first start after an update), from when the store last got data
// of the source.
func (s *Service) seed(ctx context.Context) {
	s.liveKick()
	s.live.seed.Do(func() {
		// the first caller's cancellation must not leave the jobs unrestored
		ctx := context.WithoutCancel(ctx)
		now := s.now()
		loc := s.Location(ctx)
		for name, j := range s.jobs() {
			var st jobState
			v, err := s.Store.Setting(ctx, jobKey(name))
			if err != nil || v == "" || json.Unmarshal([]byte(v), &st) != nil {
				var last time.Time
				key := loc.Key
				switch name {
				case jobForecast:
					if f, err := s.Store.LatestWeatherForecast(ctx, loc.Key, time.Time{}); err == nil && f != nil {
						last = f.FetchedAt
					}
				case jobHours:
					key = loc.MeasureKey()
					last, _ = s.Store.LastWeatherHoursFetch(ctx, key)
				case jobAlerts:
					last, _ = s.Store.WeatherAlertsChecked(ctx, loc.Key)
				case jobNowcast:
					if n, err := s.storedNowcast(ctx, loc.Key); err == nil && n != nil {
						last = n.FetchedAt
					}
				}
				if last.IsZero() {
					continue
				}
				s.live.mu.Lock()
				st = jobState{Location: key, Next: last.Add(j.every), LastAttempt: last, LastSuccess: last}
				s.live.mu.Unlock()
			}
			s.live.mu.Lock()
			if j.restore(st, now) && name == jobHours {
				s.live.lookback, s.live.gaps = st.Lookback, st.Gaps
			}
			s.live.mu.Unlock()
		}
	})
}
