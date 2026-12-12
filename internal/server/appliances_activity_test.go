package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// GET /api/appliances lists the activity sources with the meter linked to
// each; an appliance gets one only when it has variable use and the
// source has an on/off history.
func TestApplianceActivitySources(t *testing.T) {
	s, st, h := adviceServer(t)
	ctx := context.Background()
	meter := "skt"
	s.Appliances.Activity = func() []appliance.ActivitySource {
		return []appliance.ActivitySource{{ID: "ac", Name: "Woonkamer", Plugin: "MHI", LinkedMeterID: &meter, OnMetric: "power", ModeMetric: "mode_heat_cool"},
			{ID: "ac2", Name: "Slaapkamer", Plugin: "MHI", OnMetric: "power"}}
	}
	w := do(h, "GET", "/api/appliances", "127.0.0.1:1", "", nil)
	var list struct {
		Sources json.RawMessage `json:"activity_sources"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	want := `[{"id":"ac2","name":"Slaapkamer","plugin":"MHI","linked_meter_id":null},{"id":"ac","name":"Woonkamer","plugin":"MHI","linked_meter_id":"skt"}]`
	if string(list.Sources) != want {
		t.Fatalf("activity_sources %s, want %s", list.Sources, want)
	}
	if err := st.SavePlugin(ctx, store.PluginInstance{ID: "mhi", Type: "mhi", Name: "MHI", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePluginDevice(ctx, store.PluginDevice{ID: "ac", PluginID: "mhi", Name: "Woonkamer", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for body, msg := range map[string]string{
		`{"appliance":{"name":"W","type":"washer","activity":{"plugin_device_id":"ac"}}}`:  "variabel gebruik",
		`{"appliance":{"name":"A","type":"airco","activity":{"plugin_device_id":"nope"}}}`: "niet gevonden",
		`{"appliance":{"name":"A","type":"airco","activity":{"plugin_device_id":"ac"}}}`:   "aan/uit-geschiedenis",
	} {
		w := do(h, "POST", "/api/appliances", "127.0.0.1:1", body, nil)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), msg) {
			t.Errorf("%s: %d %s, want 400 with %q", body, w.Code, w.Body, msg)
		}
	}
	if err := st.AddPluginSamples(ctx, "ac", time.Now().Add(-time.Hour), []store.PluginSample{{Metric: "power", Value: 1}}); err != nil {
		t.Fatal(err)
	}
	id, _ := createAppliance(t, h, `{"appliance":{"name":"Airco","type":"airco","source":{"device_id":"skt"},"activity":{"plugin_device_id":"ac"},"manual":{"power_kw":1.5}}}`)
	w = do(h, "GET", "/api/appliances/"+id, "127.0.0.1:1", "", nil)
	var got struct {
		Appliance struct {
			Activity *appliance.ActivityRef `json:"activity"`
		} `json:"appliance"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Appliance.Activity == nil || got.Appliance.Activity.PluginDeviceID != "ac" {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(do(h, "GET", "/api/appliances", "127.0.0.1:1", "", nil).Body.String(), `"activity":{"plugin_device_id":"ac","name":"`) {
		t.Fatal("the list does not show the activity source with its name")
	}
}
