package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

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
	return s, st, s.Handler()
}

func readRevision(t *testing.T, h http.Handler) (string, map[string]any) {
	t.Helper()
	w := do(h, "GET", "/api/advice/settings", "127.0.0.1:1", "", nil)
	var got struct {
		Revision string         `json:"revision"`
		Settings map[string]any `json:"settings"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Revision == "" {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	return got.Revision, got.Settings
}

// The settings and their revision in one answer belong together: the revision
// is the one GET gives for the same settings, and a stale save is refused.
func TestAdviceSettingsRevisionAndConflict(t *testing.T) {
	_, _, h := adviceServer(t)
	rev, _ := readRevision(t, h)
	body := `{"revision":"` + rev + `","settings":{"profiles":[{"name":"Vaatwasser","duration_min":60,"power_kw":1.2,"from":"08:00","until":"22:00"}]}}`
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
	bad := `{"revision":"` + saved.Revision + `","settings":{"profiles":[{"name":"x","duration_min":7,"power_kw":1}]}}`
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", bad, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid save: %d, want 400", w.Code)
	}
}

// Concurrent saves from the same revision: exactly one succeeds, the others get
// 409, and the stored settings are the winner's.
func TestAdviceConcurrentSavesOneWinner(t *testing.T) {
	_, _, h := adviceServer(t)
	rev, _ := readRevision(t, h)
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := `{"revision":"` + rev + `","settings":{"profiles":[{"name":"P` + itoa(int64(i)) + `","duration_min":60,"power_kw":1}]}}`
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

// A linked device's run is the median of its measured runs over the last 14
// days; a profile whose run length differs from the measured runs gets no
// estimate, and a P1 meter cannot be linked. Nothing is refused for a gone
// device's link: that is shown on the profile.
func TestAdviceLinkedDeviceAndNoData(t *testing.T) {
	_, st, h := adviceServer(t)
	now := time.Now()
	base := now.Add(-13 * 24 * time.Hour).Truncate(costs.SlotStep)
	var qs []store.Quarter
	for q := base; q.Before(now.Truncate(costs.SlotStep)); q = q.Add(costs.SlotStep) {
		v := 0.0
		qs = append(qs, store.Quarter{DeviceID: "skt", Start: q, ImportKWh: &v, ExportKWh: &v, Quality: history.QualityComplete, Coverage: 1})
	}
	// three runs of two hours (8 quarter hours of 0.5 kWh), on different days
	for _, at := range []int{10, 300, 600} {
		for i := 0; i < 8; i++ {
			v := 0.5
			qs[at+i].ImportKWh = &v
		}
	}
	if err := st.SaveQuarters(context.Background(), qs); err != nil {
		t.Fatal(err)
	}
	rev, _ := readRevision(t, h)
	body := `{"revision":"` + rev + `","settings":{"profiles":[` +
		`{"name":"Droger","device_id":"skt","duration_min":120},` +
		`{"name":"Afwas","device_id":"skt","duration_min":60}]}}`
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", body, nil); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	rev, _ = readRevision(t, h)
	lamp := `{"revision":"` + rev + `","settings":{"profiles":[{"name":"Lamp","device_id":"p1","duration_min":60}]}}`
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", lamp, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("P1 link: %d %s, want 400", w.Code, w.Body)
	}
	w := do(h, "GET", "/api/advice", "127.0.0.1:1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("advice: %d %s", w.Code, w.Body)
	}
	var res struct {
		Profiles []struct {
			Profile struct {
				ID string `json:"id"`
			} `json:"profile"`
			Status string `json:"status"`
			Reason string `json:"reason"`
			Energy struct {
				Kind      string  `json:"kind"`
				KWhPerRun float64 `json:"kwh_per_run"`
			} `json:"energy"`
		} `json:"profiles"`
		ValidUntil time.Time `json:"valid_until"`
		Timezone   string    `json:"timezone"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Profiles) != 2 {
		t.Fatalf("profiles %s", w.Body)
	}
	droger, afwas := res.Profiles[0], res.Profiles[1]
	if droger.Profile.ID == "" || afwas.Profile.ID == "" || droger.Profile.ID == afwas.Profile.ID {
		t.Fatalf("profile ids not assigned: %+v %+v", droger.Profile, afwas.Profile)
	}
	if droger.Status != "ok" || droger.Energy.Kind != "measured" || droger.Energy.KWhPerRun < 3.99 || droger.Energy.KWhPerRun > 4.01 {
		t.Fatalf("linked device: %+v, want 4 kWh per two hour run", droger)
	}
	if afwas.Status != "insufficient_data" || !strings.Contains(afwas.Reason, "looptijd") {
		t.Fatalf("run length 60 against measured 120 minutes: %+v", afwas)
	}
	if !res.ValidUntil.After(now) || res.Timezone != "UTC" {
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
// the advice reports: without it every cost is a scenario.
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
