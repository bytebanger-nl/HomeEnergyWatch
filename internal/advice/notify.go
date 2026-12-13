package advice

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
)

// notifiedKey is the settings-table key of the notices already sent: one key
// per appliance (the id of its #143 profile after the migration) and start
// day.
const notifiedKey = "advice_notified"

// Notice is one notification: the cheapest run of a profile starts soon, and
// the shift is worth it as a final (not provisional, not conditional) cost.
type Notice struct {
	ProfileID string
	// ZoneID is set for a climate notice (a thermal zone instead of an
	// appliance).
	ZoneID  string
	Profile string
	Title   string
	Body    string
	Tag     string
	Start   time.Time
	// Key identifies the notice (profile and start day); it is recorded before
	// the notice is sent.
	Key string
}

// noticeKey is the profile and the local day of the run's start.
func noticeKey(profileID string, start time.Time, loc *time.Location) string {
	return profileID + "|" + start.In(loc).Format("2006-01-02")
}

// Notices returns the notices due at now, one per profile at most. A run that
// starts within NoticeLead, on any day in the advice (so a run just after
// midnight is found before midnight), and whose best shift is final, is due
// unless sent has its key.
func Notices(res *Result, now time.Time, loc *time.Location, sent map[string]bool) []Notice {
	var out []Notice
	for _, pa := range res.Profiles {
		p := pa.Profile
		if !p.Notify || pa.Status != "ok" {
			continue
		}
	days:
		for _, d := range pa.Days {
			if d.Best == nil || d.Provisional || d.Conditional || !d.ShiftAdvised {
				continue
			}
			start := d.Best.Start
			if start.Before(now) || start.Sub(now) > NoticeLead {
				continue
			}
			key := noticeKey(p.ID, start, loc)
			if sent[key] {
				break days
			}
			out = append(out, Notice{
				ProfileID: p.ID,
				Profile:   p.Name,
				Title:     "Energieadvies: " + p.Name,
				// the notice names the assumption its final cost rests on
				Body: fmt.Sprintf("Start om %s: %s voor de run, %s minder dan %s (aanname: alleen stroom van het net).",
					start.In(loc).Format("15:04"), euro(d.Best.EUR), euro(d.SavingEUR), compared(d.ReferenceKind)),
				Tag:   "advice-" + p.ID,
				Start: start,
				Key:   key,
			})
			break days
		}
	}
	return append(out, climateNotices(res, now, loc, sent)...)
}

// climateNotices returns the due climate notices: a firm advice (not
// conditional) of a zone that asked for notifications, whose action is
// within NoticeLead; one per zone per day. The threshold is part of the
// gate; the amounts are expected, never a saving.
func climateNotices(res *Result, now time.Time, loc *time.Location, sent map[string]bool) []Notice {
	var out []Notice
	for _, c := range res.Climate {
		a := c.Advice
		if !c.Notify || c.Gate != ClimateFirm || a == nil || a.Conditional || a.ActAt == nil {
			continue
		}
		at := *a.ActAt
		if at.Before(now.Add(-ClockStep)) || at.Sub(now) > NoticeLead {
			continue
		}
		key := noticeKey("climate:"+c.ZoneID, at, loc)
		if sent[key] {
			continue
		}
		out = append(out, Notice{ZoneID: c.ZoneID, Profile: c.Zone, Title: "Klimaatadvies: " + c.Zone, Body: climateBody(c, loc),
			Tag: "climate-" + c.ZoneID, Start: at, Key: key})
	}
	return out
}

// climateBody is the text of a climate notice.
func climateBody(c ClimateAdvice, loc *time.Location) string {
	a := c.Advice
	what := sourceName(kindOf(a.Source))
	var act string
	switch a.Name {
	case StrategyPause:
		act = fmt.Sprintf("Zet de %s nu uit en om %s weer aan", what, a.Start.In(loc).Format("15:04"))
	case StrategyPrecool:
		act = fmt.Sprintf("Koel met de %s vanaf %s voor", what, a.Start.In(loc).Format("15:04"))
	default:
		act = fmt.Sprintf("Zet de %s om %s aan", what, a.Start.In(loc).Format("15:04"))
		if r := c.Reference; r != nil && r.Start != nil {
			act += " in plaats van " + r.Start.In(loc).Format("15:04")
		}
	}
	goal := ""
	if t := c.Target; t != nil {
		goal = fmt.Sprintf(": %s °C om %s verwacht", strings.Replace(fmt.Sprintf("%.1f", t.TargetC), ".", ",", 1), t.At.In(loc).Format("15:04"))
	}
	return fmt.Sprintf("%s%s, ca. %s verwacht voordeel (conservatief scenario %s).", act, goal,
		euro(deref(a.ExpectedAdvantage.Median)), euro(deref(a.ExpectedAdvantage.Conservative)))
}

// kindOf is the kind of a source key ("airco:<device>").
func kindOf(key string) string {
	kind, _, _ := strings.Cut(key, ":")
	return kind
}

// compared names what the saving of a notice is measured against: the
// usual start of the appliance, or starting at once.
func compared(kind string) string {
	if kind == RefUsual {
		return "je gebruikelijke start"
	}
	return "direct starten"
}

// euro formats an amount in Dutch notation: "€ 0,23".
func euro(v float64) string {
	return "€ " + strings.Replace(fmt.Sprintf("%.2f", v), ".", ",", 1)
}

// Notifier sends the due notices. Each notice is recorded as sent before it
// is handed to Send, so a notice is sent at most once: a crash or a failed
// record sends nothing, and a failed delivery is logged and not retried.
type Notifier struct {
	// Env builds the sources for the settings; an error skips the pass.
	Env   func(set Settings) (Env, error)
	Store *store.Store
	// Send delivers one notice (Web Push to the subscribed apps).
	Send func(ctx context.Context, n Notice) error
	Loc  *time.Location
	Log  *slog.Logger
	Now  func() time.Time
}

// Tick runs one pass: it builds the advice from the current settings, and for
// each due notice re-reads the settings (the profile must still be on), records
// the notice and sends it.
func (n *Notifier) Tick(ctx context.Context) error {
	now := n.Now()
	set, err := LoadStored(ctx, n.Store)
	if err != nil {
		return err
	}
	env, err := n.Env(set.Settings)
	if err != nil {
		return nil // no meter (yet): nothing to decide
	}
	apps, err := env.Appliances(ctx)
	if err != nil {
		return err
	}
	if env.Log == nil {
		env.Log = n.Log
	}
	zones, err := climateZones(ctx, env)
	if err != nil {
		// the climate zones fail alone: the appliance notices go on
		n.Log.Warn("klimaatzones niet gelezen; geen klimaatmeldingen", "err", err)
		zones = nil
	}
	if !anyNotify(apps) && !anyZoneNotify(zones) {
		return nil
	}
	res, err := Build(ctx, env, set.Settings, now, n.Loc)
	if err != nil {
		return err
	}
	sent, err := loadNotified(ctx, n.Store)
	if err != nil {
		return err
	}
	pruneNotified(sent, now, n.Loc)
	for _, notice := range Notices(res, now, n.Loc, sent) {
		if notice.ZoneID != "" && !stillNotifyZone(ctx, env, notice.ZoneID) || notice.ZoneID == "" && !stillNotify(ctx, env, notice.ProfileID) {
			continue
		}
		sent[notice.Key] = true
		if err := saveNotified(ctx, n.Store, sent); err != nil {
			delete(sent, notice.Key)
			n.Log.Warn("energieadvies melding niet vastgelegd; niet verstuurd", "profiel", notice.Profile, "err", err)
			continue
		}
		if err := n.Send(ctx, notice); err != nil {
			n.Log.Warn("energieadvies melding niet afgeleverd", "profiel", notice.Profile, "err", err)
		}
	}
	return nil
}

// stillNotify reports whether the appliance still exists and still asks
// for a notification in its stored configuration.
func stillNotify(ctx context.Context, env Env, id string) bool {
	apps, err := env.Appliances(ctx)
	if err != nil {
		return false
	}
	for _, e := range apps {
		if e.Config.ID == id {
			return e.Config.Notify
		}
	}
	return false
}

// Run calls Tick every interval until ctx ends.
func (n *Notifier) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := n.Tick(ctx); err != nil {
				n.Log.Warn("energieadvies", "err", err)
			}
		}
	}
}

// climateZones lists the thermal zones (none without the climate port).
func climateZones(ctx context.Context, env Env) ([]thermal.ZoneView, error) {
	if env.Climate == nil {
		return nil, nil
	}
	return env.Climate.Zones(ctx)
}

func anyZoneNotify(zones []thermal.ZoneView) bool {
	for _, z := range zones {
		if z.Config.Comfort.Notify {
			return true
		}
	}
	return false
}

// stillNotifyZone reports whether the zone still exists and still asks for
// a notification.
func stillNotifyZone(ctx context.Context, env Env, id string) bool {
	zones, err := climateZones(ctx, env)
	if err != nil {
		return false
	}
	for _, z := range zones {
		if z.Config.ID == id {
			return z.Config.Comfort.Notify
		}
	}
	return false
}

func anyNotify(apps []appliance.Effective) bool {
	for _, e := range apps {
		if e.Config.Notify {
			return true
		}
	}
	return false
}

// pruneNotified drops the keys of days before yesterday: only the notices of
// today and tomorrow can still be due.
func pruneNotified(sent map[string]bool, now time.Time, loc *time.Location) {
	floor := now.In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	for k := range sent {
		if day := k[strings.LastIndex(k, "|")+1:]; day < floor {
			delete(sent, k)
		}
	}
}

// aliasNotified copies the keys of the notices sent under an old
// appliance id to its new id (renamed: old to new) in the stored JSON raw,
// so a renamed appliance is not notified again for a day it already was.
// The old keys stay: they may belong to the appliance that has that id now.
func aliasNotified(raw string, renamed map[string]string) (string, error) {
	sent := map[string]bool{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &sent); err != nil {
			return "", err
		}
	}
	var add []string
	for k := range sent {
		if i := strings.LastIndex(k, "|"); i >= 0 {
			if to, ok := renamed[k[:i]]; ok {
				add = append(add, to+k[i:])
			}
		}
	}
	for _, k := range add {
		sent[k] = true
	}
	out, err := json.Marshal(sent)
	return string(out), err
}

func loadNotified(ctx context.Context, st *store.Store) (map[string]bool, error) {
	out := map[string]bool{}
	raw, err := st.Setting(ctx, notifiedKey)
	if err != nil || raw == "" {
		return out, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func saveNotified(ctx context.Context, st *store.Store, sent map[string]bool) error {
	raw, err := json.Marshal(sent)
	if err != nil {
		return err
	}
	return st.SaveSetting(ctx, notifiedKey, string(raw))
}
