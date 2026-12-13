package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// weatherServer is a server with a weather service whose forecast comes
// from a fake Open-Meteo that counts its requests.
func weatherServer(t *testing.T) (*Server, *atomic.Int64, *bool) {
	t.Helper()
	var requests atomic.Int64
	om := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		h := time.Now().UTC().Truncate(time.Hour)
		fmt.Fprintf(w, `{"current":{"time":%d,"temperature_2m":6.4},"hourly":{"time":[%d,%d],"temperature_2m":[6.4,null]},"daily":{"time":[%d],"temperature_2m_max":[7.8]}}`,
			h.Unix(), h.Unix(), h.Add(time.Hour).Unix(), h.Truncate(24*time.Hour).Unix())
	}))
	t.Cleanup(om.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	on := true
	b := &weather.Budget{Name: "openmeteo", Cap: weather.ForecastCap, Store: st, Loc: time.UTC}
	s := newServer(t)
	s.Weather = &weather.Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC,
		Forecasts: &weather.OpenMeteo{BaseURL: om.URL, HTTP: b.Client()}, ForecastBudget: b,
		ForecastOn: func(context.Context) bool { return on }}
	return s, &requests, &on
}

// The daily cap reached between the check and the request is a 429 with
// Retry-After, not a 502.
func TestWeatherRefreshCapRace(t *testing.T) {
	s, _, _ := weatherServer(t)
	used := &weather.Budget{Name: "other", Cap: 0}
	s.Weather.Forecasts.(*weather.OpenMeteo).HTTP = used.Client()
	w := do(s.Handler(), "POST", "/api/weather/refresh", "192.168.1.20:5000", "", nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// The KNMI key is stored but never returned; the setting shows only that a
// key is set and how the days and hours are fetched.
func TestKNMISetting(t *testing.T) {
	s, _, _ := weatherServer(t)
	h := s.Handler()
	w := do(h, "GET", "/api/settings/knmi", "192.168.1.20:5000", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":false`) || !strings.Contains(w.Body.String(), `"day_data":`) {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	hdr := map[string]string{"Content-Type": "application/json"}
	if w := do(h, "PUT", "/api/settings/knmi", "192.168.1.20:5000", `{"key":"met spatie"}`, hdr); w.Code != http.StatusBadRequest {
		t.Fatalf("bad key: %d %s", w.Code, w.Body)
	}
	w = do(h, "PUT", "/api/settings/knmi", "192.168.1.20:5000", `{"key":"geheim-1234"}`, hdr)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":true`) || strings.Contains(w.Body.String(), "geheim") {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	for _, p := range []string{"/api/settings/knmi", "/api/settings/forecast", "/api/weather"} {
		if w := do(h, "GET", p, "192.168.1.20:5000", "", nil); strings.Contains(w.Body.String(), "geheim") {
			t.Fatalf("%s shows the key: %s", p, w.Body)
		}
	}
	w = do(h, "PUT", "/api/settings/knmi", "192.168.1.20:5000", `{"key":""}`, hdr)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
}

// GET /api/weather/history returns the stored hours, validated.
func TestWeatherHistory(t *testing.T) {
	s, _, _ := weatherServer(t)
	h := s.Handler()
	w := do(h, "GET", "/api/weather/history", "192.168.1.20:5000", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hours":[]`) {
		t.Fatalf("empty: %d %s", w.Code, w.Body)
	}
	for _, q := range []string{"?from=gisteren", "?from=2026-01-01T00:00:00Z&to=2025-01-01T00:00:00Z", "?from=2024-01-01T00:00:00Z&to=2026-01-01T00:00:00Z"} {
		if w := do(h, "GET", "/api/weather/history"+q, "192.168.1.20:5000", "", nil); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", q, w.Code)
		}
	}
}

// GET /api/weather reads the store only; "Nu verversen" fetches, and is
// refused with 429 and Retry-After within 10 minutes; the SSE snapshot has
// the same revision.
func TestWeatherAPI(t *testing.T) {
	s, requests, on := weatherServer(t)
	h := s.Handler()
	w := do(h, "GET", "/api/weather", "192.168.1.20:5000", "", nil)
	var v weather.View
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Status != weather.StateError || !v.Forecast.Loading || v.Location.Station != weather.DefaultStation {
		t.Fatalf("before: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"current":null`) || !strings.Contains(w.Body.String(), `"attribution":[{"text":"Weerdata: Open-Meteo.com`) {
		t.Fatalf("body %s", w.Body)
	}
	w = do(h, "POST", "/api/weather/refresh", "192.168.1.20:5000", "", nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Status != weather.StateFresh || v.Revision == 0 || v.Current == nil {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"temp_c":null`) {
		t.Fatalf("unknown value not null: %s", w.Body)
	}
	w = do(h, "POST", "/api/weather/refresh", "192.168.1.20:5000", "", nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"retry_after":`) {
		t.Fatalf("second refresh: %d %v %s", w.Code, w.Header(), w.Body)
	}
	for i := 0; i < 3; i++ {
		do(h, "GET", "/api/weather", "192.168.1.20:5000", "", nil)
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("%d requests to the source", n)
	}
	// the snapshot of /api/stream carries the same revision
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "/api/stream", nil)
	r.RemoteAddr, r.Host = "192.168.1.20:5000", "hwlocal.local:8080"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	line := strings.SplitN(strings.SplitN(rec.Body.String(), "data: ", 2)[1], "\n", 2)[0]
	var snap struct {
		Data struct {
			Weather weather.Summary `json:"weather"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(line), &snap); err != nil || snap.Data.Weather.Revision != v.Revision || snap.Data.Weather.Status != weather.StateFresh {
		t.Fatalf("snapshot %v %s", err, line)
	}
	*on = false
	if w = do(h, "POST", "/api/weather/refresh", "192.168.1.20:5000", "", nil); w.Code != http.StatusConflict {
		t.Fatalf("refresh while off: %d", w.Code)
	}
	if w = do(h, "POST", "/api/weather/refresh", "8.8.8.8:5000", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("public client: %d", w.Code)
	}
}
