// Package appliance owns the household appliances the energy advice is about:
// their configuration, the observations of their use (cycles detected on
// their own meter, moments the user registered) and the profile learned from
// those observations. It knows no prices and never switches anything: the
// advice (package advice) reads the published profiles, and money stays with
// package costs.
//
// The pure parts (detect, moments, learn, effective) take data and return
// data; Service runs them incrementally on the stored quarter hours and
// publishes every result as one revision (see service.go).
package appliance

import (
	"encoding/json"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

// Type is the kind of appliance; it decides how its use is learned.
type Type string

// The appliance types.
const (
	TypeWasher     Type = "washer"
	TypeDryer      Type = "dryer"
	TypeDishwasher Type = "dishwasher"
	TypeAirco      Type = "airco"
	TypeBoiler     Type = "boiler"
	TypeOther      Type = "other"
)

// Usage is how an appliance uses energy: in cycles (a wash), continuously (a
// boiler) or variably (an air conditioner). Cycles are learned as events;
// continuous and variable use as energy per day and per active hour.
type Usage string

// The usages.
const (
	UsageCycle      Usage = "cycle"
	UsageContinuous Usage = "continuous"
	UsageVariable   Usage = "variable"
)

// Origin says where the value of a profile field comes from.
type Origin string

// The origins of a field value.
const (
	OriginMeasured Origin = "measured" // learned from the appliance's own meter
	OriginDerived  Origin = "derived"  // learned from registrations or computed from other fields
	OriginManual   Origin = "manual"   // entered by the user
	OriginDefault  Origin = "default"  // the type's typical band, accepted by the user
	OriginUnknown  Origin = "unknown"
)

// Confidence is how far a learned value can be trusted (report §3.3).
type Confidence string

// The confidence levels, from none to high.
const (
	ConfidenceNone   Confidence = "none"
	ConfidenceLow    Confidence = "low"    // in opbouw
	ConfidenceMedium Confidence = "medium" // redelijk
	ConfidenceHigh   Confidence = "high"
)

// rank orders the confidence levels.
func (c Confidence) rank() int {
	switch c {
	case ConfidenceLow:
		return 1
	case ConfidenceMedium:
		return 2
	case ConfidenceHigh:
		return 3
	}
	return 0
}

// AtLeast reports whether c is at least min.
func (c Confidence) AtLeast(min Confidence) bool { return c.rank() >= min.rank() }

// minConfidence returns the lower of two levels.
func minConfidence(a, b Confidence) Confidence {
	if b.rank() < a.rank() {
		return b
	}
	return a
}

// Event origins: a cycle detected on the appliance's own meter, a moment
// of use the user registered, or a period the appliance was on according
// to the on/off history of its activity source (a plugin device, SA R5).
// An activity moment ranks like a measured one for its times; its energy
// only ever comes from the appliance's own meter.
const (
	EventMeasured   = "measured"
	EventRegistered = "registered"
	EventActivity   = "activity"
)

// observed reports whether an event origin is an observation of the
// appliance (a measured cycle or an activity period), not the user's word.
func observed(origin string) bool { return origin == EventMeasured || origin == EventActivity }

// Modes of an activity moment: the majority of its activity source's mode
// while it was on (plugin.MajorityMode).
const (
	ModeHeat  = plugin.ModeHeat
	ModeCool  = plugin.ModeCool
	ModeOther = plugin.ModeOther
)

// User judgements of an event.
const (
	StateNone      = "none"
	StateConfirmed = "confirmed"
	StateCorrected = "corrected"
	StateRejected  = "rejected"
)

// Learning states of an appliance.
const (
	LearningOn     = "on"
	LearningPaused = "paused"
)

// Profile statuses (what the user sees in the list).
const (
	StatusAuto     = "auto"     // every value that matters is learned with enough confidence
	StatusLearning = "learning" // still collecting observations; nothing usable yet
	StatusManual   = "manual"   // every value that matters is the user's (or the accepted default)
	StatusMixed    = "mixed"    // learned and manual values together
	// StatusRelearning: learning started over (a change of meter, type or
	// usage, or a re-analysis) and the published profile is of the
	// generation before; its learned values are not used until the new
	// analysis is published ("opnieuw analyseren").
	StatusRelearning = "relearning"
)

// Field keys of a profile.
const (
	FieldEnergy      = "energy_kwh"
	FieldDuration    = "duration_min"
	FieldPerWeek     = "per_week"
	FieldPower       = "power_kw"
	FieldKWhPerDay   = "kwh_per_day"
	FieldUsualStart  = "usual_start"
	FieldTemperature = "temperature"
	// FieldActiveHoursDay and FieldActiveHoursWeek are the hours an
	// appliance with an activity source is on per day and per week.
	FieldActiveHoursDay  = "active_hours_day"
	FieldActiveHoursWeek = "active_hours_week"
)

// QuarterStep is the grid of every observation: the quarter hour.
const QuarterStep = 15 * time.Minute

// Limits of what an appliance can be (the API checks them).
const (
	MaxAppliances          = 20
	MaxWindows             = 4
	MaxRegistrationsPerDay = 48
	MaxNameLen             = 60
	MaxPowerKW             = 50.0
	MaxEnergyKWh           = 200.0
	MaxDurationMin         = 24 * 60
	MaxPerWeek             = 7 * 24.0 // at most one use per hour
	MaxMinSavingEUR        = 10.0
	MinComfortC            = 5.0
	MaxComfortC            = 35.0
	// EventsPage is the number of events per page of a profile.
	EventsPage = 50
)

// SourceRef is the meter that measures an appliance: a socket or a kWh
// meter. Shared: the meter also measures other things, so its values are
// never the appliance's own.
type SourceRef struct {
	DeviceID string `json:"device_id"`
	Shared   bool   `json:"shared"`
}

// ActivityRef is the activity source of an appliance with variable use (an
// air conditioner): a plugin device whose on/off history tells when the
// appliance ran. It never gives energy.
type ActivityRef struct {
	PluginDeviceID string `json:"plugin_device_id"`
}

// Source is one period in which a meter measured an appliance: [From, To),
// To zero while it still does.
type Source struct {
	DeviceID string
	Shared   bool
	From     time.Time
	To       time.Time
}

// Open reports whether the source still measures the appliance.
func (s Source) Open() bool { return s.To.IsZero() }

// overlaps reports whether the source's period overlaps [from, to).
func (s Source) overlaps(from, to time.Time) bool {
	return s.From.Before(to) && (s.To.IsZero() || s.To.After(from))
}

// ClockWindow is a time of day range (HH:MM on a quarter hour, may wrap
// midnight).
type ClockWindow struct {
	From  string `json:"from"`
	Until string `json:"until"`
}

// Manual holds the values the user entered. Energy is either EnergyKWh or
// PowerKW over DurationMin, never both. NominalKW (the type plate) is shown,
// never used as an average.
type Manual struct {
	EnergyKWh   *float64      `json:"energy_kwh"`
	PowerKW     *float64      `json:"power_kw"`
	DurationMin *int          `json:"duration_min"`
	NominalKW   *float64      `json:"nominal_kw"`
	PerWeek     *float64      `json:"per_week"`
	Days        []int         `json:"days"`    // 0 = Monday .. 6 = Sunday
	Windows     []ClockWindow `json:"windows"` // when the appliance is used (and may run)
	Months      []int         `json:"months"`  // 1..12
}

// Flex is what the user allows when a run is shifted. It is never learned
// and never widened.
type Flex struct {
	Shiftable   bool     `json:"shiftable"`
	MaxDelayMin *int     `json:"max_delay_min"`
	Deadline    string   `json:"deadline"`
	QuietFrom   string   `json:"quiet_from"`
	QuietUntil  string   `json:"quiet_until"`
	ComfortMinC *float64 `json:"comfort_min_c"`
	ComfortMaxC *float64 `json:"comfort_max_c"`
}

// Config is an appliance as the user configures it.
type Config struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Type   Type       `json:"type"`
	Usage  Usage      `json:"usage"`
	Source *SourceRef `json:"source"`
	// Activity is the activity source (nil: none).
	Activity *ActivityRef `json:"activity"`
	Learning string       `json:"learning"`
	Manual   Manual       `json:"manual"`
	// Pinned are the fields whose manual value wins over learning.
	Pinned []string `json:"pinned"`
	// UseDefault: the user accepted the type's typical band as estimate.
	UseDefault   bool     `json:"use_default"`
	Flex         Flex     `json:"flex"`
	Notify       bool     `json:"notify"`
	MinSavingEUR *float64 `json:"min_saving_eur"`
	// MigratedFrom is the id of the #143 advice profile the appliance was
	// made from ("" for one the user created). It marks that profile as
	// migrated and never changes.
	MigratedFrom string `json:"migrated_from,omitempty"`
	// Migration holds the #143 values the migration found no equivalent
	// for, until the user saves the appliance or dismisses it.
	Migration *MigrationState `json:"migration,omitempty"`
	// ShiftOffReason says why shifting is off when the app turned it off
	// (ShiftOffMigration); it stays after the migration note is dismissed
	// and goes when the user turns shifting on. Only the app sets it.
	ShiftOffReason string `json:"shift_off_reason,omitempty"`
}

// ShiftOffMigration: the migration turned shifting off for a value it
// kept (Config.Migration).
const ShiftOffMigration = "migration"

// KeptValue is a #143 profile value without an equivalent in the
// appliance: its JSON key, its original JSON value and why it was kept.
type KeptValue struct {
	Field  string          `json:"field"`
	Value  json.RawMessage `json:"value"`
	Reason string          `json:"reason"`
}

// MigrationState is what the user has to check of a migrated appliance.
type MigrationState struct {
	Kept []KeptValue `json:"kept"`
}

// AttentionMigration is the attention of an appliance whose migration
// kept values the user has to check ("controleren").
const AttentionMigration = "migration"

// Attention lists what the user has to look at of an appliance; empty when
// nothing.
func (c Config) Attention() []string {
	out := []string{}
	if c.Migration != nil {
		out = append(out, AttentionMigration)
	}
	return out
}

// NewID makes a new appliance id, as Create does.
func NewID() string { return newID() }

// pinned reports whether the field key is pinned.
func (c Config) pinned(key string) bool {
	for _, p := range c.Pinned {
		if p == key {
			return true
		}
	}
	return false
}

// Appliance is a stored appliance: its configuration, its revision (every
// change of the configuration bumps it), its meter periods, when learning
// starts and its learning generation (LearnEpoch: moves whenever learning
// starts over, never on a change of the moments; a profile is used only
// when it was learned in it).
type Appliance struct {
	Config     Config
	Revision   int64
	LearnEpoch int64
	Sources    []Source
	LearnFrom  time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// OpenSource returns the source that measures the appliance now, if any.
func (a Appliance) OpenSource() (Source, bool) {
	for _, s := range a.Sources {
		if s.Open() {
			return s, true
		}
	}
	return Source{}, false
}

// Event is one observation of use: a cycle measured on the appliance's own
// meter or a moment the user registered, with the user's judgement on top.
// Start and End are half-open [Start, End).
type Event struct {
	ID          string
	ApplianceID string
	Origin      string
	Start, End  time.Time
	KWh         *float64
	// Shape is the energy per quarter hour of a measured cycle.
	Shape    []float64
	DeviceID string
	// Quality is the source of the quarter hours of a measured cycle:
	// "measured" or "import".
	Quality   string
	UserState string
	UserStart *time.Time
	UserEnd   *time.Time
	UserKWh   *float64
	// MergedInto names the event the user merged this one into.
	MergedInto string
	// Orphan: the user judged this measured cycle, and a later detection
	// no longer found it (a late correction split or removed it).
	Orphan    bool
	CreatedAt time.Time
	// Mode of an activity moment (ModeHeat, ModeCool, ModeOther; "" when
	// unknown or for any other origin).
	Mode string
}

// Effective returns the start, end and energy of the event with the user's
// correction applied.
func (e Event) Effective() (start, end time.Time, kwh *float64) {
	start, end, kwh = e.Start, e.End, e.KWh
	if e.UserState == StateCorrected {
		if e.UserStart != nil {
			start = *e.UserStart
		}
		if e.UserEnd != nil {
			end = *e.UserEnd
		}
		if e.UserKWh != nil {
			kwh = e.UserKWh
		}
	}
	return start, end, kwh
}

// Coverage is what the detection saw of one local day: the minutes per local
// clock hour that were observed (measured completely by an individual meter,
// or covered by the samples of the activity source; the repeated hour of a
// 25-hour day adds up to 120), the minutes the appliance was active per
// hour, the energy of the quarter hours its own meter measured completely,
// and the cycles dropped because a gap cut them. Metered is the minutes per
// hour its own meter measured completely; nil when that is Measured (the
// coverage of a meter).
type Coverage struct {
	Day      string // YYYY-MM-DD, local
	Measured [24]int
	Active   [24]int
	Metered  *[24]int
	KWh      float64
	Dropped  int
}

// measuredMinutes is the total observed minutes of the day.
func (c Coverage) measuredMinutes() int { return total(c.Measured) }

// meteredMinutes is the total minutes of the day its own meter measured.
func (c Coverage) meteredMinutes() int {
	if c.Metered == nil {
		return c.measuredMinutes()
	}
	return total(*c.Metered)
}

func total(v [24]int) int {
	n := 0
	for _, m := range v {
		n += m
	}
	return n
}

// Period is a span of time [From, To).
type Period struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Spread is the p10 and p90 of a learned value.
type Spread struct {
	P10 float64 `json:"p10"`
	P90 float64 `json:"p90"`
}

// Candidate is a learned value shown next to a value that wins over it.
type Candidate struct {
	Value      any        `json:"value"`
	Origin     Origin     `json:"origin"`
	Confidence Confidence `json:"confidence"`
}

// Field is one value of a profile with where it comes from and how sure it
// is. Value is nil when unknown.
type Field struct {
	Key        string     `json:"key"`
	Value      any        `json:"value"`
	Unit       string     `json:"unit"`
	Origin     Origin     `json:"origin"`
	Confidence Confidence `json:"confidence"`
	Sample     int        `json:"sample"`
	Period     *Period    `json:"period"`
	Spread     *Spread    `json:"spread"`
	UpdatedAt  *time.Time `json:"updated_at"`
	Candidate  *Candidate `json:"candidate"`
	Pinned     bool       `json:"pinned"`
	// Detail holds extra figures of a field (per_week: the recent and the
	// base rate).
	Detail map[string]float64 `json:"detail,omitempty"`
	// Bound qualifies Value: BoundMin when it is a lower bound (per_week
	// from registrations alone); empty for an estimate.
	Bound string `json:"bound,omitempty"`
}

// BoundMin marks a value that is a lower bound: registrations prove use,
// not its absence.
const BoundMin = "min"

// Usual is the most usual moment of use: a weekday (nil: every day) and a
// clock range, with how many starts fell in it of how many on that day.
type Usual struct {
	Weekday *int   `json:"weekday"`
	From    string `json:"from"`
	Until   string `json:"until"`
	Count   int    `json:"count"`
	Of      int    `json:"of"`
}

// Heatmap is the weekday × hour pattern (rows Monday..Sunday, local clock):
// Starts are starts per measured hour, Active the share of measured time the
// appliance was active. nil: no measurement in that cell. A cell that was
// never measured but holds registered starts has their count in Starts and
// nil in Active.
type Heatmap struct {
	// Starts and Active come from measured coverage only; nil: not
	// measured (unknown).
	Starts [7][24]*float64 `json:"starts"`
	Active [7][24]*float64 `json:"active"`
	// Registered counts the registered starts outside measured coverage;
	// nil: none.
	Registered [7][24]*int `json:"registered"`
	// FullDays counts per weekday the whole local days in the base window
	// the meter observed (FullDay of the day's real length: 23, 24 or 25
	// hours; today never counts, it is not over). A fragment of a day says
	// nothing about non-use. 0 in a profile analysed before it existed:
	// then no weekday is "not used" until the next analysis.
	FullDays [7]int `json:"full_days"`
}

// Month is the use in one local month. Count and KWh are nil without any
// measured or observed day.
type Month struct {
	Month    string   `json:"month"` // YYYY-MM
	Count    *int     `json:"count"`
	KWh      *float64 `json:"kwh"`
	Coverage float64  `json:"coverage"`
	Complete bool     `json:"complete"`
}

// TempPoint is the energy of one day at its mean outdoor temperature.
type TempPoint struct {
	TempC float64 `json:"temp_c"`
	KWh   float64 `json:"kwh"`
}

// Temperature is the relation of daily energy and the outdoor temperature
// (variable appliances). Mode is "heat" or "cool" only when measured;
// empty is unknown (null in JSON).
type Temperature struct {
	Points []TempPoint `json:"points"`
	Slope  float64     `json:"slope_kwh_per_c"`
	Mode   *string     `json:"mode"`
}

// Why explains a profile: the period it rests on, what was usable and the
// rule that found the cycles.
type Why struct {
	// From and To are the period the profile rests on; nil before any
	// analysis.
	From          *time.Time `json:"from"`
	To            *time.Time `json:"to"`
	Usable        int        `json:"usable"`
	DroppedGaps   int        `json:"dropped_gaps"`
	Coverage      float64    `json:"coverage"`
	StandbyW      *float64   `json:"standby_w"`
	Rule          string     `json:"rule"`
	Unmeasured    int        `json:"unmeasured"`     // registrations in measured time without a measurement
	Orphans       int        `json:"orphans"`        // judged measurements a later detection no longer found
	MonthsCovered int        `json:"months_covered"` // months with measurements in the last year
}

// Quantiles are the p10, p50 and p90 of a learned value.
type Quantiles struct {
	P10 float64 `json:"p10"`
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
}

// Shapes are normalised energy per quarter hour of a cycle (each sums to
// 1): the median shape and the front- and back-loaded ones (the cycles with
// the p90 and p10 share of their energy in the first half).
type Shapes struct {
	Mid   []float64 `json:"mid"`
	Front []float64 `json:"front"`
	Back  []float64 `json:"back"`
}

// Profile is what was learned of an appliance at one analysis. It holds the
// learned candidates only; Effective merges them with the configuration.
type Profile struct {
	Usage      Usage            `json:"usage"`
	AnalysedAt time.Time        `json:"analysed_at"`
	Fields     map[string]Field `json:"fields"`
	Shift      bool             `json:"shift"`
	Heatmap    Heatmap          `json:"heatmap"`
	Months     []Month          `json:"months"`
	Temp       *Temperature     `json:"temperature"`
	// Temps are the relations per mode (heat, cool) of an appliance with
	// an activity source; Temp is the one of the mode that used the most
	// energy. Empty without.
	Temps []Temperature `json:"temperatures,omitempty"`
	Why   Why           `json:"why"`
	Usual *Usual        `json:"usual"`
	// UsualStarts is per weekday the clock minute of the usual start (a
	// pattern cell at or above the p75 of the used cells), -1 when none;
	// only set with a pattern confidence of at least medium.
	UsualStarts [7]int `json:"usual_starts"`
	// Energy and Duration (minutes) are the learned quantiles of a cycle.
	Energy   *Quantiles `json:"energy"`
	Duration *Quantiles `json:"duration"`
	Shapes   *Shapes    `json:"shapes"`
	// Cycles is the number of usable moments in the base window.
	Cycles int `json:"cycles"`
	// Days is the number of observed days in the base window.
	Days float64 `json:"days"`
	// StandbyKWh is the standby use per quarter hour the cycles were
	// detected with (nil without a meter), measured over the StandbyWindow
	// before StandbyAt.
	StandbyKWh *float64  `json:"standby_kwh"`
	StandbyAt  time.Time `json:"standby_at"`
	// Epoch is the learning epoch of the profile row the profile was
	// published on: a user change since then needs a new profile.
	Epoch int64 `json:"epoch"`
	// LearnEpoch is the appliance's learning generation the profile was
	// learned in: a reader uses the profile only while the appliance's
	// LearnEpoch is still this one (0 for a profile published before it
	// was recorded; migration 32 makes that match only when current).
	LearnEpoch int64 `json:"learn_epoch"`
	// ConfigRevision is the revision of the configuration the analysis
	// read.
	ConfigRevision int64 `json:"config_revision"`
}
