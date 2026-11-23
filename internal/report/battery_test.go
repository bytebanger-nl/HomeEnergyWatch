package report

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	_ "github.com/bytebanger-nl/homeenergywatch/internal/plugin/mhi" // the plugin types, for how they count hours
	_ "github.com/bytebanger-nl/homeenergywatch/internal/plugin/tado"
	_ "github.com/bytebanger-nl/homeenergywatch/internal/plugin/tuya"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// The battery charges at noon (cheap) and discharges in the evening
// (expensive): the report shows its energy, charge level and what that
// shift was worth; an air conditioner shows its hours on, temperatures and
// the usage of its linked meter.
func TestBatteryAndClimateSections(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	from, to := MonthPeriod(time.Date(2026, 10, 10, 0, 0, 0, 0, ams), ams)
	var qs []store.Quarter
	for q := from; q.Before(to); q = q.Add(15 * time.Minute) {
		in, ex := 0.0, 0.0
		switch h := q.In(ams).Hour(); {
		case h >= 11 && h < 15:
			in = 0.25
		case h >= 18 && h < 21:
			ex = 0.3
		}
		qs = append(qs, store.Quarter{DeviceID: "b1", Start: q, ImportKWh: fp(in), ExportKWh: fp(ex), Quality: "complete", Coverage: 1, Source: store.SourceMeasured})
	}
	if err := fx.st.SaveQuarters(ctx, qs); err != nil {
		t.Fatal(err)
	}
	for i, soc := range []float64{20, 60, 90} {
		if err := fx.st.SaveMinute(ctx, store.Minute{DeviceID: "b1", Minute: from.Add(time.Duration(i) * time.Hour), Samples: 1, Last: from, SocPct: fp(soc)}); err != nil {
			t.Fatal(err)
		}
	}
	// an air conditioner on the socket s1, on from 18:00 to 20:00 every day
	if err := fx.st.SaveDevice(ctx, store.Device{ID: "s1", Name: "Koelkast", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.SavePlugin(ctx, store.PluginInstance{ID: "pm", Type: "mhi", Name: "Airco", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.SavePluginDevice(ctx, store.PluginDevice{ID: "ac", PluginID: "pm", Name: "Woonkamer", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.SetPluginMeter(ctx, "ac", "s1"); err != nil {
		t.Fatal(err)
	}
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		for h := 0; h < 24; h++ {
			on := 0.0
			if h >= 18 && h < 20 {
				on = 1
			}
			preset := 22.0
			if on == 0 {
				preset = 16 // not counted: off
			}
			at := time.Date(d.Year(), d.Month(), d.Day(), h, 10, 0, 0, ams)
			smp := []store.PluginSample{{Metric: "power", Value: on}, {Metric: "indoor", Value: 20}, {Metric: "preset", Value: preset}, {Metric: "outdoor", Value: 9}}
			if !d.Equal(from) { // the first day from before the mode was kept
				mode := 1.0 // heating at 18:00, cooling at 19:00
				if h == 19 {
					mode = -1
				}
				smp = append(smp, store.PluginSample{Metric: "mode_heat_cool", Value: mode})
			}
			if err := fx.st.AddPluginSamples(ctx, "ac", at, smp); err != nil {
				t.Fatal(err)
			}
		}
	}
	devices := fx.b.Devices
	fx.b.Devices = func() []Device { return append(devices(), Device{"b1", "Batterij", homewizard.KindBattery}) }
	fx.b.Weather = fakeOutdoor{}

	r, err := fx.b.Build(ctx, Request{From: from, To: to, Sections: []string{SecBattery, SecClimate}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Battery == nil || len(r.Battery.List) != 1 {
		t.Fatalf("battery %+v", r.Battery)
	}
	u := r.Battery.List[0]
	days := 31.0
	if !near(u.ChargedKWh, days*16*0.25) || !near(u.DischargedKWh, days*12*0.3) || len(u.Buckets) != 31 || !near(u.Buckets[0].ImportKWh, 4) {
		t.Fatalf("energy %+v", u)
	}
	if u.SocMin == nil || *u.SocMin != 20 || *u.SocMax != 90 || !near(*u.SocAvg, 170.0/3) {
		t.Fatalf("charge level %v %v %v", u.SocMin, u.SocAvg, u.SocMax)
	}
	// all-in price: market price with 21% VAT, plus markup and tax (incl. VAT)
	cheap, dear := 0.08*1.21+0.02+0.11, 0.2*1.21+0.02+0.11
	v := u.Value
	if v == nil || math.Abs(v.ChargeEUR-u.ChargedKWh*cheap) > 0.01 || math.Abs(v.DischargeEUR-u.DischargedKWh*dear) > 0.01 || v.UnpricedKWh != 0 {
		t.Fatalf("value %+v, want %v and %v", v, u.ChargedKWh*cheap, u.DischargedKWh*dear)
	}

	if r.Climate == nil || len(r.Climate.List) != 1 {
		t.Fatalf("climate %+v", r.Climate)
	}
	c := r.Climate.List[0]
	if c.Name != "Woonkamer" || c.Plugin != "Airco" || c.Hours == nil || !near(*c.Hours, days-1) || c.DemandPct != nil ||
		c.CoolHours == nil || !near(*c.CoolHours, days-1) || c.UnknownHours == nil || !near(*c.UnknownHours, 2) ||
		c.RoomC == nil || !near(*c.RoomC, 20) || !c.RoomOwn || !near(*c.SetpointC, 22) || !c.From.Equal(from) {
		t.Fatalf("climate %+v", c) // without an external sensor, the air conditioner's own
	}
	if r.Climate.OutdoorC == nil || *r.Climate.OutdoorC != 7.5 || r.Climate.OutdoorStation != "De Bilt" {
		t.Fatalf("outdoor %v %q", r.Climate.OutdoorC, r.Climate.OutdoorStation)
	}
	if c.Meter != "Koelkast" || c.MeterKWh == nil || !near(*c.MeterKWh, 0.01*float64(31*96+4)) || c.MeterEUR == nil || *c.MeterEUR <= 0 || c.SharedMeter {
		t.Fatalf("meter %+v", c)
	}
	if _, err := r.Bytes(); err != nil {
		t.Fatal(err)
	}
}

// fakeOutdoor is the KNMI: 7.5 °C on average.
type fakeOutdoor struct{}

func (fakeOutdoor) MeanTemp(context.Context, time.Time, time.Time) (*float64, string, error) {
	return fp(7.5), "De Bilt", nil
}

// A Tuya radiator heats when its meter draws power, whatever its switch
// says: on with a low setpoint, or off with a high one. tado heats while it
// has heating demand. Its datapoint keys come from the gateway's roles.
func TestClimateHeatingHours(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	from, to := MonthPeriod(time.Date(2026, 10, 10, 0, 0, 0, 0, ams), ams)
	for _, d := range []store.Device{{ID: "s1", Name: "Koelkast", Enabled: true}, {ID: "rm", Name: "Radiatormeter", Enabled: true}} {
		if err := fx.st.SaveDevice(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []store.PluginInstance{{ID: "pt", Type: "tuya", Name: "Tuya", Enabled: true}, {ID: "pd", Type: "tado", Name: "tado", Enabled: true}} {
		if err := fx.st.SavePlugin(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []store.PluginDevice{{ID: "rad", PluginID: "pt", Name: "Badkamer", Enabled: true}, {ID: "zone", PluginID: "pd", Name: "Woonkamer", Enabled: true}} {
		if err := fx.st.SavePluginDevice(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := fx.st.SetPluginMeter(ctx, "rad", "rm"); err != nil {
		t.Fatal(err)
	}
	// the radiator is always switched on; it heats 06:00-07:30 (1500 W,
	// setpoint 24) and idles the rest of the day (2 W, setpoint 16)
	for m := from; m.Before(from.AddDate(0, 0, 2)); m = m.Add(time.Minute) {
		lt := m.In(ams)
		heat := lt.Hour() == 6 || (lt.Hour() == 7 && lt.Minute() < 30)
		w := 2.0
		if heat {
			w = 1500
		}
		if err := fx.st.SaveMinute(ctx, store.Minute{DeviceID: "rm", Minute: m, Samples: 1, Last: m, RateAvg: fp(w), RateMin: fp(w), RateMax: fp(w)}); err != nil {
			t.Fatal(err)
		}
		if lt.Minute()%10 != 0 {
			continue
		}
		set := 16.0
		if lt.Hour() == 6 || lt.Hour() == 7 {
			set = 24
		}
		demand := 0.0
		if lt.Hour() >= 17 && lt.Hour() < 20 {
			demand = 40
		}
		if err := fx.st.AddPluginSamples(ctx, "rad", m, []store.PluginSample{{Metric: "dp1", Value: 1}, {Metric: "dp16", Value: set}, {Metric: "dp24", Value: 19}}); err != nil {
			t.Fatal(err)
		}
		if err := fx.st.AddPluginSamples(ctx, "zone", m, []store.PluginSample{{Metric: "power", Value: 1}, {Metric: "temp", Value: 20.5}, {Metric: "target", Value: 20}, {Metric: "heating", Value: demand}}); err != nil {
			t.Fatal(err)
		}
	}
	fx.b.PluginRoles = func(id string) map[string]string {
		if id == "rad" {
			return map[string]string{"on": "dp1", "setpoint": "dp16", "room": "dp24"}
		}
		return nil
	}
	r, err := fx.b.Build(ctx, Request{From: from, To: to, Sections: []string{SecClimate}})
	if err != nil || r.Climate == nil || len(r.Climate.List) != 2 {
		t.Fatalf("%v %+v", err, r.Climate)
	}
	rad, zone := r.Climate.List[0], r.Climate.List[1]
	// two days of 1.5 h heating, though it was switched on all the time
	if rad.Name != "Badkamer" || rad.Hours == nil || !near(*rad.Hours, 3) || rad.SetpointC == nil || !near(*rad.SetpointC, 24) ||
		rad.RoomC == nil || !near(*rad.RoomC, 19) || !rad.RoomOwn || rad.DemandPct != nil {
		t.Fatalf("radiator %+v", rad)
	}
	// tado: 3 hours of demand a day, the hours on do not count
	if zone.Hours == nil || !near(*zone.Hours, 6) || zone.DemandPct == nil || !near(*zone.DemandPct, 40.0*3/24) ||
		zone.RoomC == nil || !near(*zone.RoomC, 20.5) || zone.RoomOwn || !near(*zone.SetpointC, 20) {
		t.Fatalf("tado %+v", zone)
	}
	// without a meter a radiator's heating hours are unknown
	if err := fx.st.SetPluginMeter(ctx, "rad", ""); err != nil {
		t.Fatal(err)
	}
	r, _ = fx.b.Build(ctx, Request{From: from, To: to, Sections: []string{SecClimate}})
	if r.Climate.List[0].Hours != nil {
		t.Fatalf("radiator without a meter %+v", r.Climate.List[0])
	}
	if _, err := r.Bytes(); err != nil {
		t.Fatal(err)
	}
}
