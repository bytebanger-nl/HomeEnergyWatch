package appliance

import (
	"context"
	"encoding/json"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// activityOf is the activity source of a stored appliance ("": none).
func activityOf(r store.ApplianceRow) string {
	var c struct {
		Activity *ActivityRef `json:"activity"`
	}
	if json.Unmarshal([]byte(r.Config), &c) != nil || c.Activity == nil {
		return ""
	}
	return c.Activity.PluginDeviceID
}

// activityID is the activity source of a configuration ("": none).
func activityID(c Config) string {
	if c.Activity == nil {
		return ""
	}
	return c.Activity.PluginDeviceID
}

// checkActivity checks the activity source of a configuration: a plugin
// device that can be one, with an on/off history, not the source of
// another appliance. An unchanged source is not checked again, so a source
// that disappeared does not block changing the rest.
func (s *Service) checkActivity(ctx context.Context, c Config, self string, others []Appliance) error {
	id := activityID(c)
	if id == "" {
		return nil
	}
	for _, o := range others {
		if o.Config.ID != self && activityID(o.Config) == id {
			return invalid("deze bron van activiteit is al gekoppeld aan %q", o.Config.Name)
		}
		if self != "" && o.Config.ID == self && activityID(o.Config) == id {
			return nil
		}
	}
	src, ok := s.activitySource(id)
	if !ok {
		return invalid("bron van activiteit niet gevonden; kies een airco")
	}
	has := false
	if src.OnMetric != "" {
		var err error
		if _, has, err = s.Store.LatestPluginSample(ctx, id, src.OnMetric); err != nil {
			return err
		}
	}
	if !has {
		return invalid("deze bron van activiteit heeft nog geen aan/uit-geschiedenis")
	}
	return nil
}

// activityStart is where the history of a newly chosen activity source is
// learned from: its oldest sample (BackfillStart). An unknown source
// starts now.
func (s *Service) activityStart(ctx context.Context, id string, now time.Time) (time.Time, error) {
	src, ok := s.activitySource(id)
	if !ok || src.OnMetric == "" {
		return BackfillStart(time.Time{}, false, now), nil
	}
	first, has, err := s.Store.FirstPluginSample(ctx, id, src.OnMetric)
	if err != nil {
		return time.Time{}, err
	}
	return BackfillStart(first, has, now), nil
}

// detectActivity runs the activity detection of a step on the appliance's
// activity source in [start, end) and reconciles it with the stored
// activity moments (DetectActivity). It reads from the local midnight
// before start, a period further back on a rewind, with plugin.OnLeadIn
// before that; the energy comes from the quarter hours of its own meter
// periods. A source that is not known (yet) analyses nothing: the
// watermark stays.
func (s *Service) detectActivity(ctx context.Context, a Appliance, start, end time.Time, rewind bool) (detection, error) {
	out := detection{safeTo: start}
	id := a.Config.Activity.PluginDeviceID
	src, ok := s.activitySource(id)
	if !ok || src.OnMetric == "" {
		return out, nil
	}
	loc := s.loc()
	// a stored period that runs across the start is detected again whole
	keep := start
	overl, err := s.Store.ApplianceEventsOverlapping(ctx, a.Config.ID, EventActivity, start, start.Add(time.Second), MaxCycle)
	if err != nil {
		return out, err
	}
	for _, e := range overl {
		keep = minTime(keep, e.Start)
	}
	keep = maxTime(keep.Truncate(QuarterStep), a.LearnFrom.Truncate(QuarterStep))
	lookback := QuarterStep
	if rewind {
		lookback = MaxCycle
	}
	from := localMidnight(keep.Add(-lookback), loc)
	read := from.Add(-plugin.OnLeadIn)
	in := ActivityInput{From: from, To: end, Keep: keep, DeviceID: id, Loc: loc}
	if in.On, err = s.activitySamples(ctx, id, src.OnMetric, read, end); err != nil {
		return out, err
	}
	if src.ModeMetric != "" {
		if in.Mode, err = s.activitySamples(ctx, id, src.ModeMetric, read, end); err != nil {
			return out, err
		}
	}
	first, has, err := s.Store.FirstPluginSample(ctx, id, src.OnMetric)
	if err != nil {
		return out, err
	}
	if has {
		in.HistoryFrom = first
	}
	for _, m := range a.Sources {
		if m.Shared || !m.overlaps(from, end) {
			continue
		}
		in.Metered = true
		lo, hi := maxTime(from, m.From), end
		if !m.To.IsZero() && m.To.Before(hi) {
			hi = m.To
		}
		qs, err := s.Store.Quarters(ctx, m.DeviceID, lo, hi)
		if err != nil {
			return out, err
		}
		in.Quarters = append(in.Quarters, qs...)
	}
	res := DetectActivity(in)
	for i := range res.Cycles {
		res.Cycles[i].ApplianceID = a.Config.ID
		res.Cycles[i].CreatedAt = s.now()
	}
	out.safeTo = res.SafeTo
	if out.coverage, err = s.keepPruned(ctx, a.Config.ID, res.Coverage, in.HistoryFrom); err != nil {
		return out, err
	}
	if res.SafeTo.After(res.ReplaceFrom) {
		stored, err := s.Store.ApplianceEvents(ctx, a.Config.ID, res.ReplaceFrom, res.SafeTo)
		if err != nil {
			return out, err
		}
		var old []Event
		for _, e := range fromEvents(stored) {
			if e.Origin == EventActivity {
				old = append(old, e)
			}
		}
		out.upsert, out.remove = Reconcile(old, res.Cycles, newID)
	}
	return out, nil
}

// activitySamples reads one metric of an activity source.
func (s *Service) activitySamples(ctx context.Context, id, metric string, from, to time.Time) ([]plugin.Sample, error) {
	rows, err := s.Store.PluginSamples(ctx, id, metric, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.Sample, 0, len(rows))
	for _, r := range rows {
		out = append(out, plugin.Sample{T: r.T, V: r.Value})
	}
	return out, nil
}

// keepPruned drops the coverage of a day that starts before the oldest
// sample of the activity source (historyFrom; zero: none) when the stored
// coverage of that day saw more: its samples were pruned with the minute
// data (HWLOCAL_RETENTION_DAYS), and what was observed then stays.
func (s *Service) keepPruned(ctx context.Context, id string, cov []Coverage, historyFrom time.Time) ([]Coverage, error) {
	if len(cov) == 0 {
		return cov, nil
	}
	loc := s.loc()
	var stored map[string]Coverage
	out := make([]Coverage, 0, len(cov))
	for _, c := range cov {
		day, err := time.ParseInLocation(time.DateOnly, c.Day, loc)
		if err != nil {
			return nil, err
		}
		if !historyFrom.IsZero() && !day.Before(historyFrom) {
			out = append(out, c)
			continue
		}
		if stored == nil {
			rows, err := s.Store.ApplianceCoverage(ctx, id, cov[0].Day, cov[len(cov)-1].Day)
			if err != nil {
				return nil, err
			}
			stored = map[string]Coverage{}
			for _, sc := range fromCoverage(rows) {
				stored[sc.Day] = sc
			}
		}
		if old, ok := stored[c.Day]; ok && old.measuredMinutes() > c.measuredMinutes() {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// activitySettled is how far an appliance with an activity source and no
// own meter can be analysed: up to its latest sample, or the meter settle
// when that is later (a plugin sample is
// final when stored; a run still on there stays open), not the quarter-hour
// settle of the meters (Settle, about an hour), so a new airco shows its
// moments soon. fallback (the meter settle) applies when the source is not
// known or has no samples.
// sampled reports whether the source has samples (false: fallback).
func (s *Service) activitySettled(ctx context.Context, device string, now, fallback time.Time) (horizon time.Time, sampled bool, err error) {
	src, ok := s.activitySource(device)
	if !ok || src.OnMetric == "" {
		return fallback, false, nil
	}
	latest, has, err := s.Store.LatestPluginSample(ctx, device, src.OnMetric)
	if err != nil || !has {
		return fallback, false, err
	}
	// never behind the meter settle: only ahead of it, up to the samples
	return maxTime(fallback, minTime(latest, now).Truncate(QuarterStep)), true, nil
}
