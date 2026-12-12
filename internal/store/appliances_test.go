package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func applianceStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return st, path
}

func applianceRow(id, name string, at time.Time) ApplianceRow {
	return ApplianceRow{ID: id, Name: name, Type: "washer", Learning: "on", Config: "{}", LearnFrom: at, Revision: 1, CreatedAt: at, UpdatedAt: at,
		Sources: []ApplianceSource{{DeviceID: "skt", From: at}}}
}

// Reopening runs no migration twice; the appliance tables survive it.
func TestApplianceMigrationsAreIdempotent(t *testing.T) {
	ctx := context.Background()
	st, path := applianceStore(t)
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	if err := st.CreateAppliance(ctx, applianceRow("a", "Wasmachine", at), &at, 1); err != nil {
		t.Fatal(err)
	}
	var v1 int
	if err := st.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v1); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	var v2 int
	if err := st2.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v2); err != nil {
		t.Fatal(err)
	}
	if v1 != v2 || v1 != len(migrations) {
		t.Fatalf("versions %d / %d, want %d", v1, v2, len(migrations))
	}
	if _, err := st2.Appliance(ctx, "a"); err != nil {
		t.Fatal(err)
	}
}

// Names are unique without case; deleting an appliance takes its sources,
// events, coverage, profile and feedback along.
func TestApplianceNamesAndCascade(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	if err := st.CreateAppliance(ctx, applianceRow("a", "Wasmachine", at), &at, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAppliance(ctx, applianceRow("b", "WASMACHINE", at), nil, 0); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("same name: %v", err)
	}
	kwh := 0.8
	if _, err := st.PublishAnalysis(ctx, Publication{ApplianceID: "a", Revision: 0, Epoch: 0, DirtySeq: 1,
		Upsert:   []ApplianceEvent{{ID: "e1", ApplianceID: "a", Origin: "measured", Start: at.Add(time.Hour), End: at.Add(2 * time.Hour), KWh: &kwh, UserState: "none"}},
		Coverage: []ApplianceCoverage{{Day: "2027-05-03"}}, AnalysedTo: at.Add(24 * time.Hour), Profile: "{}", AnalysedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAdviceFeedback(ctx, AdviceFeedback{ApplianceID: "a", Day: "2027-05-03", Verdict: "useful", At: at}, "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAppliance(ctx, "a", 1); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"appliance_sources", "appliance_events", "appliance_coverage", "appliance_profiles", "advice_feedback"} {
		var n int
		if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
	}
}

// A publication from before a reset (another epoch) or a change of the
// profile row is refused; a dirty mark stored after the analysis started
// is kept.
func TestPublishAnalysisCAS(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	if err := st.CreateAppliance(ctx, applianceRow("a", "Wasmachine", at), &at, 1); err != nil {
		t.Fatal(err)
	}
	row, err := st.ApplianceProfileRow(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	later := at.Add(48 * time.Hour)
	if err := st.MarkApplianceDirty(ctx, "a", later, 2); err != nil {
		t.Fatal(err)
	}
	rev, err := st.PublishAnalysis(ctx, Publication{ApplianceID: "a", Revision: row.Revision, Epoch: row.Epoch, DirtySeq: 1,
		AnalysedTo: at.Add(24 * time.Hour), Profile: "{}", AnalysedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	after, err := st.ApplianceProfileRow(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if after.DirtyFrom == nil || after.Revision != rev {
		t.Fatalf("dirty mark of seq 2 lost: %+v", after)
	}
	if _, err := st.PublishAnalysis(ctx, Publication{ApplianceID: "a", Revision: row.Revision, Epoch: row.Epoch, DirtySeq: 2,
		AnalysedTo: at.Add(24 * time.Hour), Profile: "{}", AnalysedAt: at}); !errors.Is(err, ErrStale) {
		t.Fatalf("publication of an old revision: %v", err)
	}
}

// migratedRow is an imported appliance migrated from the record from.
func migratedRow(id, name, from string, at time.Time) ApplianceRow {
	r := applianceRow(id, name, at)
	r.Config = `{"migrated_from":"` + from + `"}`
	return r
}

// R1: an import is one transaction. A row already imported (same id, same
// migrated_from) is skipped; an id another appliance has fails the whole
// import, so no row and no setting (the migration flag) is written.
func TestImportAppliancesAllOrNothing(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	flag := map[string]string{"flag": "1"}
	if err := st.CreateAppliance(ctx, applianceRow("own", "Eigen", at), nil, 0); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ImportAppliances(ctx, []ApplianceRow{migratedRow("a", "A", "a", at)}, nil); err != nil || n != 1 {
		t.Fatalf("first import %d: %v", n, err)
	}
	// a retry: a again (skipped) and b
	rows := []ApplianceRow{migratedRow("a", "A", "a", at), migratedRow("b", "B", "b", at)}
	clash := append(rows, migratedRow("own", "C", "own", at))
	if _, err := st.ImportAppliances(ctx, clash, flag); err == nil {
		t.Fatal("an id of another appliance was imported over")
	}
	if v, _ := st.Setting(ctx, "flag"); v != "" {
		t.Fatal("settings written by a failed import")
	}
	if _, err := st.Appliance(ctx, "b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("b of the failed import stored: %v", err)
	}
	unmarked := applianceRow("c", "C", at)
	if _, err := st.ImportAppliances(ctx, []ApplianceRow{unmarked}, flag); err == nil {
		t.Fatal("a row without migrated_from was imported")
	}
	if n, err := st.ImportAppliances(ctx, rows, flag); err != nil || n != 1 {
		t.Fatalf("retry added %d: %v", n, err)
	}
	if v, _ := st.Setting(ctx, "flag"); v != "1" {
		t.Fatal("flag not written")
	}
	all, err := st.Appliances(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("%d appliances: %v", len(all), err)
	}
}

// epochs reads the learning generation of an appliance and the epoch of
// its profile row.
func epochs(t *testing.T, st *Store, id string) (learn, profile int64) {
	t.Helper()
	s, err := st.ApplianceState(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s.Row.LearnEpoch, s.Profile.Epoch
}

// R4: every write that starts learning over moves the appliance's learning
// generation together with its profile row's epoch; a change of the moments
// moves only the epoch (a running analysis is stale, the profile stays of
// the current generation); a change of the configuration that keeps
// learning moves neither.
func TestLearnEpochMovesWithTheProfileEpoch(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	row := applianceRow("a", "Wasmachine", at)
	if err := st.CreateAppliance(ctx, row, &at, 1); err != nil {
		t.Fatal(err)
	}
	if l, p := epochs(t, st, "a"); l != 0 || p != 0 {
		t.Fatalf("new appliance: learn epoch %d, profile epoch %d", l, p)
	}
	wantLearn, wantProfile := int64(0), int64(0)
	steps := []struct {
		name         string
		learn, epoch bool
		write        func(rev int64) error
	}{
		{"configuration only", false, false, func(rev int64) error {
			r := row
			r.Revision = rev + 1
			return st.UpdateAppliance(ctx, ApplianceUpdate{Row: r, Base: rev})
		}},
		{"source or type change", true, true, func(rev int64) error {
			r := row
			r.Revision, r.Type = rev+1, "dryer"
			return st.UpdateAppliance(ctx, ApplianceUpdate{Row: r, Base: rev, Relearn: true, DirtyFrom: at, DirtySeq: 2})
		}},
		{"re-analysis", true, true, func(int64) error { return st.Reanalyse(ctx, "a", at, 3) }},
		{"moments of the user", false, true, func(int64) error { return st.SaveUserEvents(ctx, "a", nil, nil, at, 4) }},
		{"reset", true, true, func(rev int64) error {
			r := row
			r.Revision = rev + 1
			_, err := st.ResetLearning(ctx, r, rev, false)
			return err
		}},
	}
	for _, s := range steps {
		cur, err := st.Appliance(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.write(cur.Revision); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if s.learn {
			wantLearn++
		}
		if s.epoch {
			wantProfile++
		}
		if l, p := epochs(t, st, "a"); l != wantLearn || p != wantProfile {
			t.Fatalf("after %s: learn epoch %d, profile epoch %d, want %d, %d", s.name, l, p, wantLearn, wantProfile)
		}
	}
}

// writerWait is how long the state read test lets a concurrent write try
// to commit between the two reads.
const writerWait = 300 * time.Millisecond

// R4: the appliances and their profile rows are read in one transaction: a
// write that starts learning over, attempted between the two reads, is not
// seen half (the new profile epoch next to the old learning generation).
func TestApplianceStatesIsOneRead(t *testing.T) {
	ctx := context.Background()
	st, _ := applianceStore(t)
	defer st.Close()
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	if err := st.CreateAppliance(ctx, applianceRow("a", "Wasmachine", at), &at, 1); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	betweenStateReads = func() {
		betweenStateReads = nil
		go func() { done <- st.Reanalyse(ctx, "a", at, 2) }()
		select {
		case err := <-done:
			done <- err // the write committed in between
		case <-time.After(writerWait):
		}
	}
	t.Cleanup(func() { betweenStateReads = nil })
	states, err := st.ApplianceStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// both counters start at 0 and the re-analysis moves both
	if len(states) != 1 || states[0].Row.LearnEpoch != states[0].Profile.Epoch {
		t.Fatalf("mixed read: %+v", states)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if l, p := epochs(t, st, "a"); l != 1 || p != 1 {
		t.Fatalf("after the write: learn epoch %d, profile epoch %d", l, p)
	}
	if _, err := st.ApplianceState(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown appliance: %v", err)
	}
}

// R4: the migration that adds the learning generation makes a profile
// published before (without learn_epoch, read as 0) current only when it
// was published on the profile row's current epoch.
func TestLearnEpochMigration(t *testing.T) {
	ctx := context.Background()
	all := migrations
	t.Cleanup(func() { migrations = all })
	path := filepath.Join(t.TempDir(), "hwlocal.db")
	const learnEpochMigration = 32 // its user_version
	migrations = all[:learnEpochMigration-1]
	old, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2027, 5, 3, 0, 0, 0, 0, time.UTC)
	const epoch = 3
	for _, c := range []struct{ id, profile string }{
		{"current", `{"epoch":3}`}, {"stale", `{"epoch":2}`}, {"none", ""},
	} {
		if err := old.CreateAppliance(ctx, applianceRow(c.id, c.id, at), &at, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := old.db.ExecContext(ctx, `UPDATE appliance_profiles SET epoch = ?, profile = ? WHERE appliance_id = ?`,
			epoch, c.profile, c.id); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	migrations = all
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for id, want := range map[string]int64{"current": 0, "stale": 1, "none": 0} {
		if l, p := epochs(t, st, id); l != want || p != epoch {
			t.Fatalf("migrated %s: learn epoch %d, profile epoch %d, want %d, %d", id, l, p, want, epoch)
		}
	}
}
