package advice

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Settings keys of the migration of the #143 profiles (report §4.6).
const (
	migratedKey  = "advice_profiles_migrated"
	originalKey  = "advice_v1"
	migratedFlag = "1"
)

// fallbackName names a migrated profile without a usable name.
const fallbackName = "Apparaat"

// The #143 profile keys a kept value names (Profile's JSON keys).
const (
	keyName      = "name"
	keyDuration  = "duration_min"
	keyPower     = "power_kw"
	keyEnergy    = "energy_kwh"
	keyFrom      = "from"
	keyUntil     = "until"
	keyQuietFrom = "quiet_from"
	keyQuietTill = "quiet_until"
	keyDeadline  = "deadline"
	keyMinSaving = "min_saving_eur"
)

// Reasons of the kept values (Dutch, shown to the user).
const (
	reasonNoName   = "De naam was leeg; het apparaat heet nu %q."
	reasonLongName = "De naam was langer dan %d tekens en is ingekort."
	// reasonShiftOff follows the reason of a kept value that bounds or
	// prices a run: the appliance does not advise a shift #143 never gave.
	reasonShiftOff = "Verschuiven staat uit tot je dit controleert."
)

// Migrator is what the migration needs of the store: the settings and the
// one-transaction import of appliances.
type Migrator interface {
	Setting(ctx context.Context, key string) (string, error)
	SaveSetting(ctx context.Context, key, value string) error
	Appliances(ctx context.Context) ([]store.ApplianceRow, error)
	ImportAppliances(ctx context.Context, rows []store.ApplianceRow, settings map[string]string) (int, error)
	MeasuredFrom(ctx context.Context, deviceID string) (time.Time, bool, error)
}

// MigrateProfiles turns the #143 profiles into appliances, once, and never
// leaves a profile or a value behind. Every profile becomes an appliance of
// type other whose config's migrated_from is the profile id; it keeps that
// id as its own when no other appliance has it (else it gets a new one, and
// the notices already sent under the old id count for the new one too).
// A name taken by another appliance gets a suffix. Power, energy and
// duration become pinned manual values, availability a time window, quiet
// hours, deadline, threshold and notification its flexibility; a linked
// device becomes the appliance's meter from its first measured quarter
// hour, learning on. A value with an equivalent is mapped to it (quiet hours
// from == until were never quiet in #143: none). A value without one is
// kept verbatim in the config's migration for the user to check, and when
// it bounds or prices a run, shifting is off until then (an availability
// from == until let #143 advise no run at all). The limit of
// appliance.MaxAppliances does not apply: it is for the user's own.
//
// The original JSON stays under advice_v1, saved first on its own, so a
// failure later on loses nothing. The import, the advice settings without
// profiles and the flag are one transaction, written only when every
// profile has its appliance; a profile migrated by an earlier, interrupted
// run is not added again. It returns how many appliances were added.
func MigrateProfiles(ctx context.Context, st Migrator, log *slog.Logger, now time.Time) (int, error) {
	done, err := st.Setting(ctx, migratedKey)
	if err != nil || done == migratedFlag {
		return 0, err
	}
	raw, err := st.Setting(ctx, settingKey)
	if err != nil {
		return 0, err
	}
	settings := map[string]string{migratedKey: migratedFlag}
	if raw == "" {
		return st.ImportAppliances(ctx, nil, settings)
	}
	if orig, err := st.Setting(ctx, originalKey); err != nil {
		return 0, err
	} else if orig == "" {
		if err := st.SaveSetting(ctx, originalKey, raw); err != nil {
			return 0, err
		}
	}
	var set Settings
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return 0, err
	}
	// the same profiles as JSON objects: a kept value is the original
	var verbatim struct {
		Profiles []map[string]json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(raw), &verbatim); err != nil {
		return 0, err
	}
	existing, err := st.Appliances(ctx)
	if err != nil {
		return 0, err
	}
	names, ids, migrated := map[string]bool{}, map[string]bool{}, map[string]store.ApplianceRow{}
	for _, a := range existing {
		names[strings.ToLower(a.Name)] = true
		ids[a.ID] = true
		var c appliance.Config
		if err := json.Unmarshal([]byte(a.Config), &c); err != nil {
			return 0, err
		}
		if c.MigratedFrom != "" {
			migrated[c.MigratedFrom] = a
		}
	}
	// #143 let several profiles link one socket; an appliance's own meter
	// is exclusive, so such a meter becomes shared for all of them (it
	// measures more than one appliance: none learns cycles from it)
	links := map[string]int{}
	for _, p := range set.Profiles {
		if p.DeviceID != "" {
			links[p.DeviceID]++
		}
	}
	rows := make([]store.ApplianceRow, 0, len(set.Profiles))
	renamed := map[string]string{}
	for i, p := range set.Profiles {
		if row, ok := migrated[p.ID]; ok {
			rows = append(rows, row) // migrated by an interrupted run
			continue
		}
		id := p.ID
		for ids[id] {
			id = appliance.NewID()
		}
		if id != p.ID {
			renamed[p.ID] = id
			log.Info("energieadvies: profiel krijgt een nieuwe id, de oude is van een ander apparaat", "profiel", p.ID, "id", id)
		}
		ids[id] = true
		row, err := migrateProfile(ctx, st, p, verbatim.Profiles[i], id, names, links[p.DeviceID] > 1, now)
		if err != nil {
			return 0, err
		}
		rows = append(rows, row)
	}
	set.Profiles = nil
	rest, err := json.Marshal(set)
	if err != nil {
		return 0, err
	}
	settings[settingKey] = string(rest)
	if len(renamed) > 0 {
		sent, err := st.Setting(ctx, notifiedKey)
		if err != nil {
			return 0, err
		}
		if settings[notifiedKey], err = aliasNotified(sent, renamed); err != nil {
			return 0, err
		}
	}
	return st.ImportAppliances(ctx, rows, settings)
}

// migration builds the appliance of one #143 profile: each part is added
// on its own and checked with the parts before it; a part the appliance
// refuses is kept verbatim.
type migration struct {
	c    appliance.Config
	raw  map[string]json.RawMessage
	kept []appliance.KeptValue
}

// keep records the original values of keys (those the profile has).
func (m *migration) keep(reason string, keys ...string) {
	for _, k := range keys {
		if v, ok := m.raw[k]; ok {
			m.kept = append(m.kept, appliance.KeptValue{Field: k, Value: v, Reason: reason})
		}
	}
}

// part changes a copy of the config; it is kept when the config still
// checks out, else the values of keys are kept and shifting goes off.
func (m *migration) part(set func(*appliance.Config), keys ...string) {
	next := m.c
	next.Manual.Windows = append([]appliance.ClockWindow{}, m.c.Manual.Windows...)
	next.Pinned = append([]string{}, m.c.Pinned...)
	set(&next)
	if err := next.Normalize(); err != nil {
		m.keep(err.Error()+" "+reasonShiftOff, keys...)
		m.c.Flex.Shiftable, m.c.ShiftOffReason = false, appliance.ShiftOffMigration
		return
	}
	m.c = next
}

// name is the profile's name made usable and unique among names.
func (m *migration) name(name string, names map[string]bool) string {
	name = strings.TrimSpace(name)
	switch r := []rune(name); {
	case name == "":
		name = fallbackName
		m.keep(fmt.Sprintf(reasonNoName, fallbackName), keyName)
	case len(r) > appliance.MaxNameLen:
		name = strings.TrimSpace(string(r[:appliance.MaxNameLen]))
		m.keep(fmt.Sprintf(reasonLongName, appliance.MaxNameLen), keyName)
	}
	base := []rune(name)
	for n := 2; names[strings.ToLower(name)]; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		keep := min(len(base), appliance.MaxNameLen-len([]rune(suffix)))
		name = string(base[:keep]) + suffix
	}
	names[strings.ToLower(name)] = true
	return name
}

// neverQuiet reports whether #143 quiet hours from == until (both valid
// clocks): its inClock was never true for them, so they are no quiet hours.
func neverQuiet(p Profile) bool {
	_, err := appliance.ParseClock(p.QuietFrom)
	return err == nil && p.QuietFrom == p.QuietUntil
}

// migrateProfile makes the appliance of one #143 profile under id.
func migrateProfile(ctx context.Context, st Migrator, p Profile, raw map[string]json.RawMessage, id string, names map[string]bool, shared bool, now time.Time) (store.ApplianceRow, error) {
	now = now.UTC()
	m := &migration{raw: raw}
	m.c = appliance.Config{ID: id, Type: appliance.TypeOther, Usage: appliance.UsageCycle, Learning: appliance.LearningOn,
		Pinned: []string{}, Manual: appliance.Manual{Windows: []appliance.ClockWindow{}},
		Flex: appliance.Flex{Shiftable: true}, Notify: p.Notify, MigratedFrom: p.ID}
	m.c.Name = m.name(p.Name, names)
	if err := m.c.Normalize(); err != nil {
		return store.ApplianceRow{}, err
	}
	if p.DurationMin != 0 {
		m.part(func(n *appliance.Config) {
			d := p.DurationMin
			n.Manual.DurationMin = &d
			n.Pinned = append(n.Pinned, appliance.FieldDuration)
		}, keyDuration)
	}
	if p.PowerKW != 0 {
		m.part(func(n *appliance.Config) {
			v := p.PowerKW
			n.Manual.PowerKW = &v
			n.Pinned = append(n.Pinned, appliance.FieldEnergy)
		}, keyPower)
	}
	if p.EnergyKWh != 0 {
		m.part(func(n *appliance.Config) {
			v := p.EnergyKWh
			n.Manual.EnergyKWh = &v
			n.Pinned = append(n.Pinned, appliance.FieldEnergy)
		}, keyEnergy)
	}
	if p.From != "" || p.Until != "" {
		m.part(func(n *appliance.Config) {
			n.Manual.Windows = []appliance.ClockWindow{{From: p.From, Until: p.Until}}
		}, keyFrom, keyUntil)
	}
	if (p.QuietFrom != "" || p.QuietUntil != "") && !neverQuiet(p) {
		m.part(func(n *appliance.Config) { n.Flex.QuietFrom, n.Flex.QuietUntil = p.QuietFrom, p.QuietUntil }, keyQuietFrom, keyQuietTill)
	}
	if p.Deadline != "" {
		m.part(func(n *appliance.Config) { n.Flex.Deadline = p.Deadline }, keyDeadline)
	}
	// #143 used its default threshold for zero or less, as the appliance
	// does without its own
	if p.MinSavingEUR > 0 {
		m.part(func(n *appliance.Config) {
			v := p.MinSavingEUR
			n.MinSavingEUR = &v
		}, keyMinSaving)
	}
	if len(m.kept) > 0 {
		m.c.Migration = &appliance.MigrationState{Kept: m.kept}
	}
	a := appliance.Appliance{Config: m.c, Revision: 1, LearnFrom: now.Truncate(ClockStep), CreatedAt: now, UpdatedAt: now}
	if p.DeviceID != "" {
		// an error fails the migration: it is tried again at the next start
		measured, ok, err := st.MeasuredFrom(ctx, p.DeviceID)
		if err != nil {
			return store.ApplianceRow{}, err
		}
		from := appliance.BackfillStart(measured, ok, now)
		a.Sources = []appliance.Source{{DeviceID: p.DeviceID, Shared: shared, From: from}}
		a.LearnFrom = from
	}
	return appliance.Row(a)
}
