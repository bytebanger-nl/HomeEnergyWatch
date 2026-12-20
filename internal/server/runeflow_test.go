package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// priceServer is a gateway with a P1 meter, a fixed contract and RuneFlow
// (off until its setting is saved).
func priceServer(t *testing.T) (*Server, *store.Store, http.Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	if err := st.SaveDevice(ctx, store.Device{ID: "p1", ProductType: homewizard.ProductP1, Serial: "aabbccddee00", Host: "127.0.0.1:1",
		APIVersion: 1, Enabled: true, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rec := history.NewRecorder(st, log, history.Config{Location: time.UTC})
	mgr := gateway.NewManager(st, rec, gateway.NewHub(), log, gateway.Config{})
	if err := mgr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	contracts := &costs.Contracts{Store: st}
	if _, err := contracts.Save(ctx, costs.Contract{Name: "Vast", Start: "2026-01-01", Type: costs.TypeFixed,
		Electricity: costs.Electricity{RateCt: 30, TaxCt: 10}}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Manager: mgr, Recorder: rec, Hub: gateway.NewHub(), Log: log, Web: fstest.MapFS{},
		Contracts: contracts, Costs: &costs.Calculator{Store: st, Contracts: contracts, Loc: time.UTC},
		RuneFlow: &prices.RuneFlow{Store: st}}
	return s, st, s.Handler()
}

type runeFlowAnswer struct {
	Enabled  *bool           `json:"enabled"`
	Forecast json.RawMessage `json:"forecast"`
}

func readRuneFlow(t *testing.T, w interface {
	Result() *http.Response
}, code int) runeFlowAnswer {
	t.Helper()
	res := w.Result()
	body, _ := io.ReadAll(res.Body)
	var got runeFlowAnswer
	if res.StatusCode != code || json.Unmarshal(body, &got) != nil || got.Enabled == nil || got.Forecast == nil {
		t.Fatalf("status %d (want %d): %s", res.StatusCode, code, body)
	}
	return got
}

// GET and PUT /api/settings/runeflow: off by default with a null forecast;
// on gives the forecast's state and quality; every change tells the open
// apps (the new event and, for one release, the old one).
func TestRuneFlowSettingEndpoint(t *testing.T) {
	s, st, h := priceServer(t)
	s.Now = func() time.Time { return time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC) }
	got := readRuneFlow(t, do(h, "GET", "/api/settings/runeflow", "127.0.0.1:1", "", nil), 200)
	if *got.Enabled || string(got.Forecast) != "null" {
		t.Fatalf("default %+v %s", got, got.Forecast)
	}

	events, cancel := s.Hub.Subscribe()
	defer cancel()
	got = readRuneFlow(t, do(h, "PUT", "/api/settings/runeflow", "127.0.0.1:1", `{"enabled":true}`, nil), 200)
	var info map[string]json.RawMessage
	if !*got.Enabled || json.Unmarshal(got.Forecast, &info) != nil || info["quality"] == nil || info["stale"] == nil {
		t.Fatalf("on: %s", got.Forecast)
	}
	for _, want := range []string{`"type":"prices"`, `"type":"advice_prices"`} {
		select {
		case ev := <-events:
			if !strings.Contains(string(ev), want) {
				t.Fatalf("event %s, want %s", ev, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("no %s event", want)
		}
	}
	if raw, _ := st.Setting(t.Context(), "runeflow"); raw != `{"enabled":true}` {
		t.Fatalf("stored %s", raw)
	}
	if got := readRuneFlow(t, do(h, "GET", "/api/settings/runeflow", "127.0.0.1:1", "", nil), 200); !*got.Enabled || string(got.Forecast) == "null" {
		t.Fatalf("read back %s", got.Forecast)
	}

	got = readRuneFlow(t, do(h, "PUT", "/api/settings/runeflow", "127.0.0.1:1", `{"enabled":false}`, nil), 200)
	if *got.Enabled || string(got.Forecast) != "null" {
		t.Fatalf("off: %s", got.Forecast)
	}
	for _, body := range []string{`{}`, `{"enabled":"ja"}`, `nope`} {
		if w := do(h, "PUT", "/api/settings/runeflow", "127.0.0.1:1", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if set, _ := prices.LoadRuneFlowSetting(t.Context(), st); set.Enabled {
		t.Fatal("changed by a refused request")
	}

	s.RuneFlow = nil
	if w := do(s.Handler(), "GET", "/api/settings/runeflow", "127.0.0.1:1", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("without RuneFlow: %d", w.Code)
	}
}

func TestDashboardTariffsWithoutMarketData(t *testing.T) {
	_, _, handler := priceServer(t)
	w := do(handler, "GET", "/api/prices?tariffs=1&from=2025-12-31T23:45:00Z&to=2026-01-01T00:15:00Z", "127.0.0.1:1", "", nil)
	var got struct {
		Prices []struct {
			Price *float64 `json:"all_in_ct"`
		} `json:"prices"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Prices) != 2 || got.Prices[0].Price != nil || got.Prices[1].Price == nil || *got.Prices[1].Price != 40 {
		t.Fatal(w.Code, w.Body.String())
	}
}

// The dashboard's tariffs carry the forecast when asked for and RuneFlow is
// on, whatever the dashboard layout; never for an explicit range.
func TestDashboardForecastFollowsRuneFlow(t *testing.T) {
	s, st, handler := priceServer(t)
	s.Now = func() time.Time { return time.Date(2026, 3, 28, 8, 0, 0, 0, prices.Amsterdam) }
	check := func(query string, want bool) {
		t.Helper()
		w := do(handler, "GET", "/api/prices?tariffs=1"+query, "127.0.0.1:1", "", nil)
		var got struct {
			Forecast *struct{}
			Prices   []struct{ Day string }
			Gas      []struct{}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || (got.Forecast != nil) != want || len(got.Prices) != 188 || len(got.Gas) != 188 {
			t.Fatalf("%s: status %d forecast %v prices %d gas %d", query, w.Code, got.Forecast, len(got.Prices), len(got.Gas))
		}
		if want && got.Prices[96].Day != "2026-03-29" {
			t.Fatal("Dutch day boundary")
		}
	}
	const opt = "&forecast=1"
	check(opt, false)
	if err := prices.SaveRuneFlowSetting(t.Context(), st, prices.RuneFlowSetting{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check("", false)
	check(opt, true)
	// the retired advice tile no longer decides anything
	layout, err := LoadDashboardLayout(filepath.Join(t.TempDir(), "layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.DashboardLayout = layout
	if err := layout.set(keyLists{Order: []string{"prices"}, Hidden: []string{"advice"}}); err != nil {
		t.Fatal(err)
	}
	check(opt, true)
	if w := do(handler, "GET", "/api/prices?tariffs=1&forecast=1&from=2026-03-28T00:00:00Z&to=2026-03-28T01:00:00Z", "127.0.0.1:1", "", nil); w.Code != 200 || strings.Contains(w.Body.String(), `"forecast"`) {
		t.Fatalf("explicit range: %d %s", w.Code, w.Body)
	}
	s.RuneFlow = nil
	check(opt, false)
}

// An unreadable RuneFlow setting never blocks the known tariffs: they come
// as usual, without a forecast and with the reason apart; saving the setting
// again brings the forecast back (#203 R1).
func TestDashboardTariffsSurviveBrokenRuneFlowSetting(t *testing.T) {
	s, st, handler := priceServer(t)
	s.Now = func() time.Time { return time.Date(2026, 3, 28, 8, 0, 0, 0, prices.Amsterdam) }
	type answer struct {
		Forecast      *struct{} `json:"forecast"`
		ForecastError string    `json:"forecast_error"`
		Prices        []struct {
			Power *float64 `json:"all_in_ct"`
		} `json:"prices"`
		Gas []struct {
			Gas *float64 `json:"all_in_eur_m3"`
		} `json:"gas"`
	}
	read := func() answer {
		t.Helper()
		w := do(handler, "GET", "/api/prices?tariffs=1&forecast=1", "127.0.0.1:1", "", nil)
		var got answer
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return got
	}
	known := func(got answer) (power, gas int) {
		for _, p := range got.Prices {
			if p.Power != nil {
				power++
			}
		}
		for _, g := range got.Gas {
			if g.Gas != nil {
				gas++
			}
		}
		return power, gas
	}
	healthy := read()
	wantPower, wantGas := known(healthy)
	if wantPower == 0 || wantGas == 0 || healthy.ForecastError != "" {
		t.Fatalf("fixture without known tariffs: %d %d %q", wantPower, wantGas, healthy.ForecastError)
	}

	if err := st.SaveSetting(t.Context(), "runeflow", "{kapot"); err != nil {
		t.Fatal(err)
	}
	broken := read()
	if p, g := known(broken); p != wantPower || g != wantGas || len(broken.Prices) != len(healthy.Prices) || len(broken.Gas) != len(healthy.Gas) {
		t.Fatalf("known tariffs lost: power %d/%d gas %d/%d", p, wantPower, g, wantGas)
	}
	if broken.Forecast != nil || !strings.Contains(broken.ForecastError, "onleesbaar") {
		t.Fatalf("forecast %v error %q", broken.Forecast, broken.ForecastError)
	}
	// an explicit range never asks for the forecast, so it never reports on it
	if w := do(handler, "GET", "/api/prices?tariffs=1&forecast=1&from=2026-03-28T00:00:00Z&to=2026-03-28T01:00:00Z", "127.0.0.1:1", "", nil); w.Code != 200 || strings.Contains(w.Body.String(), "forecast_error") {
		t.Fatalf("explicit range: %d %s", w.Code, w.Body)
	}

	// repaired by saving the setting again (the RuneFlow card's switch)
	if w := do(handler, "PUT", "/api/settings/runeflow", "127.0.0.1:1", `{"enabled":true}`, nil); w.Code != 200 {
		t.Fatalf("repair: %d %s", w.Code, w.Body)
	}
	repaired := read()
	if p, g := known(repaired); p != wantPower || g != wantGas || repaired.Forecast == nil || repaired.ForecastError != "" {
		t.Fatalf("after repair: power %d gas %d forecast %v error %q", p, g, repaired.Forecast, repaired.ForecastError)
	}
}

// A fresh RuneFlow release extends the dashboard's tariffs past the known
// prices, marked as forecast per day.
func TestDashboardForecastExtendsTariffs(t *testing.T) {
	s, st, handler := priceServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	now := time.Now()
	gen := now.Add(-time.Hour).UTC()
	r := prices.Release{Confirmed: []int64{}, Generated: gen, Fetched: gen.Add(time.Minute), Model: "test"}
	for at := now.Truncate(time.Hour); at.Before(now.AddDate(0, 0, 3)); at = at.Add(time.Hour) {
		r.Hours = append(r.Hours, prices.ForecastHour{Start: at.UTC(), Value: .1})
	}
	b, _ := json.Marshal(r)
	if err := st.SaveRuneFlow(ctx, r.Generated, r.Fetched, gen.In(prices.Amsterdam).Format(time.DateOnly), b); err != nil {
		t.Fatal(err)
	}
	if err := prices.SaveRuneFlowSetting(ctx, st, prices.RuneFlowSetting{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	loaded := make(chan struct{}, 1)
	s.RuneFlow.OnChange = func() { loaded <- struct{}{} }
	go s.RuneFlow.Run(ctx, s.RuneFlow.Enabled) // reads the stored release; no request, it is fresh
	select {
	case <-loaded:
	case <-time.After(5 * time.Second):
		t.Fatal("release not loaded")
	}
	w := do(handler, "GET", "/api/prices?tariffs=1&forecast=1", "127.0.0.1:1", "", nil)
	var got struct {
		Forecast *struct {
			Model string `json:"model"`
			Stale bool   `json:"stale"`
		}
		Prices []struct{ Day string }
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Forecast == nil || got.Forecast.Model != "test" || got.Forecast.Stale {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(got.Prices) < 7*92 || got.Prices[len(got.Prices)-1].Day == "" {
		t.Fatalf("%d tariffs, want the forecast days", len(got.Prices))
	}
}

// The API of the removed energy advice, appliances and thermal zones is gone.
func TestRemovedAdviceAPI(t *testing.T) {
	_, _, h := priceServer(t)
	for _, p := range []string{"/api/advice", "/api/advice/settings", "/api/appliances", "/api/appliances/x/events", "/api/thermal/zones"} {
		if w := do(h, "GET", p, "127.0.0.1:1", "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
