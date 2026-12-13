// Package thermal owns the thermal zones of the climate advice (#181): a
// zone is a room with one representative room sensor and the sources that
// heat or cool it (an air conditioner, an electric radiator, the central
// heating). From the stored history (plugin samples, meters, the hourly
// weather) it detects episodes (passive cooling, heating and cooling per
// source and mode) and learns an effective response profile from them: how
// fast the room loses heat (k), how fast each source heats or cools it, the
// after-run and, with a meter, the energy per degree. No absolute W/K or COP:
// without delivered heat those are not identifiable.
//
// The learning is incremental and restart-proof like the appliance
// profiles (#174): a watermark per zone, a dirty range with a sequence
// number, a learning generation (epoch) and a conditional publication. The
// screens and the advice only read the published profile.
//
// The prognosis (Predict) runs on one frozen Inputs, built as of a moment
// through readers that refuse any later data (SA R2); the planned use u of
// a strategy is always the plan, never measured later use. Every prognosis
// that is shown is recorded with the revisions of weather, profile and
// prices (climate_forecasts) and evaluated against the measurements after
// its horizon (climate_outcomes, R4).
//
// Nothing here switches a device: thermal gets no Manager, no plugin
// controls and no rule engine.
package thermal

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Kinds of a source of a zone.
const (
	// SourceAirco is an air conditioner (HeatHours on): on/off and mode
	// from its history, heating and cooling learned apart.
	SourceAirco = "airco"
	// SourceRadiator is an electric heater with its own thermostat
	// (HeatHours meter): it heats while its meter draws power.
	SourceRadiator = "radiator"
	// SourceCV is the central heating, one source for the whole house: its
	// zone demand (tado, HomeKit) tells when it heats; without a demand
	// device it is unknown background heat.
	SourceCV = "cv"
)

// Classes of a room temperature sensor.
const (
	// SensorRoom is a room sensor (a thermostat, or the external sensor
	// linked to an air conditioner): representative.
	SensorRoom = "room"
	// SensorInDevice is a sensor built into a heater (a radiator): usable,
	// but at most "redelijk".
	SensorInDevice = "in_device"
	// SensorReturnAir is an air conditioner's return air: not
	// representative (it reads about 3 °C high while heating); only used
	// when there is nothing else, and then no firm advice.
	SensorReturnAir = "return_air"
)

// Learning states of a zone.
const (
	LearningOn     = "on"
	LearningPaused = "paused"
)

// Limits of a zone's configuration.
const (
	MaxZones        = 20
	MaxSources      = 6
	MaxSchedule     = 28
	MaxNameLen      = 60
	MinTargetC      = 5.0
	MaxTargetC      = 30.0
	MaxBandC        = 3.0
	MaxFlexMinutes  = 240
	MaxAwayPeriods  = 8
	DefaultBandC    = 0.5
	minNightC       = 5.0
	maxNightC       = 25.0
	minCoolMaxC     = 18.0
	maxCoolMaxC     = 35.0
	maxManualValues = 32
)

// Source is a source of heat or cold of a zone. DeviceID is the plugin
// device: the air conditioner, the radiator, or for CV the thermostat zone
// whose heating demand tells when it heats ("" for CV without any
// measurement: unknown background heat).
type Source struct {
	Kind     string `json:"kind"`
	DeviceID string `json:"device_id"`
}

// Key identifies a source within a zone (episodes, profile fields):
// "airco:<device>", "radiator:<device>", "cv:<device>" or "cv:".
func (s Source) Key() string { return s.Kind + ":" + s.DeviceID }

// ComfortPeriod is one entry of the weekly comfort schedule: from At (local
// "HH:MM") on the given weekdays (1 Monday .. 7 Sunday) the room should be
// at TargetC.
type ComfortPeriod struct {
	Days    []int   `json:"days"`
	At      string  `json:"at"`
	TargetC float64 `json:"target_c"`
}

// Away is a period the user is away (no comfort target).
type Away struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Flex is how much earlier or later a source may start than the reference
// (minutes).
type Flex struct {
	EarlierMin int `json:"earlier_min"`
	LaterMin   int `json:"later_min"`
}

// Comfort is the user's comfort per zone: never learned or widened by HEW.
// A device's setpoint is its current setting, not a preference.
type Comfort struct {
	Schedule  []ComfortPeriod `json:"schedule"`
	BandC     float64         `json:"band_c"`
	NightMinC *float64        `json:"night_min_c"`
	CoolMaxC  *float64        `json:"cool_max_c"`
	Away      []Away          `json:"away"`
	Flex      Flex            `json:"flex"`
	Notify    bool            `json:"notify"`
}

// Config is the user's configuration of a zone.
type Config struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Sensor is the plugin device whose room temperature (the stored
	// "room" value: the linked external sensor first) represents the zone.
	Sensor  string   `json:"sensor"`
	Sources []Source `json:"sources"`
	Comfort Comfort  `json:"comfort"`
	// CoupledWith are zones thermally coupled to this one (an open door,
	// shared central heating): a wider band and no firm advice that heats
	// one zone "for" the other.
	CoupledWith []string `json:"coupled_with"`
	// Manual holds the user's own values of profile fields (FieldKey);
	// Pinned the keys whose manual value always wins over what is learned.
	Manual   map[string]float64 `json:"manual"`
	Pinned   []string           `json:"pinned"`
	Learning string             `json:"learning"`
	// Location is the weather measurement source the zone learns with
	// (weather.Location.MeasureKey, "knmi:260"; set by the service, not by
	// the user): another station starts learning over, the forecast point
	// does not. A key with a point is read as its station.
	Location string `json:"location"`
}

// Zone is a stored zone: its configuration with the revision (409 on a
// stale save), the learning generation and the sensor periods.
type Zone struct {
	Config     Config         `json:"config"`
	Revision   int64          `json:"revision"`
	LearnEpoch int64          `json:"learn_epoch"`
	LearnFrom  time.Time      `json:"learn_from"`
	Sensors    []SensorPeriod `json:"sensors"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

// SensorPeriod is a period [From, To) in which a plugin device was the
// zone's sensor; To is zero while it still is.
type SensorPeriod struct {
	DeviceID string    `json:"device_id"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to,omitzero"`
}

// CVUnknown reports whether the zone has central heating that is not
// measured: a CV source without a demand device.
func (c Config) CVUnknown() bool {
	for _, s := range c.Sources {
		if s.Kind == SourceCV && s.DeviceID == "" {
			return true
		}
	}
	return false
}

// pinned reports whether a field key is pinned.
func (c Config) pinned(key string) bool {
	for _, k := range c.Pinned {
		if k == key {
			return true
		}
	}
	return false
}

// Errors of the zone operations.
var (
	ErrNotFound = errors.New("thermal: zone not found")
	ErrStale    = errors.New("thermal: zone changed meanwhile")
)

// InvalidError is a configuration the user has to correct (400), with a
// Dutch message.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return InvalidError{Msg: fmt.Sprintf(format, args...)}
}

// normalize checks a configuration against the known devices and the
// limits; it fills defaults (learning on, band) and empty lists.
func (c *Config) normalize(devices map[string]Device) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len([]rune(c.Name)) > MaxNameLen {
		return invalid("geef de zone een naam van hoogstens %d tekens", MaxNameLen)
	}
	if c.Learning == "" {
		c.Learning = LearningOn
	}
	if c.Learning != LearningOn && c.Learning != LearningPaused {
		return invalid("onbekende leerstand %q", c.Learning)
	}
	if c.Sensor == "" {
		return invalid("kies de temperatuursensor van de ruimte")
	}
	if d, ok := devices[c.Sensor]; ok && d.RoomMetric == "" {
		return invalid("%q meet geen kamertemperatuur", d.Name)
	}
	if len(c.Sources) > MaxSources {
		return invalid("hoogstens %d bronnen per zone", MaxSources)
	}
	seen := map[string]bool{}
	cv := 0
	for i, s := range c.Sources {
		switch s.Kind {
		case SourceAirco, SourceRadiator, SourceCV:
		default:
			return invalid("onbekende bron %q", s.Kind)
		}
		if s.Kind == SourceCV {
			cv++
		} else if s.DeviceID == "" {
			return invalid("kies het apparaat van bron %d", i+1)
		}
		if s.DeviceID != "" {
			if d, ok := devices[s.DeviceID]; ok && d.Kind != s.Kind {
				return invalid("%q is geen bron van het soort %q", d.Name, s.Kind)
			}
		}
		if seen[s.Key()] {
			return invalid("een bron staat twee keer in de zone")
		}
		seen[s.Key()] = true
	}
	if cv > 1 {
		return invalid("de centrale verwarming is één bron voor de hele woning")
	}
	if err := c.Comfort.normalize(); err != nil {
		return err
	}
	if c.CoupledWith == nil {
		c.CoupledWith = []string{}
	}
	for _, id := range c.CoupledWith {
		if id == c.ID && id != "" {
			return invalid("een zone kan niet aan zichzelf gekoppeld zijn")
		}
	}
	if c.Manual == nil {
		c.Manual = map[string]float64{}
	}
	if len(c.Manual) > maxManualValues {
		return invalid("te veel handmatige waarden")
	}
	keys := fieldKeys(c.Sources)
	for k, v := range c.Manual {
		lim, ok := keys[k]
		if !ok {
			return invalid("onbekend kenmerk %q", k)
		}
		if v < lim[0] || v > lim[1] {
			return invalid("waarde van %q buiten %g…%g", k, lim[0], lim[1])
		}
	}
	if c.Pinned == nil {
		c.Pinned = []string{}
	}
	for _, k := range c.Pinned {
		if _, ok := c.Manual[k]; !ok {
			return invalid("vastzetten kan alleen met een handmatige waarde (%q)", k)
		}
	}
	return nil
}

func (c *Comfort) normalize() error {
	if c.Schedule == nil {
		c.Schedule = []ComfortPeriod{}
	}
	if len(c.Schedule) > MaxSchedule {
		return invalid("hoogstens %d tijdvakken in het schema", MaxSchedule)
	}
	for _, p := range c.Schedule {
		if _, err := clockMinutes(p.At); err != nil {
			return invalid("ongeldige tijd %q (UU:MM)", p.At)
		}
		if p.TargetC < MinTargetC || p.TargetC > MaxTargetC {
			return invalid("doeltemperatuur buiten %g…%g °C", MinTargetC, MaxTargetC)
		}
		if len(p.Days) == 0 {
			return invalid("kies de dagen van het tijdvak om %s", p.At)
		}
		for _, d := range p.Days {
			if d < 1 || d > 7 {
				return invalid("ongeldige dag %d (1 = maandag … 7 = zondag)", d)
			}
		}
	}
	if c.BandC == 0 {
		c.BandC = DefaultBandC
	}
	if c.BandC < 0 || c.BandC > MaxBandC {
		return invalid("bandbreedte buiten 0…%g °C", MaxBandC)
	}
	if c.NightMinC != nil && (*c.NightMinC < minNightC || *c.NightMinC > maxNightC) {
		return invalid("nachtminimum buiten %g…%g °C", minNightC, maxNightC)
	}
	if c.CoolMaxC != nil && (*c.CoolMaxC < minCoolMaxC || *c.CoolMaxC > maxCoolMaxC) {
		return invalid("maximum bij koelen buiten %g…%g °C", minCoolMaxC, maxCoolMaxC)
	}
	if c.Away == nil {
		c.Away = []Away{}
	}
	if len(c.Away) > MaxAwayPeriods {
		return invalid("hoogstens %d afwezigheidsperioden", MaxAwayPeriods)
	}
	for _, a := range c.Away {
		if !a.To.After(a.From) {
			return invalid("een afwezigheid moet na haar begin eindigen")
		}
	}
	if c.Flex.EarlierMin < 0 || c.Flex.EarlierMin > MaxFlexMinutes || c.Flex.LaterMin < 0 || c.Flex.LaterMin > MaxFlexMinutes {
		return invalid("flexibiliteit buiten 0…%d minuten", MaxFlexMinutes)
	}
	return nil
}

// clockMinutes reads a local "HH:MM" as minutes after midnight.
func clockMinutes(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, err
	}
	return t.Hour()*60 + t.Minute(), nil
}
