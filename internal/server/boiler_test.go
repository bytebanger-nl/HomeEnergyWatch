package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/boiler"
	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// /api/boiler returns the gas per 5 minutes of a known device; without the
// service or with an unknown device it answers 404.
func TestBoilerView(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	if err := st.SaveDevice(ctx, store.Device{ID: "p1", Serial: "aabbccddeeff", ProductType: "HWE-P1",
		Host: "127.0.0.1:1", APIVersion: 1, Enabled: true, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	for m := -1; m < 10; m++ {
		gas := 1000.0
		if m >= 7 {
			gas += 0.05 // 50 L in the second step
		}
		if err := st.SaveMinute(ctx, store.Minute{DeviceID: "p1", Minute: t0.Add(time.Duration(m) * time.Minute), Samples: 1,
			Last: t0.Add(time.Duration(m) * time.Minute), GasM3: &gas}); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rec := history.NewRecorder(st, log, history.Config{Location: time.UTC})
	mgr := gateway.NewManager(st, rec, gateway.NewHub(), log, gateway.Config{})
	if err := mgr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := &Server{Manager: mgr, Recorder: rec, Hub: gateway.NewHub(), Log: log, Web: fstest.MapFS{}}
	const url = "/api/boiler?device=p1&from=2026-12-03T10:00:00Z&to=2026-12-03T10:10:00Z"
	if w := do(srv.Handler(), "GET", url, "127.0.0.1:1", "", nil); w.Code != 404 {
		t.Fatalf("without service: %d", w.Code)
	}
	srv.Boiler = &boiler.Service{Store: st}
	h := srv.Handler()
	if w := do(h, "GET", "/api/boiler?device=nope", "127.0.0.1:1", "", nil); w.Code != 404 {
		t.Fatalf("unknown device: %d", w.Code)
	}
	w := do(h, "GET", url, "127.0.0.1:1", "", nil)
	if w.Code != 200 {
		t.Fatalf("boiler: %d %s", w.Code, w.Body)
	}
	var res boiler.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.StepS != 300 || len(res.Points) != 2 || res.Points[1].UnknownL == nil || *res.Points[1].UnknownL != 50 {
		t.Fatalf("result %s", w.Body)
	}
}
