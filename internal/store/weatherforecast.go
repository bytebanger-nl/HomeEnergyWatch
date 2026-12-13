package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// WeatherForecast is one stored forecast revision; Fields, Current and
// Days are JSON owned by package weather.
type WeatherForecast struct {
	Revision  int64
	Location  string
	Source    string
	Model     string
	IssuedAt  time.Time
	FetchedAt time.Time
	Fields    string
	Current   string
	Days      string
}

// WeatherForecastHour is one hour of a forecast revision; nil is unknown.
type WeatherForecastHour struct {
	ValidAt    time.Time
	TempC      *float64
	FeelsC     *float64
	PrecipMM   *float64
	PrecipProb *float64
	Code       *int
	CloudPct   *float64
	WindMS     *float64
	WindDir    *float64
	GustMS     *float64
	RH         *float64
	RadWM2     *float64
}

// SaveWeatherForecast stores a new revision with its hours and returns its
// number. In the same transaction the earlier revisions of the location
// keep only their hours up to keep after their issue time (the latest
// keeps all), and revisions fetched before prune are dropped.
func (s *Store) SaveWeatherForecast(ctx context.Context, f WeatherForecast, hours []WeatherForecastHour, keep time.Duration, prune time.Time) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO weather_forecasts (location, source, model, issued_at, fetched_at, fields, current, days)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, f.Location, f.Source, f.Model, f.IssuedAt.Unix(), f.FetchedAt.Unix(), f.Fields, f.Current, f.Days)
	if err != nil {
		return 0, err
	}
	rev, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO weather_forecast_hours (revision, valid_at, temp_c, feels_c, precip_mm, precip_prob,
		code, cloud_pct, wind_ms, wind_dir, gust_ms, rh, rad_wm2) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(revision, valid_at) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for _, h := range hours {
		if _, err := stmt.ExecContext(ctx, rev, h.ValidAt.Unix(), h.TempC, h.FeelsC, h.PrecipMM, h.PrecipProb, h.Code,
			h.CloudPct, h.WindMS, h.WindDir, h.GustMS, h.RH, h.RadWM2); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM weather_forecast_hours WHERE revision IN
		(SELECT revision FROM weather_forecasts WHERE location = ? AND revision < ?)
		AND valid_at > (SELECT issued_at FROM weather_forecasts f WHERE f.revision = weather_forecast_hours.revision) + ?`,
		f.Location, rev, int64(keep/time.Second)); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM weather_forecast_hours WHERE revision IN (SELECT revision FROM weather_forecasts WHERE fetched_at < ?)`, prune.Unix()); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM weather_forecasts WHERE fetched_at < ?`, prune.Unix()); err != nil {
		return 0, err
	}
	return rev, tx.Commit()
}

// LatestWeatherForecast returns the last revision of a location fetched
// and issued at or before asOf (zero: the last one); nil when there is
// none.
func (s *Store) LatestWeatherForecast(ctx context.Context, location string, asOf time.Time) (*WeatherForecast, error) {
	return s.latestWeatherForecast(ctx, `location = ?`, []any{location}, asOf)
}

// LatestWeatherForecastOf is LatestWeatherForecast over a measurement
// source: the revisions of the location source ("knmi:260") and of every
// point of it ("knmi:260@52.09,5.12").
func (s *Store) LatestWeatherForecastOf(ctx context.Context, source string, asOf time.Time) (*WeatherForecast, error) {
	where, args := sourceWhere("location", source)
	return s.latestWeatherForecast(ctx, where, args, asOf)
}

// sourceWhere matches a forecast location column to a measurement source:
// the source itself or a point of it (its key followed by "@").
func sourceWhere(col, source string) (string, []any) {
	return "(" + col + " = ? OR substr(" + col + ", 1, ?) = ?)", []any{source, len(source) + 1, source + "@"}
}

func (s *Store) latestWeatherForecast(ctx context.Context, where string, args []any, asOf time.Time) (*WeatherForecast, error) {
	limit := int64(math.MaxInt64)
	if !asOf.IsZero() {
		limit = asOf.Unix()
	}
	var f WeatherForecast
	var issued, fetched int64
	err := s.db.QueryRowContext(ctx, `SELECT revision, location, source, model, issued_at, fetched_at, fields, current, days
		FROM weather_forecasts WHERE `+where+` AND fetched_at <= ? AND issued_at <= ?
		ORDER BY fetched_at DESC, revision DESC LIMIT 1`, append(args, limit, limit)...).
		Scan(&f.Revision, &f.Location, &f.Source, &f.Model, &issued, &fetched, &f.Fields, &f.Current, &f.Days)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f.IssuedAt, f.FetchedAt = time.Unix(issued, 0).UTC(), time.Unix(fetched, 0).UTC()
	return &f, nil
}

// WeatherForecastRevisions returns the revisions of a location fetched in
// [from, to), oldest first (without their hours).
func (s *Store) WeatherForecastRevisions(ctx context.Context, location string, from, to time.Time) ([]WeatherForecast, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT revision, location, source, model, issued_at, fetched_at
		FROM weather_forecasts WHERE location = ? AND fetched_at >= ? AND fetched_at < ? ORDER BY fetched_at, revision`,
		location, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeatherForecast
	for rows.Next() {
		var f WeatherForecast
		var issued, fetched int64
		if err := rows.Scan(&f.Revision, &f.Location, &f.Source, &f.Model, &issued, &fetched); err != nil {
			return nil, err
		}
		f.IssuedAt, f.FetchedAt = time.Unix(issued, 0).UTC(), time.Unix(fetched, 0).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}

// WeatherForecastHours returns the hours of a revision valid in [from, to),
// in order.
func (s *Store) WeatherForecastHours(ctx context.Context, revision int64, from, to time.Time) ([]WeatherForecastHour, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT valid_at, temp_c, feels_c, precip_mm, precip_prob, code, cloud_pct, wind_ms, wind_dir, gust_ms, rh, rad_wm2
		FROM weather_forecast_hours WHERE revision = ? AND valid_at >= ? AND valid_at < ? ORDER BY valid_at`, revision, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeatherForecastHour
	for rows.Next() {
		var h WeatherForecastHour
		var at int64
		if err := rows.Scan(&at, &h.TempC, &h.FeelsC, &h.PrecipMM, &h.PrecipProb, &h.Code, &h.CloudPct, &h.WindMS, &h.WindDir, &h.GustMS, &h.RH, &h.RadWM2); err != nil {
			return nil, err
		}
		h.ValidAt = time.Unix(at, 0).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}

// WeatherRequests returns the requests counted for a weather source on a
// local day (YYYY-MM-DD).
func (s *Store) WeatherRequests(ctx context.Context, source, day string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT n FROM weather_requests WHERE source = ? AND day = ?`, source, day).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// AddWeatherRequest counts one request of a source on a local day, and
// drops the counts of days before it.
func (s *Store) AddWeatherRequest(ctx context.Context, source, day string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO weather_requests (source, day, n) VALUES (?, ?, 1)
		ON CONFLICT(source, day) DO UPDATE SET n = n + 1`, source, day); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM weather_requests WHERE source = ? AND day < ?`, source, day); err != nil {
		return err
	}
	return tx.Commit()
}
