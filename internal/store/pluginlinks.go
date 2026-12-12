package store

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

// PluginMeters returns, per plugin device id, the HomeWizard device (socket
// or kWh meter) linked to it as its meter. One meter can measure several
// plugin devices.
func (s *Store) PluginMeters(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT plugin_device_id, device_id FROM plugin_device_meters`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var pd, d string
		if err := rows.Scan(&pd, &d); err != nil {
			return nil, err
		}
		out[pd] = d
	}
	return out, rows.Err()
}

// SetPluginMeter links one meter to a plugin device, replacing any other;
// an empty deviceID removes the link. An unknown HomeWizard device fails on
// the foreign key.
func (s *Store) SetPluginMeter(ctx context.Context, pluginDeviceID, deviceID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM plugin_devices WHERE id = ?", pluginDeviceID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM plugin_device_meters WHERE plugin_device_id = ?", pluginDeviceID); err != nil {
		return err
	}
	if deviceID != "" {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO plugin_device_meters (plugin_device_id, device_id) VALUES (?, ?)", pluginDeviceID, deviceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PluginSample is one numeric metric value of a plugin device.
type PluginSample struct {
	Metric string
	Value  float64
}

// AddPluginSamples stores the numeric metrics of one plugin reading at t.
// A device that no longer exists is ignored (the foreign key would fail).
func (s *Store) AddPluginSamples(ctx context.Context, deviceID string, t time.Time, samples []PluginSample) error {
	if len(samples) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, smp := range samples {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO plugin_samples (device_id, metric, ts, value)
			 SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM plugin_devices WHERE id = ?)`,
			deviceID, smp.Metric, t.UnixMilli(), smp.Value, deviceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PluginPoint is the average of a plugin metric over one bucket.
type PluginPoint struct {
	T   time.Time `json:"t"`
	Avg float64   `json:"avg"`
	Min float64   `json:"min"`
	Max float64   `json:"max"`
}

// PluginSeries returns one metric of a plugin device in [from, to), averaged
// per step (at least one second).
func (s *Store) PluginSeries(ctx context.Context, deviceID, metric string, from, to time.Time, step time.Duration) ([]PluginPoint, error) {
	stepMs := step.Milliseconds()
	if stepMs < 1000 {
		stepMs = 1000
	}
	f := from.UnixMilli()
	rows, err := s.db.QueryContext(ctx,
		`SELECT (ts - ?) / ? AS b, AVG(value), MIN(value), MAX(value)
		 FROM plugin_samples WHERE device_id = ? AND metric = ? AND ts >= ? AND ts < ?
		 GROUP BY b ORDER BY b`,
		f, stepMs, deviceID, metric, f, to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PluginPoint{}
	for rows.Next() {
		var b int64
		var p PluginPoint
		if err := rows.Scan(&b, &p.Avg, &p.Min, &p.Max); err != nil {
			return nil, err
		}
		p.T = time.UnixMilli(f + b*stepMs).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// PluginSampleAt is one stored value of a plugin metric at its time.
type PluginSampleAt struct {
	T     time.Time
	Value float64
}

// PluginSamples returns the stored values of one metric of a plugin device
// in [from, to), oldest first.
func (s *Store) PluginSamples(ctx context.Context, deviceID, metric string, from, to time.Time) ([]PluginSampleAt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ts, value FROM plugin_samples
		WHERE device_id = ? AND metric = ? AND ts >= ? AND ts < ? ORDER BY ts`,
		deviceID, metric, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PluginSampleAt
	for rows.Next() {
		var ts int64
		var smp PluginSampleAt
		if err := rows.Scan(&ts, &smp.Value); err != nil {
			return nil, err
		}
		smp.T = time.UnixMilli(ts).UTC()
		out = append(out, smp)
	}
	return out, rows.Err()
}

// FirstPluginSample returns the time of the oldest stored value of one
// metric of a plugin device; ok is false without any (older values may
// have been pruned).
func (s *Store) FirstPluginSample(ctx context.Context, deviceID, metric string) (time.Time, bool, error) {
	return s.pluginSampleBound(ctx, "min", deviceID, metric)
}

// LatestPluginSample returns the time of the newest stored value of one
// metric of a plugin device; ok is false without any.
func (s *Store) LatestPluginSample(ctx context.Context, deviceID, metric string) (time.Time, bool, error) {
	return s.pluginSampleBound(ctx, "max", deviceID, metric)
}

// pluginSampleBound is the min or max (agg) time of a plugin metric's values.
func (s *Store) pluginSampleBound(ctx context.Context, agg, deviceID, metric string) (time.Time, bool, error) {
	var ts sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT `+agg+`(ts) FROM plugin_samples WHERE device_id = ? AND metric = ?`,
		deviceID, metric).Scan(&ts)
	if err != nil || !ts.Valid {
		return time.Time{}, false, err
	}
	return time.UnixMilli(ts.Int64).UTC(), true, nil
}

// PrunePluginSamples deletes plugin samples older than before.
func (s *Store) PrunePluginSamples(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM plugin_samples WHERE ts < ?", before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ClimateMeters returns the HomeWizard meters linked to the plugin devices
// of plugins whose type is not excluded (the climate devices: air
// conditioners, tado, radiators; the caller excludes e.g. the battery).
func (s *Store) ClimateMeters(ctx context.Context, excludeTypes ...string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT m.device_id, p.type FROM plugin_device_meters m
		JOIN plugin_devices d ON d.id = m.plugin_device_id
		JOIN plugins p ON p.id = d.plugin_id ORDER BY m.device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var id, typ string
		if err := rows.Scan(&id, &typ); err != nil {
			return nil, err
		}
		if slices.Contains(excludeTypes, typ) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, rows.Err()
}

// PluginSensors returns, per plugin device id, the plugin device linked to
// it as its external room temperature sensor.
func (s *Store) PluginSensors(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT plugin_device_id, sensor_id FROM plugin_device_sensors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var pd, sensor string
		if err := rows.Scan(&pd, &sensor); err != nil {
			return nil, err
		}
		out[pd] = sensor
	}
	return out, rows.Err()
}

// SetPluginSensor links a room sensor to a plugin device, replacing any
// other; an empty sensorID removes the link.
func (s *Store) SetPluginSensor(ctx context.Context, pluginDeviceID, sensorID string) error {
	if sensorID == "" {
		_, err := s.db.ExecContext(ctx, "DELETE FROM plugin_device_sensors WHERE plugin_device_id = ?", pluginDeviceID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO plugin_device_sensors (plugin_device_id, sensor_id) VALUES (?, ?)
		ON CONFLICT(plugin_device_id) DO UPDATE SET sensor_id = excluded.sensor_id`, pluginDeviceID, sensorID)
	return err
}

// PluginShareAbove returns, per step of [from, to), the share (0..1) of a
// plugin device's samples of one metric that were above min, e.g. the
// part of each hour an air conditioner was on (min 0.5 on its 0/1 value).
func (s *Store) PluginShareAbove(ctx context.Context, deviceID, metric string, min float64, from, to time.Time, step time.Duration) ([]PluginPoint, error) {
	stepMs := max(step.Milliseconds(), 1000)
	f := from.UnixMilli()
	rows, err := s.db.QueryContext(ctx,
		`SELECT (ts - ?) / ? AS b, AVG(CASE WHEN value > ? THEN 1.0 ELSE 0.0 END)
		 FROM plugin_samples WHERE device_id = ? AND metric = ? AND ts >= ? AND ts < ?
		 GROUP BY b ORDER BY b`,
		f, stepMs, min, deviceID, metric, f, to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PluginPoint{}
	for rows.Next() {
		var b int64
		var p PluginPoint
		if err := rows.Scan(&b, &p.Avg); err != nil {
			return nil, err
		}
		p.T = time.UnixMilli(f + b*stepMs).UTC()
		p.Min, p.Max = p.Avg, p.Avg
		out = append(out, p)
	}
	return out, rows.Err()
}

// PluginShareWith is PluginShareAbove for the samples of metric above min
// that were taken together with a sample of withMetric (the same reading)
// whose value is with; with nil counts those without such a sample. E.g.
// the part of each hour an air conditioner was on and heating.
func (s *Store) PluginShareWith(ctx context.Context, deviceID, metric string, min float64, withMetric string, with *float64, from, to time.Time, step time.Duration) ([]PluginPoint, error) {
	stepMs := max(step.Milliseconds(), 1000)
	f := from.UnixMilli()
	cond := "w.value IS NULL"
	args := []any{f, stepMs, min}
	if with != nil {
		cond = "w.value = ?"
		args = append(args, *with)
	}
	args = append(args, withMetric, deviceID, metric, f, to.UnixMilli())
	rows, err := s.db.QueryContext(ctx,
		`SELECT (a.ts - ?) / ? AS b, AVG(CASE WHEN a.value > ? AND `+cond+` THEN 1.0 ELSE 0.0 END)
		 FROM plugin_samples a
		 LEFT JOIN plugin_samples w ON w.device_id = a.device_id AND w.ts = a.ts AND w.metric = ?
		 WHERE a.device_id = ? AND a.metric = ? AND a.ts >= ? AND a.ts < ?
		 GROUP BY b ORDER BY b`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PluginPoint{}
	for rows.Next() {
		var b int64
		var p PluginPoint
		if err := rows.Scan(&b, &p.Avg); err != nil {
			return nil, err
		}
		p.T = time.UnixMilli(f + b*stepMs).UTC()
		p.Min, p.Max = p.Avg, p.Avg
		out = append(out, p)
	}
	return out, rows.Err()
}
