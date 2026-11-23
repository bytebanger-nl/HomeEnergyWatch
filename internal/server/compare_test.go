package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/compare"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func TestCompareYears(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	for i, d := range []store.Device{{ID: "p1", ProductType: homewizard.ProductP1}, {ID: "wtr", ProductType: homewizard.ProductWater}} {
		d.Serial, d.Host, d.APIVersion, d.Enabled, d.CreatedAt, d.UpdatedAt = "aabbccddee1"+itoa(int64(i)), "127.0.0.1:1", 1, true, now, now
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
	calc := &costs.Calculator{Store: st, Contracts: contracts, Loc: time.UTC}
	// yesterday and the same day a year earlier: 1 kWh each
	y := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	one := 1.0
	for _, d := range []time.Time{y, compare.AddYears(y, -1)} {
		if err := st.SaveQuarters(ctx, []store.Quarter{{DeviceID: "p1", Start: d.Add(12 * time.Hour), ImportKWh: &one, Quality: history.QualityComplete, Coverage: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{Manager: mgr, Recorder: rec, Hub: gateway.NewHub(), Log: log, Web: fstest.MapFS{},
		Contracts: contracts, Costs: calc, Compare: &compare.Service{Recorder: rec, Energy: calc, Loc: time.UTC}}
	h := s.Handler()

	w := do(h, "GET", "/api/history/compare", "127.0.0.1:1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var res compare.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.To != y.Format(compare.DayLayout) || len(res.Years) != 2 || res.Years[0].Total[0] == nil || *res.Years[0].Total[0] != 1 {
		t.Fatalf("%+v", res)
	}
	for target, code := range map[string]int{
		"/api/history/compare?view=net":               http.StatusBadRequest,
		"/api/history/compare?kind=gas":               http.StatusBadRequest,
		"/api/history/compare?device=nope":            http.StatusNotFound,
		"/api/history/compare?kind=water&device=p1":   http.StatusBadRequest,
		"/api/history/compare?kind=water&view=kosten": http.StatusServiceUnavailable, // no water calculator
		"/api/history/compare?device=wtr":             http.StatusBadRequest,
		"/api/history/compare?kind=heating":           http.StatusNotFound, // no ista
	} {
		if w := do(h, "GET", target, "127.0.0.1:1", "", nil); w.Code != code {
			t.Errorf("%s: %d, want %d (%s)", target, w.Code, code, w.Body)
		}
	}
}
