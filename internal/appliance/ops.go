package appliance

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Errors of the service: an appliance or event that does not exist, and a
// change made on a revision that is no longer the stored one.
var (
	ErrNotFound = store.ErrNotFound
	ErrStale    = store.ErrStale
)

// OverlapError refuses a registration that overlaps an existing one.
type OverlapError struct{ Existing Event }

func (e OverlapError) Error() string {
	return "Er is al een geregistreerd gebruiksmoment in deze periode."
}

// Learning actions.
const (
	ActionPause     = "pause"
	ActionResume    = "resume"
	ActionReanalyse = "reanalyse"
	ActionReset     = "reset"
	// ActionDismissMigration clears what the migration kept for the user
	// to check (Config.Migration).
	ActionDismissMigration = "dismiss_migration"
)

// Event actions of the user.
const (
	ActionConfirm = "confirm"
	ActionCorrect = "correct"
	ActionReject  = "reject"
	ActionSplit   = "split"
	ActionMerge   = "merge"
)

// List returns every appliance with its published profile, as the advice
// and the screens use it: one read of configuration and profiles together,
// no measurements.
func (s *Service) List(ctx context.Context) ([]Effective, error) {
	states, err := s.Store.ApplianceStates(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Effective, 0, len(states))
	for _, st := range states {
		e, err := s.resolve(st)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// resolve merges a stored appliance with the profile row read together
// with it; an unreadable profile counts as none.
func (s *Service) resolve(st store.ApplianceState) (Effective, error) {
	a, err := fromRow(st.Row)
	if err != nil {
		return Effective{}, err
	}
	p, err := decodeProfile(st.Profile.Profile)
	if err != nil {
		s.log().Warn("apparaatprofiel onleesbaar", "apparaat", st.Row.ID, "err", err)
		p = nil
	}
	return Resolve(a, p, st.Profile.Revision), nil
}

// Get returns one appliance.
func (s *Service) Get(ctx context.Context, id string) (Appliance, error) {
	r, err := s.Store.Appliance(ctx, id)
	if err != nil {
		return Appliance{}, err
	}
	return fromRow(r)
}

// Effective returns one appliance with its published profile, read
// together.
func (s *Service) Effective(ctx context.Context, id string) (Effective, error) {
	st, err := s.Store.ApplianceState(ctx, id)
	if err != nil {
		return Effective{}, err
	}
	return s.resolve(st)
}

// checkConfig checks a configuration against the other appliances and the
// devices; self is the appliance being changed ("" for a new one).
func (s *Service) checkConfig(c Config, self string, others []Appliance) error {
	if self == "" && len(others) >= MaxAppliances {
		return invalid("hoogstens %d apparaten", MaxAppliances)
	}
	for _, o := range others {
		if o.Config.ID != self && strings.EqualFold(o.Config.Name, c.Name) {
			return invalid("er is al een apparaat met de naam %q", c.Name)
		}
	}
	if c.Source == nil {
		return nil
	}
	// the meter is checked when it is linked, not on every later edit: a
	// meter that disappeared does not block changing the rest
	unchanged := false
	for _, o := range others {
		if src, ok := o.OpenSource(); ok && o.Config.ID == self && self != "" && src.DeviceID == c.Source.DeviceID {
			unchanged = true
		}
	}
	if s.Device != nil && !unchanged {
		d, ok := s.Device(c.Source.DeviceID)
		switch {
		case !ok:
			return invalid("meter niet gevonden")
		case !linkable[d.Kind]:
			return invalid("alleen een stopcontact of kWh-meter kan een apparaat meten")
		}
	}
	for _, o := range others {
		if o.Config.ID == self {
			continue
		}
		if src, ok := o.OpenSource(); ok && src.DeviceID == c.Source.DeviceID && (!src.Shared || !c.Source.Shared) {
			return invalid("deze meter is al gekoppeld aan %q; markeer hem bij beide als gedeeld", o.Config.Name)
		}
	}
	return nil
}

// BackfillStart is where the history of a newly linked meter is learned
// from: its first measured quarter hour (ok false: none, so now), but no
// earlier than a year and a cycle back (older data is never learned from).
func BackfillStart(measured time.Time, ok bool, now time.Time) time.Time {
	from := measured
	if !ok || from.After(now) {
		from = now
	}
	if floor := now.Add(-YearWindow - MaxCycle); from.Before(floor) {
		from = floor
	}
	return from.Truncate(QuarterStep)
}

// sourceStart is where a first link of device to an appliance starts: its
// first measured quarter hour, but not before the appliance's own earlier
// periods or another appliance's period on that meter, and never after now.
func (s *Service) sourceStart(ctx context.Context, device string, self Appliance, others []Appliance, now time.Time) (time.Time, error) {
	measured, ok, err := s.Store.MeasuredFrom(ctx, device)
	if err != nil {
		return time.Time{}, err
	}
	from := BackfillStart(measured, ok, now)
	for _, src := range self.Sources {
		if !src.To.IsZero() && src.To.After(from) {
			from = src.To
		}
	}
	for _, o := range others {
		if o.Config.ID == self.Config.ID {
			continue
		}
		for _, src := range o.Sources {
			if src.DeviceID != device {
				continue
			}
			if src.To.IsZero() {
				// still linked there: only possible when both links are
				// shared (checkConfig refuses an own meter next to any open
				// link), and a shared meter teaches no cycles, so its past
				// is not backfilled on purpose
				from = now
			} else if src.To.After(from) {
				from = src.To
			}
		}
	}
	return from.Truncate(QuarterStep), nil
}

func (s *Service) all(ctx context.Context) ([]Appliance, error) {
	rows, err := s.Store.Appliances(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Appliance, 0, len(rows))
	for _, r := range rows {
		a, err := fromRow(r)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// Create adds an appliance. A linked meter's history is learned from its
// first measured quarter hour (backfill in steps).
func (s *Service) Create(ctx context.Context, c Config) (Appliance, error) {
	if err := c.Normalize(); err != nil {
		return Appliance{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	others, err := s.all(ctx)
	if err != nil {
		return Appliance{}, err
	}
	if err := s.checkConfig(c, "", others); err != nil {
		return Appliance{}, err
	}
	if err := s.checkActivity(ctx, c, "", others); err != nil {
		return Appliance{}, err
	}
	now := s.now().UTC()
	c.ID = newID()
	c.MigratedFrom, c.Migration, c.ShiftOffReason = "", nil, "" // only the migration sets them
	a := Appliance{Config: c, Revision: 1, LearnFrom: now.Truncate(QuarterStep), CreatedAt: now, UpdatedAt: now}
	var dirty *time.Time
	if c.Source != nil {
		from, err := s.sourceStart(ctx, c.Source.DeviceID, a, others, now)
		if err != nil {
			return Appliance{}, err
		}
		a.Sources = []Source{{DeviceID: c.Source.DeviceID, Shared: c.Source.Shared, From: from}}
		a.LearnFrom = from
		dirty = &from
	}
	if c.Activity != nil {
		// the history of the activity source is learned too
		from, err := s.activityStart(ctx, c.Activity.PluginDeviceID, now)
		if err != nil {
			return Appliance{}, err
		}
		if dirty == nil || from.Before(a.LearnFrom) {
			a.LearnFrom = minTime(a.LearnFrom, from)
			learn := a.LearnFrom
			dirty = &learn
		}
	}
	row, err := toRow(a)
	if err != nil {
		return Appliance{}, err
	}
	seq := int64(0)
	if dirty != nil {
		seq = s.markDirty(c.ID, *dirty)
	}
	if err := s.Store.CreateAppliance(ctx, row, dirty, seq); err != nil {
		s.forget(c.ID)
		if errors.Is(err, store.ErrNameTaken) {
			return Appliance{}, invalid("er is al een apparaat met de naam %q", c.Name)
		}
		return Appliance{}, err
	}
	s.mu.Lock()
	if st := s.state[c.ID]; st != nil {
		st.watermark = a.LearnFrom
	} else {
		s.state[c.ID] = &learnState{watermark: a.LearnFrom}
	}
	s.mu.Unlock()
	if err := s.reindex(ctx); err != nil {
		return Appliance{}, err
	}
	s.Kick()
	s.changed(c.ID, a.Revision)
	return a, nil
}

func (s *Service) forget(id string) {
	s.mu.Lock()
	delete(s.state, id)
	s.mu.Unlock()
}

// Update changes an appliance made on revision base. A different meter
// closes the old period now and opens a new one; a first meter starts at its
// history. A change of meter, activity source, type or usage analyses the
// appliance again in a new learning generation.
func (s *Service) Update(ctx context.Context, id string, base int64, c Config) (Appliance, error) {
	if err := c.Normalize(); err != nil {
		return Appliance{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Appliance{}, err
	}
	if cur.Revision != base {
		return Appliance{}, ErrStale
	}
	others, err := s.all(ctx)
	if err != nil {
		return Appliance{}, err
	}
	c.ID = id
	// the marker of the migration stays; saving is checking what it kept
	c.MigratedFrom, c.Migration = cur.Config.MigratedFrom, nil
	// the reason shifting is off stays until the user turns it on
	c.ShiftOffReason = ""
	if !c.Flex.Shiftable {
		c.ShiftOffReason = cur.Config.ShiftOffReason
	}
	if err := s.checkConfig(c, id, others); err != nil {
		return Appliance{}, err
	}
	if err := s.checkActivity(ctx, c, id, others); err != nil {
		return Appliance{}, err
	}
	now := s.now().UTC()
	a := cur
	a.Config, a.Revision, a.UpdatedAt = c, base+1, now
	relearn := c.Type != cur.Config.Type || c.Usage != cur.Config.Usage
	dirtyFrom := a.LearnFrom
	old, hadOpen := cur.OpenSource()
	switch {
	case c.Source == nil && hadOpen:
		a.Sources = closeOpen(a.Sources, now)
	case c.Source != nil && (!hadOpen || old.DeviceID != c.Source.DeviceID || old.Shared != c.Source.Shared):
		from := now.Truncate(QuarterStep)
		if !hadOpen {
			first, err := s.sourceStart(ctx, c.Source.DeviceID, cur, others, now)
			if err != nil {
				return Appliance{}, err
			}
			from = first
		}
		a.Sources = append(closeOpen(a.Sources, from), Source{DeviceID: c.Source.DeviceID, Shared: c.Source.Shared, From: from})
		if from.Before(a.LearnFrom) && len(cur.Sources) == 0 {
			a.LearnFrom = from // the history of a first meter is learned too
		}
		if !relearn || from.Before(dirtyFrom) {
			dirtyFrom = maxTime(from, a.LearnFrom)
		}
		relearn = true
	}
	if act := activityID(c); act != activityID(cur.Config) {
		// another activity source: a new learning generation, over the
		// history of the new source when it is the first one
		if act != "" && cur.Config.Activity == nil && !ownMeter(cur) {
			from, err := s.activityStart(ctx, act, now)
			if err != nil {
				return Appliance{}, err
			}
			a.LearnFrom = minTime(a.LearnFrom, from)
		}
		dirtyFrom, relearn = a.LearnFrom, true
	}
	row, err := toRow(a)
	if err != nil {
		return Appliance{}, err
	}
	u := store.ApplianceUpdate{Row: row, Base: base, Relearn: relearn, DirtyFrom: dirtyFrom}
	if relearn {
		u.DirtySeq = s.markDirty(id, dirtyFrom)
	}
	if err := s.Store.UpdateAppliance(ctx, u); err != nil {
		if errors.Is(err, store.ErrNameTaken) {
			return Appliance{}, invalid("er is al een apparaat met de naam %q", c.Name)
		}
		return Appliance{}, err
	}
	if err := s.reindex(ctx); err != nil {
		return Appliance{}, err
	}
	s.Kick()
	s.changed(id, a.Revision)
	return a, nil
}

// closeOpen ends the open period at at; a period that would be empty is
// dropped.
func closeOpen(sources []Source, at time.Time) []Source {
	out := make([]Source, 0, len(sources))
	for _, src := range sources {
		if src.Open() {
			if !at.After(src.From) {
				continue
			}
			src.To = at
		}
		out = append(out, src)
	}
	return out
}

// Delete removes an appliance with everything learned and registered of it,
// made on revision base. The measurements of its meter stay.
func (s *Service) Delete(ctx context.Context, id string, base int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.Store.DeleteAppliance(ctx, id, base); err != nil {
		return err
	}
	s.forget(id)
	if err := s.reindex(ctx); err != nil {
		return err
	}
	s.changed(id, 0)
	return nil
}

// Learn pauses, resumes, re-analyses or resets the learning of an
// appliance, or dismisses what its migration kept. A reset wipes the
// measured events, the coverage and the profile and learns from now;
// keepManual keeps the manual values and the registrations.
func (s *Service) Learn(ctx context.Context, id, action string, keepManual bool) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	a, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	switch action {
	case ActionPause, ActionResume:
		want := LearningPaused
		if action == ActionResume {
			want = LearningOn
		}
		if a.Config.Learning == want {
			return nil
		}
		a.Config.Learning = want
		if err := s.saveConfig(ctx, a, now); err != nil {
			return err
		}
		s.Kick()
	case ActionDismissMigration:
		if a.Config.Migration == nil {
			return nil
		}
		a.Config.Migration = nil
		return s.saveConfig(ctx, a, now)
	case ActionReanalyse:
		seq := s.markDirty(id, a.LearnFrom)
		if err := s.Store.Reanalyse(ctx, id, a.LearnFrom, seq); err != nil {
			return err
		}
		s.Kick()
	case ActionReset:
		base := a.Revision
		a.Revision, a.UpdatedAt, a.LearnFrom = base+1, now, now.Truncate(QuarterStep)
		if !keepManual {
			a.Config.Manual = Manual{Windows: a.Config.Manual.Windows, Days: a.Config.Manual.Days, Months: a.Config.Manual.Months}
			a.Config.Manual.EnergyKWh, a.Config.Manual.PowerKW, a.Config.Manual.DurationMin = nil, nil, nil
			a.Config.Pinned = []string{}
		}
		row, err := toRow(a)
		if err != nil {
			return err
		}
		rev, err := s.Store.ResetLearning(ctx, row, base, !keepManual)
		if err != nil {
			return err
		}
		s.mu.Lock()
		if st := s.state[id]; st != nil {
			st.dirty, st.watermark, st.analysedAt = false, a.LearnFrom, time.Time{}
			st.gen++
		}
		s.mu.Unlock()
		s.changed(id, rev)
	default:
		return invalid("onbekende actie %q", action)
	}
	return nil
}

// saveConfig stores a changed configuration of a as the next revision,
// without learning again.
func (s *Service) saveConfig(ctx context.Context, a Appliance, now time.Time) error {
	base := a.Revision
	a.Revision, a.UpdatedAt = base+1, now
	row, err := toRow(a)
	if err != nil {
		return err
	}
	if err := s.Store.UpdateAppliance(ctx, store.ApplianceUpdate{Row: row, Base: base}); err != nil {
		return err
	}
	if err := s.reindex(ctx); err != nil {
		return err
	}
	s.changed(a.Config.ID, a.Revision)
	return nil
}

// Registration is a moment of use the user registers: a start and an end
// or a duration, and optionally the energy.
type Registration struct {
	Start       time.Time
	End         *time.Time
	DurationMin *int
	KWh         *float64
}

// Register stores a moment of use. It is refused when it lies in the
// future, lasts longer than a day, overlaps a registration of the appliance
// (OverlapError) or would be more than MaxRegistrationsPerDay on its day.
func (s *Service) Register(ctx context.Context, id string, r Registration) (Event, error) {
	start := r.Start.UTC().Truncate(time.Minute)
	var end time.Time
	switch {
	case r.End != nil && r.DurationMin != nil:
		return Event{}, invalid("geef een einde óf een duur, niet allebei")
	case r.End != nil:
		end = r.End.UTC().Truncate(time.Minute)
	case r.DurationMin != nil:
		end = start.Add(time.Duration(*r.DurationMin) * time.Minute)
	default:
		return Event{}, invalid("een gebruiksmoment heeft een einde of een duur")
	}
	if err := checkSpan(start, end, r.KWh, s.now()); err != nil {
		return Event{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.Get(ctx, id); err != nil {
		return Event{}, err
	}
	overl, err := s.Store.ApplianceEventsOverlapping(ctx, id, EventRegistered, start, end, MaxCycle)
	if err != nil {
		return Event{}, err
	}
	for _, o := range fromEvents(overl) {
		os, oe, _ := o.Effective()
		if os.Before(end) && oe.After(start) {
			return Event{}, OverlapError{Existing: o}
		}
	}
	loc := s.loc()
	day := localMidnight(start, loc)
	n, err := s.Store.CountApplianceEvents(ctx, id, EventRegistered, day, day.AddDate(0, 0, 1))
	if err != nil {
		return Event{}, err
	}
	if n >= MaxRegistrationsPerDay {
		return Event{}, invalid("hoogstens %d registraties per dag", MaxRegistrationsPerDay)
	}
	ev := Event{ID: newID(), ApplianceID: id, Origin: EventRegistered, Start: start, End: end, KWh: r.KWh,
		UserState: StateNone, CreatedAt: s.now().UTC()}
	if err := s.saveUser(ctx, id, []Event{ev}, nil); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// checkSpan checks the times and energy of a moment.
func checkSpan(start, end time.Time, kwh *float64, now time.Time) error {
	switch {
	case start.After(now):
		return invalid("een gebruiksmoment kan niet in de toekomst beginnen")
	case !end.After(start):
		return invalid("het einde moet na het begin liggen")
	case end.Sub(start) > MaxCycle:
		return invalid("een gebruiksmoment duurt hoogstens 24 uur")
	case kwh != nil && (math.IsNaN(*kwh) || *kwh <= 0 || *kwh > MaxEnergyKWh):
		return invalid("energie moet groter dan 0 en hoogstens %g kWh zijn", MaxEnergyKWh)
	}
	return nil
}

// saveUser stores the user's change of events and marks the profile to be
// learned again (the epoch moves, so a running analysis starts over).
func (s *Service) saveUser(ctx context.Context, id string, upsert []Event, remove []string) error {
	from := s.watermark(id)
	seq := s.markDirty(id, from)
	if err := s.Store.SaveUserEvents(ctx, id, toEvents(upsert), remove, from, seq); err != nil {
		return err
	}
	s.Kick()
	return nil
}

// Judgement is the user's verdict on an event: confirm, correct (any of
// Start, End, KWh), reject, split at At, or merge With another event.
type Judgement struct {
	Action string
	Start  *time.Time
	End    *time.Time
	KWh    *float64
	At     *time.Time
	With   string
}

// Judge applies the user's verdict to an event and returns the changed
// events.
func (s *Service) Judge(ctx context.Context, id, eventID string, j Judgement) ([]Event, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	row, err := s.Store.ApplianceEvent(ctx, id, eventID)
	if err != nil {
		return nil, err
	}
	e := fromEvent(row)
	if e.MergedInto != "" {
		return nil, invalid("dit moment is samengevoegd met een ander moment")
	}
	var changed []Event
	switch j.Action {
	case ActionConfirm:
		if !observed(e.Origin) {
			return nil, invalid("alleen een gemeten moment kan bevestigd worden")
		}
		e.UserState, e.UserStart, e.UserEnd, e.UserKWh = StateConfirmed, nil, nil, nil
		changed = []Event{e}
	case ActionReject:
		e.UserState = StateRejected
		changed = []Event{e}
	case ActionCorrect:
		if j.Start == nil && j.End == nil && j.KWh == nil {
			return nil, invalid("geef een nieuw begin, einde of energie")
		}
		s0, e0, k0 := e.Effective()
		if j.Start != nil {
			s0 = j.Start.UTC().Truncate(time.Minute)
		}
		if j.End != nil {
			e0 = j.End.UTC().Truncate(time.Minute)
		}
		if j.KWh != nil {
			k0 = j.KWh
		}
		if err := checkSpan(s0, e0, k0, s.now()); err != nil {
			return nil, err
		}
		e.UserState, e.UserStart, e.UserEnd, e.UserKWh = StateCorrected, &s0, &e0, k0
		changed = []Event{e}
	case ActionSplit:
		parts, err := splitEvent(e, j.At, newID, s.now().UTC())
		if err != nil {
			return nil, err
		}
		changed = parts
	case ActionMerge:
		if j.With == "" || j.With == e.ID {
			return nil, invalid("kies een ander moment om mee samen te voegen")
		}
		orow, err := s.Store.ApplianceEvent(ctx, id, j.With)
		if err != nil {
			return nil, err
		}
		merged, err := mergeEvents(e, fromEvent(orow))
		if err != nil {
			return nil, err
		}
		changed = merged
	default:
		return nil, invalid("onbekende actie %q", j.Action)
	}
	if err := s.saveUser(ctx, id, changed, nil); err != nil {
		return nil, err
	}
	return changed, nil
}

// splitEvent cuts an event at at: the first part keeps the event, the
// second is a new event of the same origin; both are corrections, and the
// energy is divided by the measured shape (else by time).
func splitEvent(e Event, at *time.Time, id func() string, now time.Time) ([]Event, error) {
	if at == nil {
		return nil, invalid("geef het moment waarop gesplitst wordt")
	}
	cut := at.UTC().Truncate(time.Minute)
	s0, e0, k0 := e.Effective()
	if !cut.After(s0) || !cut.Before(e0) {
		return nil, invalid("het splitsmoment moet binnen het gebruiksmoment liggen")
	}
	if e.Origin == EventMeasured && cut.Sub(e.Start)%QuarterStep != 0 {
		return nil, invalid("een gemeten moment wordt op een kwartier gesplitst")
	}
	share := float64(cut.Sub(s0)) / float64(e0.Sub(s0))
	if len(e.Shape) > 0 {
		before, total := 0.0, 0.0
		for i, v := range e.Shape {
			total += v
			if e.Start.Add(time.Duration(i) * QuarterStep).Before(cut) {
				before += v
			}
		}
		if total > 0 {
			share = before / total
		}
	}
	first, second := e, Event{ID: id(), ApplianceID: e.ApplianceID, Origin: e.Origin, Start: cut, End: maxTime(e.End, cut.Add(time.Minute)),
		DeviceID: e.DeviceID, Quality: e.Quality, UserState: StateCorrected, CreatedAt: now, Mode: e.Mode}
	first.UserState = StateCorrected
	fs, fe := s0, cut
	first.UserStart, first.UserEnd = &fs, &fe
	ss, se := cut, e0
	second.UserStart, second.UserEnd = &ss, &se
	if e.KWh != nil && len(e.Shape) > 0 {
		k := int(cut.Sub(e.Start) / QuarterStep)
		if k > 0 && k < len(e.Shape) {
			second.Shape = append([]float64(nil), e.Shape[k:]...)
			first.Shape = append([]float64(nil), e.Shape[:k]...)
			rest := round(sum(second.Shape), kwhDigits)
			head := round(sum(first.Shape), kwhDigits)
			second.KWh, first.KWh = &rest, &head
		}
	}
	if k0 != nil {
		a, b := round(*k0*share, kwhDigits), round(*k0*(1-share), kwhDigits)
		first.UserKWh, second.UserKWh = &a, &b
	}
	return []Event{first, second}, nil
}

func sum(v []float64) float64 {
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t
}

// mergeEvents makes one moment of two: e spans both (a correction) and
// other points to it.
func mergeEvents(e, other Event) ([]Event, error) {
	if e.UserState == StateRejected || other.UserState == StateRejected {
		return nil, invalid("een afgewezen moment kan niet samengevoegd worden")
	}
	if other.MergedInto != "" {
		return nil, invalid("dit moment is al samengevoegd")
	}
	s0, e0, k0 := e.Effective()
	s1, e1, k1 := other.Effective()
	start, end := minTime(s0, s1), maxTime(e0, e1)
	if end.Sub(start) > MaxCycle {
		return nil, invalid("samen duren deze momenten langer dan 24 uur")
	}
	var kwh *float64
	switch {
	case k0 != nil && k1 != nil:
		v := round(*k0+*k1, kwhDigits)
		kwh = &v
	case k0 != nil:
		kwh = k0
	case k1 != nil:
		kwh = k1
	}
	e.UserState, e.UserStart, e.UserEnd, e.UserKWh = StateCorrected, &start, &end, kwh
	other.MergedInto = e.ID
	if other.UserState == StateNone || other.UserState == "" {
		other.UserState = StateCorrected
	}
	return []Event{e, other}, nil
}

// DeleteEvent removes a registered moment; measured moments are judged,
// not deleted. Events merged into it stand on their own again.
func (s *Service) DeleteEvent(ctx context.Context, id, eventID string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	row, err := s.Store.ApplianceEvent(ctx, id, eventID)
	if err != nil {
		return err
	}
	if row.Origin != EventRegistered {
		return invalid("alleen een geregistreerd moment kan verwijderd worden; een gemeten moment kun je afwijzen")
	}
	s0, e0, _ := fromEvent(row).Effective()
	near, err := s.Store.ApplianceEventsOverlapping(ctx, id, "", s0.Add(-MaxCycle), e0.Add(MaxCycle), MaxCycle)
	if err != nil {
		return err
	}
	var freed []Event
	for _, n := range fromEvents(near) {
		if n.MergedInto == eventID {
			n.MergedInto = ""
			freed = append(freed, n)
		}
	}
	return s.saveUser(ctx, id, freed, []string{eventID})
}

// cursorSep separates the start and the id in a page cursor.
const cursorSep = "_"

// parseCursor reads the opaque next_before of a profile page ("": none).
func parseCursor(s string) (*store.EventCursor, error) {
	if s == "" {
		return nil, nil
	}
	sec, id, ok := strings.Cut(s, cursorSep)
	n, err := strconv.ParseInt(sec, 10, 64)
	if !ok || err != nil || id == "" {
		return nil, invalid("ongeldige paginaverwijzing")
	}
	return &store.EventCursor{Start: time.Unix(n, 0).UTC(), ID: id}, nil
}

// ProfileView returns the profile screen of an appliance with a page of its
// events, newest first, before the event before ("" from the newest).
func (s *Service) ProfileView(ctx context.Context, id, before string) (ProfileView, error) {
	e, err := s.Effective(ctx, id)
	if err != nil {
		return ProfileView{}, err
	}
	v := ProfileView{ApplianceID: id, Revision: e.ProfileRevision, Status: e.Status, Confidence: e.Confidence,
		AnalysedAt: e.AnalysedAt, Fields: e.Fields, Progress: e.Progress, Events: []EventView{}, Months: []Month{},
		Temperatures: []Temperature{}, Migration: e.Config.Migration, ShiftOffReason: e.Config.ShiftOffReason}
	if p := e.Profile; p != nil {
		v.Shift, v.Months, v.Temperature, v.Why, v.Usual = p.Shift, p.Months, p.Temp, p.Why, p.Usual
		if p.Temps != nil {
			v.Temperatures = p.Temps
		}
		v.Heatmap = HeatmapView{Starts: p.Heatmap.Starts, Active: p.Heatmap.Active, Registered: p.Heatmap.Registered}
		if v.Months == nil {
			v.Months = []Month{}
		}
	} else {
		v.Why.Rule = ruleText(e.Config.Type, e.Config.Usage, nil, e.Config.Activity != nil)
	}
	cursor, err := parseCursor(before)
	if err != nil {
		return ProfileView{}, err
	}
	rows, more, err := s.Store.ApplianceEventsPage(ctx, id, cursor, EventsPage)
	if err != nil {
		return ProfileView{}, err
	}
	page := fromEvents(rows)
	if len(page) > 0 {
		lo, hi := page[len(page)-1].Start, page[0].End
		for _, ev := range page {
			s0, e0, _ := ev.Effective()
			lo, hi = minTime(lo, s0), maxTime(hi, e0)
		}
		near, err := s.Store.ApplianceEventsOverlapping(ctx, id, "", lo.Add(-Proximity), hi.Add(Proximity), MaxCycle)
		if err != nil {
			return ProfileView{}, err
		}
		linked := map[string]bool{}
		for _, m := range Moments(fromEvents(near)) {
			if m.Measured && len(m.IDs) > 1 {
				for _, mid := range m.IDs {
					linked[mid] = true
				}
			}
		}
		for _, ev := range page {
			v.Events = append(v.Events, ViewOf(ev, linked[ev.ID]))
		}
		if more {
			last := page[len(page)-1]
			next := strconv.FormatInt(last.Start.Unix(), 10) + cursorSep + last.ID
			v.NextBefore = &next
		}
	}
	return v, nil
}
