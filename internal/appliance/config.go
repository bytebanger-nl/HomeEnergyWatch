package appliance

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// InvalidError is a configuration or an input the user has to correct; its
// message is Dutch and shown as is.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

// invalid makes an InvalidError; the message is a sentence (capital,
// full stop), so the app can put its own sentence after it.
func invalid(format string, args ...any) error {
	return InvalidError{Msg: Sentence(fmt.Sprintf(format, args...))}
}

// Sentence starts s with a capital and ends it with a full stop.
func Sentence(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[n:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// ParseClock reads HH:MM on a quarter hour and returns the minute of the day.
func ParseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || t.Minute()%int(QuarterStep/time.Minute) != 0 {
		return 0, invalid("tijd %q is geen kwartier HH:MM", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// InClock reports whether minute of the day m lies in [from, until), which
// may wrap midnight. Both bounds must have been checked by ParseClock.
func InClock(m int, from, until string) bool {
	f, _ := ParseClock(from)
	u, _ := ParseClock(until)
	if f <= u {
		return m >= f && m < u
	}
	return m >= f || m < u
}

// clockOf is the HH:MM of minute of the day m.
func clockOf(m int) string { return fmt.Sprintf("%02d:%02d", (m/60)%24, m%60) }

// learnableFields are the fields a manual value can be pinned for.
var learnableFields = map[string]bool{FieldEnergy: true, FieldDuration: true, FieldPerWeek: true, FieldPower: true}

// Normalize checks a configuration on its own (the checks against other
// appliances and devices are the service's) and fills its defaults: the
// usage of the type, learning on, empty lists instead of null.
func (c *Config) Normalize() error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len([]rune(c.Name)) > MaxNameLen {
		return invalid("naam is verplicht (maximaal %d tekens)", MaxNameLen)
	}
	ti, ok := Info(c.Type)
	if !ok {
		return invalid("onbekend type %q", c.Type)
	}
	switch {
	case c.Usage == "":
		c.Usage = ti.Usage
	case c.Usage != UsageCycle && c.Usage != UsageContinuous && c.Usage != UsageVariable:
		return invalid("onbekend gebruik %q", c.Usage)
	case usageFixed(c.Type) && c.Usage != ti.Usage:
		return invalid("een %s gebruikt energie %s", strings.ToLower(ti.Label), usageLabel(ti.Usage))
	}
	switch c.Learning {
	case "":
		c.Learning = LearningOn
	case LearningOn, LearningPaused:
	default:
		return invalid("leren is aan of gepauzeerd")
	}
	if c.Source != nil && strings.TrimSpace(c.Source.DeviceID) == "" {
		c.Source = nil
	}
	if c.Activity != nil && strings.TrimSpace(c.Activity.PluginDeviceID) == "" {
		c.Activity = nil
	}
	if c.Activity != nil && c.Usage != UsageVariable {
		return invalid("alleen een apparaat met variabel gebruik (zoals een airco) kan een bron van activiteit hebben")
	}
	if err := c.Manual.check(c.Activity != nil); err != nil {
		return err
	}
	if err := c.checkPinned(); err != nil {
		return err
	}
	if err := c.Flex.check(); err != nil {
		return err
	}
	if c.MinSavingEUR != nil && (*c.MinSavingEUR < 0 || *c.MinSavingEUR > MaxMinSavingEUR) {
		return invalid("minimale besparing moet tussen 0 en %g euro liggen", MaxMinSavingEUR)
	}
	if c.UseDefault && ti.Band == nil {
		return invalid("voor dit type is geen standaardwaarde bekend")
	}
	if c.Pinned == nil {
		c.Pinned = []string{}
	}
	if c.Manual.Windows == nil {
		c.Manual.Windows = []ClockWindow{}
	}
	if c.Migration != nil && len(c.Migration.Kept) == 0 {
		c.Migration = nil
	}
	return nil
}

func usageLabel(u Usage) string {
	switch u {
	case UsageContinuous:
		return "continu"
	case UsageVariable:
		return "variabel"
	}
	return "per cyclus"
}

// check checks the manual values; with activity a power needs no duration
// (the learned active hours give it).
func (m *Manual) check(activity bool) error {
	positive := func(v *float64, max float64, what, unit string) error {
		if v == nil {
			return nil
		}
		if math.IsNaN(*v) || *v <= 0 || *v > max {
			return invalid("%s moet groter dan 0 en hoogstens %g %s zijn", what, max, unit)
		}
		return nil
	}
	if err := positive(m.EnergyKWh, MaxEnergyKWh, "energie", "kWh"); err != nil {
		return err
	}
	if err := positive(m.PowerKW, MaxPowerKW, "vermogen", "kW"); err != nil {
		return err
	}
	if err := positive(m.NominalKW, MaxPowerKW, "nominaal vermogen", "kW"); err != nil {
		return err
	}
	if err := positive(m.PerWeek, MaxPerWeek, "aantal keer per week", "keer"); err != nil {
		return err
	}
	if m.EnergyKWh != nil && m.PowerKW != nil {
		return invalid("vul energie óf vermogen met duur in, niet allebei")
	}
	if d := m.DurationMin; d != nil {
		if *d <= 0 || *d > MaxDurationMin || *d%int(QuarterStep/time.Minute) != 0 {
			return invalid("duur moet een veelvoud van 15 minuten zijn (maximaal 24 uur)")
		}
	}
	if m.PowerKW != nil {
		switch {
		case m.DurationMin == nil && !activity:
			return invalid("vermogen vraagt ook een duur")
		case m.DurationMin != nil && *m.PowerKW*float64(*m.DurationMin)/60 > MaxEnergyKWh:
			return invalid("dit vermogen over deze duur is meer dan %g kWh", MaxEnergyKWh)
		}
	}
	if m.EnergyKWh != nil && m.DurationMin != nil && *m.EnergyKWh*60/float64(*m.DurationMin) > MaxPowerKW {
		return invalid("het vermogen dat deze energie in deze duur vraagt is te groot (maximaal %g kW)", MaxPowerKW)
	}
	seen := map[int]bool{}
	for _, d := range m.Days {
		if d < 0 || d > 6 || seen[d] {
			return invalid("dagen zijn 0 (maandag) tot en met 6 (zondag), elk één keer")
		}
		seen[d] = true
	}
	seen = map[int]bool{}
	for _, mo := range m.Months {
		if mo < 1 || mo > 12 || seen[mo] {
			return invalid("maanden zijn 1 tot en met 12, elk één keer")
		}
		seen[mo] = true
	}
	if len(m.Windows) > MaxWindows {
		return invalid("hoogstens %d tijdvensters", MaxWindows)
	}
	for _, w := range m.Windows {
		f, err := ParseClock(w.From)
		if err != nil {
			return err
		}
		u, err := ParseClock(w.Until)
		if err != nil {
			return err
		}
		if f == u {
			return invalid("een tijdvenster heeft een begin en een ander eind nodig")
		}
	}
	return nil
}

// manualValue reports whether the manual values hold the field key.
func (m Manual) has(key string) bool {
	switch key {
	case FieldEnergy:
		return m.EnergyKWh != nil || m.PowerKW != nil
	case FieldDuration:
		return m.DurationMin != nil
	case FieldPerWeek:
		return m.PerWeek != nil
	case FieldPower:
		return m.PowerKW != nil
	}
	return false
}

func (c *Config) checkPinned() error {
	seen := map[string]bool{}
	out := make([]string, 0, len(c.Pinned))
	for _, k := range c.Pinned {
		if !learnableFields[k] {
			return invalid("veld %q kan niet vastgezet worden", k)
		}
		if seen[k] {
			continue
		}
		if !c.Manual.has(k) {
			return invalid("vastgezet veld %q heeft geen handmatige waarde", k)
		}
		seen[k] = true
		out = append(out, k)
	}
	c.Pinned = out
	return nil
}

func (f *Flex) check() error {
	if d := f.MaxDelayMin; d != nil && (*d < 0 || *d > MaxDurationMin || *d%int(QuarterStep/time.Minute) != 0) {
		return invalid("uitstel moet een veelvoud van 15 minuten zijn (maximaal 24 uur)")
	}
	for _, c := range []string{f.Deadline, f.QuietFrom, f.QuietUntil} {
		if c == "" {
			continue
		}
		if _, err := ParseClock(c); err != nil {
			return err
		}
	}
	if (f.QuietFrom == "") != (f.QuietUntil == "") {
		return invalid("stille uren hebben een begin en een eind nodig")
	}
	if f.QuietFrom != "" && f.QuietFrom == f.QuietUntil {
		return invalid("stille uren hebben een begin en een ander eind nodig")
	}
	for _, c := range []*float64{f.ComfortMinC, f.ComfortMaxC} {
		if c != nil && (*c < MinComfortC || *c > MaxComfortC) {
			return invalid("comfortgrenzen liggen tussen %g en %g °C", MinComfortC, MaxComfortC)
		}
	}
	if f.ComfortMinC != nil && f.ComfortMaxC != nil && *f.ComfortMinC >= *f.ComfortMaxC {
		return invalid("de ondergrens van het comfort moet onder de bovengrens liggen")
	}
	return nil
}
