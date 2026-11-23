package report

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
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
			if err := fx.st.AddPluginSamples(ctx, "ac", at, []store.PluginSample{{Metric: "power", Value: on}, {Metric: "indoor", Value: 20}, {Metric: "preset", Value: preset}, {Metric: "outdoor", Value: 9}}); err != nil {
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
	if c.Name != "Woonkamer" || c.Plugin != "Airco" || c.OnHours == nil || !near(*c.OnHours, days*2) ||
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
