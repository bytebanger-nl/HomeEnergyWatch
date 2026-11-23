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

// newWeather is the KNMI weather of the station chosen in the forecast
// settings (the gateway runs it to fetch; a report on its own only reads).
func newWeather(st *store.Store, loc *time.Location, fs *forecast.Service, log *slog.Logger) *weather.Service {
	return &weather.Service{
		Store: st, Source: &weather.KNMI{BaseURL: os.Getenv("HWLOCAL_KNMI_URL")}, Log: log, Loc: loc,
		Station: func(ctx context.Context) int { set, _ := fs.Load(ctx); return set.Station() },
		Enabled: func(ctx context.Context) bool { set, _ := fs.Load(ctx); return set.WeatherOn() },
	}
}

// climateMeters lists the meters linked to climate devices: the plugin
// devices of every plugin but the battery.
func climateMeters(st *store.Store) func(ctx context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) { return st.ClimateMeters(ctx, hwbattery.PluginType) }
}
