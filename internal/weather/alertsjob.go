package weather

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Refresh of the official warnings (§5.3b).
const (
	alertsEvery = 15 * time.Minute
	// AlertsCap is the daily cap of requests to MeteoAlarm: 96 checks, the
	// manual refreshes and the full messages of new warnings.
	AlertsCap = 120
	// alertsNoneFor: "no warnings" is only said this long after a
	// successful check; after that it is "unknown".
	alertsNoneFor = time.Hour
	// alertsAhead: announced warnings are shown this far ahead.
	alertsAhead = 48 * time.Hour
	// alertsKeep: expired warnings are kept this long.
	alertsKeep = 7 * 24 * time.Hour
)

// The states of the warnings, strictly apart: never "none" without a
// recent successful check.
const (
	AlertsActive  = "active"
	AlertsNone    = "none"
	AlertsUnknown = "unknown"
)

// ErrNoRegion: the location has no MeteoAlarm region (and no region
// name) to look for warnings in. Never "no warnings": the state stays
// unknown.
var ErrNoRegion = errors.New("geen waarschuwingsregio bekend voor deze locatie")

func (s *Service) alertsOn(ctx context.Context) bool {
	if s.Alerts == nil {
		return false
	}
	return s.AlertsOn == nil || s.AlertsOn(ctx)
}

// runAlerts checks the warnings of the location and stores them.
func (s *Service) runAlerts(ctx context.Context, loc Location) error {
	j := &s.live.alerts
	j.busy.Lock()
	defer j.busy.Unlock()
	area := AreaFor(loc)
	var set AlertSet
	var err error
	if len(area.Regions) == 0 && len(area.Names) == 0 {
		// nothing to match a warning on: an empty answer would read as
		// "no warnings"
		err = ErrNoRegion
	} else {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		set, err = s.Alerts.Alerts(rctx, area)
		cancel()
	}
	if err == nil {
		now := s.now()
		rows := make([]store.WeatherAlert, len(set.Alerts))
		for i, a := range set.Alerts {
			rows[i] = store.WeatherAlert{ID: a.ID, Source: a.Source, Sender: a.Sender, SenderName: a.SenderName, MsgType: a.MsgType,
				Sent: a.Sent, Onset: a.Onset, Expires: a.Expires, Level: a.Level, Color: a.Color, Type: a.Type, Event: a.Event,
				Headline: a.Headline, Description: a.Description, Instruction: a.Instruction, AreaDesc: a.AreaDesc, Web: a.Web, Refs: a.Refs}
		}
		checked := set.CheckedAt
		if checked.IsZero() {
			checked = now
		}
		// an answer older than the stored check is refused there
		// (store.ErrStaleAlertCheck): the stored state stays and counts as
		// a failed attempt
		err = s.Store.SaveWeatherAlerts(ctx, loc.Key, rows, checked, now.Add(-alertsKeep))
	}
	if ctx.Err() != nil && err != nil {
		return err
	}
	s.finish(ctx, jobAlerts, j, loc.Key, err)
	if err != nil {
		s.Log.Warn("weerwaarschuwingen niet opgehaald", "err", errText(err))
	}
	return err
}

// AlertFeed is the state of the official warnings of the location with
// the current ones (active first, then announced within 48 hours).
type AlertFeed struct {
	// State: active (warnings), none (no warnings, checked within the last
	// hour and the last attempt succeeded), unknown (not checked recently,
	// never, the last attempt failed or the location has no region) or off.
	State     string     `json:"state"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	AgeS      *int64     `json:"age_s,omitempty"`
	// Level: the highest level of the current warnings.
	Level   int        `json:"level,omitempty"`
	Alerts  []Alert    `json:"alerts"`
	Refresh FeedStatus `json:"refresh"`
}

// AlertsView returns the warnings of the current location. It only reads
// the store.
func (s *Service) AlertsView(ctx context.Context) (AlertFeed, error) {
	loc := s.Location(ctx)
	f := AlertFeed{State: StateOff, Alerts: []Alert{}}
	f.Refresh.Requests, f.Refresh.Cap = s.AlertsBudget.Used(ctx)
	if !s.alertsOn(ctx) {
		f.Refresh.State = StateOff
		return f, nil
	}
	now := s.now()
	checked, err := s.Store.WeatherAlertsChecked(ctx, loc.Key)
	if err != nil {
		return f, err
	}
	rows, err := s.Store.CurrentWeatherAlerts(ctx, loc.Key, now, now.Add(alertsAhead))
	if err != nil {
		return f, err
	}
	for _, r := range rows {
		a := Alert{ID: r.ID, Source: r.Source, Sender: r.Sender, SenderName: r.SenderName, MsgType: r.MsgType, Sent: r.Sent, Onset: r.Onset,
			Expires: r.Expires, Level: r.Level, Color: r.Color, Type: r.Type, Event: r.Event, Headline: r.Headline, Description: r.Description,
			Instruction: r.Instruction, AreaDesc: r.AreaDesc, Web: r.Web, Refs: r.Refs}
		a.Active = a.Onset == nil || !a.Onset.After(now)
		f.Alerts = append(f.Alerts, a)
		f.Level = max(f.Level, a.Level)
	}
	sort.SliceStable(f.Alerts, func(i, j int) bool { return f.Alerts[i].Active && !f.Alerts[j].Active })
	if !checked.IsZero() {
		f.CheckedAt = tptr(checked)
		age := int64(now.Sub(checked) / time.Second)
		f.AgeS = &age
	}
	switch {
	case len(f.Alerts) > 0:
		f.State = AlertsActive
	case !checked.IsZero() && now.Sub(checked) <= alertsNoneFor:
		f.State = AlertsNone
	default:
		f.State = AlertsUnknown
	}
	f.Refresh.State = "ok"
	s.liveKick()
	s.jobStatus(&f.Refresh, &s.live.alerts, loc.Key)
	if f.Refresh.Error != "" {
		f.Refresh.State = StateError
		// a failed last attempt (no connection, refused, no region) never
		// reads as "no warnings"
		if f.State == AlertsNone {
			f.State = AlertsUnknown
		}
	}
	return f, nil
}

// alertsPrint is the part of the warnings that decides whether the tile
// changed.
func (f *AlertFeed) print() string {
	ids := make([]string, len(f.Alerts))
	for i, a := range f.Alerts {
		ids[i] = a.ID
		if a.Active {
			ids[i] += "*"
		}
	}
	return f.State + ":" + strings.Join(ids, ",")
}
