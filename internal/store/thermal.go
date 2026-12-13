package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrZoneNameTaken means another thermal zone has the same name.
var ErrZoneNameTaken = errors.New("store: zone name taken")

// ThermalZoneSensor is a period [From, To) in which a plugin device's room
// temperature was the representative sensor of a zone; To is nil while it
// still is.
type ThermalZoneSensor struct {
	DeviceID string
	From     time.Time
	To       *time.Time
}

// ThermalZoneRow is a stored thermal zone. Config is the user's
// configuration as JSON (see package thermal); Name and Learning are kept in
// columns as well. LearnEpoch is the learning generation: it moves when
// learning starts over (sources, sensor or location changed, a re-analysis
// or reset).
type ThermalZoneRow struct {
	ID         string
	Name       string
	Learning   string
	Config     string
	LearnFrom  time.Time
	LearnEpoch int64
	Revision   int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Sensors    []ThermalZoneSensor
}

// ThermalProfile is the published profile of a zone with its learning
// state (the same scheme as ApplianceProfile).
type ThermalProfile struct {
	ZoneID     string
	Revision   int64
	Epoch      int64
	DirtyFrom  *time.Time
	DirtySeq   int64
	AnalysedTo time.Time
	Profile    string // JSON; "" before the first analysis
	AnalysedAt *time.Time
}

// ThermalZoneState is a zone with its profile row as one read saw them.
type ThermalZoneState struct {
	Row     ThermalZoneRow
	Profile ThermalProfile
}

// ThermalEpisode is a stored observation of a zone (see thermal.Episode):
// a passive period or a heating or cooling run of one source. Detail holds
// its further figures as JSON.
type ThermalEpisode struct {
	ZoneID  string
	Kind    string
	Source  string
	Start   time.Time
	End     time.Time
	TStart  float64
	TEnd    float64
	TOut    *float64
	KWh     *float64
	Quality string
	Epoch   int64
	Detail  string
}

func zoneNameTaken(err error) error {
	if err != nil && strings.Contains(err.Error(), "thermal_zones.name") {
		return ErrZoneNameTaken
	}
	return err
}

// ThermalZones returns every zone with its sensors and profile row,
// ordered by creation, read in one transaction.
func (s *Store) ThermalZones(ctx context.Context) ([]ThermalZoneState, error) {
	return s.thermalZones(ctx, "")
}

// ThermalZone returns one zone with its sensors and profile row;
// ErrNotFound when it does not exist.
func (s *Store) ThermalZone(ctx context.Context, id string) (ThermalZoneState, error) {
	out, err := s.thermalZones(ctx, id)
	if err != nil {
		return ThermalZoneState{}, err
	}
	if len(out) == 0 {
		return ThermalZoneState{}, ErrNotFound
	}
	return out[0], nil
}

func (s *Store) thermalZones(ctx context.Context, id string) ([]ThermalZoneState, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := `SELECT z.id, z.name, z.learning, z.config, z.learn_from, z.learn_epoch, z.revision, z.created_at, z.updated_at,
		coalesce(p.revision, 0), coalesce(p.epoch, 0), p.dirty_from, coalesce(p.dirty_seq, 0), coalesce(p.analysed_to, 0),
		coalesce(p.profile, ''), p.analysed_at
		FROM thermal_zones z LEFT JOIN thermal_profiles p ON p.zone_id = z.id`
	args := []any{}
	if id != "" {
		q += " WHERE z.id = ?"
		args = append(args, id)
	}
	rows, err := tx.QueryContext(ctx, q+" ORDER BY z.created_at, z.id", args...)
	if err != nil {
		return nil, err
	}
	var out []ThermalZoneState
	index := map[string]int{}
	for rows.Next() {
		var st ThermalZoneState
		var learnFrom, created, updated, analysedTo int64
		var dirty, analysedAt sql.NullInt64
		if err := rows.Scan(&st.Row.ID, &st.Row.Name, &st.Row.Learning, &st.Row.Config, &learnFrom, &st.Row.LearnEpoch,
			&st.Row.Revision, &created, &updated, &st.Profile.Revision, &st.Profile.Epoch, &dirty, &st.Profile.DirtySeq,
			&analysedTo, &st.Profile.Profile, &analysedAt); err != nil {
			rows.Close()
			return nil, err
		}
		st.Row.LearnFrom = time.Unix(learnFrom, 0).UTC()
		st.Row.CreatedAt = time.UnixMilli(created).UTC()
		st.Row.UpdatedAt = time.UnixMilli(updated).UTC()
		st.Profile.ZoneID = st.Row.ID
		st.Profile.DirtyFrom = timePtr(dirty)
		st.Profile.AnalysedTo = time.Unix(analysedTo, 0).UTC()
		st.Profile.AnalysedAt = timePtr(analysedAt)
		index[st.Row.ID] = len(out)
		out = append(out, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	srows, err := tx.QueryContext(ctx, `SELECT zone_id, plugin_device_id, from_s, to_s FROM thermal_zone_sensors ORDER BY zone_id, from_s`)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	for srows.Next() {
		var zone string
		var sc ThermalZoneSensor
		var from int64
		var to sql.NullInt64
		if err := srows.Scan(&zone, &sc.DeviceID, &from, &to); err != nil {
			return nil, err
		}
		sc.From, sc.To = time.Unix(from, 0).UTC(), timePtr(to)
		if i, ok := index[zone]; ok {
			out[i].Row.Sensors = append(out[i].Row.Sensors, sc)
		}
	}
	return out, srows.Err()
}

// CreateThermalZone stores a new zone with its sensor periods and an empty
// profile row, dirty from its LearnFrom (the backfill).
func (s *Store) CreateThermalZone(ctx context.Context, z ThermalZoneRow, seq int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO thermal_zones (id, name, config, learning, learn_from, learn_epoch, revision, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, z.ID, z.Name, z.Config, z.Learning, z.LearnFrom.Unix(), z.LearnEpoch, z.Revision,
		z.CreatedAt.UnixMilli(), z.UpdatedAt.UnixMilli()); err != nil {
		return zoneNameTaken(err)
	}
	if err := insertZoneSensors(ctx, tx, z.ID, z.Sensors); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO thermal_profiles (zone_id, dirty_from, dirty_seq, analysed_to) VALUES (?, ?, ?, ?)`,
		z.ID, z.LearnFrom.Unix(), seq, z.LearnFrom.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func insertZoneSensors(ctx context.Context, tx execer, id string, sensors []ThermalZoneSensor) error {
	for _, sc := range sensors {
		if _, err := tx.ExecContext(ctx, `INSERT INTO thermal_zone_sensors (zone_id, plugin_device_id, from_s, to_s) VALUES (?, ?, ?, ?)`,
			id, sc.DeviceID, sc.From.Unix(), unixPtr(sc.To)); err != nil {
			return err
		}
	}
	return nil
}

// ThermalZoneUpdate is a change of a zone made on revision Base. Sensors
// replaces the stored sensor periods. Relearn starts learning over from
// Row.LearnFrom: a new generation (learn_epoch + 1), the profile epoch
// bumped (an analysis running meanwhile cannot publish) and the profile
// dirty from there with sequence Seq.
type ThermalZoneUpdate struct {
	Row     ThermalZoneRow
	Base    int64
	Relearn bool
	Seq     int64
}

// UpdateThermalZone stores a change of a zone; ErrStale when its revision
// is no longer Base, ErrNotFound when it does not exist.
func (s *Store) UpdateThermalZone(ctx context.Context, u ThermalZoneUpdate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	z := u.Row
	epoch := "learn_epoch"
	if u.Relearn {
		epoch = "learn_epoch + 1"
	}
	res, err := tx.ExecContext(ctx, `UPDATE thermal_zones SET name = ?, config = ?, learning = ?, learn_from = ?, learn_epoch = `+epoch+`,
		revision = revision + 1, updated_at = ? WHERE id = ? AND revision = ?`,
		z.Name, z.Config, z.Learning, z.LearnFrom.Unix(), z.UpdatedAt.UnixMilli(), z.ID, u.Base)
	if err != nil {
		return zoneNameTaken(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return zoneMissingOrStale(ctx, tx, z.ID)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM thermal_zone_sensors WHERE zone_id = ?`, z.ID); err != nil {
		return err
	}
	if err := insertZoneSensors(ctx, tx, z.ID, z.Sensors); err != nil {
		return err
	}
	if u.Relearn {
		if err := relearnZone(ctx, tx, z.ID, z.LearnFrom, u.Seq); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func zoneMissingOrStale(ctx context.Context, tx execer, id string) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM thermal_zones WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return ErrStale
}

// relearnZone bumps the profile epoch and marks it dirty from from.
func relearnZone(ctx context.Context, tx execer, id string, from time.Time, seq int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE thermal_profiles SET epoch = epoch + 1,
		dirty_from = CASE WHEN dirty_from IS NULL OR dirty_from > ? THEN ? ELSE dirty_from END,
		dirty_seq = max(dirty_seq, ?) WHERE zone_id = ?`, from.Unix(), from.Unix(), seq, id)
	return err
}

// DeleteThermalZone removes a zone with its episodes and profile (its
// forecasts and outcomes go with it); ErrStale when its revision is no
// longer base.
func (s *Store) DeleteThermalZone(ctx context.Context, id string, base int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM thermal_zones WHERE id = ? AND revision = ?`, id, base)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return zoneMissingOrStale(ctx, tx, id)
	}
	return tx.Commit()
}

// MarkThermalDirty lowers the stored dirty range of a zone's profile to
// from and records the sequence number of the mark.
func (s *Store) MarkThermalDirty(ctx context.Context, id string, from time.Time, seq int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE thermal_profiles SET
		dirty_from = CASE WHEN dirty_from IS NULL OR dirty_from > ? THEN ? ELSE dirty_from END,
		dirty_seq = max(dirty_seq, ?) WHERE zone_id = ?`, from.Unix(), from.Unix(), seq, id)
	return err
}

// SetThermalLearning pauses ("paused") or resumes ("on") the learning of a
// zone; it is not a change of its configuration (no new revision).
func (s *Store) SetThermalLearning(ctx context.Context, id, learning string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE thermal_zones SET learning = ? WHERE id = ?`, learning, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ReanalyseThermal starts the learning of a zone over from its learn_from
// (a new generation) without dropping anything: the episodes are detected
// again and the profile is learned anew.
func (s *Store) ReanalyseThermal(ctx context.Context, id string, seq int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var from int64
	if err := tx.QueryRowContext(ctx, `SELECT learn_from FROM thermal_zones WHERE id = ?`, id).Scan(&from); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE thermal_zones SET learn_epoch = learn_epoch + 1 WHERE id = ?`, id); err != nil {
		return err
	}
	if err := relearnZone(ctx, tx, id, time.Unix(from, 0), seq); err != nil {
		return err
	}
	return tx.Commit()
}

// ResetThermal drops what a zone learned: its episodes and published
// profile (never the measurements in plugin_samples or weather_hours). The
// zone's configuration is replaced by config (the caller drops the manual
// values only when asked) under revision base; learning starts over from
// its learn_from. ErrStale when the revision moved.
func (s *Store) ResetThermal(ctx context.Context, id, config string, base, seq int64, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE thermal_zones SET config = ?, learn_epoch = learn_epoch + 1, revision = revision + 1,
		updated_at = ? WHERE id = ? AND revision = ?`, config, now.UnixMilli(), id, base)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return zoneMissingOrStale(ctx, tx, id)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM thermal_episodes WHERE zone_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE thermal_profiles SET revision = revision + 1, epoch = epoch + 1, profile = '',
		analysed_at = NULL, analysed_to = (SELECT learn_from FROM thermal_zones WHERE id = ?),
		dirty_from = (SELECT learn_from FROM thermal_zones WHERE id = ?), dirty_seq = max(dirty_seq, ?) WHERE zone_id = ?`,
		id, id, seq, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ThermalEpisodes returns the episodes of a zone starting in [from, to),
// oldest first.
func (s *Store) ThermalEpisodes(ctx context.Context, id string, from, to time.Time) ([]ThermalEpisode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, source, start, end_s, t_start, t_end, t_out, kwh, quality, epoch, detail
		FROM thermal_episodes WHERE zone_id = ? AND start >= ? AND start < ? ORDER BY start, kind, source`, id, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ThermalEpisode
	for rows.Next() {
		e := ThermalEpisode{ZoneID: id}
		var start, end int64
		var kwh, tout sql.NullFloat64
		if err := rows.Scan(&e.Kind, &e.Source, &start, &end, &e.TStart, &e.TEnd, &tout, &kwh, &e.Quality, &e.Epoch, &e.Detail); err != nil {
			return nil, err
		}
		e.Start, e.End, e.KWh, e.TOut = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC(), floatPtr(kwh), floatPtr(tout)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ThermalPublication is the result of one analysis step of a zone: the
// episodes that replace the stored ones starting in [ReplaceFrom,
// ReplaceTo), the new watermark and profile, made on the profile row of
// Revision, Epoch and DirtySeq.
type ThermalPublication struct {
	ZoneID      string
	Revision    int64
	Epoch       int64
	DirtySeq    int64
	ReplaceFrom time.Time
	ReplaceTo   time.Time
	Episodes    []ThermalEpisode
	AnalysedTo  time.Time
	Profile     string
	AnalysedAt  time.Time
	// KeepProfile: only the episodes and the watermark move; the profile
	// and its revision stay.
	KeepProfile bool
}

// PublishThermal writes an analysis step in one transaction, only when the
// profile row still has the revision and epoch the step started from
// (ErrStale otherwise: nothing is written). The dirty range is cleared only
// when no mark was stored after the step started. It returns the profile
// revision after the write.
func (s *Store) PublishThermal(ctx context.Context, p ThermalPublication) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var res sql.Result
	if p.KeepProfile {
		res, err = tx.ExecContext(ctx, `UPDATE thermal_profiles SET analysed_to = ?,
			dirty_from = CASE WHEN dirty_seq <= ? THEN NULL ELSE dirty_from END
			WHERE zone_id = ? AND revision = ? AND epoch = ?`, p.AnalysedTo.Unix(), p.DirtySeq, p.ZoneID, p.Revision, p.Epoch)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE thermal_profiles SET revision = revision + 1, analysed_to = ?, profile = ?, analysed_at = ?,
			dirty_from = CASE WHEN dirty_seq <= ? THEN NULL ELSE dirty_from END
			WHERE zone_id = ? AND revision = ? AND epoch = ?`,
			p.AnalysedTo.Unix(), p.Profile, p.AnalysedAt.Unix(), p.DirtySeq, p.ZoneID, p.Revision, p.Epoch)
	}
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrStale
	}
	if p.ReplaceTo.After(p.ReplaceFrom) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM thermal_episodes WHERE zone_id = ? AND start >= ? AND start < ?`,
			p.ZoneID, p.ReplaceFrom.Unix(), p.ReplaceTo.Unix()); err != nil {
			return 0, err
		}
	}
	for _, e := range p.Episodes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO thermal_episodes (zone_id, kind, source, start, end_s, t_start, t_end, t_out, kwh, quality, epoch, detail)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(zone_id, kind, source, start) DO UPDATE SET end_s = excluded.end_s,
			t_start = excluded.t_start, t_end = excluded.t_end, t_out = excluded.t_out, kwh = excluded.kwh, quality = excluded.quality,
			epoch = excluded.epoch, detail = excluded.detail`,
			p.ZoneID, e.Kind, e.Source, e.Start.Unix(), e.End.Unix(), e.TStart, e.TEnd, e.TOut, e.KWh, e.Quality, e.Epoch, e.Detail); err != nil {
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
