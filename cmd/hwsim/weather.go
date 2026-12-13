package main

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// weatherSim fakes the weather sources of the gateway: the Open-Meteo
// forecast, the KNMI hours (script endpoint and Data Platform) and the KNMI
// days on the Data Platform. Values are deterministic per hour (the same hour gives the
// same weather on every request) around the room simulation's outdoor
// temperature, with a daily swing, showers and wind.
type weatherSim struct {
	outdoor float64 // daily mean (°C), the room simulation's -outdoor
}

// at returns the simulated weather of an hour (UTC, whole hour).
func (w *weatherSim) at(t time.Time) (temp, feels, precip, prob, cloud, wind, dir, gust, rh, rad float64, code int) {
	local := t.In(amsterdam())
	h := float64(local.Hour()) + float64(local.Minute())/60
	n := float64(t.Unix()/3600) * 0.37
	temp = w.outdoor + 3*math.Sin(2*math.Pi*(h-9)/24) + 1.5*math.Sin(n*0.11)
	wind = 4 + 2.5*math.Sin(n*0.07) + math.Abs(math.Sin(n*0.5))
	gust = wind * 1.8
	dir = math.Mod(220+40*math.Sin(n*0.05)+360, 360)
	cloud = math.Round(50 + 45*math.Sin(n*0.13))
	prob = math.Round(math.Max(0, math.Min(100, 40+50*math.Sin(n*0.09))))
	if prob > 60 {
		precip = math.Round((prob-60)/40*1.2*10) / 10
	}
	rh = math.Round(80 + 15*math.Sin(n*0.2))
	// daylight from 08:30 to 16:30 local time
	if sun := math.Sin(math.Pi * (h - 8.5) / 8); h > 8.5 && h < 16.5 && local.Month() != time.December {
		rad = math.Round(300 * sun * (1 - cloud/120))
	} else if h > 8.5 && h < 16.5 {
		rad = math.Round(120 * sun * (1 - cloud/120))
	}
	feels = temp - wind*0.7
	switch {
	case precip >= 1:
		code = 63
	case precip > 0:
		code = 61
	case cloud > 85:
		code = 3
	case cloud > 50:
		code = 2
	case cloud > 20:
		code = 1
	}
	return
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// forecastHandler fakes Open-Meteo's /v1/forecast (timeformat=unixtime,
// wind in m/s): the requested current, hourly and daily fields for
// forecast_days days from the local midnight of today.
func (w *weatherSim) forecastHandler(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("latitude") == "" || q.Get("longitude") == "" {
		writeJSON(rw, http.StatusBadRequest, map[string]any{"error": true, "reason": "latitude and longitude required"})
		return
	}
	tz := amsterdam()
	if name := q.Get("timezone"); name != "" && name != "auto" {
		if l, err := time.LoadLocation(name); err == nil {
			tz = l
		}
	}
	days, _ := strconv.Atoi(q.Get("forecast_days"))
	if days <= 0 || days > 16 {
		days = 7
	}
	now := time.Now()
	y, m, d := now.In(tz).Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, tz)
	end := time.Date(y, m, d+days, 0, 0, 0, 0, tz)
	value := func(name string, t time.Time) any {
		temp, feels, precip, prob, cloud, wind, dir, gust, rh, rad, code := w.at(t)
		switch name {
		case "temperature_2m":
			return round1(temp)
		case "apparent_temperature":
			return round1(feels)
		case "precipitation":
			return precip
		case "precipitation_probability":
			return prob
		case "weather_code":
			return code
		case "cloud_cover":
			return cloud
		case "wind_speed_10m":
			return round1(wind)
		case "wind_direction_10m":
			return math.Round(dir)
		case "wind_gusts_10m":
			return round1(gust)
		case "relative_humidity_2m":
			return rh
		case "shortwave_radiation":
			return rad
		}
		return nil
	}
	out := map[string]any{"latitude": q.Get("latitude"), "longitude": q.Get("longitude"), "timezone": tz.String(), "utc_offset_seconds": 0}
	if fields := split(q.Get("current")); len(fields) > 0 {
		at := now.Truncate(15 * time.Minute)
		cur := map[string]any{"time": at.Unix(), "interval": 900}
		for _, f := range fields {
			cur[f] = value(f, at)
		}
		out["current"] = cur
	}
	if fields := split(q.Get("hourly")); len(fields) > 0 {
		hourly := map[string]any{}
		var times []int64
		cols := map[string][]any{}
		for t := start; t.Before(end); t = t.Add(time.Hour) {
			times = append(times, t.Unix())
			for _, f := range fields {
				cols[f] = append(cols[f], value(f, t))
			}
		}
		hourly["time"] = times
		for f, c := range cols {
			hourly[f] = c
		}
		out["hourly"] = hourly
	}
	if fields := split(q.Get("daily")); len(fields) > 0 {
		daily := map[string]any{}
		cols := map[string][]any{}
		var times []int64
		for day := start; day.Before(end); day = time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, tz) {
			next := time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, tz)
			times = append(times, day.Unix())
			lo, hi, sum, pmax, wmax, gmax, code := math.Inf(1), math.Inf(-1), 0.0, 0.0, 0.0, 0.0, 0
			for t := day; t.Before(next); t = t.Add(time.Hour) {
				temp, _, precip, prob, _, wind, _, gust, _, _, c := w.at(t)
				lo, hi, sum = math.Min(lo, temp), math.Max(hi, temp), sum+precip
				pmax, wmax, gmax, code = math.Max(pmax, prob), math.Max(wmax, wind), math.Max(gmax, gust), max(code, c)
			}
			for _, f := range fields {
				var v any
				switch f {
				case "weather_code":
					v = code
				case "temperature_2m_min":
					v = round1(lo)
				case "temperature_2m_max":
					v = round1(hi)
				case "precipitation_sum":
					v = round1(sum)
				case "precipitation_probability_max":
					v = pmax
				case "wind_speed_10m_max":
					v = round1(wmax)
				case "wind_gusts_10m_max":
					v = round1(gmax)
				case "wind_direction_10m_dominant":
					v = 225
				case "sunrise":
					v = day.Add(8*time.Hour + 40*time.Minute).Unix()
				case "sunset":
					v = day.Add(16*time.Hour + 30*time.Minute).Unix()
				}
				cols[f] = append(cols[f], v)
			}
		}
		daily["time"] = times
		for f, c := range cols {
			daily[f] = c
		}
		out["daily"] = daily
	}
	writeJSON(rw, http.StatusOK, out)
}

func split(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// measuredLag: like the KNMI, the hours are published a day later.
const measuredLag = 26 * time.Hour

// measuredHours returns the simulated measured hours ending in [from, to],
// up to measuredLag before now.
func (w *weatherSim) measuredHours(from, to time.Time) []time.Time {
	if last := time.Now().Add(-measuredLag).Truncate(time.Hour); to.After(last) {
		to = last
	}
	var out []time.Time
	for t := from.Truncate(time.Hour); !t.After(to); t = t.Add(time.Hour) {
		if !t.Before(from) {
			out = append(out, t)
		}
	}
	return out
}

// uurgegevensHandler fakes the KNMI script endpoint for hours
// (www.daggegevens.knmi.nl/klimatologie/uurgegevens): T (0.1 °C), Q
// (J/cm²), FH (0.1 m/s) and U (%) per hour, numbered 1..24 per UT day.
func (w *weatherSim) uurgegevensHandler(rw http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "bad form", http.StatusBadRequest)
		return
	}
	stamp := func(s string) (time.Time, bool) {
		if len(s) != 10 {
			return time.Time{}, false
		}
		d, err := time.Parse("20060102", s[:8])
		h, err2 := strconv.Atoi(s[8:])
		return d.Add(time.Duration(h) * time.Hour), err == nil && err2 == nil
	}
	from, ok1 := stamp(r.Form.Get("start"))
	to, ok2 := stamp(r.Form.Get("end"))
	if !ok1 || !ok2 {
		http.Error(rw, "bad dates", http.StatusBadRequest)
		return
	}
	station, _ := strconv.Atoi(r.Form.Get("stns"))
	type row struct {
		Station int    `json:"station_code"`
		Date    string `json:"date"`
		Hour    int    `json:"hour"`
		T       int    `json:"T"`
		Q       int    `json:"Q"`
		FH      int    `json:"FH"`
		U       int    `json:"U"`
	}
	out := []row{}
	for _, t := range w.measuredHours(from, to) {
		temp, _, _, _, _, wind, _, _, rh, rad, _ := w.at(t)
		day, hour := t.Truncate(24*time.Hour), t.Hour()
		if hour == 0 {
			day, hour = day.Add(-24*time.Hour), 24
		}
		out = append(out, row{Station: station, Date: day.Format("2006-01-02") + "T00:00:00.000Z", Hour: hour,
			T: int(math.Round(temp * 10)), Q: int(math.Round(rad * 3600 / 10000)), FH: int(math.Round(wind * 10)), U: int(rh)})
	}
	writeJSON(rw, http.StatusOK, out)
}

// edrHandler fakes the EDR API of the KNMI Data Platform for one station
// (/edr/v1/collections/{collection}/locations/{id}): CoverageJSON with the
// requested parameters. Any key is accepted except "weiger" (403); without
// one it answers 401 like the platform.
func (w *weatherSim) edrHandler(rw http.ResponseWriter, r *http.Request) {
	switch key := r.Header.Get("Authorization"); key {
	case "":
		writeJSON(rw, http.StatusUnauthorized, map[string]string{"error": "Authorization field missing"})
		return
	case "weiger":
		writeJSON(rw, http.StatusForbidden, map[string]string{"error": "Forbidden"})
		return
	}
	span := strings.SplitN(r.URL.Query().Get("datetime"), "/", 2)
	if len(span) != 2 {
		http.Error(rw, "datetime interval required", http.StatusUnprocessableEntity)
		return
	}
	from, err1 := time.Parse(time.RFC3339, span[0])
	to, err2 := time.Parse(time.RFC3339, span[1])
	if err1 != nil || err2 != nil {
		http.Error(rw, "bad datetime", http.StatusUnprocessableEntity)
		return
	}
	params := split(r.URL.Query().Get("parameter-name"))
	var times []time.Time
	value := func(p string, t time.Time) any { return nil }
	switch r.PathValue("collection") {
	case "hourly-in-situ-meteorological-observations-validated":
		times = w.measuredHours(from, to)
		value = func(p string, t time.Time) any {
			temp, _, _, _, _, wind, _, _, rh, rad, _ := w.at(t)
			switch p {
			case "T":
				return round1(temp)
			case "Q":
				return math.Round(rad * 3600 / 10000)
			case "FH":
				return round1(wind)
			case "U":
				return rh
			}
			return nil
		}
	case "daily-in-situ-meteorological-observations-validated":
		// a day's timestamp is its end (the next day 00:00 UTC), up to
		// yesterday
		last := time.Now().UTC().Truncate(24 * time.Hour)
		for t := from.UTC().Truncate(24 * time.Hour); !t.After(to) && !t.After(last); t = t.Add(24 * time.Hour) {
			if !t.Before(from) {
				times = append(times, t)
			}
		}
		value = func(p string, t time.Time) any {
			if p == "TG" {
				return float64(dayTG(t.Add(-24*time.Hour))) / 10
			}
			return nil
		}
	default:
		http.Error(rw, "unknown collection", http.StatusNotFound)
		return
	}
	units := map[string]string{"T": "°C", "TG": "°C", "Q": "J/cm2", "FH": "m/s", "U": "%"}
	tv := []string{}
	for _, t := range times {
		tv = append(tv, t.UTC().Format(time.RFC3339))
	}
	parameters, ranges := map[string]any{}, map[string]any{}
	for _, p := range params {
		var vals []any
		for _, t := range times {
			vals = append(vals, value(p, t))
		}
		parameters[p] = map[string]any{"type": "Parameter", "unit": map[string]any{"symbol": map[string]string{"value": units[p]}}}
		ranges[p] = map[string]any{"type": "NdArray", "dataType": "float", "axisNames": []string{"t", "y", "x"}, "shape": []int{len(times), 1, 1}, "values": vals}
	}
	rw.Header().Set("Content-Type", "application/prs.coverage+json")
	writeJSON(rw, http.StatusOK, map[string]any{"type": "Coverage",
		"domain":     map[string]any{"type": "Domain", "domainType": "PointSeries", "axes": map[string]any{"x": map[string]any{"values": []float64{5.18}}, "y": map[string]any{"values": []float64{52.1}}, "t": map[string]any{"values": tv}}},
		"parameters": parameters, "ranges": ranges})
}
