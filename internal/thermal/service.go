package thermal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// Scheduling of the learning (§5.4).
const (
	// DefaultTick is how often Run looks for zones to analyse.
	DefaultTick = 15 * time.Minute
	// ChunkDays bounds one analysis step: a backfill goes in steps of this
	// many days, with DefaultChunkPause between them so the writers of
	// measurements go first.
	ChunkDays         = 7
	DefaultChunkPause = 250 * time.Millisecond
	// Margin: samples newer than now - Margin are not analysed yet (a run
	// may still go on; the weather hours come later).
	Margin = 2 * time.Hour
	// DueLag: a zone whose watermark lags more than this is analysed.
	DueLag = 15 * time.Minute
	// ProfileRefresh: a profile is published again at least this often, so
	// its windows follow the clock.
	ProfileRefresh = 24 * time.Hour
	// DefaultRetention is how far back a new zone learns (the retention of
	// plugin_samples, HWLOCAL_RETENTION_DAYS).
	DefaultRetention = 400 * 24 * time.Hour
	// readBack is how far before a step's start its history is read (to
	// see a run's switch-on and the block before it).
	readBack = time.Hour
	// couplingShare and couplingK: two zones are proposed as coupled when
	// at least this share of one's passive periods overlap the other's
	// and their k differ at most couplingK (relative).
	couplingShare = 0.7
	couplingK     = 0.25
)

// Store is what the service needs of the database (implemented by
// *store.Store).
type Store interface {
	ThermalZones(ctx context.Context) ([]store.ThermalZoneState, error)
	ThermalZone(ctx context.Context, id string) (store.ThermalZoneState, error)
	CreateThermalZone(ctx context.Context, z store.ThermalZoneRow, seq int64) error
	UpdateThermalZone(ctx context.Context, u store.ThermalZoneUpdate) error
	DeleteThermalZone(ctx context.Context, id string, base int64) error
	MarkThermalDirty(ctx context.Context, id string, from time.Time, seq int64) error
	SetThermalLearning(ctx context.Context, id, learning string) error
	ReanalyseThermal(ctx context.Context, id string, seq int64) error
	ResetThermal(ctx context.Context, id, config string, base, seq int64, now time.Time) error
	ThermalEpisodes(ctx context.Context, id string, from, to time.Time) ([]store.ThermalEpisode, error)
	PublishThermal(ctx context.Context, p store.ThermalPublication) (int64, error)
	PluginSeries(ctx context.Context, deviceID, metric string, from, to time.Time, step time.Duration) ([]store.PluginPoint, error)
	PluginSamples(ctx context.Context, deviceID, metric string, from, to time.Time) ([]store.PluginSampleAt, error)
	FirstPluginSample(ctx context.Context, deviceID, metric string) (time.Time, bool, error)
	Minutes(ctx context.Context, deviceID string, from, to time.Time) ([]store.Minute, error)
	Quarters(ctx context.Context, deviceID string, from, to time.Time) ([]store.Quarter, error)
	RecordClimateForecast(ctx context.Context, f store.ClimateForecast, minGap time.Duration) (int64, bool, error)
	ClimateForecasts(ctx context.Context, zoneID string, from, to time.Time) ([]store.ClimateForecast, error)
	PendingClimateForecasts(ctx context.Context, before time.Time, limit int) ([]store.ClimateForecast, error)
	SaveClimateOutcome(ctx context.Context, o store.ClimateOutcome) error
	PruneClimateForecasts(ctx context.Context, before time.Time) (int64, error)
}

// learnState is the in-memory learning state of a zone (as #174): the
// dirty range with its sequence number, the watermark and the range a
// running step covers.
type learnState struct {
	dirty     bool
	from      time.Time
	seq       int64
	watermark time.Time
	paused    bool
	location  string
	inflight  bool
	inflightT time.Time
	after     time.Time
	afterSet  bool
	gen       int64
	// analysedAt is when the profile was last published.
	analysedAt time.Time
}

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

// Service owns the thermal zones: their configuration, the learning of
// their profiles (incremental, restart-proof) and, with K7, the prognoses
// and their evaluation. Screens and the advice read the published profile
// only (no history scan when a screen opens).
type Service struct {
	Store Store
	// Weather is the read port of the weather (observations, forecasts).
	Weather weather.Reader
	// Devices lists the plugin devices (nil: none).
	Devices func() []Device
	Loc     *time.Location
	Now     func() time.Time
	Log     *slog.Logger
	// OnChange is called after a publication or a change of configuration
	// with the zone and its profile revision (SSE event "thermal").
	OnChange func(id string, revision int64)
	// Cost prices energy per quarter hour from start (the advice's meter
	// and contract, costs.PriceSet.Run); nil result: not known. Optional.
	Cost func(ctx context.Context, start time.Time, kwh []float64) (*float64, error)
	// Tick, ChunkPause and Retention override the defaults.
	Tick       time.Duration
	ChunkPause time.Duration
	Retention  time.Duration

	// beforePublish is called between an analysis and its publication
	// (tests).
	beforePublish func(id string)

	mu     sync.Mutex
	loaded bool
	state  map[string]*learnState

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

func (s *Service) retention() time.Duration {
	if s.Retention > 0 {
		return s.Retention
	}
	return DefaultRetention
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

// devices returns the plugin devices by id.
func (s *Service) devices() map[string]Device {
	out := map[string]Device{}
	if s.Devices != nil {
		for _, d := range s.Devices() {
			out[d.ID] = d
		}
	}
	return out
}

// location is the current measurement source of the weather ("" without
// weather): the zones learn from its measured hours, so only another
// station is another location; moving the forecast point is not.
func (s *Service) location(ctx context.Context) string {
	if s.Weather == nil {
		return ""
	}
	return s.Weather.Location(ctx).MeasureKey()
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func marshal(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func unmarshal(raw string, v any) error {
	if raw == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), v)
}

// zoneOf converts a stored zone.
func zoneOf(r store.ThermalZoneRow) (Zone, error) {
	z := Zone{Revision: r.Revision, LearnEpoch: r.LearnEpoch, LearnFrom: r.LearnFrom, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if err := unmarshal(r.Config, &z.Config); err != nil {
		return Zone{}, err
	}
	z.Config.ID, z.Config.Name, z.Config.Learning = r.ID, r.Name, r.Learning
	for _, sc := range r.Sensors {
		sp := SensorPeriod{DeviceID: sc.DeviceID, From: sc.From}
		if sc.To != nil {
			sp.To = *sc.To
		}
		z.Sensors = append(z.Sensors, sp)
	}
	if z.Sensors == nil {
		z.Sensors = []SensorPeriod{}
	}
	_ = z.Config.Comfort.normalize()
	if z.Config.Sources == nil {
		z.Config.Sources = []Source{}
	}
	if z.Config.Manual == nil {
		z.Config.Manual = map[string]float64{}
	}
	if z.Config.Pinned == nil {
		z.Config.Pinned = []string{}
	}
	if z.Config.CoupledWith == nil {
		z.Config.CoupledWith = []string{}
	}
	return z, nil
}

// rowOf converts a zone for the store.
func rowOf(z Zone) store.ThermalZoneRow {
	c := z.Config
	r := store.ThermalZoneRow{ID: c.ID, Name: c.Name, Learning: c.Learning, Config: marshal(c), LearnFrom: z.LearnFrom,
		LearnEpoch: z.LearnEpoch, Revision: z.Revision, CreatedAt: z.CreatedAt, UpdatedAt: z.UpdatedAt}
	for _, sp := range z.Sensors {
		sc := store.ThermalZoneSensor{DeviceID: sp.DeviceID, From: sp.From}
		if !sp.To.IsZero() {
			to := sp.To
			sc.To = &to
		}
		r.Sensors = append(r.Sensors, sc)
	}
	return r
}

// decodeProfile reads a published profile; nil when none was published.
func decodeProfile(raw string) *Profile {
	if raw == "" {
		return nil
	}
	var p Profile
	if json.Unmarshal([]byte(raw), &p) != nil {
		return nil
	}
	return &p
}

// Load reads the learning state of every zone. Run calls it.
func (s *Service) Load(ctx context.Context) error {
	states, err := s.Store.ThermalZones(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = map[string]*learnState{}
	for _, st := range states {
		ls := &learnState{seq: st.Profile.DirtySeq, watermark: st.Profile.AnalysedTo, paused: st.Row.Learning == LearningPaused}
		if z, err := zoneOf(st.Row); err == nil {
			ls.location = weather.MeasureKeyOf(z.Config.Location)
		}
		if st.Profile.DirtyFrom != nil {
			ls.dirty, ls.from = true, *st.Profile.DirtyFrom
		}
		if st.Profile.AnalysedAt != nil {
			ls.analysedAt = *st.Profile.AnalysedAt
		}
		s.state[st.Row.ID] = ls
	}
	s.loaded = true
	return nil
}

// HasZones reports whether a zone exists (the weather then fetches the
// measured hours).
func (s *Service) HasZones() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.state) > 0
}

// Touch marks the zones at a measurement source (weather MeasureKey) dirty
// from from: a measured
// hour there was stored late or corrected (weather.Service.OnHours). Only a
// change before what was (or is being) analysed is marked.
func (s *Service) Touch(location string, from time.Time) {
	type persist struct {
		id   string
		from time.Time
		seq  int64
	}
	var todo []persist
	s.mu.Lock()
	for id, st := range s.state {
		if st.location != weather.MeasureKeyOf(location) {
			continue
		}
		limit := st.watermark
		if st.inflight && st.inflightT.After(limit) {
			limit = st.inflightT
		}
		if !from.Before(limit) {
			continue
		}
		st.mark(from)
		todo = append(todo, persist{id, from, st.seq})
	}
	s.mu.Unlock()
	for _, p := range todo {
		if err := s.Store.MarkThermalDirty(context.Background(), p.id, p.from, p.seq); err != nil {
			s.log().Warn("thermisch profiel: wijziging niet vastgelegd", "zone", p.id, "err", err)
		}
	}
	if len(todo) > 0 {
		s.Kick()
	}
}

// markDirty marks a zone dirty from from and returns the sequence number.
func (s *Service) markDirty(id string, from time.Time) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == nil {
		s.state = map[string]*learnState{}
	}
	st := s.state[id]
	if st == nil {
		st = &learnState{}
		s.state[id] = st
	}
	st.mark(from)
	return st.seq
}

// Run analyses the zones that need it every Tick and on Kick (and, from
// K7, records and evaluates the prognoses), until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if !s.loaded {
		if err := s.Load(ctx); err != nil {
			s.log().Error("thermische zones niet geladen", "err", err)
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
		s.afterProcess(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kickCh():
		}
	}
}

// due lists the zones that need an analysis now: dirty, behind the
// horizon, a profile older than ProfileRefresh, or at another measurement
// source.
func (s *Service) due(ctx context.Context) []string {
	now := s.now()
	horizon := now.Add(-Margin)
	loc := s.location(ctx)
	var out []string
	s.mu.Lock()
	for id, st := range s.state {
		if st.paused {
			continue
		}
		stale := st.analysedAt.IsZero() || now.Sub(st.analysedAt) >= ProfileRefresh
		if st.dirty || stale || st.watermark.Before(horizon.Add(-DueLag)) || (loc != "" && st.location != loc) {
			out = append(out, id)
		}
	}
	s.mu.Unlock()
	sort.Strings(out)
	return out
}

// Process analyses every zone that needs it, one bounded step per zone in
// turn, until none is left or ctx ends.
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
				failed[id] = true
			case err != nil:
				s.log().Warn("thermisch profiel niet geanalyseerd", "zone", id, "err", err)
				failed[id] = true
			case !more:
				failed[id] = true
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}
