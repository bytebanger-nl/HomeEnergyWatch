package server

import (
	"context"
	"encoding/json"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// adviceServer is a gateway with a P1 meter, a socket (for linked profiles)
// and a fixed contract.
func adviceServer(t *testing.T) (*Server, *store.Store, http.Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	for i, d := range []store.Device{
		{ID: "p1", ProductType: homewizard.ProductP1},
		{ID: "skt", ProductType: homewizard.ProductSocket},
	} {
		d.Serial, d.Host, d.APIVersion, d.Enabled, d.CreatedAt, d.UpdatedAt = "aabbccddee0"+itoa(int64(i)), "127.0.0.1:1", 1, true, now, now
		if err := st.SaveDevice(ctx, d); err != nil {
			t.Fatal(err)
		}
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
		Contracts: contracts, Costs: &costs.Calculator{Store: st, Contracts: contracts, Loc: time.UTC,
			Now: func() time.Time { return time.Date(2026, 9, 1, 10, 7, 0, 0, time.UTC) }}}
	s.Appliances = &appliance.Service{Store: st, Loc: time.UTC, Log: log, Device: s.applianceDevice}
	if err := s.Appliances.Load(ctx); err != nil {
		t.Fatal(err)
	}
	return s, st, s.Handler()
}

func readSettings(t *testing.T, h http.Handler) (string, map[string]any, map[string]any) {
	t.Helper()
	w := do(h, "GET", "/api/advice/settings", "127.0.0.1:1", "", nil)
	var got struct {
		Revision string         `json:"revision"`
		Settings map[string]any `json:"settings"`
	}
	var all map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || json.Unmarshal(w.Body.Bytes(), &all) != nil || got.Revision == "" {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	return got.Revision, got.Settings, all
}

func readRevision(t *testing.T, h http.Handler) (string, map[string]any) {
	t.Helper()
	rev, set, _ := readSettings(t, h)
	return rev, set
}

// The settings and their revision in one answer belong together: the revision
// is the one GET gives for the same settings, and a stale save is refused.
func TestAdviceSettingsRevisionAndConflict(t *testing.T) {
	_, _, h := adviceServer(t)
	rev, _ := readRevision(t, h)
	body := `{"revision":"` + rev + `","settings":{"meter":"p1","import_only":true}}`
	w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var saved struct {
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if again, _ := readRevision(t, h); again != saved.Revision {
		t.Fatalf("answer revision %s, stored revision %s", saved.Revision, again)
	}
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", body, nil); w.Code != http.StatusConflict {
		t.Fatalf("stale save: %d, want 409", w.Code)
	}
	bad := `{"revision":"` + saved.Revision + `","settings":{"meter":"skt"}}`
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", bad, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("socket as meter: %d, want 400", w.Code)
	}
}

// Concurrent saves from the same revision: exactly one succeeds, the others get
// 409.
func TestAdviceConcurrentSavesOneWinner(t *testing.T) {
	_, _, h := adviceServer(t)
	rev, _ := readRevision(t, h)
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := `{"revision":"` + rev + `","settings":{"import_only":` + strconv.FormatBool(i%2 == 0) + `}}`
			codes <- do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", body, nil).Code
		}(i)
	}
	wg.Wait()
	close(codes)
	ok := 0
	for c := range codes {
		switch c {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
		default:
			t.Fatalf("status %d", c)
		}
	}
	if ok != 1 {
		t.Fatalf("%d saves succeeded from one revision, want 1", ok)
	}
}

// createAppliance posts an appliance and returns its id and revision.
func createAppliance(t *testing.T, h http.Handler, body string) (string, int64) {
	t.Helper()
	w := do(h, "POST", "/api/appliances", "127.0.0.1:1", body, nil)
	var got struct {
		Appliance struct {
			ID string `json:"id"`
		} `json:"appliance"`
		Revision int64 `json:"revision"`
	}
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Appliance.ID == "" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	return got.Appliance.ID, got.Revision
}

const vaatwasser = `{"appliance":{"name":"Vaatwasser","type":"dishwasher","manual":{"power_kw":1.2,"duration_min":60,"windows":[{"from":"08:00","until":"22:00"}]},"pinned":["energy_kwh","duration_min"],"flex":{"shiftable":true}}}`

// One release of compatibility (report §4.6a): GET gives the profiles
// derived from the appliances and says they are deprecated; an old app that
// sends them back unchanged saves, a change is refused with 409, and
// settings without profiles save as before.
func TestAdviceSettingsProfilesDeprecated(t *testing.T) {
	_, _, h := adviceServer(t)
	createAppliance(t, h, vaatwasser)
	rev, set, all := readSettings(t, h)
	if all["profiles_deprecated"] != true {
		t.Fatalf("profiles_deprecated missing: %v", all)
	}
	profiles, _ := set["profiles"].([]any)
	if len(profiles) != 1 || profiles[0].(map[string]any)["name"] != "Vaatwasser" {
		t.Fatalf("derived profiles %v", set["profiles"])
	}
	set["import_only"] = true
	same, _ := json.Marshal(map[string]any{"revision": rev, "settings": set})
	w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", string(same), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("unchanged profiles: %d %s", w.Code, w.Body)
	}
	rev, set, _ = readSettings(t, h)
	if set["import_only"] != true {
		t.Fatal("the rest of the settings was not saved")
	}
	profiles[0].(map[string]any)["duration_min"] = 90
	set["profiles"] = profiles
	changed, _ := json.Marshal(map[string]any{"revision": rev, "settings": set})
	w = do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", string(changed), nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Apparaten en profielen") {
		t.Fatalf("changed profiles: %d %s, want 409", w.Code, w.Body)
	}
	delete(set, "profiles")
	none, _ := json.Marshal(map[string]any{"revision": rev, "settings": set})
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", string(none), nil); w.Code != http.StatusOK {
		t.Fatalf("without profiles: %d %s", w.Code, w.Body)
	}
}

// The advice is planned per appliance, and only reads the published
// profiles.
func TestAdvicePerAppliance(t *testing.T) {
	_, _, h := adviceServer(t)
	id, _ := createAppliance(t, h, vaatwasser)
	w := do(h, "GET", "/api/advice", "127.0.0.1:1", "", nil)
	var res struct {
		Profiles []struct {
			Status    string `json:"status"`
			Appliance struct {
				ID string `json:"id"`
			} `json:"appliance"`
			Profile struct {
				ID string `json:"id"`
			} `json:"profile"`
		} `json:"profiles"`
		ValidUntil time.Time `json:"valid_until"`
		Timezone   string    `json:"timezone"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil {
		t.Fatalf("advice: %d %s", w.Code, w.Body)
	}
	if len(res.Profiles) != 1 || res.Profiles[0].Appliance.ID != id || res.Profiles[0].Profile.ID != id || res.Profiles[0].Status == "insufficient_data" {
		t.Fatalf("advice %s", w.Body)
	}
	if !res.ValidUntil.After(time.Now()) || res.Timezone != "UTC" {
		t.Fatalf("valid until %v, timezone %q", res.ValidUntil, res.Timezone)
	}
}

// Without a P1 meter there is no advice (the cost calculation needs it).
func TestAdviceNeedsTheMeter(t *testing.T) {
	s, _, _ := adviceServer(t)
	s.Costs = nil
	if w := do(s.Handler(), "GET", "/api/advice", "127.0.0.1:1", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("no costs: %d", w.Code)
	}
}

// The import-only statement is stored with the settings and is the assumption
// the advice reports.
func TestAdviceImportOnlyIsStoredAndReported(t *testing.T) {
	_, _, h := adviceServer(t)
	rev, _ := readRevision(t, h)
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", `{"revision":"`+rev+`","settings":{"import_only":true,"profiles":[]}}`, nil); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w := do(h, "GET", "/api/advice", "127.0.0.1:1", "", nil)
	var res struct {
		ImportOnly bool `json:"import_only"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK || !res.ImportOnly {
		t.Fatalf("advice import_only: %d %s", w.Code, w.Body)
	}
}

func TestAdviceFeedback(t *testing.T) {
	_, _, h := adviceServer(t)
	id, _ := createAppliance(t, h, vaatwasser)
	now := time.Now().In(prices.Amsterdam)
	today := now.Format(time.DateOnly)
	for _, c := range []struct {
		body string
		code int
	}{
		{`{"appliance_id":"` + id + `","day":"` + today + `","verdict":"planned"}`, http.StatusNoContent},
		{`{"appliance_id":"` + id + `","day":"` + now.AddDate(0, 0, 7).Format(time.DateOnly) + `","verdict":"planned"}`, http.StatusNoContent},
		{`{"appliance_id":"` + id + `","day":"` + now.AddDate(0, 0, 8).Format(time.DateOnly) + `","verdict":"planned"}`, http.StatusBadRequest},
		{`{"appliance_id":"` + id + `","day":"` + today + `","verdict":"maybe"}`, http.StatusBadRequest},
		{`{"appliance_id":"` + id + `","day":"2020-01-01","verdict":"done"}`, http.StatusBadRequest},
		{`{"appliance_id":"missing","day":"` + today + `","verdict":"done"}`, http.StatusNotFound},
	} {
		if w := do(h, "POST", "/api/advice/feedback", "127.0.0.1:1", c.body, nil); w.Code != c.code {
			t.Errorf("%s: %d %s, want %d", c.body, w.Code, w.Body, c.code)
		}
	}
}

// End to end, the case of a gateway whose P1 meter was added a month ago: a
// dynamic contract, no solar panels and no battery (no export), and only a
// month of measured history in the year (2026, when netting still applies).
// Without the import-only statement every run is a scenario; with it the
// advice is final and advises the cheap evening, and the save reaches every
// open app through the stream.
func TestAdviceImportOnlyDynamicWithoutSolarIsFinal(t *testing.T) {
	s, st, h := adviceServer(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 10, 10, 7, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	s.Costs.Now = s.Now
	if _, err := s.Contracts.Save(ctx, costs.Contract{Name: "Dynamisch", Start: "2026-05-01", Type: costs.TypeDynamic,
		Electricity: costs.Electricity{MarkupCt: 2, TaxCt: 10}}); err != nil {
		t.Fatal(err)
	}
	// one month of measured P1 history: import only, never export
	var qs []store.Quarter
	use, none := 0.1, 0.0
	for q := now.AddDate(0, -1, 0).Truncate(time.Hour); q.Before(now.Truncate(15 * time.Minute)); q = q.Add(15 * time.Minute) {
		qs = append(qs, store.Quarter{DeviceID: "p1", Start: q, ImportKWh: &use, ExportKWh: &none, Quality: history.QualityComplete, Coverage: 1})
	}
	if err := st.SaveQuarters(ctx, qs); err != nil {
		t.Fatal(err)
	}
	// market prices for today and tomorrow: dear in the day, cheap from 20:00
	var rows []store.MarketPrice
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 2*96; i++ {
		v := 300.0
		if h := (i % 96) / 4; h >= 20 {
			v = 50
		}
		rows = append(rows, store.MarketPrice{Start: day.Add(time.Duration(i) * 15 * time.Minute), Duration: 15 * time.Minute, Value: v, Source: "test"})
	}
	if err := st.SavePrices(ctx, prices.Market, rows); err != nil {
		t.Fatal(err)
	}
	createAppliance(t, h, vaatwasser)
	type dayAdvice struct {
		Day          string                      `json:"day"`
		Best         *struct{ Conditional bool } `json:"best"`
		Conditional  bool                        `json:"conditional"`
		Provisional  bool                        `json:"provisional"`
		ShiftAdvised bool                        `json:"shift_advised"`
		SavingEUR    float64                     `json:"saving_eur"`
		Usual        *struct{ State string }     `json:"usual"`
	}
	read := func() (bool, []dayAdvice) {
		w := do(h, "GET", "/api/advice", "127.0.0.1:1", "", nil)
		var res struct {
			ImportOnly bool `json:"import_only"`
			Profiles   []struct {
				Days         []dayAdvice `json:"days"`
				MinSavingEUR float64     `json:"min_saving_eur"`
			} `json:"profiles"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil || len(res.Profiles) != 1 {
			t.Fatalf("advice: %d %s", w.Code, w.Body)
		}
		// #191: the threshold and the usual start of each day are part of the answer
		if res.Profiles[0].MinSavingEUR <= 0 {
			t.Fatalf("no threshold: %s", w.Body)
		}
		for _, d := range res.Profiles[0].Days {
			if d.Usual == nil || d.Usual.State != "unknown" {
				t.Fatalf("day %s: usual %+v, want unknown without a pattern", d.Day, d.Usual)
			}
		}
		return res.ImportOnly, res.Profiles[0].Days
	}
	only, days := read()
	if only || len(days) == 0 || days[0].Best == nil || !days[0].Conditional || days[0].ShiftAdvised {
		t.Fatalf("without import-only: %v %+v, want a scenario", only, days)
	}

	events, cancel := s.Hub.Subscribe()
	defer cancel()
	rev, set, _ := readSettings(t, h)
	set["import_only"] = true
	delete(set, "profiles")
	body, _ := json.Marshal(map[string]any{"revision": rev, "settings": set})
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", string(body), nil); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	select {
	case ev := <-events:
		if !strings.Contains(string(ev), `"type":"appliances"`) {
			t.Fatalf("stream event %s, want appliances", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no stream event after the settings were saved")
	}

	only, days = read()
	if !only || days[0].Day != "2026-06-10" || days[0].Best == nil || days[0].Best.Conditional || days[0].Conditional || days[0].Provisional {
		t.Fatalf("import-only: %v %+v, want a final advice for today", only, days)
	}
	if !days[0].ShiftAdvised || days[0].SavingEUR <= 0.05 {
		t.Fatalf("import-only today: %+v, want the cheap evening advised", days[0])
	}
}

// Without thermal zones the advice has an empty climate list (never null).
func TestAdviceClimateEmpty(t *testing.T) {
	_, _, h := adviceServer(t)
	w := do(h, "GET", "/api/advice", "127.0.0.1:1", "", nil)
	var res struct {
		Climate []json.RawMessage `json:"climate"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Climate == nil || len(res.Climate) != 0 {
		t.Fatalf("advice: %d %s", w.Code, w.Body)
	}
}

func TestDashboardTariffsWithoutMarketData(t *testing.T) {
	_, _, handler := adviceServer(t)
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

func TestDashboardForecastOptIn(t *testing.T) {
	s, _, handler := adviceServer(t)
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
			t.Fatalf("status %d forecast %v prices %d gas %d", w.Code, got.Forecast, len(got.Prices), len(got.Gas))
		}
		if want && got.Prices[96].Day != "2026-03-29" {
			t.Fatal("Dutch day boundary")
		}
	}
	const opt = "&forecast=1"
	layout, err := LoadDashboardLayout(filepath.Join(t.TempDir(), "layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.DashboardLayout = layout
	if err := layout.set(keyLists{Order: []string{"advice"}}); err != nil {
		t.Fatal(err)
	}
	check(opt, false)
	rev, set := readRevision(t, handler)
	set["runeflow"] = true
	delete(set, "profiles")
	body, _ := json.Marshal(map[string]any{"revision": rev, "settings": set})
	if w := do(handler, "PUT", "/api/advice/settings", "127.0.0.1:1", string(body), nil); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	check("", false)
	check(opt, true)
	if err := layout.set(keyLists{Hidden: []string{"advice"}}); err != nil {
		t.Fatal(err)
	}
	check(opt, false)
}
