package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrStale means a write was based on a revision (or learning epoch) that
// is no longer the stored one: someone else changed it in between.
var ErrStale = errors.New("store: stale revision")

// ErrNameTaken means another appliance has the same name.
var ErrNameTaken = errors.New("store: name taken")

// ApplianceSource is a period [From, To) in which a meter measured an
// appliance; To is nil while it still does.
type ApplianceSource struct {
	DeviceID string
	Shared   bool
	From     time.Time
	To       *time.Time
}

// ApplianceRow is a stored appliance. Config is the user's configuration as
// JSON (see package appliance); Name, Type and Learning are kept in columns
// as well. LearnEpoch is the learning generation: it moves when learning
// starts over (newGeneration); the writes of a row ignore it.
type ApplianceRow struct {
	ID         string
	Name       string
	Type       string
	Learning   string
	Config     string
	LearnFrom  time.Time
	Revision   int64
	LearnEpoch int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Sources    []ApplianceSource
}

// ApplianceEvent is a stored observation of use (see appliance.Event).
type ApplianceEvent struct {
	ID          string
	ApplianceID string
	Origin      string
	Start, End  time.Time
	KWh         *float64
	Shape       []float64
	DeviceID    string
	Quality     string
	UserState   string
	UserStart   *time.Time
	UserEnd     *time.Time
	UserKWh     *float64
	MergedInto  string
	Orphan      bool
	CreatedAt   time.Time
	// Mode is the mode of an activity moment (heat, cool, other); "" for
	// any other event.
	Mode string
}

// ApplianceCoverage is what one local day of an appliance was measured.
// Metered is the minutes per hour its own meter measured completely; nil
// when that is Measured (a meter's coverage, and every row stored before
// the column existed).
type ApplianceCoverage struct {
	Day      string
	Measured [24]int
	Active   [24]int
	Metered  *[24]int
	KWh      float64
	Dropped  int
}

// ApplianceProfile is the published profile of an appliance with its
// learning state.
type ApplianceProfile struct {
	ApplianceID string
	Revision    int64
	Epoch       int64
	DirtyFrom   *time.Time
	DirtySeq    int64
	AnalysedTo  time.Time
	Profile     string // JSON; "" before the first analysis
	AnalysedAt  *time.Time
}

// execer is what the write helpers need: the database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func unixPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Unix()
}

func timePtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

func floatPtr(v sql.NullFloat64) *float64 { return ptr(v) }

// nameTaken turns a unique violation of the name into ErrNameTaken.
func nameTaken(err error) error {
	if err != nil && strings.Contains(err.Error(), "appliances.name") {
		return ErrNameTaken
	}
	return err
}

// ApplianceState is an appliance with its profile row as one read saw
// them: the configuration and the published profile always belong together.
type ApplianceState struct {
	Row     ApplianceRow
	Profile ApplianceProfile
}

// betweenStateReads is called between the appliance and the profile reads
// of applianceStates (tests).
var betweenStateReads func()

// ApplianceStates returns every appliance with its sources and profile
// row, ordered by creation, read in one transaction.
func (s *Store) ApplianceStates(ctx context.Context) ([]ApplianceState, error) {
	return s.applianceStates(ctx, "")
}

// ApplianceState returns one appliance with its sources and profile row,
// read in one transaction; ErrNotFound when it does not exist.
func (s *Store) ApplianceState(ctx context.Context, id string) (ApplianceState, error) {
	states, err := s.applianceStates(ctx, id)
	if err != nil {
		return ApplianceState{}, err
	}
	if len(states) == 0 {
		return ApplianceState{}, ErrNotFound
	}
	return states[0], nil
}

// applianceStates reads the appliances (all with id "") and their profile
// rows in one read transaction, which holds the single connection: no
// write commits between the two reads.
func (s *Store) applianceStates(ctx context.Context, id string) ([]ApplianceState, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := appliances(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if betweenStateReads != nil {
		betweenStateReads()
	}
	profiles, err := applianceProfiles(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]ApplianceProfile, len(profiles))
	for _, p := range profiles {
		byID[p.ApplianceID] = p
	}
	out := make([]ApplianceState, 0, len(rows))
	for _, r := range rows {
		out = append(out, ApplianceState{Row: r, Profile: byID[r.ID]})
	}
	return out, nil
}

// Appliances returns every appliance with its sources, ordered by creation.
func (s *Store) Appliances(ctx context.Context) ([]ApplianceRow, error) {
	return appliances(ctx, s.db, "")
}

// Appliance returns one appliance; ErrNotFound when it does not exist.
func (s *Store) Appliance(ctx context.Context, id string) (ApplianceRow, error) {
	rows, err := appliances(ctx, s.db, id)
	if err != nil {
		return ApplianceRow{}, err
	}
	if len(rows) == 0 {
		return ApplianceRow{}, ErrNotFound
	}
	return rows[0], nil
}

func appliances(ctx context.Context, db execer, id string) ([]ApplianceRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name, type, learning, config, learn_from, revision, learn_epoch, created_at, updated_at
		FROM appliances WHERE ? = '' OR id = ? ORDER BY created_at, id`, id, id)
	if err != nil {
		return nil, err
	}
	var out []ApplianceRow
	idx := map[string]int{}
	for rows.Next() {
		var a ApplianceRow
		var learn, created, updated int64
		if err := rows.Scan(&a.ID, &a.Name, &a.Type, &a.Learning, &a.Config, &learn, &a.Revision, &a.LearnEpoch, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		a.LearnFrom, a.CreatedAt, a.UpdatedAt = time.Unix(learn, 0).UTC(), time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		idx[a.ID] = len(out)
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	src, err := db.QueryContext(ctx, `SELECT appliance_id, device_id, shared, from_s, to_s FROM appliance_sources
		WHERE ? = '' OR appliance_id = ? ORDER BY appliance_id, from_s`, id, id)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	for src.Next() {
		var aid string
		var sc ApplianceSource
		var from int64
		var to sql.NullInt64
		if err := src.Scan(&aid, &sc.DeviceID, &sc.Shared, &from, &to); err != nil {
			return nil, err
		}
		sc.From, sc.To = time.Unix(from, 0).UTC(), timePtr(to)
		if i, ok := idx[aid]; ok {
			out[i].Sources = append(out[i].Sources, sc)
		}
	}
	return out, src.Err()
}

func insertAppliance(ctx context.Context, tx execer, a ApplianceRow) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO appliances (id, name, type, learning, config, learn_from, revision, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.ID, a.Name, a.Type, a.Learning, a.Config, a.LearnFrom.Unix(), a.Revision,
		a.CreatedAt.UnixMilli(), a.UpdatedAt.UnixMilli())
	if err != nil {
		return nameTaken(err)
	}
	if err := saveSources(ctx, tx, a.ID, a.Sources); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO appliance_profiles (appliance_id, analysed_to) VALUES (?, ?)`, a.ID, a.LearnFrom.Unix())
	return err
}

func saveSources(ctx context.Context, tx execer, id string, sources []ApplianceSource) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM appliance_sources WHERE appliance_id = ?`, id); err != nil {
		return err
	}
	for _, sc := range sources {
		if _, err := tx.ExecContext(ctx, `INSERT INTO appliance_sources (appliance_id, device_id, shared, from_s, to_s) VALUES (?, ?, ?, ?, ?)`,
			id, sc.DeviceID, sc.Shared, sc.From.Unix(), unixPtr(sc.To)); err != nil {
			return err
		}
	}
	return nil
}

// CreateAppliance stores a new appliance with its sources and an empty
// profile whose learning starts dirty from dirtyFrom (nil: nothing to do).
func (s *Store) CreateAppliance(ctx context.Context, a ApplianceRow, dirtyFrom *time.Time, dirtySeq int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertAppliance(ctx, tx, a); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE appliance_profiles SET dirty_from = ?, dirty_seq = ? WHERE appliance_id = ?`,
		unixPtr(dirtyFrom), dirtySeq, a.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// ApplianceUpdate is a change of an appliance's configuration. Sources
// replaces the stored periods. Relearn starts a new learning generation (a running
// analysis can no longer publish) and marks the profile dirty from
// DirtyFrom; LearnFrom moves where learning starts.
type ApplianceUpdate struct {
	Row       ApplianceRow
	Base      int64 // the revision the change was made on
	Relearn   bool
	DirtyFrom time.Time
	DirtySeq  int64
}

// UpdateAppliance stores a changed configuration in one transaction, only
// when the stored revision is still Base (ErrStale otherwise). Row.Revision
// is written as given.
func (s *Store) UpdateAppliance(ctx context.Context, u ApplianceUpdate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	a := u.Row
	res, err := tx.ExecContext(ctx, `UPDATE appliances SET name = ?, type = ?, learning = ?, config = ?, learn_from = ?, revision = ?, updated_at = ?
		WHERE id = ? AND revision = ?`, a.Name, a.Type, a.Learning, a.Config, a.LearnFrom.Unix(), a.Revision, a.UpdatedAt.UnixMilli(), a.ID, u.Base)
	if err != nil {
		return nameTaken(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return staleOrMissing(ctx, tx, a.ID)
	}
	if err := saveSources(ctx, tx, a.ID, a.Sources); err != nil {
		return err
	}
	if u.Relearn {
		if err := relearn(ctx, tx, a.ID, u.DirtyFrom, u.DirtySeq, true); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// relearn bumps the epoch and lowers the dirty range to from; with
// generation it also starts a new learning generation.
func relearn(ctx context.Context, tx execer, id string, from time.Time, seq int64, generation bool) error {
	bump := bumpEpoch
	if generation {
		bump = newGeneration
	}
	if err := bump(ctx, tx, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE appliance_profiles SET dirty_from = min(coalesce(dirty_from, ?), ?),
		dirty_seq = max(dirty_seq, ?) WHERE appliance_id = ?`, from.Unix(), from.Unix(), seq, id)
	return err
}

// bumpEpoch bumps the profile row's epoch: an analysis that started before
// can no longer publish (a change of the moments, or a new generation).
func bumpEpoch(ctx context.Context, tx execer, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE appliance_profiles SET epoch = epoch + 1 WHERE appliance_id = ?`, id)
	return err
}

// newGeneration starts a new learning generation of an appliance, in the
// caller's transaction: the profile row's epoch moves (bumpEpoch) and so
// does the appliance's learn_epoch, so a reader no longer uses the profile
// learned before.
func newGeneration(ctx context.Context, tx execer, id string) error {
	if err := bumpEpoch(ctx, tx, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE appliances SET learn_epoch = learn_epoch + 1 WHERE id = ?`, id)
	return err
}

func staleOrMissing(ctx context.Context, tx execer, id string) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM appliances WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return ErrStale
}

// DeleteAppliance removes an appliance with its sources, events, coverage,
// profile and feedback, when its revision is still base.
func (s *Store) DeleteAppliance(ctx context.Context, id string, base int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM appliances WHERE id = ? AND revision = ?`, id, base)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return staleOrMissing(ctx, tx, id)
	}
	return tx.Commit()
}

// migratedFromSQL reads the migration marker (appliance.Config's
// migrated_from) of a stored configuration.
const migratedFromSQL = `coalesce(json_extract(config, '$.migrated_from'), '')`

// migratedFrom is the migration marker of a configuration JSON.
func migratedFrom(config string) (string, error) {
	var c struct {
		From string `json:"migrated_from"`
	}
	err := json.Unmarshal([]byte(config), &c)
	return c.From, err
}

// ImportAppliances stores migrated appliances (each with an empty profile,
// dirty from its learn_from) and the settings, in one transaction. Every row
// carries the id of its source record as its config's migrated_from. A row
// whose id exists is skipped when the stored appliance has the same marker
// (a repeated import adds nothing); any other existing id is an error. The
// settings are written only when every marker of rows then has an
// appliance; otherwise nothing is written and the error says which is
// missing. It returns how many appliances were added.
func (s *Store) ImportAppliances(ctx context.Context, rows []ApplianceRow, settings map[string]string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	var want []string
	for _, a := range rows {
		from, err := migratedFrom(a.Config)
		if err != nil {
			return 0, err
		}
		if from == "" {
			return 0, fmt.Errorf("store: imported appliance %s has no migrated_from", a.ID)
		}
		want = append(want, from)
		var stored string
		err = tx.QueryRowContext(ctx, `SELECT `+migratedFromSQL+` FROM appliances WHERE id = ?`, a.ID).Scan(&stored)
		switch {
		case err == nil && stored == from:
			continue // imported before
		case err == nil:
			return 0, fmt.Errorf("store: appliance id %s is taken by another appliance", a.ID)
		case !errors.Is(err, sql.ErrNoRows):
			return 0, err
		}
		if err := insertAppliance(ctx, tx, a); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE appliance_profiles SET dirty_from = ? WHERE appliance_id = ?`, a.LearnFrom.Unix(), a.ID); err != nil {
			return 0, err
		}
		added++
	}
	for _, from := range want {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM appliances WHERE `+migratedFromSQL+` = ?`, from).Scan(&n); err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, fmt.Errorf("store: no appliance migrated from %s", from)
		}
	}
	for k, v := range settings {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return 0, err
		}
	}
	return added, tx.Commit()
}

// ApplianceProfileRow returns the profile row of one appliance.
func (s *Store) ApplianceProfileRow(ctx context.Context, id string) (ApplianceProfile, error) {
	ps, err := applianceProfiles(ctx, s.db, id)
	if err != nil {
		return ApplianceProfile{}, err
	}
	if len(ps) == 0 {
		return ApplianceProfile{}, ErrNotFound
	}
	return ps[0], nil
}

func applianceProfiles(ctx context.Context, db execer, id string) ([]ApplianceProfile, error) {
	rows, err := db.QueryContext(ctx, `SELECT appliance_id, revision, epoch, dirty_from, dirty_seq, analysed_to, profile, analysed_at
		FROM appliance_profiles WHERE ? = '' OR appliance_id = ?`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ApplianceProfile
	for rows.Next() {
		var p ApplianceProfile
		var dirty, at sql.NullInt64
		var to int64
		if err := rows.Scan(&p.ApplianceID, &p.Revision, &p.Epoch, &dirty, &p.DirtySeq, &to, &p.Profile, &at); err != nil {
			return nil, err
		}
		p.DirtyFrom, p.AnalysedTo, p.AnalysedAt = timePtr(dirty), time.Unix(to, 0).UTC(), timePtr(at)
		out = append(out, p)
	}
	return out, rows.Err()
}

// MarkApplianceDirty lowers the stored dirty range of an appliance to from
// and records the dirty sequence number seq (never lowering it).
func (s *Store) MarkApplianceDirty(ctx context.Context, id string, from time.Time, seq int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE appliance_profiles SET dirty_from = min(coalesce(dirty_from, ?), ?),
		dirty_seq = max(dirty_seq, ?) WHERE appliance_id = ?`, from.Unix(), from.Unix(), seq, id)
	return err
}

// Reanalyse marks an appliance to be analysed again from from in a new
// learning generation: the epoch is bumped, so an analysis that runs
// meanwhile cannot publish.
func (s *Store) Reanalyse(ctx context.Context, id string, from time.Time, seq int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := relearn(ctx, tx, id, from, seq, true); err != nil {
		return err
	}
	return tx.Commit()
}

// ResetLearning wipes what was learned of an appliance in one transaction:
// its measured and activity events, coverage and profile (published empty, revision + 1),
// and starts a new learning generation. Learning starts again at row.LearnFrom. With
// dropRegistrations the registered events go as well. row is the changed
// configuration (revision base + 1).
func (s *Store) ResetLearning(ctx context.Context, row ApplianceRow, base int64, dropRegistrations bool) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE appliances SET config = ?, learn_from = ?, revision = ?, updated_at = ? WHERE id = ? AND revision = ?`,
		row.Config, row.LearnFrom.Unix(), row.Revision, row.UpdatedAt.UnixMilli(), row.ID, base)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, staleOrMissing(ctx, tx, row.ID)
	}
	del := `DELETE FROM appliance_events WHERE appliance_id = ? AND origin <> 'registered'`
	if dropRegistrations {
		del = `DELETE FROM appliance_events WHERE appliance_id = ?`
	}
	if _, err := tx.ExecContext(ctx, del, row.ID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM appliance_coverage WHERE appliance_id = ?`, row.ID); err != nil {
		return 0, err
	}
	if err := newGeneration(ctx, tx, row.ID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE appliance_profiles SET revision = revision + 1, dirty_from = NULL,
		analysed_to = ?, profile = '', analysed_at = NULL WHERE appliance_id = ?`, row.LearnFrom.Unix(), row.ID); err != nil {
		return 0, err
	}
	var rev int64
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM appliance_profiles WHERE appliance_id = ?`, row.ID).Scan(&rev); err != nil {
		return 0, err
	}
	return rev, tx.Commit()
}

const eventColumns = `id, appliance_id, origin, start, end_s, kwh, shape, device_id, quality, user_state, user_start, user_end, user_kwh,
	merged_into, orphan, created_at, mode`

func scanEvents(rows *sql.Rows) ([]ApplianceEvent, error) {
	defer rows.Close()
	var out []ApplianceEvent
	for rows.Next() {
		var e ApplianceEvent
		var start, end, created int64
		var kwh, ukwh sql.NullFloat64
		var shape, device, merged sql.NullString
		var ustart, uend sql.NullInt64
		if err := rows.Scan(&e.ID, &e.ApplianceID, &e.Origin, &start, &end, &kwh, &shape, &device, &e.Quality, &e.UserState,
			&ustart, &uend, &ukwh, &merged, &e.Orphan, &created, &e.Mode); err != nil {
			return nil, err
		}
		e.Start, e.End, e.CreatedAt = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC(), time.UnixMilli(created).UTC()
		e.KWh, e.UserKWh = floatPtr(kwh), floatPtr(ukwh)
		e.UserStart, e.UserEnd = timePtr(ustart), timePtr(uend)
		e.DeviceID, e.MergedInto = device.String, merged.String
		if shape.Valid && shape.String != "" {
			if err := json.Unmarshal([]byte(shape.String), &e.Shape); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ApplianceEvents returns the events of an appliance that start in [from,
// to), oldest first.
func (s *Store) ApplianceEvents(ctx context.Context, id string, from, to time.Time) ([]ApplianceEvent, error) {
	return applianceEvents(ctx, s.db, id, from, to)
}

func applianceEvents(ctx context.Context, db execer, id string, from, to time.Time) ([]ApplianceEvent, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+eventColumns+` FROM appliance_events
		WHERE appliance_id = ? AND start >= ? AND start < ? ORDER BY start, id`, id, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// ApplianceEventsOverlapping returns the events of an appliance whose
// interval overlaps [from, to) (origin "" for any), oldest first. A cycle
// lasts at most a day, so the index on start bounds the scan.
func (s *Store) ApplianceEventsOverlapping(ctx context.Context, id, origin string, from, to time.Time, maxLen time.Duration) ([]ApplianceEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM appliance_events
		WHERE appliance_id = ? AND (? = '' OR origin = ?) AND start >= ? AND start < ? AND end_s > ? ORDER BY start, id`,
		id, origin, origin, from.Add(-maxLen).Unix(), to.Unix(), from.Unix())
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// ApplianceEvent returns one event of an appliance.
func (s *Store) ApplianceEvent(ctx context.Context, id, eventID string) (ApplianceEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM appliance_events WHERE appliance_id = ? AND id = ?`, id, eventID)
	if err != nil {
		return ApplianceEvent{}, err
	}
	evs, err := scanEvents(rows)
	if err != nil {
		return ApplianceEvent{}, err
	}
	if len(evs) == 0 {
		return ApplianceEvent{}, ErrNotFound
	}
	return evs[0], nil
}

// EventCursor is the position of an event in the newest-first order of
// ApplianceEventsPage: its start and id. It stays valid when that event is
// removed meanwhile.
type EventCursor struct {
	Start time.Time
	ID    string
}

// ApplianceEventsPage returns up to limit events of an appliance, newest
// first, after the cursor (nil: from the newest), and whether there are
// more.
func (s *Store) ApplianceEventsPage(ctx context.Context, id string, after *EventCursor, limit int) ([]ApplianceEvent, bool, error) {
	var rows *sql.Rows
	var err error
	if after == nil {
		rows, err = s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM appliance_events WHERE appliance_id = ?
			ORDER BY start DESC, id DESC LIMIT ?`, id, limit+1)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM appliance_events WHERE appliance_id = ?
			AND (start < ? OR (start = ? AND id < ?))
			ORDER BY start DESC, id DESC LIMIT ?`, id, after.Start.Unix(), after.Start.Unix(), after.ID, limit+1)
	}
	if err != nil {
		return nil, false, err
	}
	evs, err := scanEvents(rows)
	if err != nil {
		return nil, false, err
	}
	more := len(evs) > limit
	if more {
		evs = evs[:limit]
	}
	return evs, more, nil
}

// CountApplianceEvents counts the events of an origin that start in [from, to).
func (s *Store) CountApplianceEvents(ctx context.Context, id, origin string, from, to time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM appliance_events WHERE appliance_id = ? AND origin = ? AND start >= ? AND start < ?`,
		id, origin, from.Unix(), to.Unix()).Scan(&n)
	return n, err
}

func upsertEvents(ctx context.Context, tx execer, evs []ApplianceEvent, remove []string) error {
	for _, id := range remove {
		if _, err := tx.ExecContext(ctx, `DELETE FROM appliance_events WHERE id = ?`, id); err != nil {
			return err
		}
	}
	for _, e := range evs {
		var shape any
		if len(e.Shape) > 0 {
			raw, err := json.Marshal(e.Shape)
			if err != nil {
				return err
			}
			shape = string(raw)
		}
		var device, merged any
		if e.DeviceID != "" {
			device = e.DeviceID
		}
		if e.MergedInto != "" {
			merged = e.MergedInto
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO appliance_events (`+eventColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET start = excluded.start, end_s = excluded.end_s, kwh = excluded.kwh, shape = excluded.shape,
				device_id = excluded.device_id, quality = excluded.quality, user_state = excluded.user_state,
				user_start = excluded.user_start, user_end = excluded.user_end, user_kwh = excluded.user_kwh,
				merged_into = excluded.merged_into, orphan = excluded.orphan, mode = excluded.mode`,
			e.ID, e.ApplianceID, e.Origin, e.Start.Unix(), e.End.Unix(), e.KWh, shape, device, e.Quality, e.UserState,
			unixPtr(e.UserStart), unixPtr(e.UserEnd), e.UserKWh, merged, e.Orphan, e.CreatedAt.UnixMilli(), e.Mode); err != nil {
			return err
		}
	}
	return nil
}

// SaveUserEvents stores the user's change of an appliance's events (a
// registration, a judgement, a split or merge) in one transaction, bumps
// the profile epoch (an analysis that read the events before cannot
// publish over the change; the learning generation stays) and marks the
// profile dirty from dirtyFrom.
func (s *Store) SaveUserEvents(ctx context.Context, id string, upsert []ApplianceEvent, remove []string, dirtyFrom time.Time, seq int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertEvents(ctx, tx, upsert, remove); err != nil {
		return err
	}
	if err := relearn(ctx, tx, id, dirtyFrom, seq, false); err != nil {
		return err
	}
	return tx.Commit()
}

// ApplianceCoverage returns the coverage of an appliance's days in
// [from, to] (YYYY-MM-DD, both included), oldest first.
func (s *Store) ApplianceCoverage(ctx context.Context, id, from, to string) ([]ApplianceCoverage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT day, measured, active, metered, kwh, dropped FROM appliance_coverage
		WHERE appliance_id = ? AND day >= ? AND day <= ? ORDER BY day`, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ApplianceCoverage
	for rows.Next() {
		var c ApplianceCoverage
		var measured, active, metered string
		if err := rows.Scan(&c.Day, &measured, &active, &metered, &c.KWh, &c.Dropped); err != nil {
			return nil, err
		}
		if metered != "" {
			c.Metered = new([24]int)
			if err := json.Unmarshal([]byte(metered), c.Metered); err != nil {
				return nil, err
			}
		}
		if err := json.Unmarshal([]byte(measured), &c.Measured); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(active), &c.Active); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Publication is the result of one analysis of an appliance: the measured
// events to store and remove, the coverage of the days it analysed and the
// new profile, made on the profile row of Revision, Epoch and DirtySeq.
type Publication struct {
	ApplianceID string
	Revision    int64
	Epoch       int64
	DirtySeq    int64
	Upsert      []ApplianceEvent
	Remove      []string
	Coverage    []ApplianceCoverage
	AnalysedTo  time.Time
	Profile     string
	AnalysedAt  time.Time
	// KeepProfile: the analysis changed no event. The coverage is stored,
	// the analysed range moves and the dirty mark is cleared, under the same
	// revision and epoch guard; the profile and its revision stay.
	KeepProfile bool
}

// PublishAnalysis writes an analysis in one transaction, only when the
// profile row still has the revision and epoch the analysis started from
// (ErrStale otherwise: nothing is written). The stored dirty range is
// cleared only when no dirty mark was stored after the analysis started.
// It returns the new revision (with KeepProfile: the unchanged one).
func (s *Store) PublishAnalysis(ctx context.Context, p Publication) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var res sql.Result
	if p.KeepProfile {
		res, err = tx.ExecContext(ctx, `UPDATE appliance_profiles SET analysed_to = ?,
			dirty_from = CASE WHEN dirty_seq <= ? THEN NULL ELSE dirty_from END
			WHERE appliance_id = ? AND revision = ? AND epoch = ?`,
			p.AnalysedTo.Unix(), p.DirtySeq, p.ApplianceID, p.Revision, p.Epoch)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE appliance_profiles SET revision = revision + 1, analysed_to = ?, profile = ?, analysed_at = ?,
			dirty_from = CASE WHEN dirty_seq <= ? THEN NULL ELSE dirty_from END
			WHERE appliance_id = ? AND revision = ? AND epoch = ?`,
			p.AnalysedTo.Unix(), p.Profile, p.AnalysedAt.Unix(), p.DirtySeq, p.ApplianceID, p.Revision, p.Epoch)
	}
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrStale
	}
	if err := upsertEvents(ctx, tx, p.Upsert, p.Remove); err != nil {
		return 0, err
	}
	for _, c := range p.Coverage {
		measured, err := json.Marshal(c.Measured)
		if err != nil {
			return 0, err
		}
		active, err := json.Marshal(c.Active)
		if err != nil {
			return 0, err
		}
		metered := ""
		if c.Metered != nil {
			raw, err := json.Marshal(c.Metered)
			if err != nil {
				return 0, err
			}
			metered = string(raw)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO appliance_coverage (appliance_id, day, measured, active, metered, kwh, dropped)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(appliance_id, day) DO UPDATE SET measured = excluded.measured,
			active = excluded.active, metered = excluded.metered, kwh = excluded.kwh, dropped = excluded.dropped`,
			p.ApplianceID, c.Day, string(measured), string(active), metered, c.KWh, c.Dropped); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if p.KeepProfile {
		return p.Revision, nil
	}
	return p.Revision + 1, nil
}

// AdviceFeedback is the user's verdict on the advice of an appliance for a
// day.
type AdviceFeedback struct {
	ApplianceID string
	Day         string
	Verdict     string
	At          time.Time
}

// SaveAdviceFeedback stores a verdict (the last one counts) and forgets the
// verdicts of days before pruneBefore. ErrNotFound when the appliance does
// not exist.
func (s *Store) SaveAdviceFeedback(ctx context.Context, f AdviceFeedback, pruneBefore string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM appliances WHERE id = ?`, f.ApplianceID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO advice_feedback (appliance_id, day, verdict, at) VALUES (?, ?, ?, ?)
		ON CONFLICT(appliance_id, day) DO UPDATE SET verdict = excluded.verdict, at = excluded.at`,
		f.ApplianceID, f.Day, f.Verdict, f.At.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM advice_feedback WHERE day < ?`, pruneBefore); err != nil {
		return err
	}
	return tx.Commit()
}

// AdviceFeedbackSince returns the verdicts of days from day on.
func (s *Store) AdviceFeedbackSince(ctx context.Context, day string) ([]AdviceFeedback, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT appliance_id, day, verdict, at FROM advice_feedback WHERE day >= ? ORDER BY day, appliance_id`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdviceFeedback
	for rows.Next() {
		var f AdviceFeedback
		var at int64
		if err := rows.Scan(&f.ApplianceID, &f.Day, &f.Verdict, &at); err != nil {
			return nil, err
		}
		f.At = time.UnixMilli(at).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}
