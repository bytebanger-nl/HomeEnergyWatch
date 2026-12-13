package weather

import (
	"fmt"
	"math"
	"time"
)

// Origins of a weather value: measured at a station, or a model value
// (the first hours of a forecast run). A model value is never shown or
// used as a measurement.
const (
	OriginMeasured = "measured"
	OriginModel    = "model"
)

// Location is where HEW asks the weather for: the public coordinates of the
// KNMI station chosen in the forecast settings (forecast.weather_station),
// rounded to 0.1°, never a home address. Key names it in the store
// ("knmi:260"); forecasts and hours of another station stay under their
// own key.
type Location struct {
	Key     string  `json:"key"`
	Station int     `json:"station"`
	Name    string  `json:"name"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

// StationLocation returns the location of a KNMI station; the coordinates
// are zero for an unknown station.
func StationLocation(id int) Location {
	c := coords[id]
	return Location{Key: fmt.Sprintf("knmi:%d", id), Station: id, Name: StationName(id), Lat: round1(c.lat), Lon: round1(c.lon)}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Hour is one hour of a forecast. A value the source did not give is nil
// (unknown), never 0. Temperatures, wind and humidity are the value at
// ValidAt; precipitation (and radiation) are the sum (mean) of the hour
// ending at ValidAt. ValidAt is UTC.
type Hour struct {
	ValidAt    time.Time `json:"valid_at"`
	TempC      *float64  `json:"temp_c"`
	FeelsC     *float64  `json:"feels_c"`
	PrecipMM   *float64  `json:"precip_mm"`
	PrecipProb *float64  `json:"precip_prob"` // % (ensemble), apart from the amount
	Code       *int      `json:"code"`        // WMO weather code
	CloudPct   *float64  `json:"cloud_pct"`
	WindMS     *float64  `json:"wind_ms"`
	WindDir    *float64  `json:"wind_dir"` // degrees, where the wind comes from
	GustMS     *float64  `json:"gust_ms"`
	RH         *float64  `json:"rh"`      // relative humidity %
	RadWM2     *float64  `json:"rad_wm2"` // shortwave radiation W/m²
}

// DayForecast is the forecast of one local day (HWLOCAL_TZ; 23 or 25 hours on DST
// days).
type DayForecast struct {
	Date       string     `json:"date"` // YYYY-MM-DD, local
	Code       *int       `json:"code"`
	MinC       *float64   `json:"min_c"`
	MaxC       *float64   `json:"max_c"`
	PrecipMM   *float64   `json:"precip_mm"`
	PrecipProb *float64   `json:"precip_prob"`
	WindMS     *float64   `json:"wind_ms"` // highest hourly mean
	GustMS     *float64   `json:"gust_ms"`
	WindDir    *float64   `json:"wind_dir"` // dominant
	Sunrise    *time.Time `json:"sunrise"`
	Sunset     *time.Time `json:"sunset"`
}

// Current is the source's value for now. Open-Meteo gives a model value
// (Origin model), never a measurement.
type Current struct {
	At       time.Time `json:"at"`
	Origin   string    `json:"origin"`
	TempC    *float64  `json:"temp_c"`
	FeelsC   *float64  `json:"feels_c"`
	PrecipMM *float64  `json:"precip_mm"`
	Code     *int      `json:"code"`
	CloudPct *float64  `json:"cloud_pct"`
	WindMS   *float64  `json:"wind_ms"`
	WindDir  *float64  `json:"wind_dir"`
	GustMS   *float64  `json:"gust_ms"`
	RH       *float64  `json:"rh"`
	RadWM2   *float64  `json:"rad_wm2"`
}

// Forecast is one fetched forecast: a revision in the store. IssuedAt is
// when HEW knew it (the fetch time: Open-Meteo does not report the run), so
// a forecast "as of" a moment never contains what was not known then.
type Forecast struct {
	Revision  int64         `json:"revision"`
	Location  string        `json:"location"`
	Source    string        `json:"source"`
	Model     string        `json:"model"`
	IssuedAt  time.Time     `json:"issued_at"`
	FetchedAt time.Time     `json:"fetched_at"`
	Fields    []string      `json:"fields"` // the fields the source gave
	Current   *Current      `json:"current,omitempty"`
	Hours     []Hour        `json:"hours"`
	Days      []DayForecast `json:"days"`
}

// Obs is one hour of the hourly history (weather_hours): the hour ending at
// At (UTC). Origin is measured (a KNMI station) or model (the first hours
// of a forecast run, only where no measurement is stored).
type Obs struct {
	At     time.Time `json:"at"`
	TempC  *float64  `json:"temp_c"`
	RadWM2 *float64  `json:"rad_wm2"`
	WindMS *float64  `json:"wind_ms"`
	RH     *float64  `json:"rh"`
	Origin string    `json:"origin"`
	Source string    `json:"source"`
}

// Attribution is a credit line a source requires (CC BY 4.0).
type Attribution struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

func fptr(v float64) *float64 { return &v }
