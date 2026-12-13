package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ClimateForecast is a recorded prognosis or strategy forecast of a thermal
// zone (see package thermal): what was expected at IssuedAt, with the
// revisions of its inputs so it can be reproduced and judged later. Plan
// and Series are JSON.
type ClimateForecast struct {
	ID              int64
	ZoneID          string
	IssuedAt        time.Time
	Kind            string
	Strategy        string
	WeatherRevision *int64
	WeatherIssuedAt *time.Time
	WeatherSource   string
	ProfileRevision int64
	PriceRevision   string
	Plan            string
	Series          string
	ExpectedKWh     *float64
	ExpectedCost    *float64
	Gate            string
	GateReason      string
	InputHash       string
	HorizonEnd      time.Time
	CreatedAt       time.Time
	Outcome         *ClimateOutcome
}

// ClimateOutcome is the evaluation of a forecast against the measurements
// after it. TempErr and BandHits are JSON (per horizon).
type ClimateOutcome struct {
	ForecastID     int64
	EvaluatedAt    time.Time
	Executed       string
	TempErr        string
	BandHits       string
	TargetHit      *bool
	EnergyMeasured *float64
	CostMeasured   *float64
	Coverage       *float64
}

// RecordClimateForecast stores a forecast unless the latest one of the same
// zone, kind and strategy has the same input hash (nothing changed since)
// or was issued less than minGap before it (at most one per zone and
// hour). An older row with the same hash does not count: the same inputs
// after a change in between are recorded again. recorded reports whether
// it was stored; id is the new row or the one that makes it redundant.
func (s *Store) RecordClimateForecast(ctx context.Context, f ClimateForecast, minGap time.Duration) (id int64, recorded bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var prev, prevIssued int64
	var prevHash string
	err = tx.QueryRowContext(ctx, `SELECT id, issued_at, input_hash FROM climate_forecasts WHERE zone_id = ? AND kind = ? AND strategy = ?
		AND issued_at <= ? ORDER BY issued_at DESC, id DESC LIMIT 1`,
		f.ZoneID, f.Kind, f.Strategy, f.IssuedAt.Unix()).Scan(&prev, &prevIssued, &prevHash)
	switch {
	case err == nil:
		if prevHash == f.InputHash || prevIssued > f.IssuedAt.Add(-minGap).Unix() {
			return prev, false, nil // the forecast that makes this one redundant
		}
	case !errors.Is(err, sql.ErrNoRows):
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO climate_forecasts (zone_id, issued_at, kind, strategy, weather_revision, weather_issued_at,
		weather_source, profile_revision, price_revision, plan, series, expected_kwh, expected_cost, gate, gate_reason, input_hash,
		horizon_end, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ZoneID, f.IssuedAt.Unix(), f.Kind, f.Strategy, f.WeatherRevision, unixPtr(f.WeatherIssuedAt), f.WeatherSource,
		f.ProfileRevision, f.PriceRevision, f.Plan, f.Series, f.ExpectedKWh, f.ExpectedCost, f.Gate, f.GateReason, f.InputHash,
		f.HorizonEnd.Unix(), f.CreatedAt.Unix())
	if err != nil {
		return 0, false, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, false, err
	}
	return id, true, tx.Commit()
}

const climateColumns = `f.id, f.zone_id, f.issued_at, f.kind, f.strategy, f.weather_revision, f.weather_issued_at, f.weather_source,
	f.profile_revision, f.price_revision, f.plan, f.series, f.expected_kwh, f.expected_cost, f.gate, f.gate_reason, f.input_hash,
	f.horizon_end, f.created_at, o.forecast_id, o.evaluated_at, o.executed, o.temp_err, o.band_hits, o.target_hit,
	o.energy_measured, o.cost_measured, o.coverage`

func scanClimate(rows *sql.Rows) ([]ClimateForecast, error) {
	defer rows.Close()
	out := []ClimateForecast{}
	for rows.Next() {
		var f ClimateForecast
		var issued, horizon, created int64
		var wIssued, oID, oAt, hit sql.NullInt64
		var executed, tempErr, bandHits sql.NullString
		var energy, cost, coverage sql.NullFloat64
		if err := rows.Scan(&f.ID, &f.ZoneID, &issued, &f.Kind, &f.Strategy, &f.WeatherRevision, &wIssued, &f.WeatherSource,
			&f.ProfileRevision, &f.PriceRevision, &f.Plan, &f.Series, &f.ExpectedKWh, &f.ExpectedCost, &f.Gate, &f.GateReason,
			&f.InputHash, &horizon, &created, &oID, &oAt, &executed, &tempErr, &bandHits, &hit, &energy, &cost, &coverage); err != nil {
			return nil, err
		}
		f.IssuedAt, f.HorizonEnd, f.CreatedAt = time.Unix(issued, 0).UTC(), time.Unix(horizon, 0).UTC(), time.Unix(created, 0).UTC()
		f.WeatherIssuedAt = timePtr(wIssued)
		if oID.Valid {
			o := &ClimateOutcome{ForecastID: oID.Int64, EvaluatedAt: time.Unix(oAt.Int64, 0).UTC(), Executed: executed.String,
				TempErr: tempErr.String, BandHits: bandHits.String}
			if hit.Valid {
				b := hit.Int64 != 0
				o.TargetHit = &b
			}
			if energy.Valid {
				o.EnergyMeasured = &energy.Float64
			}
			if cost.Valid {
				o.CostMeasured = &cost.Float64
			}
			if coverage.Valid {
				o.Coverage = &coverage.Float64
			}
			f.Outcome = o
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ClimateForecasts returns a zone's forecasts issued in [from, to), oldest
// first, with their evaluation when there is one.
func (s *Store) ClimateForecasts(ctx context.Context, zoneID string, from, to time.Time) ([]ClimateForecast, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+climateColumns+` FROM climate_forecasts f
		LEFT JOIN climate_outcomes o ON o.forecast_id = f.id
		WHERE f.zone_id = ? AND f.issued_at >= ? AND f.issued_at < ? ORDER BY f.issued_at, f.id`,
		zoneID, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	return scanClimate(rows)
}

// PendingClimateForecasts returns at most limit forecasts without an
// evaluation whose horizon ended at or before before, oldest first.
func (s *Store) PendingClimateForecasts(ctx context.Context, before time.Time, limit int) ([]ClimateForecast, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+climateColumns+` FROM climate_forecasts f
		LEFT JOIN climate_outcomes o ON o.forecast_id = f.id
		WHERE o.forecast_id IS NULL AND f.horizon_end <= ? ORDER BY f.horizon_end, f.id LIMIT ?`, before.Unix(), limit)
	if err != nil {
		return nil, err
	}
	return scanClimate(rows)
}

// SaveClimateOutcome stores (or replaces) the evaluation of a forecast.
func (s *Store) SaveClimateOutcome(ctx context.Context, o ClimateOutcome) error {
	var hit any
	if o.TargetHit != nil {
		hit = 0
		if *o.TargetHit {
			hit = 1
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO climate_outcomes (forecast_id, evaluated_at, executed, temp_err, band_hits,
		target_hit, energy_measured, cost_measured, coverage) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM climate_forecasts WHERE id = ?)`,
		o.ForecastID, o.EvaluatedAt.Unix(), o.Executed, o.TempErr, o.BandHits, hit, o.EnergyMeasured, o.CostMeasured, o.Coverage, o.ForecastID)
	return err
}

// PruneClimateForecasts deletes the forecasts issued before before (with
// their evaluations).
func (s *Store) PruneClimateForecasts(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM climate_forecasts WHERE issued_at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
