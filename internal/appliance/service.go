package appliance

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Scheduling of the learning (report §4.3).
const (
	// DefaultTick is how often Run looks for appliances to analyse.
	DefaultTick = 5 * time.Minute
	// ChunkDays bounds one analysis step: a backfill goes in steps of this
	// many days.
	ChunkDays = 31
	// DefaultChunkPause is the pause between two steps of a backfill, so
	// the writers of measurements go first on the single connection.
	DefaultChunkPause = 250 * time.Millisecond
	// DueLag: an appliance with a meter whose watermark lags the settled
	// quarters by more than this is analysed even without a dirty mark.
	DueLag = 15 * time.Minute
	// ProfileRefresh: a profile is published again at least this often, so
	// its windows follow the clock even when nothing new was measured.
	ProfileRefresh = 24 * time.Hour
	// StandbyRefresh: the standby is measured again at least this often.
	StandbyRefresh = 24 * time.Hour
)

// learnState is the in-memory learning state of one appliance (report §4.3,
// SA R1): the dirty range with its sequence number, the watermark, and the
// range a running analysis covers.
type learnState struct {
	dirty     bool
	from      time.Time
	seq       int64
	watermark time.Time
	paused    bool
	metered   bool   // has or had a meter period
	activity  string // the activity source ("": none)
	inflight  bool
	inflightT time.Time // end of the range the running analysis covers
	after     time.Time // lowest dirty mark since the running analysis started
	afterSet  bool
	// analysedAt is when the profile was last published; an appliance is
	// due again ProfileRefresh later, also without a meter.
	analysedAt time.Time
	// gen counts resets: a step that started before one leaves the state
	// alone.
	gen int64
}

// mark lowers the dirty range to from and counts the mark.
func (st *learnState) mark(from time.Time) {
	if !st.dirty || from.Before(st.from) {
		st.from = from
	}
	st.dirty = true
	st.seq++
	if st.inflight && (!st.afterSet || from.Before(st.after)) {
		st.after, st.afterSet = from, true
	}
}

// sourceRef is a meter period of an appliance, indexed by device.
type sourceRef struct {
	id       string
	from, to time.Time
}

// Service learns the profiles of the appliances incrementally and owns
// every change of their configuration and events. Touch marks the
// appliances a meter's changed quarter hours belong to; Run analyses the
// marked ones in bounded steps and publishes each result as one revision.
type Service struct {
	Store Store
	Loc   *time.Location
	Now   func() time.Time
	Log   *slog.Logger
	// Settle: quarter hours newer than now - Settle are not analysed yet
	// (they may still change; history.Recorder.Settle).
	Settle time.Duration
	// Device looks a meter up (nil: none is known).
	Device func(id string) (DeviceInfo, bool)
	// Activity lists the plugin devices that can be an activity source
	// (nil: none).
	Activity func() []ActivitySource
	// Temps returns the daily mean outdoor temperature by local day for
	// [from, to) (nil: no temperatures).
	Temps func(ctx context.Context, from, to time.Time) (map[string]float64, error)
	// OnChange is called after a publication or a change of configuration
	// with the appliance and its revision (nil: nobody is told).
	OnChange func(id string, revision int64)
	// Tick and ChunkPause override DefaultTick and DefaultChunkPause.
	Tick       time.Duration
	ChunkPause time.Duration

	// beforePublish is called between the analysis and its publication,
	// afterRead after reading the appliance with its profile row (tests).
	beforePublish func(id string)
	afterRead     func(id string)

	mu      sync.Mutex
	loaded  bool
	state   map[string]*learnState
	sources map[string][]sourceRef // by device

	// writeMu serialises the changes of configuration and events with the
	// publication of an analysis.
	writeMu sync.Mutex

	kickOnce sync.Once
	kick     chan struct{}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) loc() *time.Location {
	if s.Loc != nil {
		return s.Loc
	}
	return time.Local
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) kickCh() chan struct{} {
	s.kickOnce.Do(func() { s.kick = make(chan struct{}, 1) })
	return s.kick
}

// Kick asks Run to look for work now.
func (s *Service) Kick() {
	select {
	case s.kickCh() <- struct{}{}:
	default:
	}
}

func (s *Service) changed(id string, rev int64) {
	if s.OnChange != nil {
		s.OnChange(id, rev)
	}
}

// Load reads the learning state of every appliance. Run calls it; it can
// be called before Run so that Touch works from the start.
func (s *Service) Load(ctx context.Context) error {
	states, err := s.Store.ApplianceStates(ctx)
	if err != nil {
		return err
	}
	rows := make([]store.ApplianceRow, 0, len(states))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = map[string]*learnState{}
	for _, state := range states {
		r, p := state.Row, state.Profile
		rows = append(rows, r)
		st := &learnState{seq: p.DirtySeq, watermark: p.AnalysedTo, paused: r.Learning == LearningPaused, metered: len(r.Sources) > 0,
			activity: activityOf(r)}
		if p.AnalysedAt != nil {
			st.analysedAt = *p.AnalysedAt
		}
		if p.DirtyFrom != nil {
			st.dirty, st.from = true, *p.DirtyFrom
		}
		s.state[r.ID] = st
	}
	s.indexSources(rows)
	s.loaded = true
	return nil
}

// indexSources rebuilds the device index of the meter periods; s.mu held.
func (s *Service) indexSources(rows []store.ApplianceRow) {
	s.sources = map[string][]sourceRef{}
	for _, r := range rows {
		for _, sc := range r.Sources {
			if sc.Shared {
				continue // a shared meter never yields the appliance's own values
			}
			ref := sourceRef{id: r.ID, from: sc.From}
			if sc.To != nil {
				ref.to = *sc.To
			}
			s.sources[sc.DeviceID] = append(s.sources[sc.DeviceID], ref)
		}
	}
}

// reindex reloads the device index after a change of configuration.
func (s *Service) reindex(ctx context.Context) error {
	rows, err := s.Store.Appliances(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.indexSources(rows)
	for _, r := range rows {
		if st := s.state[r.ID]; st != nil {
			st.paused = r.Learning == LearningPaused
			st.metered = len(r.Sources) > 0
			st.activity = activityOf(r)
		}
	}
	s.mu.Unlock()
	return nil
}

// Touch marks the appliances that device measured in [from, now) dirty
// from from: the stored quarter hours of the device changed from there.
// Only a change before what was (or is being) analysed is marked, in memory
// and in the store; newer quarter hours are found by the watermark.
func (s *Service) Touch(deviceID string, from time.Time) {
	now := s.now()
	type persist struct {
		id   string
		from time.Time
		seq  int64
	}
	var todo []persist
	s.mu.Lock()
	for _, ref := range s.sources[deviceID] {
		if !(ref.from.Before(now) && (ref.to.IsZero() || ref.to.After(from))) {
			continue
		}
		st := s.state[ref.id]
		if st == nil {
			continue
		}
		at := from
		if at.Before(ref.from) {
			at = ref.from
		}
		limit := st.watermark
		if st.inflight && st.inflightT.After(limit) {
			limit = st.inflightT
		}
		if !at.Before(limit) {
			// not analysed yet: the watermark finds it (the quarter in
			// progress, touched on every pass, costs nothing)
			continue
		}
		st.mark(at)
		todo = append(todo, persist{ref.id, at, st.seq})
	}
	s.mu.Unlock()
	for _, p := range todo {
		if err := s.Store.MarkApplianceDirty(context.Background(), p.id, p.from, p.seq); err != nil {
			s.log().Warn("apparaatprofiel: wijziging niet vastgelegd", "apparaat", p.id, "err", err)
		}
	}
}

// markDirty marks an appliance dirty from from (after a change by the user)
// and returns the sequence number to store with it.
func (s *Service) markDirty(id string, from time.Time) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state[id]
	if st == nil {
		st = &learnState{}
		s.state[id] = st
	}
	st.mark(from)
	return st.seq
}

// watermark returns the analysed watermark of an appliance.
func (s *Service) watermark(id string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.state[id]; st != nil {
		return st.watermark
	}
	return time.Time{}
}

// Run analyses the appliances that need it every Tick and on Kick, until
// ctx ends.
func (s *Service) Run(ctx context.Context) {
	if !s.loaded {
		if err := s.Load(ctx); err != nil {
			s.log().Error("apparaatprofielen niet geladen", "err", err)
		}
	}
	tick := s.Tick
	if tick <= 0 {
		tick = DefaultTick
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		s.Process(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kickCh():
		}
	}
}

// due lists the appliances that need an analysis now. One with an
// activity source is also due when its source has a sample after the
// watermark (plugin samples come without a hook).
func (s *Service) due(ctx context.Context) []string {
	now := s.now()
	settled := now.Add(-s.Settle)
	type probe struct {
		id, device string
		watermark  time.Time
	}
	var probes []probe
	var out []string
	s.mu.Lock()
	for id, st := range s.state {
		if st.paused {
			continue
		}
		stale := !st.analysedAt.IsZero() && now.Sub(st.analysedAt) >= ProfileRefresh
		switch {
		case st.dirty || stale || (st.metered && st.watermark.Before(settled.Add(-DueLag))):
			out = append(out, id)
		case st.activity != "":
			probes = append(probes, probe{id, st.activity, st.watermark})
		}
	}
	s.mu.Unlock()
	for _, p := range probes {
		if s.activityDue(ctx, p.device, p.watermark, now) {
			out = append(out, p.id)
		}
	}
	sort.Strings(out)
	return out
}

// activityDue reports whether an appliance with an activity source can be
// analysed further than its watermark: its horizon (activitySettled, the
// same the step uses) lies after it. So a new quarter hour with a sample
// is analysed on the next tick.
func (s *Service) activityDue(ctx context.Context, device string, watermark, now time.Time) bool {
	horizon, sampled, err := s.activitySettled(ctx, device, now, now.Add(-s.Settle).Truncate(QuarterStep))
	if err != nil {
		s.log().Warn("apparaatprofiel: activiteit niet gelezen", "bron", device, "err", err)
		return false
	}
	return sampled && horizon.After(watermark)
}

// activitySource looks an activity source up.
func (s *Service) activitySource(id string) (ActivitySource, bool) {
	for _, src := range s.ActivitySources() {
		if src.ID == id {
			return src, true
		}
	}
	return ActivitySource{}, false
}

// ActivityName names the activity source id (false: not known now).
func (s *Service) ActivityName(id string) (string, bool) {
	src, ok := s.activitySource(id)
	return src.Name, ok
}

// MeterHistory is what a meter has measured, for the editor: since when,
// and from when a new link would learn (at most the learning year).
type MeterHistory struct {
	DeviceID  string     `json:"device_id"`
	From      *time.Time `json:"from"`
	LearnFrom *time.Time `json:"learn_from"`
	Days      int        `json:"days"`
}

// MeterHistory returns the measured history of device at now; From and
// LearnFrom are nil when the meter has no quarter hours yet.
func (s *Service) MeterHistory(ctx context.Context, device string, now time.Time) (MeterHistory, error) {
	out := MeterHistory{DeviceID: device}
	from, ok, err := s.Store.MeasuredFrom(ctx, device)
	if err != nil || !ok || from.After(now) {
		return out, err
	}
	learn := BackfillStart(from, ok, now)
	out.From, out.LearnFrom = &from, &learn
	out.Days = int(now.Sub(from) / (24 * time.Hour))
	return out, nil
}

// ActivitySources returns the plugin devices that can be an activity
// source, by name; never nil.
func (s *Service) ActivitySources() []ActivitySource {
	out := []ActivitySource{}
	if s.Activity != nil {
		out = append(out, s.Activity()...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Process analyses every appliance that needs it, one bounded step per
// appliance in turn, until none is left or ctx ends.
func (s *Service) Process(ctx context.Context) {
	pause := s.ChunkPause
	if pause <= 0 {
		pause = DefaultChunkPause
	}
	failed := map[string]bool{}
	for {
		var ids []string
		for _, id := range s.due(ctx) {
			if !failed[id] {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			more, err := s.Step(ctx, id)
			switch {
			case errors.Is(err, store.ErrStale), errors.Is(err, store.ErrNotFound):
				// changed or removed meanwhile: picked up again by the next pass
				failed[id] = true
			case err != nil:
				s.log().Warn("apparaatprofiel niet geanalyseerd", "apparaat", id, "err", err)
				failed[id] = true
			case !more:
				failed[id] = true // done for this pass
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// Step runs one bounded analysis of an appliance (report §4.3): detect from
// the dirty range or the watermark for at most ChunkDays, learn from the
// stored events with the new ones, and publish events, coverage and profile
// in one transaction, only when no reset, re-analysis or change of the user
// came in between. An analysis that found nothing new only moves the
// analysed range: no new revision. more reports that the appliance still
// needs analysing.
func (s *Service) Step(ctx context.Context, id string) (more bool, err error) {
	// the appliance with its profile row in one read: the row's revision
	// and epoch guard the publication, so a change of the configuration
	// after this read makes it stale (R1), and the profile is published
	// with the learning generation and configuration it was learned from
	// (R4)
	state, err := s.Store.ApplianceState(ctx, id)
	if err != nil {
		return false, err
	}
	prow := state.Profile
	s.mu.Lock()
	st := s.state[id]
	if st == nil {
		st = &learnState{seq: prow.DirtySeq, watermark: prow.AnalysedTo}
		s.state[id] = st
	}
	dirty, from0, seq0, gen0 := st.dirty, st.from, st.seq, st.gen
	s.mu.Unlock()
	if s.afterRead != nil {
		s.afterRead(id)
	}
	a, err := fromRow(state.Row)
	if err != nil {
		return false, err
	}
	prev, err := decodeProfile(prow.Profile)
	if err != nil {
		prev = nil // an unreadable profile is learned anew
	}
	now := s.now()
	settled := now.Add(-s.Settle).Truncate(QuarterStep)
	if a.Config.Activity != nil && !ownMeter(a) {
		if settled, _, err = s.activitySettled(ctx, a.Config.Activity.PluginDeviceID, now, settled); err != nil {
			return false, err
		}
	}

	start := prow.AnalysedTo
	rewind := dirty && from0.Before(start)
	if rewind {
		start = from0
	}
	if start.Before(a.LearnFrom) {
		start = a.LearnFrom
	}
	start = start.Truncate(QuarterStep)
	end := start.AddDate(0, 0, ChunkDays)
	if end.After(settled) {
		end = settled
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

	// a profile of an earlier generation (another meter, type or usage, a
	// reanalysis) gives the detection nothing: no p90 split, no standby
	cur := prev
	if prev != nil && prev.LearnEpoch != a.LearnEpoch {
		cur = nil
	}
	det, err := s.detect(ctx, a, cur, start, end, rewind || cur == nil)
	if err != nil {
		return false, err
	}
	loc := s.loc()
	yearFrom := now.Add(-YearWindow)
	covRows, err := s.Store.ApplianceCoverage(ctx, id, dayOf(yearFrom, loc), dayOf(now, loc))
	if err != nil {
		return false, err
	}
	cov := map[string]Coverage{}
	for _, c := range fromCoverage(covRows) {
		cov[c.Day] = c
	}
	for _, c := range det.coverage {
		cov[c.Day] = c
	}
	if prev != nil && prev.Epoch == prow.Epoch && prev.LearnEpoch == a.LearnEpoch && len(det.upsert) == 0 && len(det.remove) == 0 &&
		det.standbyAt.IsZero() && now.Sub(prev.AnalysedAt) < ProfileRefresh {
		// no event changed: store the coverage (an idle quarter only adds
		// measured time) and move the analysed range under the same guard,
		// keep the profile and its revision, tell nobody; the profile
		// follows the coverage at the next ProfileRefresh
		s.writeMu.Lock()
		_, err := s.Store.PublishAnalysis(ctx, store.Publication{ApplianceID: id, Revision: prow.Revision, Epoch: prow.Epoch,
			DirtySeq: seq0, Coverage: toCoverage(det.coverage), AnalysedTo: det.safeTo, KeepProfile: true})
		s.writeMu.Unlock()
		if err != nil {
			return false, err
		}
		return s.settle(st, gen0, seq0, det.safeTo, settled, start, time.Time{}), nil
	}

	if prev != nil && cur == nil && end.Before(settled) {
		// a new generation still rewinding: the events after this chunk
		// are of the old generation and not detected again yet; store what
		// was detected, publish no profile (readers keep relearning) until
		// the rewind is caught up
		s.writeMu.Lock()
		_, err := s.Store.PublishAnalysis(ctx, store.Publication{ApplianceID: id, Revision: prow.Revision, Epoch: prow.Epoch,
			DirtySeq: seq0, Upsert: toEvents(det.upsert), Remove: det.remove, Coverage: toCoverage(det.coverage),
			AnalysedTo: det.safeTo, KeepProfile: true})
		s.writeMu.Unlock()
		if err != nil {
			return false, err
		}
		return s.settle(st, gen0, seq0, det.safeTo, settled, start, time.Time{}), nil
	}

	// learn from the stored events with this detection applied
	stored, err := s.Store.ApplianceEvents(ctx, id, yearFrom.Add(-MaxCycle), now.Add(time.Minute))
	if err != nil {
		return false, err
	}
	removed := map[string]bool{}
	for _, r := range det.remove {
		removed[r] = true
	}
	updated := map[string]Event{}
	for _, e := range det.upsert {
		updated[e.ID] = e
	}
	var events []Event
	for _, e := range fromEvents(stored) {
		if removed[e.ID] {
			continue
		}
		if u, ok := updated[e.ID]; ok {
			e = u
			delete(updated, e.ID)
		}
		events = append(events, e)
	}
	for _, e := range det.upsert {
		if _, ok := updated[e.ID]; ok {
			events = append(events, e)
		}
	}
	covList := make([]Coverage, 0, len(cov))
	for _, c := range cov {
		covList = append(covList, c)
	}
	in := LearnInput{Type: a.Config.Type, Usage: a.Config.Usage, Events: events, Coverage: covList, Now: now, Loc: loc, LearnFrom: a.LearnFrom,
		Activity: a.Config.Activity != nil}
	if !ownMeter(a) && a.Config.Activity == nil {
		// learn from the day of the earliest registration in the learning
		// window, also one made before the appliance was created; the
		// registrations are evidence of use only, never observed time
		from := a.LearnFrom
		for _, e := range events {
			if e.Origin == EventRegistered && !e.Start.Before(yearFrom) && e.Start.Before(from) {
				from = localMidnight(e.Start, loc)
			}
		}
		in.LearnFrom = from
	}
	standby, standbyAt := det.standby, det.standbyAt
	if standby == nil && cur != nil {
		standby = cur.StandbyKWh
	}
	if standbyAt.IsZero() && cur != nil {
		standbyAt = cur.StandbyAt
	}
	if standby != nil {
		w := *standby * quarterKWhToW
		w = round(w, 1)
		in.StandbyW = &w
	}
	if a.Config.Usage == UsageVariable && s.Temps != nil {
		temps, err := s.Temps(ctx, now.Add(-BaseWindow), now)
		if err != nil {
			s.log().Warn("apparaatprofiel: temperaturen niet gelezen", "apparaat", id, "err", err)
		}
		in.Temps = temps
	}
	prof := Learn(in)
	prof.StandbyKWh, prof.StandbyAt = standby, standbyAt
	prof.Epoch, prof.LearnEpoch, prof.ConfigRevision = prow.Epoch, a.LearnEpoch, a.Revision
	raw, err := marshalProfile(prof)
	if err != nil {
		return false, err
	}
	if s.beforePublish != nil {
		s.beforePublish(id)
	}

	s.writeMu.Lock()
	rev, err := s.Store.PublishAnalysis(ctx, store.Publication{
		ApplianceID: id, Revision: prow.Revision, Epoch: prow.Epoch, DirtySeq: seq0,
		Upsert: toEvents(det.upsert), Remove: det.remove, Coverage: toCoverage(det.coverage),
		AnalysedTo: det.safeTo, Profile: raw, AnalysedAt: now,
	})
	s.writeMu.Unlock()
	if err != nil {
		return false, err
	}
	more = s.settle(st, gen0, seq0, det.safeTo, settled, start, now)
	s.changed(id, rev)
	return more, nil
}

// ownMeter reports whether the appliance has or had a meter of its own.
func ownMeter(a Appliance) bool {
	for _, src := range a.Sources {
		if !src.Shared {
			return true
		}
	}
	return false
}

// settle records a published analysis in the learning state: the new
// watermark, the dirty mark cleared unless a new one came in, and the time
// of a new profile (zero: none). A reset since the step began (gen) wins:
// the state is left as the reset made it. It reports whether the
// appliance still needs analysing.
func (s *Service) settle(st *learnState, gen0, seq0 int64, safeTo, settled, start, analysedAt time.Time) bool {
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
	return st.dirty || ((st.metered || st.activity != "") && st.watermark.Before(settled.Add(-DueLag)) && safeTo.After(start))
}

// detection is the outcome of the detection part of a step.
type detection struct {
	upsert    []Event
	remove    []string
	coverage  []Coverage
	safeTo    time.Time
	standby   *float64
	standbyAt time.Time // set when the standby was measured again
}

// detect runs the cycle detection of a step on the appliance's own meter
// periods in [start, end) and reconciles it with the stored events. It
// reads from the local midnight before start (the coverage is per day; an
// unfinished cycle at the watermark was left open, so the watermark is its
// start); rewind (a change before the watermark, or a first analysis) reads
// a cycle length further back, for a cycle running into the change.
func (s *Service) detect(ctx context.Context, a Appliance, prev *Profile, start, end time.Time, rewind bool) (detection, error) {
	if a.Config.Activity != nil {
		return s.detectActivity(ctx, a, start, end, rewind)
	}
	out := detection{safeTo: end}
	loc := s.loc()
	var own []Source
	for _, src := range a.Sources {
		if !src.Shared && src.overlaps(start.Add(-MaxCycle), end) {
			own = append(own, src)
		}
	}
	if len(own) == 0 {
		return out, nil // no meter of its own here: nothing to detect
	}
	// a stored cycle that runs across the start is detected again whole
	keep := start
	overl, err := s.Store.ApplianceEventsOverlapping(ctx, a.Config.ID, EventMeasured, start, start.Add(time.Second), MaxCycle)
	if err != nil {
		return out, err
	}
	for _, e := range overl {
		if e.Start.Before(keep) {
			keep = e.Start
		}
	}
	keep = keep.Add(-MaxPause(a.Config.Type)).Truncate(QuarterStep)
	if keep.Before(a.LearnFrom) {
		keep = a.LearnFrom.Truncate(QuarterStep)
	}
	lookback := QuarterStep
	if rewind {
		lookback = MaxCycle
	}
	from := localMidnight(keep.Add(-lookback), loc)
	readFrom := from
	var p90 time.Duration
	if prev != nil && prev.Duration != nil {
		p90 = time.Duration(prev.Duration.P90) * time.Minute
	}
	// the standby is measured once per local day, over the StandbyWindow
	// before that day's midnight: the same value whatever the step's range,
	// so a re-analysis gives what the incremental steps gave
	standbyDay := localMidnight(end, loc)
	refresh := prev == nil || prev.StandbyKWh == nil || prev.StandbyAt.Before(standbyDay)
	if refresh {
		if r := standbyDay.Add(-StandbyWindow); r.Before(readFrom) {
			readFrom = r
		}
	}
	var qs []store.Quarter
	minutesFrom := time.Time{}
	for _, src := range own {
		lo, hi := maxTime(readFrom, src.From), end
		if !src.To.IsZero() && src.To.Before(hi) {
			hi = src.To
		}
		if !hi.After(lo) {
			continue
		}
		part, err := s.Store.Quarters(ctx, src.DeviceID, lo, hi)
		if err != nil {
			return out, err
		}
		qs = append(qs, part...)
		first, ok, err := s.Store.FirstMinute(ctx, src.DeviceID)
		if err != nil {
			return out, err
		}
		if ok && first.After(minutesFrom) {
			minutesFrom = first
		}
	}
	var standby float64
	switch {
	case refresh:
		var window, today []store.Quarter
		for _, q := range qs {
			switch {
			case q.Start.Before(standbyDay.Add(-StandbyWindow)):
			case q.Start.Before(standbyDay):
				window = append(window, q)
			default:
				today = append(today, q)
			}
		}
		switch {
		case len(window) > 0:
			standby = Standby(window)
			out.standby, out.standbyAt = &standby, standbyDay
		case prev != nil && prev.StandbyKWh != nil:
			standby = *prev.StandbyKWh
		case len(today) > 0:
			// a meter measured since today only: a first estimate, measured
			// again on the next step
			standby = Standby(today)
			out.standby = &standby
		}
	default:
		standby = *prev.StandbyKWh
		out.standby = prev.StandbyKWh
	}
	deviceAt := func(t time.Time) string {
		for _, src := range own {
			if !t.Before(src.From) && (src.To.IsZero() || t.Before(src.To)) {
				return src.DeviceID
			}
		}
		return ""
	}
	minutes := func(lo, hi time.Time) []store.Minute {
		dev := deviceAt(lo)
		if dev == "" {
			return nil
		}
		ms, err := s.Store.Minutes(ctx, dev, lo, hi)
		if err != nil {
			s.log().Warn("apparaatprofiel: minuten niet gelezen", "apparaat", a.Config.ID, "err", err)
			return nil
		}
		return ms
	}
	var inWindow []store.Quarter
	for _, q := range qs {
		if !q.Start.Before(from) {
			inWindow = append(inWindow, q)
		}
	}
	storedWin, err := s.Store.ApplianceEvents(ctx, a.Config.ID, from.Add(-MaxCycle), end)
	if err != nil {
		return out, err
	}
	var known []Event
	for _, e := range fromEvents(storedWin) {
		if e.Origin == EventMeasured {
			known = append(known, e)
		}
	}
	res := DetectCycles(DetectInput{Quarters: inWindow, From: from, To: end, Keep: keep, Standby: standby,
		Type: a.Config.Type, Usage: a.Config.Usage, P90: p90, Minutes: minutes, MinutesFrom: minutesFrom, Known: known, Loc: loc})
	for i := range res.Cycles {
		res.Cycles[i].ApplianceID = a.Config.ID
		res.Cycles[i].DeviceID = deviceAt(res.Cycles[i].Start)
		res.Cycles[i].CreatedAt = s.now()
	}
	out.safeTo, out.coverage = res.SafeTo, res.Coverage
	if res.SafeTo.After(res.ReplaceFrom) {
		var old []Event
		for _, e := range known {
			if !e.Start.Before(res.ReplaceFrom) && e.Start.Before(res.SafeTo) {
				old = append(old, e)
			}
		}
		out.upsert, out.remove = Reconcile(old, res.Cycles, newID)
	}
	return out, nil
}
