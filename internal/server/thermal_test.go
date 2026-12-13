package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
)

func thermalServer(t *testing.T) http.Handler {
	t.Helper()
	s, st, _ := adviceServer(t)
	ctx := context.Background()
	if err := st.SavePlugin(ctx, store.PluginInstance{ID: "p", Type: "tado", Name: "P", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePluginDevice(ctx, store.PluginDevice{ID: "room", PluginID: "p", Name: "room", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	s.Thermal = &thermal.Service{Store: st, Log: s.Log, Devices: func() []thermal.Device {
		return []thermal.Device{{ID: "room", Name: "Kamer", RoomSensor: true, RoomMetric: "temp"},
			{ID: "ac", Name: "Airco", Kind: thermal.SourceAirco, OnMetric: "power"}}
	}}
	if err := s.Thermal.Load(ctx); err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

var jsonHeader = map[string]string{"Content-Type": "application/json"}

func TestThermalZonesAPI(t *testing.T) {
	h := thermalServer(t)
	const remote = "127.0.0.1:1"
	if w := do(h, "GET", "/api/thermal/zones/suggest", remote, "", nil); w.Code != 200 {
		t.Fatalf("suggest %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/thermal/zones", remote, `{"zone":{"name":"","sensor":"room"}}`, jsonHeader); w.Code != 400 {
		t.Fatalf("empty name %d %s", w.Code, w.Body)
	}
	w := do(h, "POST", "/api/thermal/zones", remote, `{"zone":{"name":"Woonkamer","sensor":"room","sources":[{"kind":"airco","device_id":"ac"}]}}`, jsonHeader)
	if w.Code != 201 {
		t.Fatalf("create %d %s", w.Code, w.Body)
	}
	var z struct {
		Config struct {
			ID string `json:"id"`
		} `json:"config"`
		Revision int64  `json:"revision"`
		Status   string `json:"status"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &z); err != nil || z.Config.ID == "" || z.Status != thermal.StatusLearning {
		t.Fatalf("created %s", w.Body)
	}
	w = do(h, "GET", "/api/thermal/zones", remote, "", nil)
	var list struct {
		Zones   []map[string]any `json:"zones"`
		Devices []map[string]any `json:"devices"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Zones) != 1 || len(list.Devices) != 2 {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID+"/profile", remote, "", nil); w.Code != 200 {
		t.Fatalf("profile %d %s", w.Code, w.Body)
	}
	body := `{"revision":` + strconv.FormatInt(z.Revision+1, 10) + `,"zone":{"name":"Kamer","sensor":"room"}}`
	if w := do(h, "PUT", "/api/thermal/zones/"+z.Config.ID, remote, body, jsonHeader); w.Code != 409 {
		t.Fatalf("stale update %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/thermal/zones/"+z.Config.ID, remote, `{"zone":{"name":"Kamer","sensor":"room"}}`, jsonHeader); w.Code != 400 {
		t.Fatalf("update without revision %d %s", w.Code, w.Body)
	}
	body = `{"revision":` + strconv.FormatInt(z.Revision, 10) + `,"zone":{"name":"Kamer","sensor":"room","manual":{"k":0.02},"pinned":["k"]}}`
	if w := do(h, "PUT", "/api/thermal/zones/"+z.Config.ID, remote, body, jsonHeader); w.Code != 200 {
		t.Fatalf("update %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/thermal/zones/"+z.Config.ID+"/learning", remote, `{"action":"pause"}`, jsonHeader); w.Code != 200 || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("pause %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/thermal/zones/"+z.Config.ID+"/learning", remote, `{"action":"nope"}`, jsonHeader); w.Code != 400 {
		t.Fatalf("bad action %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID+"/comfort/suggest", remote, "", nil); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"schedule":[]`) || !strings.Contains(w.Body.String(), `"reason":"Nog te weinig`) {
		t.Fatalf("comfort suggest %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/thermal/zones/nope/comfort/suggest", remote, "", nil); w.Code != 404 {
		t.Fatalf("comfort suggest unknown zone %d", w.Code)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID+"/quality", remote, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"calibrated":false`) {
		t.Fatalf("quality %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID+"/forecasts", remote, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"forecasts":[]`) {
		t.Fatalf("forecasts %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID+"/forecasts?from=2026-01-01T00:00:00Z&to=2026-06-01T00:00:00Z", remote, "", nil); w.Code != 400 {
		t.Fatalf("long period %d", w.Code)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID+"/forecasts?from=gisteren", remote, "", nil); w.Code != 400 {
		t.Fatalf("bad time %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/thermal/zones/"+z.Config.ID, remote, "", nil); w.Code != 400 {
		t.Fatalf("delete without revision %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/thermal/zones/"+z.Config.ID+"?revision="+strconv.FormatInt(z.Revision+1, 10), remote, "", nil); w.Code != 204 {
		t.Fatalf("delete %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/thermal/zones/"+z.Config.ID, remote, "", nil); w.Code != 404 {
		t.Fatalf("deleted %d", w.Code)
	}
}
