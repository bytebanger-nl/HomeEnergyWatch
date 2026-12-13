package thermal

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Statuses of a zone's profile.
const (
	StatusLearning   = "learning"   // no profile yet (the backfill runs)
	StatusRelearning = "relearning" // learning started over; the old profile is not used
	StatusPaused     = "paused"
	StatusBuilding   = "building" // in opbouw: not enough evidence yet
	StatusReady      = "ready"    // k and a source's response at least "redelijk"
)

// Learning actions (POST /api/thermal/zones/{id}/learning).
const (
	ActionPause     = "pause"
	ActionResume    = "resume"
	ActionReanalyse = "reanalyse"
	ActionReset     = "reset"
)

// MaxEpisodesShown is how many recent episodes the profile view lists.
const MaxEpisodesShown = 50

// Progress is how far learning a field is: usable observations of the
// needed ones (e.g. "3 van 5 opwarmmomenten").
type Progress struct {
	Field  string `json:"field"`
	Seen   int    `json:"seen"`
	Needed int    `json:"needed"`
}

// ZoneView is a zone as the API shows it: its configuration with the state
// of its published profile (never a history scan).
type ZoneView struct {
	Zone
	// Indoor is the zone's current room temperature (nil: none in the last
	// IndoorMaxAge).
	Indoor          *IndoorNow  `json:"indoor"`
	Status          string      `json:"status"`
	ProfileRevision int64       `json:"profile_revision"`
	AnalysedAt      *time.Time  `json:"analysed_at"`
	AnalysedTo      time.Time   `json:"analysed_to"`
	Sensor          SensorState `json:"sensor"`
	Counts          Counts      `json:"counts"`
	Progress        []Progress  `json:"progress"`
}

// ProfileView is a zone with its effective profile (the user's values
// applied) and its latest episodes.
type ProfileView struct {
	ZoneView
	Profile  *Profile  `json:"profile"`
	Episodes []Episode `json:"episodes"`
}

// storeErr maps the store's errors.
func storeErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, store.ErrStale):
		return ErrStale
	case errors.Is(err, store.ErrZoneNameTaken):
		return invalid("er is al een zone met deze naam")
	}
	return err
}

// view makes the view of a stored zone.
func (s *Service) view(ctx context.Context, st store.ThermalZoneState, devices map[string]Device) (ZoneView, *Profile, error) {
	z, err := zoneOf(st.Row)
	if err != nil {
		return ZoneView{}, nil, err
	}
	indoor, err := s.indoorNow(ctx, z, devices)
	if err != nil {
		return ZoneView{}, nil, err
	}
	v := ZoneView{Zone: z, Indoor: indoor, ProfileRevision: st.Profile.Revision, AnalysedAt: st.Profile.AnalysedAt, AnalysedTo: st.Profile.AnalysedTo,
		Sensor: sensorState(z, devices), Progress: []Progress{}}
	p := decodeProfile(st.Profile.Profile)
	switch {
	case p != nil && p.LearnEpoch != z.LearnEpoch:
		p = nil
		v.Status = StatusRelearning
	case p == nil:
		v.Status = StatusLearning
	}
	eff := Effective(p, z.Config)
	if eff != nil {
		v.Counts = eff.Counts
		v.Status = StatusBuilding
		ready := eff.K.Value != nil
		anySource := false
		need := func(field string, seen int) {
			if seen < MinEvidence {
				v.Progress = append(v.Progress, Progress{Field: field, Seen: seen, Needed: MinEvidence})
			}
		}
		need(FieldK, eff.K.Sample)
		for _, sp := range eff.Sources {
			f, _ := sp.field(FieldRise60)
			need(f.Key, sp.Episodes)
			if f.Value != nil {
				anySource = true
			}
		}
		if ready && (anySource || len(eff.Sources) == 0) {
			v.Status = StatusReady
		}
	}
	if z.Config.Learning == LearningPaused {
		v.Status = StatusPaused
	}
	return v, eff, nil
}

// Zones returns every zone with the state of its profile.
func (s *Service) Zones(ctx context.Context) ([]ZoneView, error) {
	states, err := s.Store.ThermalZones(ctx)
	if err != nil {
		return nil, err
	}
	devices := s.devices()
	out := make([]ZoneView, 0, len(states))
	for _, st := range states {
		v, _, err := s.view(ctx, st, devices)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ZoneView returns one zone.
func (s *Service) ZoneView(ctx context.Context, id string) (ZoneView, error) {
	st, err := s.Store.ThermalZone(ctx, id)
	if err != nil {
		return ZoneView{}, storeErr(err)
	}
	v, _, err := s.view(ctx, st, s.devices())
	return v, err
}

// Profile returns a zone's effective profile with its latest episodes.
func (s *Service) Profile(ctx context.Context, id string) (ProfileView, error) {
	st, err := s.Store.ThermalZone(ctx, id)
	if err != nil {
		return ProfileView{}, storeErr(err)
	}
	v, eff, err := s.view(ctx, st, s.devices())
	if err != nil {
		return ProfileView{}, err
	}
	now := s.now()
	rows, err := s.Store.ThermalEpisodes(ctx, id, now.Add(-BaseWindow), now.Add(time.Minute))
	if err != nil {
		return ProfileView{}, err
	}
	eps := slices.DeleteFunc(fromStore(rows), func(e Episode) bool { return e.Epoch != v.LearnEpoch })
	if len(eps) > MaxEpisodesShown {
		eps = eps[len(eps)-MaxEpisodesShown:]
	}
	slices.Reverse(eps)
	if eps == nil {
		eps = []Episode{}
	}
	return ProfileView{ZoneView: v, Profile: eff, Episodes: eps}, nil
}

// Suggestions proposes zones from the existing links (§5.4).
func (s *Service) Suggestions(ctx context.Context) ([]Suggestion, error) {
	states, err := s.Store.ThermalZones(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, st := range states {
		if z, err := zoneOf(st.Row); err == nil {
			used[z.Config.Sensor] = true
		}
	}
	var devices []Device
	if s.Devices != nil {
		devices = s.Devices()
	}
	out := Suggest(devices, used)
	if out == nil {
		out = []Suggestion{}
	}
	return out, nil
}

// checkDevices checks that the sensor and sources of a configuration exist
// (unchanged ones are not checked again: a device that disappeared does not
// block changing the rest).
func checkDevices(c Config, old *Config, devices map[string]Device) error {
	if old == nil || old.Sensor != c.Sensor {
		d, ok := devices[c.Sensor]
		if !ok {
			return invalid("temperatuursensor niet gevonden")
		}
		if d.RoomMetric == "" {
			return invalid("%q meet geen kamertemperatuur", d.Name)
		}
	}
	known := map[string]bool{}
	if old != nil {
		for _, src := range old.Sources {
			known[src.Key()] = true
		}
	}
	for _, src := range c.Sources {
		if src.DeviceID == "" || known[src.Key()] {
			continue
		}
		d, ok := devices[src.DeviceID]
		if !ok {
			return invalid("apparaat van bron %q niet gevonden", src.Kind)
		}
		if d.Kind != src.Kind {
			return invalid("%q is geen bron van het soort %q", d.Name, src.Kind)
		}
	}
	return nil
}

// checkCoupled checks that the coupled zones exist.
func checkCoupled(c Config, states []store.ThermalZoneState) error {
	ids := map[string]bool{}
	for _, st := range states {
		ids[st.Row.ID] = true
	}
	for _, id := range c.CoupledWith {
		if !ids[id] || id == c.ID {
			return invalid("gekoppelde zone niet gevonden")
		}
	}
	return nil
}

// learnFrom is where a new zone learns from: the oldest stored room value
// of its sensor, at most the retention back; now without any.
func (s *Service) learnFrom(ctx context.Context, sensor Device, now time.Time) (time.Time, error) {
	metric := sensor.RoomMetric
	if metric == "" {
		metric = plugin.RoomMetric
	}
	first, ok, err := s.Store.FirstPluginSample(ctx, sensor.ID, metric)
	if err != nil {
		return time.Time{}, err
	}
	oldest := now.Add(-s.retention())
	switch {
	case !ok || first.After(now):
		return now.Truncate(Block), nil
	case first.Before(oldest):
		return oldest.Truncate(Block), nil
	}
	return first.Truncate(Block), nil
}

// Create stores a new zone; it learns from its sensor's history (bounded
// backfill, in chunks with pauses).
func (s *Service) Create(ctx context.Context, c Config) (ZoneView, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	states, err := s.Store.ThermalZones(ctx)
	if err != nil {
		return ZoneView{}, err
	}
	if len(states) >= MaxZones {
		return ZoneView{}, invalid("hoogstens %d zones", MaxZones)
	}
	devices := s.devices()
	c.ID = newID()
	c.Learning = LearningOn
	if err := c.normalize(devices); err != nil {
		return ZoneView{}, err
	}
	if err := checkDevices(c, nil, devices); err != nil {
		return ZoneView{}, err
	}
	if err := checkCoupled(c, states); err != nil {
		return ZoneView{}, err
	}
	now := s.now().UTC()
	c.Location = s.location(ctx)
	from, err := s.learnFrom(ctx, devices[c.Sensor], now)
	if err != nil {
		return ZoneView{}, err
	}
	z := Zone{Config: c, Revision: 1, LearnFrom: from, CreatedAt: now, UpdatedAt: now,
		Sensors: []SensorPeriod{{DeviceID: c.Sensor, From: from}}}
	seq := s.markDirty(c.ID, from)
	s.mu.Lock()
	s.state[c.ID].location, s.state[c.ID].watermark = c.Location, from
	s.mu.Unlock()
	if err := s.Store.CreateThermalZone(ctx, rowOf(z), seq); err != nil {
		s.mu.Lock()
		delete(s.state, c.ID)
		s.mu.Unlock()
		return ZoneView{}, storeErr(err)
	}
	s.Kick()
	s.changed(c.ID, 0)
	return s.ZoneView(ctx, c.ID)
}

// Update changes a zone made on revision base. Another sensor counts from
// now (the old one keeps its period: no history lost); another sensor or
// other sources start learning over. The learning state and the location
// are not changed here.
func (s *Service) Update(ctx context.Context, id string, base int64, c Config) (ZoneView, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	states, err := s.Store.ThermalZones(ctx)
	if err != nil {
		return ZoneView{}, err
	}
	var cur *store.ThermalZoneState
	for i := range states {
		if states[i].Row.ID == id {
			cur = &states[i]
		}
	}
	if cur == nil {
		return ZoneView{}, ErrNotFound
	}
	z, err := zoneOf(cur.Row)
	if err != nil {
		return ZoneView{}, err
	}
	if z.Revision != base {
		return ZoneView{}, ErrStale
	}
	devices := s.devices()
	c.ID, c.Learning, c.Location = id, z.Config.Learning, z.Config.Location
	if err := c.normalize(devices); err != nil {
		return ZoneView{}, err
	}
	if err := checkDevices(c, &z.Config, devices); err != nil {
		return ZoneView{}, err
	}
	if err := checkCoupled(c, states); err != nil {
		return ZoneView{}, err
	}
	now := s.now().UTC()
	relearn := !sameSources(c.Sources, z.Config.Sources)
	if c.Sensor != z.Config.Sensor {
		relearn = true
		for i := range z.Sensors {
			if z.Sensors[i].To.IsZero() {
				z.Sensors[i].To = now
			}
		}
		z.Sensors = append(z.Sensors, SensorPeriod{DeviceID: c.Sensor, From: now})
	}
	z.Config, z.UpdatedAt = c, now
	var seq int64
	if relearn {
		seq = s.markDirty(id, z.LearnFrom)
	}
	if err := s.Store.UpdateThermalZone(ctx, store.ThermalZoneUpdate{Row: rowOf(z), Base: base, Relearn: relearn, Seq: seq}); err != nil {
		return ZoneView{}, storeErr(err)
	}
	if relearn {
		s.Kick()
	}
	v, err := s.ZoneView(ctx, id)
	if err == nil {
		s.changed(id, v.ProfileRevision)
	}
	return v, err
}

// sameSources reports whether two source lists hold the same sources.
func sameSources(a, b []Source) bool {
	if len(a) != len(b) {
		return false
	}
	keys := map[string]bool{}
	for _, s := range a {
		keys[s.Key()] = true
	}
	for _, s := range b {
		if !keys[s.Key()] {
			return false
		}
	}
	return true
}

// Delete removes a zone made on revision base with what it learned (never
// the measurements).
func (s *Service) Delete(ctx context.Context, id string, base int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.Store.DeleteThermalZone(ctx, id, base); err != nil {
		return storeErr(err)
	}
	s.mu.Lock()
	if st := s.state[id]; st != nil {
		st.gen++
	}
	delete(s.state, id)
	s.mu.Unlock()
	s.changed(id, 0)
	return nil
}

// Learn pauses, resumes, re-analyses or resets a zone's learning. A reset
// drops the episodes and the learned profile, never the measurements, and
// the manual values only with clearManual.
func (s *Service) Learn(ctx context.Context, id, action string, clearManual bool) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	st, err := s.Store.ThermalZone(ctx, id)
	if err != nil {
		return storeErr(err)
	}
	z, err := zoneOf(st.Row)
	if err != nil {
		return err
	}
	switch action {
	case ActionPause, ActionResume:
		learning := LearningPaused
		if action == ActionResume {
			learning = LearningOn
		}
		if err := s.Store.SetThermalLearning(ctx, id, learning); err != nil {
			return storeErr(err)
		}
		s.mu.Lock()
		if ls := s.state[id]; ls != nil {
			ls.paused = learning == LearningPaused
		}
		s.mu.Unlock()
	case ActionReanalyse:
		seq := s.markDirty(id, z.LearnFrom)
		if err := s.Store.ReanalyseThermal(ctx, id, seq); err != nil {
			return storeErr(err)
		}
	case ActionReset:
		c := z.Config
		if clearManual {
			c.Manual, c.Pinned = map[string]float64{}, []string{}
		}
		seq := s.markDirty(id, z.LearnFrom)
		if err := s.Store.ResetThermal(ctx, id, marshal(c), z.Revision, seq, s.now()); err != nil {
			return storeErr(err)
		}
		s.mu.Lock()
		if ls := s.state[id]; ls != nil {
			ls.gen++
			ls.watermark, ls.analysedAt = z.LearnFrom, time.Time{}
		}
		s.mu.Unlock()
	default:
		return invalid("onbekende actie %q", action)
	}
	s.Kick()
	s.changed(id, st.Profile.Revision)
	return nil
}

// DeviceChoice is a plugin device the zone editor offers, with what it can
// be: a sensor (with its class) and/or a source.
type DeviceChoice struct {
	Device
	SensorClass string `json:"sensor_class,omitempty"`
	HasRoom     bool   `json:"has_room"`
}

// DeviceChoices lists the plugin devices that can be a zone's sensor or
// source.
func (s *Service) DeviceChoices() []DeviceChoice {
	out := []DeviceChoice{}
	if s.Devices == nil {
		return out
	}
	for _, d := range s.Devices() {
		c := DeviceChoice{Device: d, HasRoom: d.RoomMetric != ""}
		if c.HasRoom {
			c.SensorClass = d.SensorClass()
		}
		if c.HasRoom || d.Kind != "" {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b DeviceChoice) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	return out
}

// Origins of a current room temperature.
const (
	OriginExternal = "external" // the external room sensor linked to the zone's device
	OriginOwn      = "own"      // the sensor device's own sensor
)

// IndoorNow is a zone's current room temperature as the precedence rule
// gives it (the linked external sensor while it is online and recent, else
// the device's own sensor; plugin.RoomMetric): its last reading, when it
// was taken, where it came from and its sensor class. The return air of
// an air conditioner is never "external". Representative: it is a room
// temperature (return air never is, also when it is all the zone has).
type IndoorNow struct {
	Value          float64   `json:"value"`
	At             time.Time `json:"at"`
	Origin         string    `json:"origin"`
	Class          string    `json:"class"`
	Device         string    `json:"device"`
	Representative bool      `json:"representative"`
}

// indoorNow reads the last room temperature of the zone's current sensor
// in the last IndoorMaxAge.
func (s *Service) indoorNow(ctx context.Context, z Zone, devices map[string]Device) (*IndoorNow, error) {
	now := s.now()
	rd := reader{st: s.Store, devices: devices}
	rs, err := rd.roomSamples(ctx, z.Config.Sensor, now.Add(-IndoorMaxAge), now.Add(time.Millisecond))
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	last := rs[len(rs)-1]
	d, ok := devices[z.Config.Sensor]
	in := &IndoorNow{Value: round(last.V, 2), At: last.At, Origin: OriginOwn, Class: SensorRoom, Device: z.Config.Sensor}
	switch {
	case !ok:
	case last.Own || !d.LinkSensor || d.Sensor == "":
		// (without a linked sensor the value can only be the device's own)
		in.Class = d.ownClass()
	default:
		in.Origin, in.Class, in.Device = OriginExternal, SensorRoom, d.Sensor
	}
	in.Representative = in.Class != SensorReturnAir
	return in, nil
}
