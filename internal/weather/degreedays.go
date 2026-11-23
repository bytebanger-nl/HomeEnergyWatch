package weather

import (
	"math"
	"time"
)

// BaseTemp is the indoor temperature below which a house is heated, as the
// Dutch degree days count it (°C).
const BaseTemp = 18

// DegreeDays returns the weighted degree days of a day with mean
// temperature t: 18 °C minus t (never below zero), weighted by the month as
// the Dutch energy sector does (November–February 1.1, March and October
// 1.0, April–September 0.8), since the sun and wind differ per season.
func DegreeDays(month time.Month, t float64) float64 {
	return math.Max(0, BaseTemp-t) * monthWeight(month)
}

// CoolBaseTemp is the daily mean temperature above which a house may be
// cooled (°C).
const CoolBaseTemp = 18

// CoolingDegreeDays returns the cooling degree days of a day with mean
// temperature t: t minus 18 °C, never below zero (not weighted).
func CoolingDegreeDays(t float64) float64 { return math.Max(0, t-CoolBaseTemp) }

func monthWeight(m time.Month) float64 {
	switch {
	case m >= time.April && m <= time.September:
		return 0.8
	case m == time.March || m == time.October:
		return 1.0
	default:
		return 1.1
	}
}

// Degrees are the degree days of a station: measured per day, and the
// normal value per calendar day.
type Degrees struct {
	Station     int
	StationName string
	// Actual: the degree days of measured days (YYYY-MM-DD).
	Actual map[string]float64
	// Normal: the mean degree days per calendar day (MM-DD; 02-29 included)
	// over NormalFrom..NormalTo, smoothed over a few weeks.
	Normal               map[string]float64
	NormalFrom, NormalTo int // years
	// CoolActual and CoolNormal: the same for cooling degree days.
	CoolActual map[string]float64
	CoolNormal map[string]float64
	// Last: the last measured day, "" when none.
	Last string
}

// ExpectedCool returns the cooling degree days of a day like Expected.
func (d *Degrees) ExpectedCool(date string) (float64, bool) {
	if v, ok := d.CoolActual[date]; ok {
		return v, true
	}
	if len(date) < 10 {
		return 0, false
	}
	v, ok := d.CoolNormal[date[5:10]]
	return v, ok
}

// Expected returns the degree days of a day: measured when known, else
// normal. ok is false when neither is known.
func (d *Degrees) Expected(date string) (float64, bool) {
	if v, ok := d.Actual[date]; ok {
		return v, true
	}
	if len(date) < 10 {
		return 0, false
	}
	v, ok := d.Normal[date[5:10]]
	return v, ok
}

// smoothDays is the half width of the window over which normals are
// averaged: single days of a few years are noisy.
const smoothDays = 7

// normals computes the normal degree days per calendar day from measured
// days: per calendar day the mean over the years, then a moving average
// over ±smoothDays days around the year.
func normals(days map[string]float64) map[string]float64 {
	// calendar days of a leap year, in order
	var cal []string
	for d := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == 2024; d = d.AddDate(0, 0, 1) {
		cal = append(cal, d.Format("01-02"))
	}
	sum := map[string]float64{}
	n := map[string]int{}
	for date, v := range days {
		if len(date) < 10 {
			continue
		}
		sum[date[5:10]] += v
		n[date[5:10]]++
	}
	mean := make([]float64, len(cal))
	have := make([]bool, len(cal))
	for i, k := range cal {
		if n[k] > 0 {
			mean[i], have[i] = sum[k]/float64(n[k]), true
		}
	}
	out := map[string]float64{}
	for i, k := range cal {
		var s float64
		var c int
		for j := -smoothDays; j <= smoothDays; j++ {
			x := (i + j + len(cal)) % len(cal)
			if have[x] {
				s += mean[x]
				c++
			}
		}
		if c > 0 {
			out[k] = s / float64(c)
		}
	}
	return out
}
