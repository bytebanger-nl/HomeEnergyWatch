package thermal

import (
	"context"
	"math"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Step runs one bounded analysis of a zone (§5.4): detect from the dirty
// range or the watermark for at most ChunkDays, learn from the stored
// episodes with the new ones, and publish episodes and profile in one
// transaction, only when no reset, re-analysis or change of the user came
// in between. A step that found nothing new only moves the watermark (no
// new revision). more reports that the zone still needs analysing.
func (s *Service) Step(ctx context.Context, id string) (more bool, err error) {
	state, err := s.Store.ThermalZone(ctx, id)
	if err != nil {
		return false, err
	}
	z, err := zoneOf(state.Row)
	if err != nil {
		return false, err
	}
	prow := state.Profile
	s.mu.Lock()
	if s.state == nil {
		s.state = map[string]*learnState{}
	}
	st := s.state[id]
	if st == nil {
		st = &learnState{seq: prow.DirtySeq, watermark: prow.AnalysedTo, location: weather.MeasureKeyOf(z.Config.Location)}
		s.state[id] = st
	}
	dirty, from0, seq0, gen0 := st.dirty, st.from, st.seq, st.gen
	s.mu.Unlock()

	// another measurement source (station): learning starts over, the
	// history of the old one stays under its own key. A zone stored with a
	// forecast key compares by its source, so moving the point never does.
	if loc := s.location(ctx); loc != "" && weather.MeasureKeyOf(z.Config.Location) != loc {
		return true, s.relocate(ctx, z, loc)
	}

	now := s.now()
	horizon := now.Add(-Margin).Truncate(Block)
	start := prow.AnalysedTo
	if dirty && from0.Before(start) {
		start = from0
	}
	if start.Before(z.LearnFrom) {
		start = z.LearnFrom
	}
	start = start.Truncate(Block)
	end := start.AddDate(0, 0, ChunkDays)
	if end.After(horizon) {
		end = horizon
	}
	if end.Before(start) {
		end = start
	}
	s.mu.Lock()
	st.inflight, st.inflightT, st.afterSet = true, end, false
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		st.inflight = false
		s.mu.Unlock()
	}()

	devices := s.devices()
	rd := reader{st: s.Store, weather: s.Weather, devices: devices}
	det := DetectResult{SafeTo: start}
	if end.After(start) {
		data, err := rd.readZone(ctx, z, start.Add(-readBack), end)
		if err != nil {
			return false, err
		}
		det = Detect(DetectInput{From: start, To: end, Temps: data.temps, Outdoor: data.outdoor, Sources: data.sources,
			CVUnknown: z.Config.CVUnknown(), Loc: s.loc()})
	}
	stored, err := s.Store.ThermalEpisodes(ctx, id, start, det.SafeTo)
	if err != nil {
		return false, err
	}
	prev := decodeProfile(prow.Profile)
	current := prev != nil && prev.LearnEpoch == z.LearnEpoch && prev.Epoch == prow.Epoch
	tested := current && prev.Backtest != nil && prev.Backtest.HorizonsAt != nil && now.Sub(*prev.Backtest.HorizonsAt) < BacktestEvery
	horizonsDue := !tested && !end.Before(horizon)
	if current && !horizonsDue && len(det.Episodes) == 0 && len(stored) == 0 && now.Sub(prev.AnalysedAt) < ProfileRefresh {
		// nothing new: move the watermark under the same guard, keep the
		// profile and its revision, tell nobody
		s.writeMu.Lock()
		_, err := s.Store.PublishThermal(ctx, store.ThermalPublication{ZoneID: id, Revision: prow.Revision, Epoch: prow.Epoch,
			DirtySeq: seq0, AnalysedTo: det.SafeTo, KeepProfile: true})
		s.writeMu.Unlock()
		if err != nil {
			return false, err
		}
		return s.settle(st, gen0, seq0, det.SafeTo, horizon, start, time.Time{}), nil
	}

	// learn from the stored episodes with this step applied
	all, err := s.Store.ThermalEpisodes(ctx, id, now.Add(-BaseWindow-24*time.Hour), now.Add(time.Minute))
	if err != nil {
		return false, err
	}
	var eps []Episode
	for _, e := range fromStore(all) {
		if !e.Start.Before(start) && e.Start.Before(det.SafeTo) {
			continue // replaced by this step
		}
		if e.Epoch != z.LearnEpoch {
			continue // from before learning started over: not learned from
		}
		eps = append(eps, e)
	}
	eps = append(eps, det.Episodes...)
	sortEpisodes(eps)

	sensor := sensorState(z, devices)
	rise, passive := BacktestEpisodes(eps, now)
	bt := &Backtest{At: now, From: now.Add(-BacktestWindow), Rise: rise, Passive: passive, Plan: PlanAtOrigin,
		Horizons: []HorizonQuality{}, Outdoor: map[string]int{}}
	switch {
	case tested:
		bt.Horizons, bt.HorizonsAt, bt.Outdoor = prev.Backtest.Horizons, prev.Backtest.HorizonsAt, prev.Backtest.Outdoor
	case horizonsDue:
		// caught up: test the prognosis per horizon (at most daily)
		if err := s.backtestZone(ctx, z, rd, eps, sensor, now, horizon, bt); err != nil {
			return false, err
		}
	}
	metered := map[string]bool{}
	for _, src := range z.Config.Sources {
		if d, ok := devices[src.DeviceID]; ok && d.Meter != "" {
			metered[src.Key()] = true
		}
	}
	p := Learn(LearnInput{Now: now, Episodes: eps, Sources: z.Config.Sources, Metered: metered, Sensor: sensor, Backtest: bt,
		CVUnknown: z.Config.CVUnknown()})
	p.Epoch, p.LearnEpoch, p.ConfigRevision, p.AnalysedAt, p.Location = prow.Epoch, z.LearnEpoch, z.Revision, now, z.Config.Location
	if p.CouplingSuggested, err = s.coupling(ctx, id, eps, now); err != nil {
		return false, err
	}
	if s.beforePublish != nil {
		s.beforePublish(id)
	}
	s.writeMu.Lock()
	rev, err := s.Store.PublishThermal(ctx, store.ThermalPublication{ZoneID: id, Revision: prow.Revision, Epoch: prow.Epoch,
		DirtySeq: seq0, ReplaceFrom: start, ReplaceTo: det.SafeTo, Episodes: toStore(id, det.Episodes, z.LearnEpoch),
		AnalysedTo: det.SafeTo, Profile: marshal(p), AnalysedAt: now})
	s.writeMu.Unlock()
	if err != nil {
		return false, err
	}
	more = s.settle(st, gen0, seq0, det.SafeTo, horizon, start, now)
	s.changed(id, rev)
	return more, nil
}

// sensorState judges the zone's current sensor.
func sensorState(z Zone, devices map[string]Device) SensorState {
	cls := zoneSensorClass(z, devices)
	s := SensorState{Device: z.Config.Sensor, Class: cls, Representative: cls != SensorReturnAir}
	switch cls {
	case SensorReturnAir:
		s.Note = "Retourlucht van de airco: niet representatief voor de kamer"
	case SensorInDevice:
		s.Note = "Sensor in het apparaat: hoogstens redelijk betrouwbaar"
	}
	return s
}

// settle records a published step in the learning state (as #174). A
// reset since the step began (gen) wins. It reports whether the zone still
// needs analysing.
func (s *Service) settle(st *learnState, gen0, seq0 int64, safeTo, horizon, start, analysedAt time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.gen != gen0 {
		return false
	}
	if !analysedAt.IsZero() {
		st.analysedAt = analysedAt
	}
	st.watermark = safeTo
	if st.seq == seq0 {
		st.dirty = false
	} else if st.afterSet {
		st.from = st.after
	}
	return st.dirty || (st.watermark.Before(horizon.Add(-DueLag)) && safeTo.After(start))
}

// relocate starts a zone's learning over at another measurement source
// (KNMI station).
func (s *Service) relocate(ctx context.Context, z Zone, loc string) error {
	seq := s.markDirty(z.Config.ID, z.LearnFrom)
	z.Config.Location = loc
	z.UpdatedAt = s.now().UTC()
	s.writeMu.Lock()
	err := s.Store.UpdateThermalZone(ctx, store.ThermalZoneUpdate{Row: rowOf(z), Base: z.Revision, Relearn: true, Seq: seq})
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	if st := s.state[z.Config.ID]; st != nil {
		st.location = loc
	}
	s.mu.Unlock()
	s.log().Info("thermische zone leert opnieuw: andere weerlocatie", "zone", z.Config.Name, "locatie", loc)
	return nil
}

// backtestZone tests the prognosis per horizon over the last
// BacktestWindow: the zone's history read once into memory and read back
// per origin through as-of readers; the model at each origin is learned
// from the episodes that ended before that day.
func (s *Service) backtestZone(ctx context.Context, z Zone, rd reader, eps []Episode, sensor SensorState, now, horizon time.Time, bt *Backtest) error {
	from := now.Add(-BacktestWindow)
	if from.Before(z.LearnFrom) {
		from = z.LearnFrom
	}
	data, err := rd.readZone(ctx, z, from.Add(-24*time.Hour-StateWindow), horizon)
	if err != nil {
		return err
	}
	hist := newMemHistory(data)
	loc := s.loc()
	models := map[string]Model{}
	coupled := len(z.Config.CoupledWith) > 0
	modelAt := func(o time.Time) Model {
		day := time.Date(o.In(loc).Year(), o.In(loc).Month(), o.In(loc).Day(), 0, 0, 0, 0, loc)
		key := day.Format(time.DateOnly)
		if m, ok := models[key]; ok {
			return m
		}
		var before []Episode
		for _, e := range eps {
			if !e.End.After(day) {
				before = append(before, e)
			}
		}
		p := Learn(LearnInput{Now: day, Episodes: before, Sources: z.Config.Sources, Sensor: sensor, CVUnknown: z.Config.CVUnknown()})
		m := modelOf(&p, coupled, MinEvidence)
		models[key] = m
		return m
	}
	var origins []time.Time
	maxH := time.Duration(Horizons[len(Horizons)-1]) * time.Hour
	for o := from.Truncate(time.Hour).Add(time.Hour); !o.Add(maxH).After(horizon); o = o.Add(time.Hour) {
		origins = append(origins, o)
	}
	hq, counts, err := backtestHorizons(ctx, horizonInput{hist: hist, weather: s.Weather, location: z.Config.Location, origins: origins, modelAt: modelAt})
	if err != nil {
		return err
	}
	at := now
	bt.Horizons, bt.HorizonsAt, bt.Outdoor = hq, &at, counts
	return nil
}

// coupling proposes the zones that cooled passively at the same time as
// this one in at least couplingShare of its passive periods, with a k at
// most couplingK apart (§5.4).
func (s *Service) coupling(ctx context.Context, id string, eps []Episode, now time.Time) ([]string, error) {
	var mine []Episode
	var ks []float64
	for _, e := range eps { // of the current epoch (Step)
		if e.Kind == EpisodePassive && e.K != nil && now.Sub(e.Start) <= BaseWindow {
			mine = append(mine, e)
			ks = append(ks, *e.K)
		}
	}
	out := []string{}
	if len(mine) < MinEvidence {
		return out, nil
	}
	s.mu.Lock()
	var others []string
	for other := range s.state {
		if other != id {
			others = append(others, other)
		}
	}
	s.mu.Unlock()
	kMine := median(ks)
	for _, other := range others {
		ost, err := s.Store.ThermalZone(ctx, other)
		if err != nil {
			continue // deleted meanwhile
		}
		oz, err := zoneOf(ost.Row)
		if err != nil {
			return nil, err
		}
		rows, err := s.Store.ThermalEpisodes(ctx, other, now.Add(-BaseWindow), now.Add(time.Minute))
		if err != nil {
			return nil, err
		}
		var theirs []Episode
		var kt []float64
		for _, e := range fromStore(rows) {
			// only the other zone's current learning, as for this one
			if e.Kind == EpisodePassive && e.K != nil && e.Epoch == oz.LearnEpoch {
				theirs = append(theirs, e)
				kt = append(kt, *e.K)
			}
		}
		if len(theirs) < MinEvidence {
			continue
		}
		overlap := 0
		for _, a := range mine {
			for _, b := range theirs {
				if a.Start.Before(b.End) && b.Start.Before(a.End) {
					overlap++
					break
				}
			}
		}
		kOther := median(kt)
		if float64(overlap)/float64(len(mine)) >= couplingShare &&
			math.Abs(kMine-kOther) <= couplingK*math.Max(math.Abs(kMine), math.Abs(kOther)) {
			out = append(out, other)
		}
	}
	return out, nil
}
