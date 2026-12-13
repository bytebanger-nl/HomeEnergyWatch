package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// WeatherAlert is a stored official weather warning (a CAP message) of a
// location; times in UTC.
type WeatherAlert struct {
	ID, Source, Sender, SenderName, MsgType string
	Sent                                    time.Time
	Onset                                   *time.Time
	Expires                                 time.Time
	Level                                   int
	Color, Type, Event, Headline            string
	Description, Instruction, AreaDesc, Web string
	Refs                                    []string
}

// SaveWeatherAlerts stores what a successful check of the warnings of a
// location returned at checked: every alert is marked as seen then, the
// messages an Update or Cancel refers to (and a Cancel itself) are
// cancelled, and alerts that expired before prune are deleted. Alerts not
// seen at the last check are no longer current. A check older than the
// stored one is refused (ErrStaleAlertCheck): the time of the last check
// never goes back, so older data cannot replace newer.
func (s *Store) SaveWeatherAlerts(ctx context.Context, location string, alerts []WeatherAlert, checked, prune time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := checked.UTC().UnixMilli()
	var stored int64
	switch err := tx.QueryRowContext(ctx, `SELECT checked_at FROM weather_alert_checks WHERE location = ?`, location).Scan(&stored); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case at < stored:
		return ErrStaleAlertCheck
	}
	for _, a := range alerts {
		var onset *int64
		if a.Onset != nil {
			v := a.Onset.UTC().Unix()
			onset = &v
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO weather_alerts (location, identifier, source, sender, sender_name, msg_type, sent, onset, expires,
				level, color, type, event, headline, description, instruction, area_desc, web, refs, last_seen, cancelled)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(location, identifier) DO UPDATE SET source=excluded.source, sender=excluded.sender, sender_name=excluded.sender_name,
				msg_type=excluded.msg_type, sent=excluded.sent, onset=excluded.onset, expires=excluded.expires, level=excluded.level,
				color=excluded.color, type=excluded.type, event=excluded.event, headline=excluded.headline, description=excluded.description,
				instruction=excluded.instruction, area_desc=excluded.area_desc, web=excluded.web, refs=excluded.refs, last_seen=excluded.last_seen,
				cancelled=MAX(cancelled, excluded.cancelled)`,
			location, a.ID, a.Source, a.Sender, a.SenderName, a.MsgType, a.Sent.UTC().Unix(), onset, a.Expires.UTC().Unix(),
			a.Level, a.Color, a.Type, a.Event, a.Headline, a.Description, a.Instruction, a.AreaDesc, a.Web, strings.Join(a.Refs, " "), at,
			strings.EqualFold(a.MsgType, "Cancel")); err != nil {
			return err
		}
	}
	for _, a := range alerts {
		for _, ref := range a.Refs {
			if ref == a.ID {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE weather_alerts SET cancelled = 1 WHERE location = ? AND identifier = ?`, location, ref); err != nil {
				return err
			}
		}
	}
	// a replaced message that arrives after its replacement stays replaced
	if _, err := tx.ExecContext(ctx, `UPDATE weather_alerts SET cancelled = 1 WHERE location = ? AND cancelled = 0 AND EXISTS (
			SELECT 1 FROM weather_alerts n WHERE n.location = weather_alerts.location AND n.identifier <> weather_alerts.identifier
			AND (' ' || n.refs || ' ') LIKE ('% ' || weather_alerts.identifier || ' %'))`, location); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO weather_alert_checks (location, checked_at) VALUES (?, ?)
		ON CONFLICT(location) DO UPDATE SET checked_at = excluded.checked_at`, location, at); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM weather_alerts WHERE expires < ?`, prune.UTC().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrStaleAlertCheck: a check of the warnings older than the stored one.
var ErrStaleAlertCheck = errors.New("store: weather alert check older than the stored one")

// WeatherAlertsChecked returns when the warnings of a location were last
// checked successfully (zero: never).
func (s *Store) WeatherAlertsChecked(ctx context.Context, location string) (time.Time, error) {
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT checked_at FROM weather_alert_checks WHERE location = ?`, location).Scan(&ms)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return time.UnixMilli(ms).UTC(), err
}

// CurrentWeatherAlerts returns the warnings (level 2 and up) of a location
// seen at its last check, not cancelled or replaced, that have not expired
// at now and start before until; highest level first.
func (s *Store) CurrentWeatherAlerts(ctx context.Context, location string, now, until time.Time) ([]WeatherAlert, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.identifier, a.source, a.sender, a.sender_name, a.msg_type, a.sent, a.onset, a.expires, a.level,
			a.color, a.type, a.event, a.headline, a.description, a.instruction, a.area_desc, a.web, a.refs
		FROM weather_alerts a JOIN weather_alert_checks c ON c.location = a.location AND c.checked_at = a.last_seen
		WHERE a.location = ? AND a.cancelled = 0 AND a.level >= 2 AND a.msg_type <> 'Cancel' AND a.expires > ? AND (a.onset IS NULL OR a.onset < ?)
		ORDER BY a.level DESC, COALESCE(a.onset, a.sent), a.identifier`, location, now.UTC().Unix(), until.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeatherAlert
	for rows.Next() {
		var a WeatherAlert
		var sent, expires int64
		var onset *int64
		var refs string
		if err := rows.Scan(&a.ID, &a.Source, &a.Sender, &a.SenderName, &a.MsgType, &sent, &onset, &expires, &a.Level,
			&a.Color, &a.Type, &a.Event, &a.Headline, &a.Description, &a.Instruction, &a.AreaDesc, &a.Web, &refs); err != nil {
			return nil, err
		}
		a.Sent, a.Expires = time.Unix(sent, 0).UTC(), time.Unix(expires, 0).UTC()
		if onset != nil {
			t := time.Unix(*onset, 0).UTC()
			a.Onset = &t
		}
		a.Refs = strings.Fields(refs)
		out = append(out, a)
	}
	return out, rows.Err()
}
