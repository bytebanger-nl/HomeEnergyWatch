// Package advice turns contract prices into advice on when to run a device
// and whether heating with gas or with an electric heat pump costs less. It is
// deterministic and read-only: it never switches a device or a rule. Money is
// priced by internal/costs (PriceSet, Marginal); this package only searches,
// compares and decides what to tell the user.
package advice

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// Rule parameters live here, not in the calculations.
const (
	DefaultMinSaving = 0.05 // EUR; below this a shift is not advised

	// ClockStep is the grid of the advice: quarter hours.
	ClockStep = 15 * time.Minute

	// NoticeLead: a notification is sent when the advised start is at most
	// this far ahead; at most one per appliance per day.
	NoticeLead = 2 * time.Hour

	// physical limits of the heating assumptions
	minGasKWh, maxGasKWh = 8.0, 12.0 // gas energy content per m3
	minBoiler, maxBoiler = 0.5, 1.1  // boiler efficiency (1.1: condensing, gross value)
	minCOP, maxCOP       = 1.0, 8.0
)

// Profile is the #143 form of an appliance's run, kept in the API for one
// release (report §4.6a): GET /api/advice and /api/advice/settings derive it
// from the appliance. Either PowerKW or EnergyKWh is set (the other follows
// from the duration), or DeviceID is set and the energy is learned.
type Profile struct {
	// ID identifies the profile across renames and deletes (assigned by the
	// gateway on save; a client keeps what it read).
	ID          string  `json:"id,omitempty"`
	Name        string  `json:"name"`
	DeviceID    string  `json:"device_id,omitempty"`
	DurationMin int     `json:"duration_min"`
	PowerKW     float64 `json:"power_kw,omitempty"`
	EnergyKWh   float64 `json:"energy_kwh,omitempty"`
	// From and Until bound when the run may take place (clock HH:MM, may
	// wrap midnight). Both empty: any time.
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
	// QuietFrom and QuietUntil are hours the run must not overlap (clock,
	// may wrap midnight). Both empty: none.
	QuietFrom  string `json:"quiet_from,omitempty"`
	QuietUntil string `json:"quiet_until,omitempty"`
	// Deadline: the run that starts on a day must have ended by this clock
	// time on that day. Empty: none. 00:00 is the end of the day.
	Deadline string `json:"deadline,omitempty"`
	// MinSavingEUR: the smallest saving worth a shift. Zero: DefaultMinSaving.
	MinSavingEUR float64 `json:"min_saving_eur,omitempty"`
	// Notify: send a notification when the cheapest run starts soon. Off by
	// default.
	Notify bool `json:"notify,omitempty"`
}

// Energy returns the kWh of a manual profile's run.
func (p Profile) Energy() float64 {
	if p.PowerKW > 0 {
		return p.PowerKW * float64(p.DurationMin) / 60
	}
	return p.EnergyKWh
}

// HeatingAssumptions are the user's own figures for the gas-versus-heat-pump
// comparison. Nothing is assumed: a comparison without them is not made.
type HeatingAssumptions struct {
	GasKWhPerM3      float64 `json:"gas_kwh_per_m3"`    // gas energy content, e.g. 9.77
	BoilerEfficiency float64 `json:"boiler_efficiency"` // 0.5-1.1, e.g. 0.9
	COP              float64 `json:"cop"`               // heat pump / airco COP at the expected temperature
}

// Settings are the saved advice settings (one JSON value in the settings table).
type Settings struct {
	RuneFlow bool `json:"runeflow,omitempty"`
	// Meter is the P1 meter whose net-metering position prices the energy.
	// Empty: the only P1 meter of the gateway (refused when there are several).
	Meter string `json:"meter,omitempty"`
	// Profiles are the #143 profiles: read once to migrate them to
	// appliances (MigrateProfiles), then derived from the appliances for
	// the API (deprecated, report §4.6a). Never stored after the migration.
	Profiles []Profile           `json:"profiles,omitempty"`
	Heating  *HeatingAssumptions `json:"heating,omitempty"`
	// ImportOnly states that the meter takes power from the grid only: no own
	// generation and no storage. Only then is a run's cost final; without it
	// every cost is a scenario, because the feed-in that follows is not known.
	ImportOnly bool `json:"import_only,omitempty"`
	// Defaults for the appliances (mockup B3). nil: not set; GET shows the
	// default and a PUT without it keeps the stored value.
	// LearnNew: a new appliance starts with learning on (default true).
	LearnNew *bool `json:"learn_new,omitempty"`
	// MinSavingEUR is the threshold of an appliance without its own
	// (default DefaultMinSaving).
	MinSavingEUR *float64 `json:"min_saving_eur,omitempty"`
	// NotifyDefault: a new appliance asks for notices (default false).
	NotifyDefault *bool `json:"notify_default,omitempty"`
}

// LearnNewOn reports whether a new appliance starts with learning on.
func (s Settings) LearnNewOn() bool { return s.LearnNew == nil || *s.LearnNew }

// DefaultSaving is the threshold of an appliance without its own.
func (s Settings) DefaultSaving() float64 {
	if s.MinSavingEUR != nil && *s.MinSavingEUR > 0 {
		return *s.MinSavingEUR
	}
	return DefaultMinSaving
}

// NotifyNew reports whether a new appliance asks for notices.
func (s Settings) NotifyNew() bool { return s.NotifyDefault != nil && *s.NotifyDefault }

// WithDefaults fills the unset appliance defaults with their values, as
// the API shows them.
func (s Settings) WithDefaults() Settings {
	learn, saving, notify := s.LearnNewOn(), s.DefaultSaving(), s.NotifyNew()
	s.LearnNew, s.MinSavingEUR, s.NotifyDefault = &learn, &saving, &notify
	return s
}

// keepDefaults takes the appliance defaults a change does not set from
// the stored settings (an older app does not know them).
func (s *Settings) keepDefaults(cur Settings) {
	if s.LearnNew == nil {
		s.LearnNew = cur.LearnNew
	}
	if s.MinSavingEUR == nil {
		s.MinSavingEUR = cur.MinSavingEUR
	}
	if s.NotifyDefault == nil {
		s.NotifyDefault = cur.NotifyDefault
	}
}

// DeviceInfo is what the settings need to know of a device: its kind (p1,
// socket, kwh, ...) and name.
type DeviceInfo struct{ Kind, Name string }

// Devices looks a device up by id; false when it does not exist.
type Devices func(id string) (DeviceInfo, bool)

// Validate checks the settings as a change of base (the stored settings):
// the meter when it is new or changed (dev nil skips the check) and the
// heating assumptions. Profiles are not part of the stored settings any more.
func (s *Settings) Validate(base Settings, dev Devices) error {
	if dev != nil && s.Meter != "" && s.Meter != base.Meter {
		if d, ok := dev(s.Meter); !ok || d.Kind != "p1" {
			return errors.New("de gekozen P1-meter bestaat niet")
		}
	}
	if v := s.MinSavingEUR; v != nil && (*v < 0 || *v > appliance.MaxMinSavingEUR) {
		return fmt.Errorf("minimale besparing moet tussen 0 en %g euro liggen", appliance.MaxMinSavingEUR)
	}
	if h := s.Heating; h != nil {
		if h.GasKWhPerM3 < minGasKWh || h.GasKWhPerM3 > maxGasKWh {
			return errors.New("gasenergie-inhoud moet tussen 8 en 12 kWh/m3 liggen")
		}
		if h.BoilerEfficiency < minBoiler || h.BoilerEfficiency > maxBoiler {
			return errors.New("ketelrendement moet tussen 0,5 en 1,1 liggen")
		}
		if h.COP < minCOP || h.COP > maxCOP {
			return errors.New("COP moet tussen 1 en 8 liggen")
		}
	}
	return nil
}

// DerivedProfiles is the #143 view of the appliances (deprecated, read
// only): from the configuration alone, so it does not change while the
// profile is learned.
func DerivedProfiles(apps []appliance.Effective) []Profile {
	out := make([]Profile, 0, len(apps))
	for _, e := range apps {
		out = append(out, derivedProfile(e.Config))
	}
	return out
}

func derivedProfile(c appliance.Config) Profile {
	p := Profile{ID: c.ID, Name: c.Name, Deadline: c.Flex.Deadline, QuietFrom: c.Flex.QuietFrom, QuietUntil: c.Flex.QuietUntil, Notify: c.Notify}
	if c.Source != nil {
		p.DeviceID = c.Source.DeviceID
	}
	if d := c.Manual.DurationMin; d != nil {
		p.DurationMin = *d
	}
	if v := c.Manual.PowerKW; v != nil {
		p.PowerKW = *v
	}
	if v := c.Manual.EnergyKWh; v != nil {
		p.EnergyKWh = *v
	}
	if len(c.Manual.Windows) > 0 {
		p.From, p.Until = c.Manual.Windows[0].From, c.Manual.Windows[0].Until
	}
	if c.MinSavingEUR != nil {
		p.MinSavingEUR = *c.MinSavingEUR
	}
	return p
}

// SameProfiles reports whether a client sent the derived profiles back
// unchanged (an old tab that only changed the heating or the meter).
func SameProfiles(sent, derived []Profile) bool {
	if len(sent) != len(derived) {
		return false
	}
	for i := range sent {
		a := sent[i]
		a.Name = strings.TrimSpace(a.Name)
		if a != derived[i] {
			return false
		}
	}
	return true
}

// inClock reports whether the local clock time of t lies in [from, until),
// which may wrap midnight. Empty bounds: always true.
func inClock(t time.Time, from, until string) bool {
	if from == "" {
		return true
	}
	return appliance.InClock(t.Hour()*60+t.Minute(), from, until)
}
