package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

// steadyWeather is a weather.Reader with a flat forecast around now.
type steadyWeather struct{ now time.Time }

func (w steadyWeather) Location(context.Context) weather.Location {
	return weather.StationLocation(260)
}

func (w steadyWeather) ForecastAsOf(_ context.Context, location string, asOf time.Time) (*weather.Forecast, error) {
	issued := w.now.Add(-time.Hour).Truncate(time.Hour)
	if !asOf.IsZero() && asOf.Before(issued) {
		return nil, nil
	}
	f := &weather.Forecast{Revision: 1, Location: location, Source: "openmeteo", IssuedAt: issued, FetchedAt: issued}
	for h := 0; h < 60; h++ {
		t := 5.0
		f.Hours = append(f.Hours, weather.Hour{ValidAt: issued.Add(time.Duration(h) * time.Hour), TempC: &t})
	}
	return f, nil
}

func (w steadyWeather) Observations(context.Context, string, time.Time, time.Time) ([]weather.Obs, error) {
	return nil, nil
}

func (w steadyWeather) ForecastErrors(context.Context, string, time.Time, time.Duration) ([]weather.HorizonError, error) {
	return nil, nil
}

// A zone whose sensor has readings from the last minutes gets a prognosis,
// also right after the gateway (re)started: the current, unfinished
// five-minute block counts, and within it the external sensor's readings
// win over the air conditioner's own (return air) ones. The zone shows the
// current room temperature with its origin.
func TestThermalAdviceRecentReadings(t *testing.T) {
	s, st, _ := adviceServer(t)
	ctx := context.Background()
	if err := st.SavePlugin(ctx, store.PluginInstance{ID: "p", Type: "mhi", Name: "P", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"ac", "tado"} {
		if err := st.SavePluginDevice(ctx, store.PluginDevice{ID: id, PluginID: "p", Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	// a moment two and a half minutes into a five-minute block: every
	// reading after the restart lies in the unfinished block
	now := time.Now().Truncate(5 * time.Minute).Add(150 * time.Second)
	s.Now = func() time.Time { return now }
	add := func(at time.Time, room, own float64) {
		t.Helper()
		if err := st.AddPluginSamples(ctx, "ac", at, []store.PluginSample{{Metric: "room", Value: room}, {Metric: "room_own", Value: own},
			{Metric: "power", Value: 0}, {Metric: "mode_heat_cool", Value: 1}, {Metric: "preset", Value: 21}}); err != nil {
			t.Fatal(err)
		}
	}
	// a run two days ago, then the gateway was off until a few minutes ago
	for i := 0; i < 20; i++ {
		add(now.Add(-48*time.Hour+time.Duration(i)*30*time.Second), 19, 0)
	}
	// after the restart: first the air conditioner's own sensor (the
	// external one was not read yet), then the external sensor
	start := now.Add(-140 * time.Second)
	for i := 0; i < 5; i++ {
		own, room := 0.0, 20.0
		if i < 2 {
			own, room = 1, 24 // return air
		}
		add(start.Add(time.Duration(i)*30*time.Second), room, own)
	}
	s.Thermal = &thermal.Service{Store: st, Log: s.Log, Now: func() time.Time { return now }, Weather: steadyWeather{now: now}, Devices: func() []thermal.Device {
		return []thermal.Device{{ID: "ac", Name: "Airco", Kind: thermal.SourceAirco, LinkSensor: true, Sensor: "tado", RoomMetric: "room",
			OwnMetric: "room_own", OnMetric: "power", ModeMetric: "mode_heat_cool", SetpointMetric: "preset"},
			{ID: "tado", Name: "tado", RoomSensor: true, RoomMetric: "temp"}}
	}}
	if err := s.Thermal.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	const remote = "127.0.0.1:1"
	body := `{"zone":{"name":"Woonkamer","sensor":"ac","sources":[{"kind":"airco","device_id":"ac"}],
		"manual":{"k":0.02,"airco:ac/heat/rise_60":1.5},"pinned":["k","airco:ac/heat/rise_60"],
		"comfort":{"schedule":[{"days":[1,2,3,4,5,6,7],"at":"07:00","target_c":21}]}}}`
	w := do(h, "POST", "/api/thermal/zones", remote, body, jsonHeader)
	if w.Code != http.StatusCreated {
		t.Fatalf("create %d %s", w.Code, w.Body)
	}
	// the service publishes the first profile (Run does this in the gateway)
	s.Thermal.Process(ctx)
	var z struct {
		Config struct {
			ID string `json:"id"`
		} `json:"config"`
		Indoor *thermal.IndoorNow `json:"indoor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &z); err != nil {
		t.Fatal(err)
	}
	w = do(h, "GET", "/api/thermal/zones/"+z.Config.ID, remote, "", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &z); err != nil {
		t.Fatal(err)
	}
	in := z.Indoor
	if in == nil || in.Value != 20 || in.Origin != thermal.OriginExternal || in.Class != thermal.SensorRoom || in.Device != "tado" ||
		!in.Representative || in.At.Before(now.Add(-time.Minute)) {
		t.Fatalf("indoor %+v", in)
	}
	w = do(h, "GET", "/api/advice", remote, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("advice %d %s", w.Code, w.Body)
	}
	var adv struct {
		Climate []struct {
			ReasonCode string `json:"reason_code"`
			Reason     string `json:"reason"`
			Prognosis  struct {
				Available bool          `json:"available"`
				Path      *thermal.Path `json:"path"`
			} `json:"prognosis"`
		} `json:"climate"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &adv); err != nil || len(adv.Climate) != 1 {
		t.Fatalf("advice %s", w.Body)
	}
	c := adv.Climate[0]
	if !c.Prognosis.Available || c.Prognosis.Path == nil || len(c.Prognosis.Path.Median) == 0 {
		t.Fatalf("no prognosis: %s %q", c.ReasonCode, c.Reason)
	}
	// it starts from the external sensor's 20 °C, not the return air
	if m := c.Prognosis.Path.Median[0]; m < 19.5 || m > 20.5 {
		t.Fatalf("prognosis starts at %.2f", m)
	}
}
