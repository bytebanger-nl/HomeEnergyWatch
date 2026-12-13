// Package weather keeps the daily mean temperature of a KNMI weather
// station and turns it into degree days, so that forecasts of gas usage can
// follow the weather instead of copying last year's: the degree days of the
// days that passed, and normal degree days (the mean of the last years) for
// the days still to come.
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Day is the daily mean temperature of one day at a station.
type Day struct {
	Date  string  // YYYY-MM-DD
	TempC float64 // daily mean (KNMI's TG)
}

// KNMI fetches daily data from the KNMI (daggegevens.knmi.nl); no key needed.
type KNMI struct {
	BaseURL string // default https://www.daggegevens.knmi.nl
	HTTP    *http.Client
}

// SourceKNMIScript names the KNMI script endpoint (daggegevens.knmi.nl) as
// a source in the store.
const SourceKNMIScript = "knmi-script"

// Days returns the days of [from, to] (YYYY-MM-DD, both included) that the
// station has a mean temperature for, oldest first.
func (k *KNMI) Days(ctx context.Context, station int, from, to string) ([]Day, error) {
	base := k.BaseURL
	if base == "" {
		base = "https://www.daggegevens.knmi.nl"
	}
	form := url.Values{
		"start": {strings.ReplaceAll(from, "-", "")},
		"end":   {strings.ReplaceAll(to, "-", "")},
		"vars":  {"TG"},
		"stns":  {fmt.Sprint(station)},
		"fmt":   {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/klimatologie/daggegevens", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hc := k.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: time.Minute}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(SourceKNMIScript, resp)
	}
	var rows []struct {
		Station int      `json:"station_code"`
		Date    string   `json:"date"`
		TG      *float64 `json:"TG"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, fmt.Errorf("knmi: unexpected response: %w (%w)", errUnexpected, err)
	}
	out := make([]Day, 0, len(rows))
	for _, r := range rows {
		if r.TG == nil || r.Station != station || len(r.Date) < 10 {
			continue // not measured that day
		}
		out = append(out, Day{Date: r.Date[:10], TempC: *r.TG / 10})
	}
	return out, nil
}

// Hours returns the measured hours of the station ending in (from, to]
// (whole UTC hours): temperature (T, 0.1 °C), global radiation (Q, J/cm²
// per hour, as W/m²), mean wind (FH, 0.1 m/s) and humidity (U, %). KNMI
// publishes them a day or two later and may correct them afterwards.
func (k *KNMI) Hours(ctx context.Context, station int, from, to time.Time) ([]Obs, error) {
	base := k.BaseURL
	if base == "" {
		base = "https://www.daggegevens.knmi.nl"
	}
	// KNMI numbers the hours of a UT day 1..24: hour h ends at h:00
	stamp := func(t time.Time) string {
		t = t.UTC().Truncate(time.Hour)
		if t.Hour() == 0 {
			return t.Add(-time.Hour).Format("20060102") + "24"
		}
		return t.Format("2006010215")
	}
	form := url.Values{
		"start": {stamp(from.Add(time.Hour))},
		"end":   {stamp(to)},
		"vars":  {"T:Q:FH:U"},
		"stns":  {fmt.Sprint(station)},
		"fmt":   {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/klimatologie/uurgegevens", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := clientOr(k.HTTP).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(SourceKNMIScript, resp)
	}
	var rows []struct {
		Station int      `json:"station_code"`
		Date    string   `json:"date"`
		Hour    int      `json:"hour"`
		T       *float64 `json:"T"`
		Q       *float64 `json:"Q"`
		FH      *float64 `json:"FH"`
		U       *float64 `json:"U"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&rows); err != nil {
		return nil, fmt.Errorf("knmi: unexpected response: %w (%w)", errUnexpected, err)
	}
	scale := func(v *float64, f float64) *float64 {
		if v == nil {
			return nil
		}
		x := round2(*v * f)
		return &x
	}
	var out []Obs
	for _, r := range rows {
		day, err := time.Parse(time.DateOnly, r.Date[:min(len(r.Date), 10)])
		if err != nil || r.Station != station || r.Hour < 1 || r.Hour > 24 {
			continue
		}
		at := day.Add(time.Duration(r.Hour) * time.Hour)
		if !at.After(from) || at.After(to) || (r.T == nil && r.Q == nil && r.FH == nil && r.U == nil) {
			continue
		}
		out = append(out, Obs{At: at, TempC: scale(r.T, 0.1), RadWM2: scale(r.Q, jcm2ToWm2), WindMS: scale(r.FH, 0.1), RH: scale(r.U, 1),
			Origin: OriginMeasured, Source: SourceKNMIScript})
	}
	return out, nil
}

// jcm2ToWm2 turns J/cm² per hour into the mean W/m² of that hour.
const jcm2ToWm2 = 10000.0 / 3600

// round2 rounds a converted value to 0.01, so 0.1 °C units stay exact.
func round2(v float64) float64 { return math.Round(v*100) / 100 }
