package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/forecast"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin/hwbattery"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// newWeather is the weather of the station chosen in the forecast settings:
// the KNMI days of the degree days, and the forecast, warnings and rain
// nowcast of the weather location (the station, or the user's place
// looked up by postcode), each source behind its adapter with its daily
// cap (the gateway runs it to fetch; a report on its own only reads).
// HWLOCAL_*_URL point a source at the simulator.
func newWeather(st *store.Store, loc *time.Location, fs *forecast.Service, log *slog.Logger) *weather.Service {
	forecasts := &weather.Budget{Name: "openmeteo", Cap: weather.ForecastCap, Store: st, Loc: loc}
	hours := &weather.Budget{Name: "knmi-hours", Cap: weather.HoursCap, Store: st, Loc: loc}
	alerts := &weather.Budget{Name: "meteoalarm", Cap: weather.AlertsCap, Store: st, Loc: loc}
	rain := &weather.Budget{Name: "buienradar", Cap: weather.NowcastCap, Store: st, Loc: loc}
	lookups := &weather.Budget{Name: "pdok", Cap: weather.LookupCap, Store: st, Loc: loc}
	svc := &weather.Service{
		Store: st, Log: log, Loc: loc,
		Station:        func(ctx context.Context) int { set, _ := fs.Load(ctx); return set.Station() },
		Enabled:        func(ctx context.Context) bool { set, _ := fs.Load(ctx); return set.WeatherOn() },
		Forecasts:      &weather.OpenMeteo{BaseURL: os.Getenv("HWLOCAL_OPENMETEO_URL"), HTTP: forecasts.Client()},
		ForecastBudget: forecasts,
		ForecastOn:     func(ctx context.Context) bool { set, _ := fs.Load(ctx); return set.ForecastOn() },
		HoursBudget:    hours,
		Alerts:         &weather.MeteoAlarm{BaseURL: os.Getenv("HWLOCAL_METEOALARM_URL"), HTTP: alerts.Client(), State: st},
		AlertsBudget:   alerts,
		AlertsOn:       func(ctx context.Context) bool { set, _ := fs.Load(ctx); return set.AlertsOn() },
		Rain:           &weather.Buienradar{BaseURL: os.Getenv("HWLOCAL_BUIENRADAR_URL"), HTTP: rain.Client()},
		RainBudget:     rain,
		RainOn:         func(ctx context.Context) bool { set, _ := fs.Load(ctx); return set.NowcastOn() },
		Geocoder:       &weather.PDOK{BaseURL: os.Getenv("HWLOCAL_PDOK_URL"), HTTP: lookups.Client()},
	}
	// the days of the degree days and the measured hours: the KNMI Data
	// Platform with the user's key, else the KNMI script while it works (the
	// days have no daily cap: Sync fetches a year at a time, every 6 hours
	// only what is missing; the client without a cap still sends HEW's
	// User-Agent and has the request timeout)
	svc.Source = &weather.Measured{
		KDP:    &weather.KDP{BaseURL: os.Getenv("HWLOCAL_KDP_URL"), Key: svc.KDPKey, HTTP: (*weather.Budget)(nil).Client()},
		Script: &weather.KNMI{BaseURL: os.Getenv("HWLOCAL_KNMI_URL")},
	}
	svc.Hours = &weather.Measured{
		KDP:    &weather.KDP{BaseURL: os.Getenv("HWLOCAL_KDP_URL"), Key: svc.KDPKey, HTTP: hours.Client()},
		Script: &weather.KNMI{BaseURL: os.Getenv("HWLOCAL_KNMI_URL"), HTTP: hours.Client()},
	}
	return svc
}

// climateMeters lists the meters linked to climate devices: the plugin
// devices of every plugin but the battery.
func climateMeters(st *store.Store) func(ctx context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) { return st.ClimateMeters(ctx, hwbattery.PluginType) }
}
