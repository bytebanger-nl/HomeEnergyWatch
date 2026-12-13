package weather

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Origins of a weather value: measured at a station, or a model value
// (the first hours of a forecast run). A model value is never shown or
// used as a measurement.
const (
	OriginMeasured = "measured"
	OriginModel    = "model"
)

// Location is where HEW asks the weather for, never a home address: the
// public coordinates of the KNMI station chosen in the forecast settings
// (forecast.weather_station), rounded to 0.1°, or, when the user looked up
// a postcode (Point), that place rounded to 0.01° (about 1 km). The
// station stays the source of the measurements either way. Key names it in
// the store ("knmi:260", with a point "knmi:260@52.09,5.12"): forecasts,
// warnings and the rain nowcast of another location stay under their own
// key, so a change never shows old data as current. The measured hours
// belong to the station and are kept under MeasureKey (see below).
type Location struct {
	Key     string  `json:"key"`
	Station int     `json:"station"`
	Name    string  `json:"name"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	// Point: the coordinates are the user's own place (from a postcode),
	// not the station's.
	Point bool `json:"point,omitempty"`
}

// StationLocation returns the location of a KNMI station; the coordinates
// are zero for an unknown station.
func StationLocation(id int) Location {
	c := coords[id]
	return Location{Key: fmt.Sprintf("knmi:%d", id), Station: id, Name: StationName(id), Lat: round1(c.lat), Lon: round1(c.lon)}
}

// At returns the location moved to a point (rounded to 0.01°), keeping its
// station for the measurements.
func (l Location) At(p Point) Location {
	p = p.Rounded()
	l.Lat, l.Lon, l.Point = p.Lat, p.Lon, true
	l.Key = fmt.Sprintf("knmi:%d@%s,%s", l.Station, coord(p.Lat), coord(p.Lon))
	return l
}

// A location has two keys, defined here only:
//
//   - Key, the forecast location: the station, or the point it was moved
//     to ("knmi:260@52.09,5.12"). The forecast, the warnings and the rain
//     nowcast are fetched and stored per Key, so moving the point fetches
//     them again and never shows the old point's data as current.
//   - MeasureKey, the measurement source: the station whose measured hours
//     are the history ("knmi:260"), whatever point the forecasts are for.
//     The hourly history and everything learned from it (the thermal
//     zones) follow this key, so moving the point leaves them as they are;
//     only another station is another source.

// MeasureKey is the key of the location's measurement source.
func (l Location) MeasureKey() string { return MeasureKeyOf(l.Key) }

// MeasureKeyOf is the measurement source of a location key, forecast or
// measurement: the key without its point ("knmi:260@52.09,5.12" →
// "knmi:260"; "knmi:260" stays as it is).
func MeasureKeyOf(location string) string {
	if i := strings.IndexByte(location, '@'); i >= 0 {
		return location[:i]
	}
	return location
}

// coord formats a rounded coordinate for a key or a request ("52.1",
// "52.09"): the shortest form, so a station's key and requests stay as
// they were.
func coord(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Point is a place in WGS84 degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Rounded returns the point rounded to 0.01° (about 1 km): the only form
// HEW stores or sends.
func (p Point) Rounded() Point { return Point{Lat: round2(p.Lat), Lon: round2(p.Lon)} }

// InNL reports whether the point lies in (a box around) the Netherlands,
// where the sources and stations of HEW are.
func (p Point) InNL() bool { return p.Lat >= 50.6 && p.Lat <= 53.8 && p.Lon >= 3.2 && p.Lon <= 7.3 }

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
