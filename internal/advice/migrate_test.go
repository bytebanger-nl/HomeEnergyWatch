package advice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// v143 is a #143 settings value with two profiles, one linked to a socket.
const v143 = `{"meter":"p1","import_only":true,"profiles":[
 {"id":"a1","name":"Wasmachine","duration_min":120,"energy_kwh":1.2,"from":"08:00","until":"22:00","deadline":"18:00","quiet_from":"23:00","quiet_until":"07:00","min_saving_eur":0.25,"notify":true},
 {"id":"b2","name":"wasmachine","device_id":"skt","duration_min":60,"power_kw":2}]}`

func TestMigrateProfiles(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first := time.Date(2027, 3, 1, 10, 7, 0, 0, time.UTC)
	v := 0.1
	if err := st.SaveQuarters(ctx, []store.Quarter{{DeviceID: "skt", Start: first.Truncate(15 * time.Minute), ImportKWh: &v, Quality: "complete", Coverage: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSetting(ctx, settingKey, v143); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 6, 10, 12, 0, 0, 0, time.UTC)
	n, err := MigrateProfiles(ctx, st, quietLog, now)
	if err != nil || n != 2 {
		t.Fatalf("migrated %d: %v", n, err)
	}
	// a second run (a restart) does nothing
	if n, err := MigrateProfiles(ctx, st, quietLog, now.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("second run %d: %v", n, err)
	}
	if orig, _ := st.Setting(ctx, originalKey); orig != v143 {
		t.Fatal("original settings not kept")
	}
	set, err := LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if set.Settings.Profiles != nil || set.Settings.Meter != "p1" || !set.Settings.ImportOnly {
		t.Fatalf("advice settings after migration %+v", set.Settings)
	}
	svc := &appliance.Service{Store: st, Loc: ams, Now: func() time.Time { return now }}
	a, err := svc.Get(ctx, "a1")
	if err != nil {
		t.Fatal(err)
	}
	c := a.Config
	if c.Name != "Wasmachine" || c.Type != appliance.TypeOther || *c.Manual.EnergyKWh != 1.2 || *c.Manual.DurationMin != 120 ||
		!slices.Contains(c.Pinned, appliance.FieldEnergy) || !slices.Contains(c.Pinned, appliance.FieldDuration) ||
		len(c.Manual.Windows) != 1 || c.Manual.Windows[0].From != "08:00" || c.Flex.Deadline != "18:00" || c.Flex.QuietFrom != "23:00" ||
		*c.MinSavingEUR != 0.25 || !c.Notify || !c.Flex.Shiftable || len(a.Sources) != 0 {
		t.Fatalf("a1 %+v", c)
	}
	b, err := svc.Get(ctx, "b2")
	if err != nil {
		t.Fatal(err)
	}
	if b.Config.Name != "wasmachine (2)" || *b.Config.Manual.PowerKW != 2 || len(b.Sources) != 1 || b.Sources[0].DeviceID != "skt" ||
		!b.Sources[0].From.Equal(first.Truncate(15*time.Minute)) || b.Config.Learning != appliance.LearningOn {
		t.Fatalf("b2 %+v sources %+v", b.Config, b.Sources)
	}
	// the derived profiles give the same advice inputs back (one release
	// of compatibility)
	apps, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	derived := DerivedProfiles(apps)
	if len(derived) != 2 || derived[0].ID != "a1" || derived[0].EnergyKWh != 1.2 || derived[0].From != "08:00" || derived[1].PowerKW != 2 {
		t.Fatalf("derived %+v", derived)
	}
}

// S5: a failed migration leaves its flag unset, so the next start tries
// again (the gateway logs it and runs on).
func TestFailedMigrationIsRetried(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveSetting(ctx, settingKey, `{"profiles":[{"id":"a1","name":"`+strings.Repeat("x", 2)+`","duration_min":"oops"}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfiles(ctx, st, quietLog, time.Now()); err == nil {
		t.Fatal("unreadable settings migrated")
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag == migratedFlag {
		t.Fatal("flag set after a failure")
	}
}

// Without #143 settings the migration only sets its flag.
func TestMigrateNothing(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, err := MigrateProfiles(ctx, st, quietLog, time.Now()); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag != migratedFlag {
		t.Fatal("flag not set")
	}
}

// B1: #143 allowed several profiles on one socket. Such a meter becomes
// shared for all of them: both stay editable and neither learns cycles of
// the other. N5: the backfill starts at most a year (and a cycle) back.
func TestMigrateProfilesOnOneSocket(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2027, 6, 10, 12, 0, 0, 0, time.UTC)
	v := 0.1
	old := now.AddDate(-2, 0, 0)
	if err := st.SaveQuarters(ctx, []store.Quarter{{DeviceID: "skt", Start: old, ImportKWh: &v, Quality: "complete", Coverage: 1},
		{DeviceID: "solo", Start: old, ImportKWh: &v, Quality: "complete", Coverage: 1}}); err != nil {
		t.Fatal(err)
	}
	raw := `{"profiles":[{"id":"a1","name":"Was","device_id":"skt","duration_min":120},{"id":"b2","name":"Droog","device_id":"skt","duration_min":60},{"id":"c3","name":"Vaat","device_id":"solo","duration_min":60}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if n, err := MigrateProfiles(ctx, st, quietLog, now); err != nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	svc := &appliance.Service{Store: st, Loc: time.UTC, Now: func() time.Time { return now },
		Device: func(string) (appliance.DeviceInfo, bool) { return appliance.DeviceInfo{Kind: "socket"}, true }}
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a1", "b2"} {
		a, err := svc.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if a.Config.Source == nil || !a.Config.Source.Shared {
			t.Fatalf("%s source %+v, want shared", id, a.Config.Source)
		}
		c := a.Config
		c.Name += " (bewerkt)"
		if _, err := svc.Update(ctx, id, a.Revision, c); err != nil {
			t.Fatalf("edit of migrated %s: %v", id, err)
		}
	}
	c, err := svc.Get(ctx, "c3")
	if err != nil {
		t.Fatal(err)
	}
	floor := now.Add(-appliance.YearWindow - appliance.MaxCycle).Truncate(ClockStep)
	if c.Config.Source.Shared || !c.Sources[0].From.Equal(floor) {
		t.Fatalf("c3 source %+v from %v, want own meter from %v", c.Config.Source, c.Sources[0].From, floor)
	}
}

// quietLog takes the migration's log lines in tests that do not read them.
var quietLog = slog.New(slog.DiscardHandler)

// failingImport fails the import, as a migration that cannot finish.
type failingImport struct{ *store.Store }

func (failingImport) ImportAppliances(context.Context, []store.ApplianceRow, map[string]string) (int, error) {
	return 0, errors.New("import failed")
}

// Blocker 1: when the migration fails, the original is saved anyway, and a
// settings save before the next (successful) start keeps the profiles, so
// they are migrated then.
func TestSaveBeforeMigrationKeepsProfiles(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveSetting(ctx, settingKey, v143); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfiles(ctx, failingImport{st}, quietLog, time.Now()); err == nil {
		t.Fatal("failed import reported as done")
	}
	if orig, _ := st.Setting(ctx, originalKey); orig != v143 {
		t.Fatal("original not saved before the import")
	}
	cur, err := LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	set := cur.Settings
	set.Profiles = nil // a client of the new API sends none
	set.ImportOnly = false
	saved, err := SaveStored(ctx, st, cur.Revision, set, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Settings.Profiles) != 2 || saved.Settings.ImportOnly {
		t.Fatalf("after save %+v", saved.Settings)
	}
	if n, err := MigrateProfiles(ctx, st, quietLog, time.Now()); err != nil || n != 2 {
		t.Fatalf("migrated %d: %v", n, err)
	}
	// once migrated, a save drops them for good (the appliances own them)
	cur, err = LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := SaveStored(ctx, st, cur.Revision, cur.Settings, nil); err != nil || saved.Settings.Profiles != nil {
		t.Fatalf("after migration %+v %v", saved.Settings, err)
	}
}

// migrateOne migrates the #143 profile JSON prof (id "a1") on a fresh store
// and returns the appliance.
func migrateOne(t *testing.T, prof string) appliance.Appliance {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	raw := `{"profiles":[` + prof + `]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if n, err := MigrateProfiles(ctx, st, quietLog, time.Now()); err != nil || n != 1 {
		t.Fatalf("migrated %d: %v", n, err)
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag != migratedFlag {
		t.Fatal("flag not set")
	}
	a, err := (&appliance.Service{Store: st, Loc: ams, Now: time.Now}).Get(ctx, "a1")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// R1: every #143 value the appliances refuse is kept verbatim with a
// reason, the appliance is marked for checking, and a kept value that
// bounds or prices a run turns shifting off (no advice #143 never gave).
// A value with an equivalent is mapped and not listed.
func TestMigrateKeepsWhatAppliancesRefuse(t *testing.T) {
	long := strings.Repeat("é", appliance.MaxNameLen+1)
	for _, tc := range []struct {
		name  string
		prof  string
		kept  map[string]string // field: original JSON
		shift bool
		check func(c appliance.Config) bool
	}{
		{"window from == until", `{"id":"a1","name":"W","duration_min":60,"energy_kwh":1,"from":"10:00","until":"10:00"}`,
			map[string]string{"from": `"10:00"`, "until": `"10:00"`}, false,
			func(c appliance.Config) bool { return len(c.Manual.Windows) == 0 && *c.Manual.EnergyKWh == 1 }},
		{"quiet from == until is mapped to none", `{"id":"a1","name":"W","duration_min":60,"energy_kwh":1,"quiet_from":"22:00","quiet_until":"22:00"}`,
			nil, true, func(c appliance.Config) bool { return c.Flex.QuietFrom == "" && c.Flex.QuietUntil == "" }},
		{"empty name", `{"id":"a1","name":"  ","duration_min":60,"energy_kwh":1}`,
			map[string]string{"name": `"  "`}, true, func(c appliance.Config) bool { return c.Name == fallbackName }},
		{"too long name", `{"id":"a1","name":"` + long + `","duration_min":60,"energy_kwh":1}`,
			map[string]string{"name": `"` + long + `"`}, true,
			func(c appliance.Config) bool { return c.Name == strings.Repeat("é", appliance.MaxNameLen) }},
		{"duration off the quarter", `{"id":"a1","name":"W","duration_min":7,"energy_kwh":1}`,
			map[string]string{"duration_min": "7"}, false,
			func(c appliance.Config) bool { return c.Manual.DurationMin == nil && *c.Manual.EnergyKWh == 1 }},
		{"power without a usable duration", `{"id":"a1","name":"W","duration_min":7,"power_kw":2}`,
			map[string]string{"duration_min": "7", "power_kw": "2"}, false,
			func(c appliance.Config) bool { return c.Manual.PowerKW == nil }},
		{"power above the limit", `{"id":"a1","name":"W","duration_min":60,"power_kw":60}`,
			map[string]string{"power_kw": "60"}, false, func(c appliance.Config) bool { return c.Manual.PowerKW == nil }},
		{"energy above the limit", `{"id":"a1","name":"W","duration_min":1440,"energy_kwh":250}`,
			map[string]string{"energy_kwh": "250"}, false, func(c appliance.Config) bool { return c.Manual.EnergyKWh == nil }},
		{"power and energy", `{"id":"a1","name":"W","duration_min":60,"power_kw":1,"energy_kwh":2}`,
			map[string]string{"energy_kwh": "2"}, false, func(c appliance.Config) bool { return *c.Manual.PowerKW == 1 && c.Manual.EnergyKWh == nil }},
		{"invalid deadline", `{"id":"a1","name":"W","duration_min":60,"energy_kwh":1,"deadline":"25:00"}`,
			map[string]string{"deadline": `"25:00"`}, false, func(c appliance.Config) bool { return c.Flex.Deadline == "" }},
		{"invalid window clock", `{"id":"a1","name":"W","duration_min":60,"energy_kwh":1,"from":"8:07","until":"22:00"}`,
			map[string]string{"from": `"8:07"`, "until": `"22:00"`}, false, func(c appliance.Config) bool { return len(c.Manual.Windows) == 0 }},
		{"quiet hours without an end", `{"id":"a1","name":"W","duration_min":60,"energy_kwh":1,"quiet_from":"23:00"}`,
			map[string]string{"quiet_from": `"23:00"`}, false, func(c appliance.Config) bool { return c.Flex.QuietFrom == "" }},
		{"threshold above the limit", `{"id":"a1","name":"W","duration_min":60,"energy_kwh":1,"min_saving_eur":1e9}`,
			map[string]string{"min_saving_eur": "1e9"}, false, func(c appliance.Config) bool { return c.MinSavingEUR == nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := migrateOne(t, tc.prof).Config
			if c.MigratedFrom != "a1" || c.Flex.Shiftable != tc.shift || !tc.check(c) {
				t.Fatalf("config %+v", c)
			}
			got := map[string]string{}
			if c.Migration != nil {
				for _, k := range c.Migration.Kept {
					if !strings.HasSuffix(k.Reason, ".") || k.Reason[0] < 'A' || k.Reason[0] > 'Z' {
						t.Errorf("reason %q is no sentence", k.Reason)
					}
					got[k.Field] = string(k.Value)
				}
			}
			if len(tc.kept) == 0 && c.Migration != nil {
				t.Fatalf("migration state %+v, want none", c.Migration)
			}
			if len(tc.kept) > 0 && !reflect.DeepEqual(got, tc.kept) {
				t.Fatalf("kept %v, want %v", got, tc.kept)
			}
			if want := len(tc.kept) > 0; slices.Contains(c.Attention(), appliance.AttentionMigration) != want {
				t.Fatalf("attention %v", c.Attention())
			}
		})
	}
}

// legacyInClock is #143's inClock (main:internal/advice/profile.go): the
// clock of t in [from, until), wrapping midnight; empty bounds always.
func legacyInClock(t time.Time, from, until string) bool {
	if from == "" {
		return true
	}
	f, _ := appliance.ParseClock(from)
	u, _ := appliance.ParseClock(until)
	c := t.Hour()*60 + t.Minute()
	if f <= u {
		return c >= f && c < u
	}
	return c >= f || c < u
}

// R1: the equivalences the migration rests on, on #143's own clock rule
// and on the advice the migrated appliances get. Quiet hours from == until
// were never quiet: the migrated appliance (no quiet hours) gets the same
// days as one that never had them. An availability from == until let no
// run fit: #143 advised no run on any day; the migrated appliance does not
// advise or notify either (shifting off until the user checks it).
func TestMigrationEquivalence(t *testing.T) {
	d := day(2027, 6, 10)
	for m := 0; m < 24*60; m += int(ClockStep / time.Minute) {
		at := d.Add(time.Duration(m) * time.Minute)
		if legacyInClock(at, "22:00", "22:00") || legacyInClock(at, "10:00", "10:00") {
			t.Fatalf("#143 clock %v lies in an empty range", at)
		}
	}
	ctx := context.Background()
	values := make([]float64, 3*96)
	for i := range values {
		values[i] = 300
	}
	values[44], values[45], values[90], values[91] = 50, 50, 20, 20 // cheap at 11:00 and 22:30
	st, calc := worldStore(t, d, values...)
	raw := `{"import_only":true,"profiles":[
 {"id":"q","name":"Stil","duration_min":30,"energy_kwh":1,"quiet_from":"22:00","quiet_until":"22:00","deadline":"00:00","notify":true},
 {"id":"n","name":"Gewoon","duration_min":30,"energy_kwh":1,"deadline":"00:00","notify":true},
 {"id":"w","name":"Nooit","duration_min":30,"energy_kwh":1,"from":"10:00","until":"10:00","notify":true}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	now := d.Add(9*time.Hour + 30*time.Minute)
	if _, err := MigrateProfiles(ctx, st, quietLog, now); err != nil {
		t.Fatal(err)
	}
	apps := &appliance.Service{Store: st, Loc: ams, Now: func() time.Time { return now }}
	set, err := LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Build(ctx, Env{Calc: calc, Meter: "p1", Appliances: apps.List}, set.Settings, now, ams)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ProfileAdvice{}
	for _, pa := range res.Profiles {
		by[pa.Appliance.ID] = pa
	}
	if !reflect.DeepEqual(by["q"].Days, by["n"].Days) || by["q"].Status != StatusOK || by["q"].Days[0].Best == nil {
		t.Fatalf("quiet from == until %+v\nnone %+v", by["q"].Days, by["n"].Days)
	}
	w := by["w"]
	for _, dd := range w.Days {
		if dd.Best != nil || dd.ShiftAdvised || dd.Reason != ReasonNoFeasible {
			t.Fatalf("availability from == until advised %+v", dd)
		}
	}
	for _, n := range Notices(res, now, ams, map[string]bool{}) {
		if n.ProfileID == "w" {
			t.Fatalf("notice for an appliance #143 never advised: %+v", n)
		}
	}
}

// R1: no profile is skipped. More profiles than MaxAppliances migrate
// next to the user's own appliances (the limit is for the user's own), a
// taken name gets a suffix, and the flag is set.
func TestMigrationIgnoresTheApplianceLimit(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2027, 6, 10, 12, 0, 0, 0, time.UTC)
	svc := &appliance.Service{Store: st, Loc: time.UTC, Now: func() time.Time { return now }}
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	const own = 5
	for i := range own {
		if _, err := svc.Create(ctx, appliance.Config{Name: fmt.Sprintf("Profiel %d", i), Type: appliance.TypeOther}); err != nil {
			t.Fatal(err)
		}
	}
	profiles := appliance.MaxAppliances + 2
	var ps []string
	for i := range profiles {
		ps = append(ps, fmt.Sprintf(`{"id":"p%d","name":"PROFIEL %d","duration_min":60,"energy_kwh":1}`, i, i))
	}
	if err := st.SaveSetting(ctx, settingKey, `{"profiles":[`+strings.Join(ps, ",")+`]}`); err != nil {
		t.Fatal(err)
	}
	if n, err := MigrateProfiles(ctx, st, quietLog, now); err != nil || n != profiles {
		t.Fatalf("migrated %d of %d: %v", n, profiles, err)
	}
	all, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != own+profiles {
		t.Fatalf("%d appliances, want %d", len(all), own+profiles)
	}
	a, err := svc.Get(ctx, "p0")
	if err != nil || a.Config.Name != "PROFIEL 0 (2)" || a.Config.MigratedFrom != "p0" {
		t.Fatalf("p0 %+v %v", a.Config, err)
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag != migratedFlag {
		t.Fatal("flag not set")
	}
}

// R1: a profile whose id another appliance has gets a new id with
// migrated_from set to the old one, and the notice already sent today
// under the old id is not sent again under the new one.
func TestMigrationIDClash(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := day(2027, 6, 10).Add(9 * time.Hour)
	svc := &appliance.Service{Store: st, Loc: ams, Now: func() time.Time { return now }}
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	own, err := svc.Create(ctx, appliance.Config{Name: "Eigen", Type: appliance.TypeOther})
	if err != nil {
		t.Fatal(err)
	}
	old := own.Config.ID
	today := old + "|2027-06-10"
	if err := st.SaveSetting(ctx, notifiedKey, `{"`+today+`":true}`); err != nil {
		t.Fatal(err)
	}
	raw := `{"profiles":[{"id":"` + old + `","name":"Wasmachine","duration_min":60,"energy_kwh":1,"notify":true}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if n, err := MigrateProfiles(ctx, st, quietLog, now); err != nil || n != 1 {
		t.Fatalf("migrated %d: %v", n, err)
	}
	all, err := svc.List(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("%d appliances: %v", len(all), err)
	}
	var moved appliance.Config
	for _, e := range all {
		if e.Config.Name == "Wasmachine" {
			moved = e.Config
		}
	}
	if moved.ID == "" || moved.ID == old || moved.MigratedFrom != old {
		t.Fatalf("migrated %+v, want a new id from %s", moved, old)
	}
	if mine, err := svc.Get(ctx, old); err != nil || mine.Config.Name != "Eigen" || mine.Config.MigratedFrom != "" {
		t.Fatalf("own appliance %+v %v", mine.Config, err)
	}
	sent, err := loadNotified(ctx, st)
	if err != nil || !sent[today] || !sent[moved.ID+"|2027-06-10"] {
		t.Fatalf("notified %v %v", sent, err)
	}
	start := now.Add(time.Hour)
	res := &Result{Profiles: []ProfileAdvice{{Profile: Profile{ID: moved.ID, Name: moved.Name, Notify: true}, Status: StatusOK,
		Days: []DayAdvice{{Day: "2027-06-10", Reason: ReasonOK, Best: &Window{Start: start, End: start.Add(time.Hour)},
			Reference: &Window{Start: now}, ShiftAdvised: true}}}}}
	if n := Notices(res, now, ams, sent); len(n) != 0 {
		t.Fatalf("notice repeated under the new id: %+v", n)
	}
}

// R1: a retry after a failed import, and after an interrupted run whose
// appliances are already stored without the flag, adds each profile once.
func TestMigrationRetryAddsNothingTwice(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2027, 6, 10, 12, 0, 0, 0, time.UTC)
	raw := `{"profiles":[{"id":"a1","name":"Was","duration_min":60,"energy_kwh":1},{"id":"b2","name":"Droog","duration_min":60,"energy_kwh":2}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfiles(ctx, failingImport{st}, quietLog, now); err == nil {
		t.Fatal("failed import reported as done")
	}
	// an earlier run stored a1 but not the flag
	row, err := migrateProfile(ctx, st, Profile{ID: "a1", Name: "Was", DurationMin: 60, EnergyKWh: 1}, nil, "a1", map[string]bool{}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportAppliances(ctx, []store.ApplianceRow{row}, nil); err != nil {
		t.Fatal(err)
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag == migratedFlag {
		t.Fatal("flag set by a partial import")
	}
	if n, err := MigrateProfiles(ctx, st, quietLog, now); err != nil || n != 1 {
		t.Fatalf("retry added %d: %v", n, err)
	}
	rows, err := st.Appliances(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%d appliances after the retry: %v", len(rows), err)
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag != migratedFlag {
		t.Fatal("flag not set")
	}
}

// R1: a meter whose history cannot be read fails the migration (tried
// again at the next start) instead of learning from now.
func TestMigrationFailsOnMeasuredFrom(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveSetting(ctx, settingKey, `{"profiles":[{"id":"a1","name":"Was","device_id":"skt","duration_min":60}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfiles(ctx, brokenHistory{st}, quietLog, time.Now()); err == nil {
		t.Fatal("unreadable history migrated")
	}
	if flag, _ := st.Setting(ctx, migratedKey); flag == migratedFlag {
		t.Fatal("flag set")
	}
	if rows, _ := st.Appliances(ctx); len(rows) != 0 {
		t.Fatalf("%d appliances stored", len(rows))
	}
}

// brokenHistory fails to read a meter's history.
type brokenHistory struct{ *store.Store }

func (brokenHistory) MeasuredFrom(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, fmt.Errorf("disk error")
}

// R1: the user checks a migrated appliance by dismissing what was kept,
// or by saving it; either clears the state (a new revision, OnChange), and
// migrated_from stays. A client cannot set either.
func TestMigrationStateIsCleared(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	raw := `{"profiles":[{"id":"a1","name":"A","duration_min":60,"energy_kwh":1,"from":"10:00","until":"10:00"},
 {"id":"b2","name":"B","duration_min":60,"energy_kwh":1,"from":"10:00","until":"10:00"}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfiles(ctx, st, quietLog, time.Now()); err != nil {
		t.Fatal(err)
	}
	var changes []string
	svc := &appliance.Service{Store: st, Loc: ams, Now: time.Now,
		OnChange: func(id string, rev int64) { changes = append(changes, fmt.Sprintf("%s %d", id, rev)) }}
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.Learn(ctx, "a1", appliance.ActionDismissMigration, false); err != nil {
		t.Fatal(err)
	}
	a, err := svc.Get(ctx, "a1")
	if err != nil || a.Config.Migration != nil || a.Revision != 2 || a.Config.MigratedFrom != "a1" || !slices.Contains(changes, "a1 2") {
		t.Fatalf("dismissed %+v rev %d changes %v %v", a.Config, a.Revision, changes, err)
	}
	b, err := svc.Get(ctx, "b2")
	if err != nil || b.Config.Migration == nil {
		t.Fatalf("b2 %+v %v", b.Config, err)
	}
	c := b.Config
	c.MigratedFrom = "spoofed"
	if b, err = svc.Update(ctx, "b2", b.Revision, c); err != nil {
		t.Fatal(err)
	}
	if b.Config.Migration != nil || b.Config.MigratedFrom != "b2" {
		t.Fatalf("saved %+v", b.Config)
	}
	stored, err := svc.Get(ctx, "b2")
	if err != nil || stored.Config.Migration != nil || stored.Config.MigratedFrom != "b2" {
		t.Fatalf("stored %+v %v", stored.Config, err)
	}
	made, err := svc.Create(ctx, appliance.Config{Name: "C", Type: appliance.TypeOther, MigratedFrom: "x",
		Migration: &appliance.MigrationState{Kept: []appliance.KeptValue{{Field: "from", Value: json.RawMessage(`"1"`), Reason: "X."}}}})
	if err != nil || made.Config.MigratedFrom != "" || made.Config.Migration != nil {
		t.Fatalf("created %+v %v", made.Config, err)
	}
}

// SF3: the reason shifting is off stays after the dismissal and goes only
// when the user turns shifting on; a client cannot set it.
func TestShiftOffReasonStaysUntilShiftingIsOn(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	raw := `{"profiles":[{"id":"a1","name":"A","duration_min":60,"energy_kwh":1,"from":"10:00","until":"10:00"}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfiles(ctx, st, quietLog, time.Now()); err != nil {
		t.Fatal(err)
	}
	svc := &appliance.Service{Store: st, Loc: ams, Now: time.Now}
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.Learn(ctx, "a1", appliance.ActionDismissMigration, false); err != nil {
		t.Fatal(err)
	}
	a, err := svc.Get(ctx, "a1")
	if err != nil || a.Config.ShiftOffReason != appliance.ShiftOffMigration || a.Config.Flex.Shiftable {
		t.Fatalf("after dismissal %+v %v", a.Config, err)
	}
	c := a.Config
	c.Name = "A2" // a save with shifting still off keeps the reason
	if a, err = svc.Update(ctx, "a1", a.Revision, c); err != nil || a.Config.ShiftOffReason != appliance.ShiftOffMigration {
		t.Fatalf("saved with shifting off %+v %v", a.Config, err)
	}
	c = a.Config
	c.Flex.Shiftable = true
	if a, err = svc.Update(ctx, "a1", a.Revision, c); err != nil || a.Config.ShiftOffReason != "" {
		t.Fatalf("shifting on %+v %v", a.Config, err)
	}
	made, err := svc.Create(ctx, appliance.Config{Name: "B", Type: appliance.TypeOther, ShiftOffReason: appliance.ShiftOffMigration})
	if err != nil || made.Config.ShiftOffReason != "" {
		t.Fatalf("created %+v %v", made.Config, err)
	}
}
