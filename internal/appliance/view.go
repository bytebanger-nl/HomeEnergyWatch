package appliance

import "time"

// SourceView is the meter of an appliance as the list shows it.
type SourceView struct {
	DeviceID   string    `json:"device_id"`
	DeviceName string    `json:"device_name"`
	Shared     bool      `json:"shared"`
	From       time.Time `json:"from"`
}

// UsualView is the usual moment in a summary.
type UsualView struct {
	Weekday *int   `json:"weekday"`
	From    string `json:"from"`
	Until   string `json:"until"`
}

// Figures are the key figures of a summary; nil when unknown.
type Figures struct {
	KWhPerCycle *float64 `json:"kwh_per_cycle"`
	DurationMin *int     `json:"duration_min"`
	PerWeek     *float64 `json:"per_week"`
	// PerWeekBound is BoundMin when PerWeek is a lower bound (registrations
	// only); omitted otherwise.
	PerWeekBound string     `json:"per_week_bound,omitempty"`
	KWhPerDay    *float64   `json:"kwh_per_day"`
	Usual        *UsualView `json:"usual"`
	// ActiveHoursDay: hours on per day (an appliance with an activity
	// source).
	ActiveHoursDay *float64 `json:"active_hours_day"`
}

// Summary is one appliance in the list.
type Summary struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Type     Type        `json:"type"`
	Usage    Usage       `json:"usage"`
	Revision int64       `json:"revision"`
	Source   *SourceView `json:"source"`
	// Activity is the activity source with its name (null: none).
	Activity *ActivityView `json:"activity"`
	Learning string        `json:"learning"`
	Status   string        `json:"status"`
	// Attention lists what the user has to check (AttentionMigration);
	// never null.
	Attention []string `json:"attention"`
	// ShiftOffReason: why the app turned shifting off (ShiftOffMigration),
	// omitted otherwise.
	ShiftOffReason string     `json:"shift_off_reason,omitempty"`
	Confidence     Confidence `json:"confidence"`
	Summary        Figures    `json:"summary"`
	Progress       *Progress  `json:"progress"`
	AnalysedAt     *time.Time `json:"analysed_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// ActivityView is the activity source of a list entry: the plugin device
// and its name (empty when the device is not known now).
type ActivityView struct {
	PluginDeviceID string `json:"plugin_device_id"`
	Name           string `json:"name"`
}

// Summarise makes the list entry of an effective appliance. device names
// the meter and activity the activity source (nil: no names).
func Summarise(e Effective, device func(id string) (DeviceInfo, bool), activity func(id string) (string, bool)) Summary {
	c := e.Config
	s := Summary{ID: c.ID, Name: c.Name, Type: c.Type, Usage: c.Usage, Revision: e.Revision, Learning: c.Learning,
		Status: e.Status, Attention: c.Attention(), ShiftOffReason: c.ShiftOffReason, Confidence: e.Confidence, Progress: e.Progress, AnalysedAt: e.AnalysedAt, UpdatedAt: e.UpdatedAt}
	if e.Source != nil {
		sv := &SourceView{DeviceID: e.Source.DeviceID, Shared: e.Source.Shared, From: e.Source.From}
		if device != nil {
			if d, ok := device(e.Source.DeviceID); ok {
				sv.DeviceName = d.Name
			}
		}
		s.Source = sv
	}
	if c.Activity != nil {
		av := &ActivityView{PluginDeviceID: c.Activity.PluginDeviceID}
		if activity != nil {
			av.Name, _ = activity(av.PluginDeviceID)
		}
		s.Activity = av
	}
	for _, f := range e.Fields {
		if f.Key == FieldPerWeek {
			// also without a value yet (too few registrations)
			s.Summary.PerWeekBound = f.Bound
		}
		v, ok := number(f.Value)
		if !ok || (f.Origin != OriginManual && f.Origin != OriginDefault && !f.Confidence.AtLeast(ConfidenceLow)) {
			continue
		}
		switch f.Key {
		case FieldEnergy:
			s.Summary.KWhPerCycle = &v
		case FieldDuration:
			d := int(v)
			s.Summary.DurationMin = &d
		case FieldPerWeek:
			s.Summary.PerWeek = &v
		case FieldKWhPerDay:
			s.Summary.KWhPerDay = &v
		case FieldActiveHoursDay:
			s.Summary.ActiveHoursDay = &v
		}
	}
	if e.Usual != nil {
		s.Summary.Usual = &UsualView{Weekday: e.Usual.Weekday, From: e.Usual.From, Until: e.Usual.Until}
	}
	return s
}

// EventSpan is the effective start, end and energy of an event.
type EventSpan struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	KWh   *float64  `json:"kwh"`
}

// EventView is an event as the profile lists it. Linked: part of a moment
// together with an event of the other origin (a registration that a
// measurement confirms).
type EventView struct {
	ID        string    `json:"id"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	KWh       *float64  `json:"kwh"`
	Origin    string    `json:"origin"`
	UserState string    `json:"user_state"`
	Effective EventSpan `json:"effective"`
	Linked    bool      `json:"linked"`
	Orphan    bool      `json:"orphan"`
	// Merged is the id of the event this one was merged into (nil: not
	// merged). A merged-away event is listed, never linked and never a
	// moment of its own.
	Merged *string `json:"merged"`
	// Mode of an activity moment: heat, cool or other (omitted when
	// unknown and for any other origin).
	Mode string `json:"mode,omitempty"`
}

// ViewOf is the view of one event.
func ViewOf(e Event, linked bool) EventView {
	s, en, kwh := e.Effective()
	state := e.UserState
	if state == "" {
		state = StateNone
	}
	v := EventView{ID: e.ID, Start: e.Start, End: e.End, KWh: e.KWh, Origin: e.Origin, UserState: state,
		Effective: EventSpan{Start: s, End: en, KWh: kwh}, Linked: linked && e.MergedInto == "", Orphan: e.Orphan, Mode: e.Mode}
	if e.MergedInto != "" {
		into := e.MergedInto
		v.Merged = &into
	}
	return v
}

// HeatmapView is the pattern of a profile view.
type HeatmapView struct {
	Starts [7][24]*float64 `json:"starts"`
	Active [7][24]*float64 `json:"active"`
	// Registered counts registered starts outside measured coverage (R2).
	Registered [7][24]*int `json:"registered"`
}

// ProfileView is the profile screen of an appliance.
type ProfileView struct {
	ApplianceID string       `json:"appliance_id"`
	Revision    int64        `json:"revision"`
	Status      string       `json:"status"`
	Confidence  Confidence   `json:"confidence"`
	AnalysedAt  *time.Time   `json:"analysed_at"`
	Shift       bool         `json:"shift"`
	Fields      []Field      `json:"fields"`
	Heatmap     HeatmapView  `json:"heatmap"`
	Months      []Month      `json:"months"`
	Temperature *Temperature `json:"temperature"`
	// Temperatures are the relations per mode (heat, cool) of an appliance
	// with an activity source; never null.
	Temperatures []Temperature `json:"temperatures"`
	Why          Why           `json:"why"`
	Usual        *Usual        `json:"usual"`
	Progress     *Progress     `json:"progress"`
	Events       []EventView   `json:"events"`
	NextBefore   *string       `json:"next_before"`
	// Migration is what the migration kept of the #143 profile for the
	// user to check; nil when nothing.
	Migration *MigrationState `json:"migration"`
	// ShiftOffReason: why the app turned shifting off (ShiftOffMigration),
	// omitted otherwise; the screen points to Aanpassen to turn it on.
	ShiftOffReason string `json:"shift_off_reason,omitempty"`
}
