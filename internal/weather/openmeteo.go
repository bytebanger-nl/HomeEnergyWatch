package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// OpenMeteo fetches the forecast from Open-Meteo (open-meteo.com): the
// KNMI HARMONIE model (2 km, 0-60 h, a run every hour) seamlessly followed
// by ECMWF up to 15 days ("knmi_seamless"). No key; free for non-commercial
// use with attribution (CC BY 4.0). It sends only the rounded station
// coordinates and field names.
type OpenMeteo struct {
	BaseURL string // default https://api.open-meteo.com
	Model   string // default knmi_seamless
	HTTP    *http.Client
}

// SourceOpenMeteo names the source in the store and the API.
const SourceOpenMeteo = "open-meteo"

// forecastDays: today and the 7 days after it.
const forecastDays = 8

const (
	omHourly  = "temperature_2m,apparent_temperature,precipitation,precipitation_probability,weather_code,cloud_cover,wind_speed_10m,wind_direction_10m,wind_gusts_10m,relative_humidity_2m,shortwave_radiation"
	omCurrent = "temperature_2m,apparent_temperature,precipitation,weather_code,cloud_cover,wind_speed_10m,wind_direction_10m,wind_gusts_10m,relative_humidity_2m,shortwave_radiation"
	omDaily   = "weather_code,temperature_2m_min,temperature_2m_max,precipitation_sum,precipitation_probability_max,wind_speed_10m_max,wind_gusts_10m_max,wind_direction_10m_dominant,sunrise,sunset"
)

func (o *OpenMeteo) model() string {
	if o.Model != "" {
		return o.Model
	}
	return "knmi_seamless"
}

// Attribution is the credit Open-Meteo's licence asks for.
func (o *OpenMeteo) Attribution() []Attribution {
	return []Attribution{{Text: "Weerdata: Open-Meteo.com (CC BY 4.0), KNMI HARMONIE en ECMWF", URL: "https://open-meteo.com/"}}
}

// omSeries is a column of Open-Meteo values; null is unknown.
type omSeries []*float64

func (s omSeries) at(i int) *float64 {
	if i < len(s) && s[i] != nil && !math.IsNaN(*s[i]) {
		v := *s[i]
		return &v
	}
	return nil
}

func (s omSeries) code(i int) *int {
	if v := s.at(i); v != nil {
		c := int(math.Round(*v))
		return &c
	}
	return nil
}

type omResponse struct {
	Error   bool                       `json:"error"`
	Reason  string                     `json:"reason"`
	Current map[string]*float64        `json:"current"`
	Hourly  map[string]json.RawMessage `json:"hourly"`
	Daily   map[string]json.RawMessage `json:"daily"`
}

// Forecast fetches the forecast for the location; the days are local days
// of tz.
func (o *OpenMeteo) Forecast(ctx context.Context, loc Location, tz *time.Location) (*Forecast, error) {
	if loc.Lat == 0 && loc.Lon == 0 {
		return nil, fmt.Errorf("open-meteo: geen coördinaten voor station %d", loc.Station)
	}
	base := o.BaseURL
	if base == "" {
		base = "https://api.open-meteo.com"
	}
	zone := "auto"
	if tz != nil && tz.String() != "Local" && tz.String() != "" {
		zone = tz.String()
	}
	q := url.Values{
		"latitude":        {fmt.Sprintf("%.1f", loc.Lat)},
		"longitude":       {fmt.Sprintf("%.1f", loc.Lon)},
		"models":          {o.model()},
		"timezone":        {zone},
		"timeformat":      {"unixtime"},
		"wind_speed_unit": {"ms"},
		"forecast_days":   {fmt.Sprint(forecastDays)},
		"current":         {omCurrent},
		"hourly":          {omHourly},
		"daily":           {omDaily},
	}
	resp, err := get(ctx, o.HTTP, SourceOpenMeteo, strings.TrimRight(base, "/")+"/v1/forecast?"+q.Encode(), nil, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r omResponse
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("open-meteo: onverwacht antwoord: %w", err)
	}
	if r.Error {
		return nil, fmt.Errorf("open-meteo: %s", r.Reason)
	}
	return o.parse(&r, tz)
}

func (o *OpenMeteo) parse(r *omResponse, tz *time.Location) (*Forecast, error) {
	if tz == nil {
		tz = time.UTC
	}
	col := func(m map[string]json.RawMessage, name string) omSeries {
		var s omSeries
		if raw, ok := m[name]; ok {
			_ = json.Unmarshal(raw, &s)
		}
		return s
	}
	times := col(r.Hourly, "time")
	if len(times) == 0 {
		return nil, fmt.Errorf("open-meteo: verwachting zonder uren")
	}
	f := &Forecast{Source: SourceOpenMeteo, Model: o.model()}
	temp, feels, precip, prob := col(r.Hourly, "temperature_2m"), col(r.Hourly, "apparent_temperature"), col(r.Hourly, "precipitation"), col(r.Hourly, "precipitation_probability")
	code, cloud, wind, dir := col(r.Hourly, "weather_code"), col(r.Hourly, "cloud_cover"), col(r.Hourly, "wind_speed_10m"), col(r.Hourly, "wind_direction_10m")
	gust, rh, rad := col(r.Hourly, "wind_gusts_10m"), col(r.Hourly, "relative_humidity_2m"), col(r.Hourly, "shortwave_radiation")
	have := map[string]bool{}
	mark := func(name string, v any) {
		switch x := v.(type) {
		case *float64:
			if x != nil {
				have[name] = true
			}
		case *int:
			if x != nil {
				have[name] = true
			}
		}
	}
	for i, t := range times {
		if t == nil {
			continue
		}
		h := Hour{ValidAt: time.Unix(int64(*t), 0).UTC(), TempC: temp.at(i), FeelsC: feels.at(i), PrecipMM: precip.at(i), PrecipProb: prob.at(i),
			Code: code.code(i), CloudPct: cloud.at(i), WindMS: wind.at(i), WindDir: dir.at(i), GustMS: gust.at(i), RH: rh.at(i), RadWM2: rad.at(i)}
		for name, v := range map[string]any{"temp_c": h.TempC, "feels_c": h.FeelsC, "precip_mm": h.PrecipMM, "precip_prob": h.PrecipProb,
			"code": h.Code, "cloud_pct": h.CloudPct, "wind_ms": h.WindMS, "wind_dir": h.WindDir, "gust_ms": h.GustMS, "rh": h.RH, "rad_wm2": h.RadWM2} {
			mark(name, v)
		}
		f.Hours = append(f.Hours, h)
	}
	dt := col(r.Daily, "time")
	dcode, dmin, dmax, dsum := col(r.Daily, "weather_code"), col(r.Daily, "temperature_2m_min"), col(r.Daily, "temperature_2m_max"), col(r.Daily, "precipitation_sum")
	dprob, dwind, dgust, ddir := col(r.Daily, "precipitation_probability_max"), col(r.Daily, "wind_speed_10m_max"), col(r.Daily, "wind_gusts_10m_max"), col(r.Daily, "wind_direction_10m_dominant")
	rise, set := col(r.Daily, "sunrise"), col(r.Daily, "sunset")
	unix := func(v *float64) *time.Time {
		if v == nil {
			return nil
		}
		t := time.Unix(int64(*v), 0).UTC()
		return &t
	}
	for i, t := range dt {
		if t == nil {
			continue
		}
		f.Days = append(f.Days, DayForecast{Date: time.Unix(int64(*t), 0).In(tz).Format(time.DateOnly), Code: dcode.code(i), MinC: dmin.at(i), MaxC: dmax.at(i),
			PrecipMM: dsum.at(i), PrecipProb: dprob.at(i), WindMS: dwind.at(i), GustMS: dgust.at(i), WindDir: ddir.at(i), Sunrise: unix(rise.at(i)), Sunset: unix(set.at(i))})
	}
	if ct := r.Current["time"]; ct != nil {
		c := r.Current
		val := func(k string) *float64 { return omSeries{c[k]}.at(0) }
		f.Current = &Current{At: time.Unix(int64(*ct), 0).UTC(), Origin: OriginModel, TempC: val("temperature_2m"), FeelsC: val("apparent_temperature"),
			PrecipMM: val("precipitation"), Code: omSeries{c["weather_code"]}.code(0), CloudPct: val("cloud_cover"), WindMS: val("wind_speed_10m"),
			WindDir: val("wind_direction_10m"), GustMS: val("wind_gusts_10m"), RH: val("relative_humidity_2m"), RadWM2: val("shortwave_radiation")}
	}
	for _, name := range []string{"temp_c", "feels_c", "precip_mm", "precip_prob", "code", "cloud_pct", "wind_ms", "wind_dir", "gust_ms", "rh", "rad_wm2"} {
		if have[name] {
			f.Fields = append(f.Fields, name)
		}
	}
	return f, nil
}
