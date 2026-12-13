package weather

import (
	"context"
	"encoding/json"
	"time"
)

// Refresh of the rain nowcast. Buienradar updates it every 5 minutes; HEW
// asks as often, one request at a time, with the backoff of every source.
const (
	nowcastEvery  = 5 * time.Minute
	nowcastJitter = 20 * time.Second
	// NowcastCap is the daily cap of requests to Buienradar: a fetch is
	// two (the documented URL answers with a redirect, followed through
	// the same budget), 288 fetches every 5 minutes (300 on the 25-hour
	// day DST ends), plus the manual refreshes and a few retries (a retry
	// waits at least as long as the regular interval, so it takes a
	// regular fetch's place).
	NowcastCap = 640
)

// nowcastKey is the store key of the last nowcast (one row: a nowcast is
// expired after 30 minutes, so only the last one is worth keeping; a
// restart shows it until then).
const nowcastKey = "weather_nowcast"

func (s *Service) rainOn(ctx context.Context) bool {
	return s.Rain != nil && (s.RainOn == nil || s.RainOn(ctx))
}

// runNowcast fetches the nowcast of the location and stores it.
func (s *Service) runNowcast(ctx context.Context, loc Location) error {
	j := &s.live.nowcast
	j.busy.Lock()
	defer j.busy.Unlock()
	rctx, cancel := context.WithTimeout(ctx, requestTimeout+5*time.Second)
	n, err := s.Rain.Nowcast(rctx, loc)
	cancel()
	if err == nil && (n == nil || len(n.Slots) == 0) {
		err = ErrNoNowcast
	}
	if err == nil {
		n.Location, n.FetchedAt = loc.Key, s.now().UTC().Truncate(time.Second)
		b, _ := json.Marshal(n)
		err = s.Store.SaveSetting(context.WithoutCancel(ctx), nowcastKey, string(b))
	}
	if ctx.Err() != nil && err != nil {
		return err
	}
	s.finish(ctx, jobNowcast, j, loc.Key, err)
	if err != nil {
		s.Log.Warn("neerslagverwachting niet opgehaald", "err", errText(err))
	}
	s.publish(ctx)
	return err
}

// storedNowcast returns the last nowcast of a location; nil when none (or
// only one of another location) is stored.
func (s *Service) storedNowcast(ctx context.Context, location string) (*Nowcast, error) {
	v, err := s.Store.Setting(ctx, nowcastKey)
	if err != nil || v == "" {
		return nil, err
	}
	var n Nowcast
	if json.Unmarshal([]byte(v), &n) != nil || n.Location != location {
		return nil, nil
	}
	return &n, nil
}

// nowcastState returns the state of a nowcast fetched at fetched (zero:
// none) at now.
func nowcastState(on bool, fetched, now time.Time) string {
	switch age := now.Sub(fetched); {
	case !on:
		return StateOff
	case fetched.IsZero():
		return StateError
	case age > NowcastExpireAfter:
		return StateExpired
	case age > NowcastFreshFor:
		return StateStale
	default:
		return StateFresh
	}
}

// RainView is the rain nowcast of the location as the API serves it:
// fresh (at most 15 minutes old), stale (at most 30: shown with its age,
// the slots that passed dropped), expired or error (every slot unknown) or
// off (no slots). The outlook is seen from now; it is unknown, never dry,
// where the nowcast has no value.
type RainView struct {
	State     string     `json:"state"`
	Source    string     `json:"source,omitempty"`
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	AgeS      *int64     `json:"age_s,omitempty"`
	RainOutlook
	Refresh     FeedStatus    `json:"refresh"`
	Attribution []Attribution `json:"attribution"`
}

// RainView returns the rain nowcast of the current location, seen from
// now. It only reads the store: automations and screens use this, never
// the source.
func (s *Service) RainView(ctx context.Context) (RainView, error) {
	now := s.now()
	loc := s.Location(ctx)
	v := RainView{Attribution: []Attribution{}}
	if a, ok := s.Rain.(attributed); ok {
		v.Attribution = a.Attribution()
	}
	v.Refresh.Requests, v.Refresh.Cap = s.RainBudget.Used(ctx)
	if !s.rainOn(ctx) {
		v.State, v.Refresh.State = StateOff, StateOff
		v.Slots, v.Periods = []RainSlot{}, []RainPeriod{}
		return v, nil
	}
	n, err := s.storedNowcast(ctx, loc.Key)
	if err != nil {
		return v, err
	}
	var fetched time.Time
	if n != nil {
		fetched = n.FetchedAt
		v.Source, v.FetchedAt = n.Source, tptr(fetched)
		age := int64(now.Sub(fetched) / time.Second)
		v.AgeS = &age
	}
	v.State = nowcastState(true, fetched, now)
	v.Refresh.State = v.State
	s.liveKick()
	s.jobStatus(&v.Refresh, &s.live.nowcast, loc.Key)
	if n == nil {
		v.Refresh.Loading = v.Refresh.Error == ""
	}
	if v.State == StateExpired || v.State == StateError {
		n = nil // too old or none: every slot unknown, never dry
	}
	v.RainOutlook = Outlook(n, now)
	return v, nil
}
