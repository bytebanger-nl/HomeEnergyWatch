package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// WeatherHour is one hour of the weather history: the hour ending at At.
// Origin is "measured" or "model"; nil is unknown.
type WeatherHour struct {
	At        time.Time
	TempC     *float64
	RadWM2    *float64
	WindMS    *float64
	RH        *float64
	Origin    string
	Source    string
	FetchedAt time.Time
}

// OriginMeasured is the origin of a measured hour.
const OriginMeasured = "measured"

func sameValue(a, b *float64) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// SaveWeatherHours stores hours of a location. A measured hour replaces
// what was stored; a model hour is only stored where no measured hour is.
func (s *Store) SaveWeatherHours(ctx context.Context, location string, hours []WeatherHour) error {
	if len(hours) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, h := range hours {
		var old WeatherHour
		found := true
		err := tx.QueryRowContext(ctx, `SELECT temp_c, rad_wm2, wind_ms, rh, origin FROM weather_hours WHERE location = ? AND at = ?`, location, h.At.Unix()).
			Scan(&old.TempC, &old.RadWM2, &old.WindMS, &old.RH, &old.Origin)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			found = false
		}
		measured := h.Origin == OriginMeasured
		if found && old.Origin == OriginMeasured && !measured {
			continue // a model value never replaces a measurement
		}
		if found && measured && old.Origin == OriginMeasured && sameValue(old.TempC, h.TempC) && sameValue(old.RadWM2, h.RadWM2) &&
			sameValue(old.WindMS, h.WindMS) && sameValue(old.RH, h.RH) {
			continue // the same measurement again
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO weather_hours (location, at, temp_c, rad_wm2, wind_ms, rh, origin, source, fetched_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(location, at) DO UPDATE SET temp_c = excluded.temp_c, rad_wm2 = excluded.rad_wm2, wind_ms = excluded.wind_ms,
				rh = excluded.rh, origin = excluded.origin, source = excluded.source, fetched_at = excluded.fetched_at`,
			location, h.At.Unix(), h.TempC, h.RadWM2, h.WindMS, h.RH, h.Origin, h.Source, h.FetchedAt.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// WeatherHours returns the hours of a location ending in (from, to], in
// order.
func (s *Store) WeatherHours(ctx context.Context, location string, from, to time.Time) ([]WeatherHour, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, temp_c, rad_wm2, wind_ms, rh, origin, source, fetched_at FROM weather_hours
		WHERE location = ? AND at > ? AND at <= ? ORDER BY at`, location, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeatherHour
	for rows.Next() {
		var h WeatherHour
		var at, fetched int64
		if err := rows.Scan(&at, &h.TempC, &h.RadWM2, &h.WindMS, &h.RH, &h.Origin, &h.Source, &fetched); err != nil {
			return nil, err
		}
		h.At, h.FetchedAt = time.Unix(at, 0).UTC(), time.Unix(fetched, 0).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}

// MeasuredWeatherSpan returns the first and last measured hour of a
// location (zero when none).
func (s *Store) MeasuredWeatherSpan(ctx context.Context, location string) (first, last time.Time, err error) {
	var f, l *int64
	err = s.db.QueryRowContext(ctx, `SELECT MIN(at), MAX(at) FROM weather_hours WHERE location = ? AND origin = 'measured'`, location).Scan(&f, &l)
	if f != nil {
		first = time.Unix(*f, 0).UTC()
	}
	if l != nil {
		last = time.Unix(*l, 0).UTC()
	}
	return first, last, err
}

// HourGap is a stretch without measured hours between two measured ones:
// the hours ending in (After, Before) are missing.
type HourGap struct{ After, Before time.Time }

// MeasuredWeatherGaps returns the gaps longer than min between measured
// hours of a location that overlap [from, to], newest first. A gap that
// began before from (the hour before it lies outside the window) is
// returned with After clamped to from.
func (s *Store) MeasuredWeatherGaps(ctx context.Context, location string, from, to time.Time, min time.Duration) ([]HourGap, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT MAX(prev, ?), at FROM (
			SELECT at, LAG(at) OVER (ORDER BY at) AS prev FROM weather_hours
			WHERE location = ? AND origin = 'measured' AND at <= ?)
		WHERE prev IS NOT NULL AND at > ? AND at - MAX(prev, ?) > ? ORDER BY at DESC`,
		from.Unix(), location, to.Unix(), from.Unix(), from.Unix(), int64(min/time.Second))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HourGap
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out = append(out, HourGap{After: time.Unix(a, 0).UTC(), Before: time.Unix(b, 0).UTC()})
	}
	return out, rows.Err()
}

// LastWeatherHoursFetch returns when measured hours of a location were
// last stored (zero: never).
func (s *Store) LastWeatherHoursFetch(ctx context.Context, location string) (time.Time, error) {
	var f *int64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(fetched_at) FROM weather_hours WHERE location = ? AND origin = 'measured'`, location).Scan(&f)
	if err != nil || f == nil {
		return time.Time{}, err
	}
	return time.Unix(*f, 0).UTC(), nil
}
