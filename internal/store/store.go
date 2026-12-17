// Package store persists devices and measurement history in SQLite.
package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure Go SQLite driver
)

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
	// aead encrypts plugin configs (passwords, keys) when UseKey was
	// called; see secret.go.
	aead cipher.AEAD
}

// Open opens (and creates or migrates) the database file.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// The database holds device tokens. Create it owner-only before SQLite
	// opens it: SQLite gives the -wal and -shm files it creates the mode of
	// the database file. Files of older versions are tightened too.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite has a single writer; keeps things simple
	s := &Store{db: db}
	if err := s.migrate(context.Background(), path); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: migrate: %w", err)
	}
	// Idempotent safety net for the plugin tables. Migration 9 creates them,
	// but a database advanced to the same user_version by a different branch's
	// migration 9 (the alerts branch adds rules/push_subscriptions there) would
	// otherwise never get them: the counter is already at 9, so migration 9
	// never runs. CREATE TABLE IF NOT EXISTS closes that gap without touching
	// the version or any existing data. See docs/PLUGINS.md.
	if err := s.ensurePluginSchema(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: plugin schema: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

var migrations = []string{
	// 1: initial schema
	`CREATE TABLE devices (
		id            TEXT PRIMARY KEY,
		serial        TEXT NOT NULL DEFAULT '',
		name          TEXT NOT NULL DEFAULT '',
		product_type  TEXT NOT NULL DEFAULT '',
		product_name  TEXT NOT NULL DEFAULT '',
		firmware      TEXT NOT NULL DEFAULT '',
		host          TEXT NOT NULL,
		v2_host       TEXT NOT NULL DEFAULT '',
		api_version   INTEGER NOT NULL DEFAULT 1,
		token         TEXT NOT NULL DEFAULT '',
		v2_available  INTEGER NOT NULL DEFAULT 0,
		enabled       INTEGER NOT NULL DEFAULT 1,
		source        TEXT NOT NULL DEFAULT 'manual',
		created_at    INTEGER NOT NULL,
		updated_at    INTEGER NOT NULL
	);
	CREATE TABLE minute_samples (
		device_id   TEXT NOT NULL,
		minute      INTEGER NOT NULL,
		samples     INTEGER NOT NULL,
		rate_avg REAL,
		rate_min REAL,
		rate_max REAL,
		last_ms     INTEGER NOT NULL,
		import_kwh  REAL,
		export_kwh  REAL,
		gas_m3      REAL,
		water_m3    REAL,
		soc_pct     REAL,
		PRIMARY KEY (device_id, minute)
	) WITHOUT ROWID;
	CREATE TABLE quarter_hours (
		device_id  TEXT NOT NULL,
		start      INTEGER NOT NULL,
		import_kwh REAL,
		export_kwh REAL,
		gas_m3     REAL,
		water_m3   REAL,
		quality    TEXT NOT NULL,
		coverage   REAL NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (device_id, start)
	) WITHOUT ROWID;`,
	// 2: provenance of quarter hours (measured by the gateway or imported)
	`ALTER TABLE quarter_hours ADD COLUMN source TEXT NOT NULL DEFAULT 'measured';`,
	// 3: market prices per delivery period
	`CREATE TABLE prices (
		market     TEXT NOT NULL,
		start      INTEGER NOT NULL,
		duration_s INTEGER NOT NULL,
		eur_mwh    REAL NOT NULL,
		source     TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (market, start)
	) WITHOUT ROWID;`,
	// 4: prices of other commodities (gas per m³): the unit follows the market
	`ALTER TABLE prices RENAME COLUMN eur_mwh TO price;`,
	// 5: energy contracts (the contract itself is JSON, see package costs)
	`CREATE TABLE contracts (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		start_date TEXT NOT NULL UNIQUE,
		data       TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,
	// 6: what-if contracts to compare costs with (JSON, see package costs)
	`CREATE TABLE scenarios (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		data       TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,
	// 7: water contracts, a timeline of their own next to the energy ones
	`CREATE TABLE water_contracts (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		start_date TEXT NOT NULL UNIQUE,
		data       TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,
	// 8: grid quality: per-phase voltage, current and power per minute (pruned
	// like minute_samples) with the meter's event counters, and the events
	// derived from those counters (kept forever)
	`CREATE TABLE grid_minutes (
		device_id TEXT NOT NULL,
		minute    INTEGER NOT NULL,
		last_ms   INTEGER NOT NULL,
		v1_min REAL, v1_avg REAL, v1_max REAL, i1_max REAL, p1_avg REAL,
		v2_min REAL, v2_avg REAL, v2_max REAL, i2_max REAL, p2_avg REAL,
		v3_min REAL, v3_avg REAL, v3_max REAL, i3_max REAL, p3_avg REAL,
		sag_l1 REAL, sag_l2 REAL, sag_l3 REAL,
		swell_l1 REAL, swell_l2 REAL, swell_l3 REAL,
		fail_any REAL, fail_long REAL,
		PRIMARY KEY (device_id, minute)
	) WITHOUT ROWID;
	CREATE TABLE grid_events (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		device_id TEXT NOT NULL,
		kind      TEXT NOT NULL,
		phase     INTEGER NOT NULL,
		count     INTEGER NOT NULL,
		since_ms  INTEGER NOT NULL,
		at_ms     INTEGER NOT NULL
	);
	CREATE INDEX grid_events_device_at ON grid_events (device_id, at_ms);`,
	// 9: generic plugins and their devices (read-only integrations next to the
	// HomeWizard energy core; config is JSON, see package plugin). IF NOT
	// EXISTS so this stays consistent with store.ensurePluginSchema, the
	// safety net that creates the same tables on a database advanced to this
	// version by another branch's migration 9 (see docs/PLUGINS.md).
	`CREATE TABLE IF NOT EXISTS plugins (
		id         TEXT PRIMARY KEY,
		type       TEXT NOT NULL,
		name       TEXT NOT NULL DEFAULT '',
		config     TEXT NOT NULL DEFAULT '{}',
		enabled    INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS plugin_devices (
		id         TEXT PRIMARY KEY,
		plugin_id  TEXT NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
		name       TEXT NOT NULL DEFAULT '',
		address    TEXT NOT NULL DEFAULT '',
		config     TEXT NOT NULL DEFAULT '{}',
		enabled    INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS plugin_devices_plugin ON plugin_devices (plugin_id);`,
	// 10: alert rules (JSON, see package rules) with whether they may fire,
	// and the Web Push subscriptions of the PWA installs that get alerts.
	// IF NOT EXISTS because a database that ran the alerts branch's own
	// migration 9 already has these; this renumbered copy must be a no-op
	// there (plugins is 9 on main, so alerts moved to 10 on merge). See
	// docs/PLUGINS.md.
	`CREATE TABLE IF NOT EXISTS rules (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		data       TEXT NOT NULL,
		armed      INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS push_subscriptions (
		endpoint   TEXT PRIMARY KEY,
		p256dh     TEXT NOT NULL,
		auth       TEXT NOT NULL,
		label      TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);`,
	// 11: HomeWizard meters (sockets, kWh meters) that measure a plugin
	// device (e.g. the indoor and outdoor unit of an air conditioner), and
	// the numeric metrics of plugin devices over time (pruned like
	// minute_samples) for the history next to the meters' usage
	`CREATE TABLE plugin_device_meters (
		plugin_device_id TEXT NOT NULL REFERENCES plugin_devices(id) ON DELETE CASCADE,
		device_id        TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
		PRIMARY KEY (plugin_device_id, device_id)
	);
	CREATE TABLE plugin_samples (
		device_id TEXT NOT NULL REFERENCES plugin_devices(id) ON DELETE CASCADE,
		metric    TEXT NOT NULL,
		ts        INTEGER NOT NULL,
		value     REAL NOT NULL,
		PRIMARY KEY (device_id, metric, ts)
	) WITHOUT ROWID;`,
	// 12: tabs of their own for plugin devices (at most a few, named by the
	// user); a device without a tab shows on the default Klimaat tab
	`CREATE TABLE plugin_tabs (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		name     TEXT NOT NULL,
		position INTEGER NOT NULL DEFAULT 0
	);
	ALTER TABLE plugin_devices ADD COLUMN tab_id INTEGER REFERENCES plugin_tabs(id) ON DELETE SET NULL;`,
	// 13: one meter per plugin device (a meter may still measure several
	// devices, e.g. air conditioner units on one group): keep the first
	// linked meter, and none for tado rooms, which use no electricity
	`DELETE FROM plugin_device_meters WHERE rowid NOT IN (
		SELECT MIN(rowid) FROM plugin_device_meters GROUP BY plugin_device_id);
	DELETE FROM plugin_device_meters WHERE plugin_device_id IN (
		SELECT d.id FROM plugin_devices d JOIN plugins p ON p.id = d.plugin_id WHERE p.type = 'tado');
	CREATE UNIQUE INDEX plugin_device_meters_one ON plugin_device_meters (plugin_device_id);`,

	// 14: show the meter readings (totals per tariff, gas, water) on a
	// device's card on Live
	`ALTER TABLE devices ADD COLUMN show_counters INTEGER NOT NULL DEFAULT 0;`,

	// 15: the user's own dashboard tiles with values, charts and controls
	// of plugin devices; items is a JSON array checked by the server
	`CREATE TABLE dashboard_tiles (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		name     TEXT NOT NULL,
		position INTEGER NOT NULL DEFAULT 0,
		size     TEXT NOT NULL DEFAULT 'small',
		items    TEXT NOT NULL DEFAULT '[]'
	);`,

	// 15: the form of a dashboard tile (how its values are laid out)
	`ALTER TABLE dashboard_tiles ADD COLUMN style TEXT NOT NULL DEFAULT 'value';`,

	// 17: where an automation with wait or regulate actions is (JSON, see
	// package rules), so a restart goes on where it was
	`CREATE TABLE rule_runs (
		rule_id    INTEGER PRIMARY KEY,
		data       TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,

	// 18: heating via mijn.ista.nl (see docs/ISTA.md): addresses, settlement
	// periods, services, radiators, their factors per period, readings per
	// radiator per day (cumulative within the period), totals and building
	// average per day, months, the last raw answer per call, sync state and
	// the ista contracts per period
	`CREATE TABLE ista_addresses (
		cuid       TEXT PRIMARY KEY,
		account    TEXT NOT NULL,
		address    TEXT NOT NULL DEFAULT '',
		zip        TEXT NOT NULL DEFAULT '',
		city       TEXT NOT NULL DEFAULT '',
		move_in    TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE ista_periods (
		cuid  TEXT NOT NULL,
		y         INTEGER NOT NULL,
		start_day TEXT NOT NULL,
		end_day   TEXT NOT NULL,
		ta        REAL,
		PRIMARY KEY (cuid, y)
	);
	CREATE TABLE ista_services (
		cuid        TEXT NOT NULL,
		service_id  INTEGER NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		meter_type  TEXT NOT NULL DEFAULT '',
		unit        TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (cuid, service_id)
	);
	CREATE TABLE ista_meters (
		meter_id   INTEGER PRIMARY KEY,
		cuid       TEXT NOT NULL,
		service_id INTEGER NOT NULL,
		rad_nr     INTEGER NOT NULL DEFAULT 0,
		position   TEXT NOT NULL DEFAULT '',
		meter_nr   INTEGER NOT NULL DEFAULT 0,
		art_nr     INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE ista_meter_periods (
		meter_id      INTEGER NOT NULL,
		y             INTEGER NOT NULL,
		calc_factor   REAL NOT NULL,
		reduction     REAL NOT NULL,
		multiply      REAL NOT NULL,
		transfer_loss REAL NOT NULL,
		begin_value   REAL NOT NULL,
		PRIMARY KEY (meter_id, y)
	);
	CREATE TABLE ista_readings (
		meter_id   INTEGER NOT NULL,
		day        TEXT NOT NULL,
		y          INTEGER NOT NULL,
		c_value    REAL NOT NULL,
		cc_value   REAL NOT NULL,
		ccd_value  REAL NOT NULL,
		end_value  REAL NOT NULL,
		estimated  INTEGER NOT NULL DEFAULT 0,
		fetched_at INTEGER NOT NULL,
		PRIMARY KEY (meter_id, day)
	);
	CREATE TABLE ista_days (
		cuid           TEXT NOT NULL,
		day            TEXT NOT NULL,
		y              INTEGER NOT NULL,
		total_now      REAL NOT NULL,
		building_avg   REAL,
		estimated      INTEGER NOT NULL DEFAULT 0,
		fetched_at     INTEGER NOT NULL,
		avg_fetched_at INTEGER,
		PRIMARY KEY (cuid, day)
	);
	CREATE TABLE ista_months (
		cuid         TEXT NOT NULL,
		service_id   INTEGER NOT NULL,
		year         INTEGER NOT NULL,
		month        INTEGER NOT NULL,
		total        REAL NOT NULL,
		building_avg REAL,
		approx       INTEGER NOT NULL DEFAULT 0,
		avg_temp     REAL,
		fetched_at   INTEGER NOT NULL,
		PRIMARY KEY (cuid, service_id, year, month)
	);
	CREATE TABLE ista_raw (
		endpoint   TEXT NOT NULL,
		key        TEXT NOT NULL,
		fetched_at INTEGER NOT NULL,
		body       TEXT NOT NULL,
		PRIMARY KEY (endpoint, key)
	);
	CREATE TABLE ista_sync (
		account TEXT PRIMARY KEY,
		data    TEXT NOT NULL
	);
	CREATE TABLE ista_contracts (
		cuid       TEXT NOT NULL,
		y          INTEGER NOT NULL,
		data       TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (cuid, y)
	);`,

	// 19: e-mail (one row: the SMTP settings, sealed like plugin configs)
	// and scheduled reports (JSON, see package report) with the last period
	// sent, so a restart neither repeats nor skips one
	`CREATE TABLE mail_settings (
		id     INTEGER PRIMARY KEY CHECK (id = 1),
		config TEXT NOT NULL
	);
	CREATE TABLE report_schedules (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		data        TEXT NOT NULL,
		last_period TEXT NOT NULL DEFAULT '',
		last_at     INTEGER NOT NULL DEFAULT 0,
		last_error  TEXT NOT NULL DEFAULT ''
	);`,

	// 20: small settings by key (JSON values), e.g. the forecast settings
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,

	// 21: when an automation regulated (end_ms NULL: it still does), so the
	// chart of a rule shows its own regulating, not that of another rule on
	// the same device
	`CREATE TABLE rule_regulate_periods (
		rule_id  INTEGER NOT NULL,
		start_ms INTEGER NOT NULL,
		end_ms   INTEGER
	);
	CREATE INDEX rule_regulate_periods_rule ON rule_regulate_periods (rule_id, start_ms);`,

	// 22: a scheduled report sent on time without heating (ista had not
	// measured the period yet) remembers the period whose heating report
	// still has to follow, with its own last attempt, so a restart neither
	// drops nor repeats it
	`ALTER TABLE report_schedules ADD COLUMN heating_period TEXT NOT NULL DEFAULT '';
	ALTER TABLE report_schedules ADD COLUMN heating_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE report_schedules ADD COLUMN heating_error TEXT NOT NULL DEFAULT '';`,

	// 23: the tariff the P1 meter itself registered: its T1 (low, "dal")
	// counters per minute, and per quarter hour the part of the import and
	// export that the meter counted at the low tariff (holidays included)
	`ALTER TABLE minute_samples ADD COLUMN import_low_kwh REAL;
	ALTER TABLE minute_samples ADD COLUMN export_low_kwh REAL;
	ALTER TABLE quarter_hours ADD COLUMN import_low_kwh REAL;
	ALTER TABLE quarter_hours ADD COLUMN export_low_kwh REAL;`,

	// 24: when a device (HomeWizard or plugin) did not respond (end_ms NULL:
	// it still does not); cut: the gateway stopped during it, so its end is
	// when the gateway stopped, not when the device came back
	`CREATE TABLE device_outages (
		device_id TEXT NOT NULL,
		start_ms  INTEGER NOT NULL,
		end_ms    INTEGER,
		cut       INTEGER NOT NULL DEFAULT 0,
		message   TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX device_outages_device ON device_outages (device_id, start_ms);`,

	// 25: an outage the user confirmed as read (the overview of outages and
	// the notice on the dashboard)
	`ALTER TABLE device_outages ADD COLUMN ack INTEGER NOT NULL DEFAULT 0;`,

	// 26: messages for the user about something that went wrong (a report
	// not mailed, a backup failed, ...), with when it first and last
	// happened and how often while unread; ack: confirmed as read
	`CREATE TABLE notices (
		id       INTEGER PRIMARY KEY,
		kind     TEXT NOT NULL,
		subject  TEXT NOT NULL DEFAULT '',
		title    TEXT NOT NULL,
		text     TEXT NOT NULL DEFAULT '',
		first_ms INTEGER NOT NULL,
		last_ms  INTEGER NOT NULL,
		count    INTEGER NOT NULL DEFAULT 1,
		ack      INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX notices_last ON notices (last_ms);`,

	// 27: whether a manual action (an automation started by hand, from the
	// dashboard) is switched on
	`ALTER TABLE rules ADD COLUMN active INTEGER NOT NULL DEFAULT 0;`,

	// 28: the daily mean temperature of a KNMI weather station (°C), for
	// degree days
	`CREATE TABLE weather_days (
		station INTEGER NOT NULL,
		day     TEXT NOT NULL,
		temp_c  REAL NOT NULL,
		PRIMARY KEY (station, day)
	) WITHOUT ROWID;`,

	// 29: the external room temperature sensor of a plugin device (an air
	// conditioner's tado room), used before the device's own sensor
	`CREATE TABLE plugin_device_sensors (
		plugin_device_id TEXT PRIMARY KEY REFERENCES plugin_devices(id) ON DELETE CASCADE,
		sensor_id        TEXT NOT NULL REFERENCES plugin_devices(id) ON DELETE CASCADE
	);`,

	// 30: household appliances of the energy advice (see package
	// appliance): the user's configuration, the meters that measured them
	// (half-open periods), the observed moments of use (measured cycles and
	// registrations, with the user's judgement), what each local day was
	// measured, and the published learned profile with its learning state
	// (revision, epoch, dirty range and watermark)
	`CREATE TABLE appliances (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		type       TEXT NOT NULL,
		config     TEXT NOT NULL DEFAULT '{}',
		learning   TEXT NOT NULL DEFAULT 'on',
		learn_from INTEGER NOT NULL,
		revision   INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX appliances_name ON appliances (name COLLATE NOCASE);
	CREATE TABLE appliance_sources (
		appliance_id TEXT NOT NULL REFERENCES appliances(id) ON DELETE CASCADE,
		device_id    TEXT NOT NULL,
		shared       INTEGER NOT NULL DEFAULT 0,
		from_s       INTEGER NOT NULL,
		to_s         INTEGER,
		PRIMARY KEY (appliance_id, from_s)
	);
	CREATE INDEX appliance_sources_device ON appliance_sources (device_id);
	CREATE TABLE appliance_events (
		id           TEXT PRIMARY KEY,
		appliance_id TEXT NOT NULL REFERENCES appliances(id) ON DELETE CASCADE,
		origin       TEXT NOT NULL,
		start        INTEGER NOT NULL,
		end_s        INTEGER NOT NULL,
		kwh          REAL,
		shape        TEXT,
		device_id    TEXT,
		quality      TEXT NOT NULL DEFAULT '',
		user_state   TEXT NOT NULL DEFAULT 'none',
		user_start   INTEGER,
		user_end     INTEGER,
		user_kwh     REAL,
		merged_into  TEXT,
		orphan       INTEGER NOT NULL DEFAULT 0,
		created_at   INTEGER NOT NULL,
		UNIQUE (appliance_id, origin, start)
	);
	CREATE INDEX appliance_events_start ON appliance_events (appliance_id, start);
	CREATE TABLE appliance_coverage (
		appliance_id TEXT NOT NULL REFERENCES appliances(id) ON DELETE CASCADE,
		day          TEXT NOT NULL,
		measured     TEXT NOT NULL,
		active       TEXT NOT NULL,
		kwh          REAL NOT NULL DEFAULT 0,
		dropped      INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (appliance_id, day)
	) WITHOUT ROWID;
	CREATE TABLE appliance_profiles (
		appliance_id TEXT PRIMARY KEY REFERENCES appliances(id) ON DELETE CASCADE,
		revision     INTEGER NOT NULL DEFAULT 0,
		epoch        INTEGER NOT NULL DEFAULT 0,
		dirty_from   INTEGER,
		dirty_seq    INTEGER NOT NULL DEFAULT 0,
		analysed_to  INTEGER NOT NULL DEFAULT 0,
		profile      TEXT NOT NULL DEFAULT '',
		analysed_at  INTEGER
	);`,

	// 31: the user's explicit feedback on an advice, per appliance and day
	// (the last verdict counts; pruned after a year and a month)
	`CREATE TABLE advice_feedback (
		appliance_id TEXT NOT NULL REFERENCES appliances(id) ON DELETE CASCADE,
		day          TEXT NOT NULL,
		verdict      TEXT NOT NULL,
		at           INTEGER NOT NULL,
		PRIMARY KEY (appliance_id, day)
	) WITHOUT ROWID;`,

	// 32: the learning generation of an appliance (SA R4): bumped whenever
	// learning starts over (meter, type or usage, re-analysis, reset), so a
	// reader uses a published profile only when it was learned in the
	// current generation. A profile published before has no learn_epoch
	// (read as 0): it is current (0) only when it was published on the
	// profile row's current epoch; otherwise the generation starts at 1 and
	// the profile waits for the next analysis.
	`ALTER TABLE appliances ADD COLUMN learn_epoch INTEGER NOT NULL DEFAULT 0;
	UPDATE appliances SET learn_epoch = coalesce((SELECT CASE WHEN json_valid(p.profile)
		THEN CASE WHEN json_extract(p.profile, '$.epoch') = p.epoch THEN 0 ELSE 1 END ELSE 0 END
		FROM appliance_profiles p WHERE p.appliance_id = appliances.id), 0);`,

	// 33: activity of an appliance from a plugin device's on/off history
	// (SA R5): the mode of an activity moment (heat, cool, other; '' for
	// any other event), and per day the minutes its own meter measured
	// completely ('' for the rows before: the same as measured, which then
	// came from that meter)
	`ALTER TABLE appliance_events ADD COLUMN mode TEXT NOT NULL DEFAULT '';
	ALTER TABLE appliance_coverage ADD COLUMN metered TEXT NOT NULL DEFAULT '';`,

	// 34: weather forecasts (#181): one revision per fetched forecast of a
	// location (kept 30 days; AUTOINCREMENT so a revision number is never
	// used twice), its hours (0-48 h per revision, the latest keeps all),
	// and the requests per weather source and local day (the daily cap)
	`CREATE TABLE weather_forecasts (
		revision   INTEGER PRIMARY KEY AUTOINCREMENT,
		location   TEXT NOT NULL,
		source     TEXT NOT NULL,
		model      TEXT NOT NULL DEFAULT '',
		issued_at  INTEGER NOT NULL,
		fetched_at INTEGER NOT NULL,
		fields     TEXT NOT NULL DEFAULT '[]',
		current    TEXT NOT NULL DEFAULT '',
		days       TEXT NOT NULL DEFAULT '[]'
	);
	CREATE INDEX weather_forecasts_location ON weather_forecasts (location, fetched_at);
	CREATE TABLE weather_forecast_hours (
		revision    INTEGER NOT NULL REFERENCES weather_forecasts(revision) ON DELETE CASCADE,
		valid_at    INTEGER NOT NULL,
		temp_c      REAL,
		feels_c     REAL,
		precip_mm   REAL,
		precip_prob REAL,
		code        INTEGER,
		cloud_pct   REAL,
		wind_ms     REAL,
		wind_dir    REAL,
		gust_ms     REAL,
		rh          REAL,
		rad_wm2     REAL,
		PRIMARY KEY (revision, valid_at)
	) WITHOUT ROWID;
	CREATE TABLE weather_requests (
		source TEXT NOT NULL,
		day    TEXT NOT NULL,
		n      INTEGER NOT NULL,
		PRIMARY KEY (source, day)
	) WITHOUT ROWID;`,

	// 35: the hourly weather history of a location (#181), kept forever:
	// the hour ending at 'at' (UTC seconds), measured at a KNMI station or
	// a model value (the first hours of a forecast run) where nothing is
	// measured; a measurement replaces a model value, never the other way
	// round
	`CREATE TABLE weather_hours (
		location   TEXT NOT NULL,
		at         INTEGER NOT NULL,
		temp_c     REAL,
		rad_wm2    REAL,
		wind_ms    REAL,
		rh         REAL,
		origin     TEXT NOT NULL,
		source     TEXT NOT NULL,
		fetched_at INTEGER NOT NULL,
		PRIMARY KEY (location, at)
	) WITHOUT ROWID;`,
	// 36: where a stored day mean came from: the KNMI script endpoint (all
	// days stored so far) or the KNMI Data Platform
	`ALTER TABLE weather_days ADD COLUMN source TEXT NOT NULL DEFAULT 'knmi-script';`,
	// 37: the official weather warnings (CAP messages via MeteoAlarm) per
	// location, with when each was last seen and when the location was last
	// checked successfully: "no warnings" only counts after a recent check
	`CREATE TABLE weather_alerts (
		location    TEXT NOT NULL,
		identifier  TEXT NOT NULL,
		source      TEXT NOT NULL,
		sender      TEXT NOT NULL DEFAULT '',
		sender_name TEXT NOT NULL DEFAULT '',
		msg_type    TEXT NOT NULL,
		sent        INTEGER NOT NULL,
		onset       INTEGER,
		expires     INTEGER NOT NULL,
		level       INTEGER NOT NULL,
		color       TEXT NOT NULL DEFAULT '',
		type        TEXT NOT NULL DEFAULT '',
		event       TEXT NOT NULL DEFAULT '',
		headline    TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		instruction TEXT NOT NULL DEFAULT '',
		area_desc   TEXT NOT NULL DEFAULT '',
		web         TEXT NOT NULL DEFAULT '',
		refs        TEXT NOT NULL DEFAULT '',
		last_seen   INTEGER NOT NULL,
		cancelled   INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (location, identifier)
	) WITHOUT ROWID;
	CREATE TABLE weather_alert_checks (
		location   TEXT PRIMARY KEY,
		checked_at INTEGER NOT NULL
	) WITHOUT ROWID;`,
	// 38: thermal zones of the climate advice (#181, see package thermal):
	// the user's configuration (sources, comfort, manual and pinned values,
	// coupling), which room sensor counted when (half-open periods), the
	// episodes learned from (passive cooling, heating and cooling per
	// source, with their figures in detail), and the published response
	// profile with its learning state (revision, epoch, dirty range and
	// watermark)
	`CREATE TABLE thermal_zones (
		id          TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		config      TEXT NOT NULL DEFAULT '{}',
		learning    TEXT NOT NULL DEFAULT 'on',
		learn_from  INTEGER NOT NULL,
		learn_epoch INTEGER NOT NULL DEFAULT 0,
		revision    INTEGER NOT NULL DEFAULT 1,
		created_at  INTEGER NOT NULL,
		updated_at  INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX thermal_zones_name ON thermal_zones (name COLLATE NOCASE);
	CREATE TABLE thermal_zone_sensors (
		zone_id          TEXT NOT NULL REFERENCES thermal_zones(id) ON DELETE CASCADE,
		plugin_device_id TEXT NOT NULL,
		from_s           INTEGER NOT NULL,
		to_s             INTEGER,
		PRIMARY KEY (zone_id, from_s)
	);
	CREATE TABLE thermal_episodes (
		zone_id TEXT NOT NULL REFERENCES thermal_zones(id) ON DELETE CASCADE,
		kind    TEXT NOT NULL,
		source  TEXT NOT NULL DEFAULT '',
		start   INTEGER NOT NULL,
		end_s   INTEGER NOT NULL,
		t_start REAL NOT NULL,
		t_end   REAL NOT NULL,
		t_out   REAL,
		kwh     REAL,
		quality TEXT NOT NULL DEFAULT '',
		epoch   INTEGER NOT NULL DEFAULT 0,
		detail  TEXT NOT NULL DEFAULT '{}',
		PRIMARY KEY (zone_id, kind, source, start)
	) WITHOUT ROWID;
	CREATE INDEX thermal_episodes_start ON thermal_episodes (zone_id, start);
	CREATE TABLE thermal_profiles (
		zone_id     TEXT PRIMARY KEY REFERENCES thermal_zones(id) ON DELETE CASCADE,
		revision    INTEGER NOT NULL DEFAULT 0,
		epoch       INTEGER NOT NULL DEFAULT 0,
		dirty_from  INTEGER,
		dirty_seq   INTEGER NOT NULL DEFAULT 0,
		analysed_to INTEGER NOT NULL DEFAULT 0,
		profile     TEXT NOT NULL DEFAULT '',
		analysed_at INTEGER
	);`,
	// 39: the recorded climate prognoses and strategy forecasts of the
	// thermal zones with the revisions of their inputs (weather, profile,
	// prices), and their evaluation against what was measured afterwards
	`CREATE TABLE climate_forecasts (
		id                INTEGER PRIMARY KEY AUTOINCREMENT,
		zone_id           TEXT NOT NULL REFERENCES thermal_zones(id) ON DELETE CASCADE,
		issued_at         INTEGER NOT NULL,
		kind              TEXT NOT NULL,
		strategy          TEXT NOT NULL DEFAULT '',
		weather_revision  INTEGER,
		weather_issued_at INTEGER,
		weather_source    TEXT NOT NULL DEFAULT '',
		profile_revision  INTEGER NOT NULL DEFAULT 0,
		price_revision    TEXT NOT NULL DEFAULT '',
		plan              TEXT NOT NULL DEFAULT '[]',
		series            TEXT NOT NULL DEFAULT '{}',
		expected_kwh      REAL,
		expected_cost     REAL,
		gate              TEXT NOT NULL DEFAULT '',
		gate_reason       TEXT NOT NULL DEFAULT '',
		input_hash        TEXT NOT NULL,
		horizon_end       INTEGER NOT NULL,
		created_at        INTEGER NOT NULL
	);
	CREATE INDEX climate_forecasts_zone ON climate_forecasts (zone_id, issued_at);
	CREATE INDEX climate_forecasts_hash ON climate_forecasts (zone_id, input_hash);
	CREATE TABLE climate_outcomes (
		forecast_id     INTEGER PRIMARY KEY REFERENCES climate_forecasts(id) ON DELETE CASCADE,
		evaluated_at    INTEGER NOT NULL,
		executed        TEXT NOT NULL,
		temp_err        TEXT NOT NULL DEFAULT '{}',
		band_hits       TEXT NOT NULL DEFAULT '{}',
		target_hit      INTEGER,
		energy_measured REAL,
		cost_measured   REAL,
		coverage        REAL
	);`,
	// Immutable RuneFlow releases. One payload per generation, never a market price.
	`CREATE TABLE runeflow (
		generated INTEGER PRIMARY KEY,
		fetched INTEGER NOT NULL,
		issue_day TEXT NOT NULL,
		payload BLOB NOT NULL
	);`,
}

// migrate brings the schema up to date. Before changing an existing
// database it writes a copy to <path>.v<old version>.bak, so an update that
// goes wrong can be undone by putting that file back. A database written by
// a newer version is refused rather than used with an older schema.
func (s *Store) migrate(ctx context.Context, path string) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database heeft schemaversie %d, dit programma kent tot en met %d: installeer de nieuwere versie van hwlocal", version, len(migrations))
	}
	if version > 0 && version < len(migrations) {
		backup := fmt.Sprintf("%s.v%d.bak", path, version)
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
				return fmt.Errorf("backup voor migratie: %w", err)
			}
			if err := os.Chmod(backup, 0o600); err != nil {
				return err
			}
		}
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Device is a configured HomeWizard device.
type Device struct {
	ID          string
	Serial      string
	Name        string
	ProductType string
	ProductName string
	Firmware    string
	Host        string
	// V2Host is the address of the API v2 (HTTPS) endpoint, when known.
	V2Host      string
	APIVersion  int
	Token       string
	V2Available bool
	Enabled     bool
	Source      string
	// ShowCounters shows the meter readings on the device's card on Live.
	ShowCounters bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ErrNotFound is returned when a device does not exist.
var ErrNotFound = errors.New("store: not found")

const deviceColumns = `id, serial, name, product_type, product_name, firmware, host, v2_host, api_version,
	token, v2_available, enabled, source, show_counters, created_at, updated_at`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var created, updated int64
	err := row.Scan(&d.ID, &d.Serial, &d.Name, &d.ProductType, &d.ProductName, &d.Firmware,
		&d.Host, &d.V2Host, &d.APIVersion, &d.Token, &d.V2Available, &d.Enabled, &d.Source, &d.ShowCounters, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.CreatedAt = time.UnixMilli(created).UTC()
	d.UpdatedAt = time.UnixMilli(updated).UTC()
	return d, err
}

// Devices returns all devices ordered by creation.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+deviceColumns+" FROM devices ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Device returns one device.
func (s *Store) Device(ctx context.Context, id string) (Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM devices WHERE id = ?", id))
}

// SaveDevice inserts or updates a device.
func (s *Store) SaveDevice(ctx context.Context, d Device) error {
	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO devices (`+deviceColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET serial=excluded.serial, name=excluded.name,
			product_type=excluded.product_type, product_name=excluded.product_name,
			firmware=excluded.firmware, host=excluded.host, v2_host=excluded.v2_host, api_version=excluded.api_version,
			token=excluded.token, v2_available=excluded.v2_available, enabled=excluded.enabled,
			source=excluded.source, show_counters=excluded.show_counters, updated_at=excluded.updated_at`,
		d.ID, d.Serial, d.Name, d.ProductType, d.ProductName, d.Firmware, d.Host, d.V2Host, d.APIVersion,
		d.Token, d.V2Available, d.Enabled, d.Source, d.ShowCounters, d.CreatedAt.UnixMilli(), now.UnixMilli())
	return err
}

// DeleteDevice removes a device and, if purge is set, its history.
func (s *Store) DeleteDevice(ctx context.Context, id string, purge bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "DELETE FROM devices WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if purge {
		if _, err := tx.ExecContext(ctx, "DELETE FROM minute_samples WHERE device_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM quarter_hours WHERE device_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM grid_minutes WHERE device_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM grid_events WHERE device_id = ?", id); err != nil {
			return err
		}
	}
	if err := pruneOutages(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}
