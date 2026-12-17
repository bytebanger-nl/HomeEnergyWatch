package store

import (
	"context"
	"time"
)

// SaveRuneFlow keeps the original prediction even if the same generation
// later contains actuals. Keep 40 days, including the seven-day lead-in.
func (s *Store) SaveRuneFlow(ctx context.Context, generated, fetched time.Time, day string, data []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO runeflow VALUES(?,?,?,?) ON CONFLICT(generated) DO NOTHING", generated.Unix(), fetched.Unix(), day, data); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM runeflow WHERE generated < ?", fetched.Add(-40*24*time.Hour).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// RuneFlowDays returns the latest release and the first one of each local day.
// Sampling once per day avoids overweighting days with many refreshes.
func (s *Store) RuneFlowDays(ctx context.Context, since time.Time) ([][]byte, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT payload FROM runeflow WHERE generated IN
 (SELECT min(generated) FROM runeflow WHERE generated >= ? GROUP BY issue_day
 UNION SELECT max(generated) FROM runeflow WHERE generated >= ?) ORDER BY generated ASC`, since.Unix(), since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
