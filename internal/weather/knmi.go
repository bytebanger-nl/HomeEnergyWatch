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
		return nil, fmt.Errorf("knmi: HTTP %d", resp.StatusCode)
	}
	var rows []struct {
		Station int      `json:"station_code"`
		Date    string   `json:"date"`
		TG      *float64 `json:"TG"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, fmt.Errorf("knmi: unexpected response: %w", err)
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
