package weather

import (
	"context"
	"time"
)

// The weather service reads every source through one of these ports; an
// adapter per source implements it (openmeteo.go, knmi.go, kdp.go,
// meteoalarm.go, buienradar.go, pdok.go), so a source can be replaced
// without touching the rest. Adapters return neutral types (Day, Forecast,
// Obs, Alert, Nowcast, Point); nothing outside this package sees a
// source's own format.

// DaySource fetches the daily mean temperature of a station: the days of
// [from, to] (YYYY-MM-DD, both included, UT days as KNMI counts them) that
// the station has a value for, oldest first.
type DaySource interface {
	Days(ctx context.Context, station int, from, to string) ([]Day, error)
}

// Source is the former name of DaySource.
type Source = DaySource

// ForecastSource fetches the forecast for a location; tz is the zone of
// its local days.
type ForecastSource interface {
	Forecast(ctx context.Context, loc Location, tz *time.Location) (*Forecast, error)
}

// HourSource fetches the measured hours of a station: the hours ending in
// (from, to] (UTC) that the station measured, oldest first.
type HourSource interface {
	Hours(ctx context.Context, station int, from, to time.Time) ([]Obs, error)
}

// Geocoder finds the coordinates of a Dutch address. The address is only
// sent to look it up: HEW never stores, logs or returns it.
type Geocoder interface {
	Geocode(ctx context.Context, a Address) (Point, error)
}

// RainSource fetches the rain nowcast for a location: the expected
// intensity per 5 minutes for about the next 2 hours.
type RainSource interface {
	Nowcast(ctx context.Context, loc Location) (*Nowcast, error)
}

// attributed is implemented by a source that must be credited.
type attributed interface {
	Attribution() []Attribution
}
