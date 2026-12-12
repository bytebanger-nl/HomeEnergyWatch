package appliance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Store is what the service needs of the database (implemented by
// *store.Store).
type Store interface {
	Appliances(ctx context.Context) ([]store.ApplianceRow, error)
	Appliance(ctx context.Context, id string) (store.ApplianceRow, error)
	CreateAppliance(ctx context.Context, a store.ApplianceRow, dirtyFrom *time.Time, dirtySeq int64) error
	UpdateAppliance(ctx context.Context, u store.ApplianceUpdate) error
	DeleteAppliance(ctx context.Context, id string, base int64) error
	ImportAppliances(ctx context.Context, rows []store.ApplianceRow, settings map[string]string) (int, error)
	ApplianceStates(ctx context.Context) ([]store.ApplianceState, error)
	ApplianceState(ctx context.Context, id string) (store.ApplianceState, error)
	MarkApplianceDirty(ctx context.Context, id string, from time.Time, seq int64) error
	Reanalyse(ctx context.Context, id string, from time.Time, seq int64) error
	ResetLearning(ctx context.Context, row store.ApplianceRow, base int64, dropRegistrations bool) (int64, error)
	ApplianceEvents(ctx context.Context, id string, from, to time.Time) ([]store.ApplianceEvent, error)
	ApplianceEventsOverlapping(ctx context.Context, id, origin string, from, to time.Time, maxLen time.Duration) ([]store.ApplianceEvent, error)
	ApplianceEvent(ctx context.Context, id, eventID string) (store.ApplianceEvent, error)
	ApplianceEventsPage(ctx context.Context, id string, after *store.EventCursor, limit int) ([]store.ApplianceEvent, bool, error)
	CountApplianceEvents(ctx context.Context, id, origin string, from, to time.Time) (int, error)
	SaveUserEvents(ctx context.Context, id string, upsert []store.ApplianceEvent, remove []string, dirtyFrom time.Time, seq int64) error
	ApplianceCoverage(ctx context.Context, id, from, to string) ([]store.ApplianceCoverage, error)
	PublishAnalysis(ctx context.Context, p store.Publication) (int64, error)
	Quarters(ctx context.Context, deviceID string, from, to time.Time) ([]store.Quarter, error)
	Minutes(ctx context.Context, deviceID string, from, to time.Time) ([]store.Minute, error)
	MeasuredFrom(ctx context.Context, deviceID string) (time.Time, bool, error)
	FirstMinute(ctx context.Context, deviceID string) (time.Time, bool, error)
	// the history of an activity source (plugin_samples)
	PluginSamples(ctx context.Context, deviceID, metric string, from, to time.Time) ([]store.PluginSampleAt, error)
	FirstPluginSample(ctx context.Context, deviceID, metric string) (time.Time, bool, error)
	LatestPluginSample(ctx context.Context, deviceID, metric string) (time.Time, bool, error)
}

// DeviceInfo is what the service needs to know of a meter.
type DeviceInfo struct{ Kind, Name string }

// ActivitySource is a plugin device whose on/off history can tell when an
// appliance with variable use ran (an air conditioner: on is running). It
// is what the editor offers (GET /api/appliances "activity_sources");
// LinkedMeterID is the HomeWizard meter linked to the device (nil: none),
// the meter the editor suggests. OnMetric and ModeMetric are the stored
// metric keys of its on/off value and of its heat/cool mode (""
// unknown: not read yet since the start).
type ActivitySource struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Plugin        string  `json:"plugin"`
	LinkedMeterID *string `json:"linked_meter_id"`
	OnMetric      string  `json:"-"`
	ModeMetric    string  `json:"-"`
}

// linkable are the device kinds that can measure one appliance.
var linkable = map[string]bool{"socket": true, "kwh": true}

// newID is a random id of an appliance or an event.
func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b)
}

// fromRow converts a stored appliance.
func fromRow(r store.ApplianceRow) (Appliance, error) {
	a := Appliance{Revision: r.Revision, LearnEpoch: r.LearnEpoch, LearnFrom: r.LearnFrom, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if err := json.Unmarshal([]byte(r.Config), &a.Config); err != nil {
		return Appliance{}, err
	}
	a.Config.ID, a.Config.Name, a.Config.Type, a.Config.Learning = r.ID, r.Name, Type(r.Type), r.Learning
	a.Config.Source = nil
	for _, s := range r.Sources {
		src := Source{DeviceID: s.DeviceID, Shared: s.Shared, From: s.From}
		if s.To != nil {
			src.To = *s.To
		} else {
			a.Config.Source = &SourceRef{DeviceID: s.DeviceID, Shared: s.Shared}
		}
		a.Sources = append(a.Sources, src)
	}
	if a.Config.Pinned == nil {
		a.Config.Pinned = []string{}
	}
	if a.Config.Manual.Windows == nil {
		a.Config.Manual.Windows = []ClockWindow{}
	}
	return a, nil
}

// Row converts an appliance for the store (the migration of the #143
// profiles imports its rows); the configuration is normalised first.
func Row(a Appliance) (store.ApplianceRow, error) {
	if err := a.Config.Normalize(); err != nil {
		return store.ApplianceRow{}, err
	}
	return toRow(a)
}

// toRow converts an appliance for the store; the configuration is stored
// without its source (the sources table holds it).
func toRow(a Appliance) (store.ApplianceRow, error) {
	c := a.Config
	c.Source = nil
	raw, err := json.Marshal(c)
	if err != nil {
		return store.ApplianceRow{}, err
	}
	r := store.ApplianceRow{ID: c.ID, Name: c.Name, Type: string(c.Type), Learning: c.Learning, Config: string(raw),
		LearnFrom: a.LearnFrom, Revision: a.Revision, LearnEpoch: a.LearnEpoch, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
	for _, s := range a.Sources {
		sc := store.ApplianceSource{DeviceID: s.DeviceID, Shared: s.Shared, From: s.From}
		if !s.To.IsZero() {
			to := s.To
			sc.To = &to
		}
		r.Sources = append(r.Sources, sc)
	}
	return r, nil
}

func fromEvent(e store.ApplianceEvent) Event {
	return Event{ID: e.ID, ApplianceID: e.ApplianceID, Origin: e.Origin, Start: e.Start, End: e.End, KWh: e.KWh, Shape: e.Shape,
		DeviceID: e.DeviceID, Quality: e.Quality, UserState: e.UserState, UserStart: e.UserStart, UserEnd: e.UserEnd,
		UserKWh: e.UserKWh, MergedInto: e.MergedInto, Orphan: e.Orphan, CreatedAt: e.CreatedAt, Mode: e.Mode}
}

func toEvent(e Event) store.ApplianceEvent {
	return store.ApplianceEvent{ID: e.ID, ApplianceID: e.ApplianceID, Origin: e.Origin, Start: e.Start, End: e.End, KWh: e.KWh,
		Shape: e.Shape, DeviceID: e.DeviceID, Quality: e.Quality, UserState: e.UserState, UserStart: e.UserStart,
		UserEnd: e.UserEnd, UserKWh: e.UserKWh, MergedInto: e.MergedInto, Orphan: e.Orphan, CreatedAt: e.CreatedAt, Mode: e.Mode}
}

func fromEvents(es []store.ApplianceEvent) []Event {
	out := make([]Event, 0, len(es))
	for _, e := range es {
		out = append(out, fromEvent(e))
	}
	return out
}

func toEvents(es []Event) []store.ApplianceEvent {
	out := make([]store.ApplianceEvent, 0, len(es))
	for _, e := range es {
		out = append(out, toEvent(e))
	}
	return out
}

func fromCoverage(cs []store.ApplianceCoverage) []Coverage {
	out := make([]Coverage, 0, len(cs))
	for _, c := range cs {
		out = append(out, Coverage{Day: c.Day, Measured: c.Measured, Active: c.Active, Metered: c.Metered, KWh: c.KWh, Dropped: c.Dropped})
	}
	return out
}

func toCoverage(cs []Coverage) []store.ApplianceCoverage {
	out := make([]store.ApplianceCoverage, 0, len(cs))
	for _, c := range cs {
		out = append(out, store.ApplianceCoverage{Day: c.Day, Measured: c.Measured, Active: c.Active, Metered: c.Metered, KWh: c.KWh, Dropped: c.Dropped})
	}
	return out
}

// marshalProfile encodes a profile for publication.
func marshalProfile(p Profile) (string, error) {
	raw, err := json.Marshal(p)
	return string(raw), err
}

// decodeProfile reads a published profile; nil when none was published.
func decodeProfile(raw string) (*Profile, error) {
	if raw == "" {
		return nil, nil
	}
	var p Profile
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	return &p, nil
}
