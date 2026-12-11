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
)

// Limits, defaults and rule parameters live here, not in the calculations.
const (
	MaxProfiles      = 20
	MaxDurationMin   = 24 * 60
	MaxPowerKW       = 50.0
	MaxEnergyKWh     = 200.0
	DefaultMinSaving = 0.05 // EUR; below this a shift is not advised

	// A linked device's run is the median of its measured runs in the last
	// MeasureDays days. A quarter hour counts as running when it used at least
	// ActiveQuarterKWh. The estimate needs MinCoverage of the quarter hours
	// measured completely, MinRuns runs, and a run length within RunTolerance
	// quarter hours of the profile's; otherwise nothing is guessed.
	MeasureDays      = 14
	ActiveQuarterKWh = 0.02
	MinCoverage      = 0.9
	MinRuns          = 3
	RunTolerance     = 2 // quarter hours

	// ClockStep is the grid of the advice: quarter hours.
	ClockStep = 15 * time.Minute

	// NoticeLead: a notification is sent when the advised start is at most
	// this far ahead; at most one per profile per day.
	NoticeLead = 2 * time.Hour

	// physical limits of the heating assumptions
	minGasKWh, maxGasKWh = 8.0, 12.0 // gas energy content per m3
	minBoiler, maxBoiler = 0.5, 1.1  // boiler efficiency (1.1: condensing, gross value)
	minCOP, maxCOP       = 1.0, 8.0
)

// Profile is one device run the user wants advice for. Either PowerKW or
// EnergyKWh is set (the other follows from the duration), or DeviceID is set
// and the energy is estimated from that device's measurements.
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

// minSaving returns the threshold for a shift.
func (p Profile) minSaving() float64 {
	if p.MinSavingEUR > 0 {
		return p.MinSavingEUR
	}
	return DefaultMinSaving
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
	// Meter is the P1 meter whose net-metering position prices the energy.
	// Empty: the only P1 meter of the gateway (refused when there are several).
	Meter    string              `json:"meter,omitempty"`
	Profiles []Profile           `json:"profiles"`
	Heating  *HeatingAssumptions `json:"heating,omitempty"`
	// ImportOnly states that the meter takes power from the grid only: no own
	// generation and no storage. Only then is a run's cost final; without it
	// every cost is a scenario, because the feed-in that follows is not known.
	ImportOnly bool `json:"import_only,omitempty"`
}

// DeviceInfo is what the settings need to know of a device: its kind (p1,
// socket, kwh, ...) and name.
type DeviceInfo struct{ Kind, Name string }

// Devices looks a device up by id; false when it does not exist.
type Devices func(id string) (DeviceInfo, bool)

// linkable are the kinds a profile can be linked to: their measurements are
// the energy of the device's runs.
var linkable = map[string]bool{"socket": true, "kwh": true}

// Validate checks the settings as a change of base (the stored settings).
// Devices are checked when a link is new or changed: a link that was saved
// and whose device is gone stays in the settings (its advice says so), so an
// unrelated change is never refused because of it. dev nil skips the device
// checks. Derived limits are checked on what a run uses: the energy, and the
// power that energy implies over the duration.
func (s *Settings) Validate(base Settings, dev Devices) error {
	if len(s.Profiles) > MaxProfiles {
		return fmt.Errorf("maximaal %d profielen", MaxProfiles)
	}
	if dev != nil && s.Meter != "" && s.Meter != base.Meter {
		if d, ok := dev(s.Meter); !ok || d.Kind != "p1" {
			return errors.New("de gekozen P1-meter bestaat niet")
		}
	}
	old := map[string]Profile{}
	for _, p := range base.Profiles {
		old[p.ID] = p
	}
	ids := map[string]bool{}
	names := map[string]bool{}
	for i := range s.Profiles {
		p := &s.Profiles[i]
		if p.ID == "" || ids[p.ID] {
			return fmt.Errorf("profiel %q heeft geen unieke id", p.Name)
		}
		ids[p.ID] = true
		if err := p.validate(); err != nil {
			return fmt.Errorf("profiel %q: %w", p.Name, err)
		}
		if p.DeviceID != "" && dev != nil && old[p.ID].DeviceID != p.DeviceID {
			d, ok := dev(p.DeviceID)
			switch {
			case !ok:
				return fmt.Errorf("profiel %q: apparaat niet gevonden", p.Name)
			case !linkable[d.Kind]:
				return fmt.Errorf("profiel %q: alleen een stopcontact of kWh-meter kan gekoppeld worden", p.Name)
			}
		}
		key := strings.ToLower(p.Name)
		if names[key] {
			return fmt.Errorf("profiel %q komt twee keer voor", p.Name)
		}
		names[key] = true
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

func (p *Profile) validate() error {
	name := strings.TrimSpace(p.Name)
	if name == "" || len([]rune(name)) > 60 {
		return errors.New("naam is verplicht (maximaal 60 tekens)")
	}
	p.Name = name
	if p.DurationMin <= 0 || p.DurationMin > MaxDurationMin || p.DurationMin%int(ClockStep/time.Minute) != 0 {
		return errors.New("looptijd moet een veelvoud van 15 minuten zijn (maximaal 24 uur)")
	}
	if p.DeviceID != "" {
		if p.PowerKW != 0 || p.EnergyKWh != 0 {
			return errors.New("bij een gekoppeld apparaat komt de energie uit de meting; vul geen vermogen of energie in")
		}
	} else {
		switch {
		case p.PowerKW < 0 || p.EnergyKWh < 0:
			return errors.New("vermogen en energie kunnen niet negatief zijn")
		case p.PowerKW > 0 && p.EnergyKWh > 0, p.PowerKW == 0 && p.EnergyKWh == 0:
			return errors.New("vul precies één van vermogen of energie in, of koppel een apparaat")
		}
		// the limits hold for what the run uses: the energy, and the power it
		// implies (200 kWh in 15 minutes is 800 kW; 50 kW for 24 h is 1200 kWh)
		if p.PowerKW > MaxPowerKW {
			return errors.New("vermogen is te groot (maximaal 50 kW)")
		}
		if p.Energy() > MaxEnergyKWh {
			return errors.New("energie is te groot (maximaal 200 kWh per run)")
		}
		if p.Energy()*60/float64(p.DurationMin) > MaxPowerKW {
			return errors.New("het vermogen dat deze energie in deze looptijd vraagt is te groot (maximaal 50 kW)")
		}
	}
	for _, c := range []string{p.From, p.Until, p.QuietFrom, p.QuietUntil, p.Deadline} {
		if _, err := parseClock(c); err != nil && c != "" {
			return err
		}
	}
	if (p.From == "") != (p.Until == "") {
		return errors.New("beschikbaarheid heeft een begin en een eind nodig")
	}
	if (p.QuietFrom == "") != (p.QuietUntil == "") {
		return errors.New("stille uren hebben een begin en een eind nodig")
	}
	if p.MinSavingEUR < 0 || p.MinSavingEUR > 10 {
		return errors.New("minimale besparing moet tussen 0 en 10 euro liggen")
	}
	return nil
}

// clock is a time of day in minutes since midnight.
type clock int

// parseClock reads HH:MM on a quarter hour.
func parseClock(s string) (clock, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || t.Minute()%int(ClockStep/time.Minute) != 0 {
		return 0, fmt.Errorf("tijd %q is geen kwartier HH:MM", s)
	}
	return clock(t.Hour()*60 + t.Minute()), nil
}

// inClock reports whether the local clock time of t lies in [from, until),
// which may wrap midnight. Empty bounds: always true.
func inClock(t time.Time, from, until string) bool {
	if from == "" {
		return true
	}
	f, _ := parseClock(from)
	u, _ := parseClock(until)
	c := clock(t.Hour()*60 + t.Minute())
	if f <= u {
		return c >= f && c < u
	}
	return c >= f || c < u
}
