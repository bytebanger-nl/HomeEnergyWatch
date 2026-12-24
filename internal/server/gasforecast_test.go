package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

type gasAnswer struct {
	Forecast *struct {
		Generated *time.Time `json:"generated_at"`
		Failed    bool
	} `json:"gas_forecast"`
	Error  string `json:"gas_forecast_error"`
	Prices []struct {
		Power *float64 `json:"all_in_ct"`
	}
	Gas []struct {
		Start, End time.Time
		Day        string
		Forecast   bool
		Estimate   bool
		Gas        *float64    `json:"all_in_eur_m3"`
		Band       *[2]float64 `json:"band_eur_m3"`
	}
}

func readGas(t *testing.T, h http.Handler, query string) gasAnswer {
	t.Helper()
	w := do(h, "GET", "/api/prices?tariffs=1"+query, "127.0.0.1:1", "", nil)
	var got gasAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return got
}

func TestGasForecastSettingEndpoint(t *testing.T) {
	const path = "/api/settings/gas-forecast"
	s, st, _ := priceServer(t)
	if w := do(s.Handler(), "GET", path, "127.0.0.1:1", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("not wired: %d", w.Code)
	}
	s.GasForecast = &prices.GasForecast{Store: st}
	h := s.Handler()
	if got := readRuneFlow(t, do(h, "GET", path, "127.0.0.1:1", "", nil), 200); *got.Enabled || string(got.Forecast) != "null" {
		t.Fatalf("default %s", got.Forecast)
	}
	events, cancel := s.Hub.Subscribe()
	defer cancel()
	if got := readRuneFlow(t, do(h, "PUT", path, "127.0.0.1:1", `{"enabled":true}`, nil), 200); !*got.Enabled || string(got.Forecast) == "null" {
		t.Fatalf("on: %s", got.Forecast)
	}
	select {
	case ev := <-events:
		if !strings.Contains(string(ev), `"type":"prices"`) {
			t.Fatalf("event %s", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	if w := do(h, "PUT", path, "127.0.0.1:1", `{}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("without enabled: %d", w.Code)
	}
	_ = st.SaveSetting(t.Context(), "gas_forecast", "{kapot")
	if w := do(h, "GET", path, "127.0.0.1:1", "", nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("unreadable: %d", w.Code)
	}
}

// The gas forecast extends only the gas tariffs, only when it is on and only
// for the dashboard's own request; an unreadable setting leaves the known
// tariffs as they are.
func TestDashboardGasForecast(t *testing.T) {
	s, st, h := priceServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := s.Contracts.Save(ctx, costs.Contract{Name: "Dynamisch", Start: "2026-01-02", Type: costs.TypeDynamic}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	start, end := prices.GasDayBounds(now)
	if now.Before(start) {
		start, end = prices.GasDayBounds(now.AddDate(0, 0, -1))
	}
	if err := st.SavePrices(ctx, prices.GasMarket, []store.MarketPrice{{Start: start, Duration: end.Sub(start), Value: .5, Source: "test"}}); err != nil {
		t.Fatal(err)
	}
	eex := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Gasday;IndexValue (€/MWh);IndexVolume (MWh);Status;Timestamp Let\n%s;60;1000;Temporary NGP;%s\n",
			end.In(prices.Amsterdam).Format("02/01/2006"), now.In(prices.Amsterdam).Format("02/01/2006 15:04"))
	}))
	defer eex.Close()
	fetched := make(chan struct{}, 1)
	s.GasForecast = &prices.GasForecast{Store: st, BaseURL: eex.URL, OnChange: func() { fetched <- struct{}{} }}

	off := readGas(t, h, "&forecast=1")
	if off.Forecast != nil || len(off.Gas) != len(off.Prices) || off.Gas[0].Day != "" {
		t.Fatalf("off: %+v", off.Forecast)
	}
	if err := s.GasForecast.SaveSetting(ctx, prices.ForecastSetting{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	go s.GasForecast.Run(ctx)
	select {
	case <-fetched:
	case <-time.After(10 * time.Second):
		t.Fatal("not fetched")
	}
	on := readGas(t, h, "&forecast=1")
	if on.Forecast == nil || on.Forecast.Generated == nil || on.Forecast.Failed || on.Error != "" {
		t.Fatalf("on: %+v %q", on.Forecast, on.Error)
	}
	if len(on.Prices) != len(off.Prices) || len(on.Gas) < 8*92 {
		t.Fatalf("electricity %d (was %d), gas %d", len(on.Prices), len(off.Prices), len(on.Gas))
	}
	days := map[string]bool{} // calendar day -> estimate, of its last quarter
	for _, g := range on.Gas {
		if g.Forecast {
			if g.Gas == nil {
				t.Fatal("forecast without a price")
			}
			days[g.Day] = g.Estimate
		}
	}
	tomorrow := end.In(prices.Amsterdam).Format(time.DateOnly)
	if est, ok := days[tomorrow]; !ok || est || len(days) < 7 {
		t.Fatalf("gas days %v, tomorrow %s", days, tomorrow)
	}
	if est := days[end.In(prices.Amsterdam).AddDate(0, 0, 1).Format(time.DateOnly)]; !est {
		t.Fatalf("the day after is no estimate: %v", days)
	}
	if got := readGas(t, h, ""); got.Forecast != nil || len(got.Gas) != len(off.Gas) {
		t.Fatal("not asked for")
	}
	_ = st.SaveSetting(ctx, "gas_forecast", "{kapot")
	if got := readGas(t, h, "&forecast=1"); got.Forecast != nil || got.Error == "" || len(got.Gas) != len(off.Gas) {
		t.Fatalf("broken setting: %+v", got.Error)
	}
}

// Gas has the time axis of electricity: whole Dutch calendar days, today up
// to and including the seventh day after it. The running gas day started
// yesterday, and the price changes at 06:00.
func TestDashboardGasHorizon(t *testing.T) {
	for name, c := range map[string]struct {
		now   time.Time
		slots int
	}{
		"before 06:00": {time.Date(2026, 12, 24, 5, 59, 0, 0, prices.Amsterdam), 8 * 96},
		"after 06:00":  {time.Date(2026, 12, 24, 6, 0, 0, 0, prices.Amsterdam), 8 * 96},
		"spring":       {time.Date(2026, 3, 25, 12, 0, 0, 0, prices.Amsterdam), 8*96 - 4},
		"autumn":       {time.Date(2026, 10, 25, 12, 0, 0, 0, prices.Amsterdam), 8*96 + 4},
		"spring last":  {time.Date(2026, 3, 22, 12, 0, 0, 0, prices.Amsterdam), 8*96 - 4},
	} {
		t.Run(name, func(t *testing.T) {
			s, st, h := priceServer(t)
			s.Now = func() time.Time { return c.now }
			if _, err := s.Contracts.Save(t.Context(), costs.Contract{Name: "Dynamisch", Start: "2026-01-02", Type: costs.TypeDynamic}); err != nil {
				t.Fatal(err)
			}
			midnight := time.Date(c.now.Year(), c.now.Month(), c.now.Day(), 0, 0, 0, 0, prices.Amsterdam)
			var known []store.MarketPrice
			for i, v := range []float64{.4, .5} { // the gas days of yesterday and today
				start, end := prices.GasDayBounds(midnight.AddDate(0, 0, i-1))
				known = append(known, store.MarketPrice{Start: start, Duration: end.Sub(start), Value: v, Source: "test"})
			}
			if err := st.SavePrices(t.Context(), prices.GasMarket, known); err != nil {
				t.Fatal(err)
			}
			s.GasForecast = &prices.GasForecast{Store: st}
			if err := s.GasForecast.SaveSetting(t.Context(), prices.ForecastSetting{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			gas := readGas(t, h, "&forecast=1").Gas
			if len(gas) != c.slots {
				t.Fatalf("%d quarters, want %d", len(gas), c.slots)
			}
			first, last := gas[0], gas[len(gas)-1]
			end := midnight.AddDate(0, 0, prices.ForecastDays+1)
			if !first.Start.Equal(midnight) || !last.End.Equal(end) || last.Day != end.AddDate(0, 0, -1).Format(time.DateOnly) {
				t.Fatalf("from %v up to %v (%s)", first.Start, last.End, last.Day)
			}
			six := time.Date(c.now.Year(), c.now.Month(), c.now.Day(), 6, 0, 0, 0, prices.Amsterdam)
			tomorrow := six.AddDate(0, 0, 1)
			for _, g := range gas {
				if g.Gas == nil || g.Day != g.Start.In(prices.Amsterdam).Format(time.DateOnly) {
					t.Fatalf("%v: %+v", g.Start, g)
				}
				if (*g.Gas == *first.Gas) != g.Start.Before(six) || g.Estimate != !g.Start.Before(tomorrow) {
					t.Fatalf("%v: price %v, estimate %v", g.Start, *g.Gas, g.Estimate)
				}
			}
		})
	}
}
