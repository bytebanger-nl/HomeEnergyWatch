package advice

import (
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

func TestRuneFlowLastDay(t *testing.T) {
	d := day(2027, 1, 1)
	now := d.Add(10 * time.Hour)
	_, calc := worldStore(t, d)
	r := &prices.Release{Generated: now.Add(-time.Hour), Fetched: now}
	env := Env{Calc: calc, Meter: "p1", Appliances: manualApps(manualApp("w", "Was", 60, 1)), Forecast: prices.Outlook{Release: r}}
	last := d.AddDate(0, 0, 7)
	for at := now; at.Before(last.AddDate(0, 0, 2)); at = at.Add(time.Hour) {
		r.Hours = append(r.Hours, prices.ForecastHour{Start: at, Value: .10})
	}
	build := func(n int) *Result {
		t.Helper()
		res, err := Build(t.Context(), env, Settings{ImportOnly: true, RuneFlow: true}, now, ams)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Week) != n || len(res.Profiles[0].Days) != n {
			t.Fatalf("days %d / %d, want %d", len(res.Week), len(res.Profiles[0].Days), n)
		}
		return res
	}
	res := build(8)
	if p := res.Week[7]; p.Day != "2027-01-08" || p.Forecast != 96 || len(p.Hours) != 24 {
		t.Fatalf("D+7 %+v", p)
	}
	set, err := calc.PriceSet(t.Context(), "p1", now, last.AddDate(0, 0, 2), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range set.WithForecast(r, now).Quarters() {
		if !q.Start.Before(last.AddDate(0, 0, 1)) && q.Known {
			t.Fatal("beyond D+7")
		}
	}
	end := last.Add(12 * time.Hour)
	r.Hours = r.Hours[:int(end.Sub(now)/time.Hour)]
	env.Forecast.Failed = true
	res = build(8)
	if p := res.Week[7]; p.Known != 48 || p.Total != 96 || p.Hours[12].Average != nil {
		t.Fatal("partial coverage")
	}
	if a := res.Profiles[0].Days[7]; a.Best == nil || a.Best.End.After(end) || !a.Provisional {
		t.Fatalf("partial advice %+v", a)
	}
	r.Hours = r.Hours[:len(r.Hours)-12]
	build(7)
	r.Generated = now.Add(-16 * time.Hour)
	if !build(2).Forecast.Stale {
		t.Fatal("expired")
	}
}

func TestRuneFlowLastDayClockChange(t *testing.T) {
	_, calc := worldStore(t, day(2027, 1, 1))
	for _, tc := range []struct {
		last  time.Time
		hours int
	}{{day(2027, 3, 28), 23}, {day(2027, 10, 31), 25}} {
		now := tc.last.AddDate(0, 0, -7).Add(10 * time.Hour)
		r := &prices.Release{Generated: now.Add(-time.Hour), Fetched: now}
		for at := tc.last; at.Before(tc.last.AddDate(0, 0, 1)); at = at.Add(time.Hour) {
			r.Hours = append(r.Hours, prices.ForecastHour{Start: at, Value: .1})
		}
		env := Env{Calc: calc, Meter: "p1", Appliances: manualApps(), Forecast: prices.Outlook{Release: r}}
		res, err := Build(t.Context(), env, Settings{ImportOnly: true, RuneFlow: true}, now, ams)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Week) != 8 || len(res.Week[7].Hours) != tc.hours || res.Week[7].Forecast != tc.hours*4 || res.Week[6].Known != 0 {
			t.Fatalf("%v D+7 expected %d hours", tc.last, tc.hours)
		}
	}
}
