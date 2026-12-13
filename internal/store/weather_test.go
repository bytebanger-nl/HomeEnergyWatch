package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Days stored before the source column count as the KNMI script's; the
// same mean from another source leaves a day as it was, another mean
// replaces value and source.
func TestWeatherDaySource(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if err := s.SaveWeatherDays(ctx, 260, []WeatherDay{{"2026-12-01", 4.5}, {"2026-12-02", 5}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWeatherDaysFrom(ctx, 260, "kdp", []WeatherDay{{"2026-12-01", 4.5}, {"2026-12-02", 5.2}, {"2026-12-03", 6}}); err != nil {
		t.Fatal(err)
	}
	for day, want := range map[string]string{"2026-12-01": "knmi-script", "2026-12-02": "kdp", "2026-12-03": "kdp", "2026-12-04": ""} {
		if src, err := s.WeatherDaySource(ctx, 260, day); err != nil || src != want {
			t.Fatalf("%s: %q %v", day, src, err)
		}
	}
	days, _ := s.WeatherDays(ctx, 260, "2026-12-01", "2026-12-03")
	if len(days) != 3 || days[1].TempC != 5.2 {
		t.Fatalf("%+v", days)
	}
}

// The time of the last check of the warnings never goes back.
func TestWeatherAlertCheckNeverBack(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	a := WeatherAlert{ID: "nl.1", Source: "meteoalarm", MsgType: "Alert", Sent: t0, Expires: t0.Add(6 * time.Hour), Level: 2}
	if err := s.SaveWeatherAlerts(ctx, "knmi:260", []WeatherAlert{a}, t0, t0.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWeatherAlerts(ctx, "knmi:260", nil, t0.Add(-30*time.Minute), t0.Add(-time.Hour)); !errors.Is(err, ErrStaleAlertCheck) {
		t.Fatalf("older check: %v", err)
	}
	checked, _ := s.WeatherAlertsChecked(ctx, "knmi:260")
	cur, _ := s.CurrentWeatherAlerts(ctx, "knmi:260", t0, t0.Add(time.Hour))
	if !checked.Equal(t0) || len(cur) != 1 {
		t.Fatalf("%v %v", checked, cur)
	}
}

// A gap that began before the window (its last measured hour lies
// outside) is found, clamped to the window start; one shorter than min
// once clamped is not.
func TestMeasuredGapBeforeWindow(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	temp := 4.0
	var hours []WeatherHour
	for _, h := range []int{1, 2, 3, 4, 5, 20, 21, 22, 23} {
		hours = append(hours, WeatherHour{At: day.Add(time.Duration(h) * time.Hour), TempC: &temp, Origin: OriginMeasured, Source: "kdp", FetchedAt: day})
	}
	if _, err := s.SaveWeatherHours(ctx, "knmi:260", hours); err != nil {
		t.Fatal(err)
	}
	from, to := day.Add(10*time.Hour), day.Add(23*time.Hour)
	gaps, err := s.MeasuredWeatherGaps(ctx, "knmi:260", from, to, 6*time.Hour)
	if err != nil || len(gaps) != 1 || !gaps[0].After.Equal(from) || !gaps[0].Before.Equal(day.Add(20*time.Hour)) {
		t.Fatalf("%+v %v", gaps, err)
	}
	if gaps, _ := s.MeasuredWeatherGaps(ctx, "knmi:260", day.Add(16*time.Hour), to, 6*time.Hour); len(gaps) != 0 {
		t.Fatalf("short after clamping: %+v", gaps)
	}
	if gaps, _ := s.MeasuredWeatherGaps(ctx, "knmi:260", day, to, 6*time.Hour); len(gaps) != 1 || !gaps[0].After.Equal(day.Add(5*time.Hour)) {
		t.Fatalf("whole gap: %+v", gaps)
	}
}
