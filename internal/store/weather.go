package store

import (
	"context"
	"database/sql"
	"errors"
)

// WeatherDay is the daily mean temperature of one day at a weather station.
type WeatherDay struct {
	Day   string // YYYY-MM-DD
	TempC float64
}

// SaveWeatherDays upserts days of a station.
func (s *Store) SaveWeatherDays(ctx context.Context, station int, days []WeatherDay) error {
	if len(days) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range days {
		if _, err := tx.ExecContext(ctx, `INSERT INTO weather_days (station, day, temp_c) VALUES (?, ?, ?)
			ON CONFLICT(station, day) DO UPDATE SET temp_c=excluded.temp_c`, station, d.Day, d.TempC); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveWeatherDaysFrom upserts days of a station with the source that
// served them; a stored day only changes (value and source) when its
// temperature differs, so the same TG from another source keeps the row
// as it was.
func (s *Store) SaveWeatherDaysFrom(ctx context.Context, station int, source string, days []WeatherDay) error {
	if len(days) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range days {
		if _, err := tx.ExecContext(ctx, `INSERT INTO weather_days (station, day, temp_c, source) VALUES (?, ?, ?, ?)
			ON CONFLICT(station, day) DO UPDATE SET temp_c=excluded.temp_c, source=excluded.source WHERE temp_c <> excluded.temp_c`, station, d.Day, d.TempC, source); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// WeatherDaySource returns the source of a stored day ("" when the day is
// not stored).
func (s *Store) WeatherDaySource(ctx context.Context, station int, day string) (string, error) {
	var src string
	err := s.db.QueryRowContext(ctx, `SELECT source FROM weather_days WHERE station = ? AND day = ?`, station, day).Scan(&src)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return src, err
}

// WeatherDays returns the stored days of a station in [from, to]
// (YYYY-MM-DD, both included), oldest first.
func (s *Store) WeatherDays(ctx context.Context, station int, from, to string) ([]WeatherDay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT day, temp_c FROM weather_days WHERE station = ? AND day >= ? AND day <= ? ORDER BY day`, station, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeatherDay
	for rows.Next() {
		var d WeatherDay
		if err := rows.Scan(&d.Day, &d.TempC); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// WeatherDayCount returns how many days of a station are stored in [from,
// to], and the last of them ("" when none).
func (s *Store) WeatherDayCount(ctx context.Context, station int, from, to string) (n int, last string, err error) {
	var l *string
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(day) FROM weather_days WHERE station = ? AND day >= ? AND day <= ?`, station, from, to).Scan(&n, &l)
	if l != nil {
		last = *l
	}
	return n, last, err
}
