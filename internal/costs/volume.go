package costs

import (
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/history"
)

// Volume is what the meters counted: kWh for electricity, m³ for gas and water.
type Volume struct {
	ImportKWh float64 `json:"import_kwh"`
	ExportKWh float64 `json:"export_kwh"`
	GasM3     float64 `json:"gas_m3"`
	WaterM3   float64 `json:"water_m3"`
}

// LiveVolume is the meters' own count since midnight. A counter whose value
// at midnight is not known has no count (nil): that is unknown, not zero.
type LiveVolume struct {
	ImportKWh *float64 `json:"import_kwh"`
	ExportKWh *float64 `json:"export_kwh"`
	GasM3     *float64 `json:"gas_m3"`
	WaterM3   *float64 `json:"water_m3"`
}

// Difference is live minus processed per counter, signed: a positive value is
// usage the costs do not include yet; a negative value is usage the costs
// count but the live count does not show (processed ahead of the live count,
// for instance after a meter reset). Nil where the live count is unknown.
type Difference struct {
	ImportKWh *float64 `json:"import_kwh"`
	ExportKWh *float64 `json:"export_kwh"`
	GasM3     *float64 `json:"gas_m3"`
	WaterM3   *float64 `json:"water_m3"`
}

// LiveOf reads a LiveVolume from a live reading's today values
// (history.Recorder.Today): a key that is absent stays nil.
func LiveOf(today map[string]float64) LiveVolume {
	get := func(key string) *float64 {
		v, ok := today[key]
		if !ok {
			return nil
		}
		return &v
	}
	return LiveVolume{
		ImportKWh: get(history.TodayImportKWh),
		ExportKWh: get(history.TodayExportKWh),
		GasM3:     get(history.TodayGasM3),
		WaterM3:   get(history.TodayWaterM3),
	}
}

// Today sets the meter's live reading of the current day next to the
// processed costs of that day. Processed is what the day bucket counts: its
// quarter hours that are settled and complete up to Through. Difference is
// live minus processed; the two add up to the live count exactly, whatever
// the sign. Nothing is clamped or rounded to zero here: a page decides how to
// show a difference.
type Today struct {
	AsOf       time.Time  `json:"as_of"`            // when the live reading was taken
	Through    time.Time  `json:"through,omitzero"` // the processed quarter hours end here (see Bucket.Through)
	Live       LiveVolume `json:"live"`             // the counters since midnight (null: unknown)
	Processed  Volume     `json:"processed"`        // what the day bucket counts
	Difference Difference `json:"difference"`       // live minus processed (null: live unknown)
}

// NewToday pairs the live count with the processed day bucket.
func NewToday(day *Bucket, live LiveVolume, asOf time.Time) Today {
	processed := Volume{ImportKWh: day.ImportKWh, ExportKWh: day.ExportKWh, GasM3: day.GasM3, WaterM3: day.WaterM3}
	return Today{
		AsOf:      asOf,
		Through:   day.Through,
		Live:      live,
		Processed: processed,
		Difference: Difference{
			ImportKWh: difference(live.ImportKWh, processed.ImportKWh),
			ExportKWh: difference(live.ExportKWh, processed.ExportKWh),
			GasM3:     difference(live.GasM3, processed.GasM3),
			WaterM3:   difference(live.WaterM3, processed.WaterM3),
		},
	}
}

func difference(live *float64, processed float64) *float64 {
	if live == nil {
		return nil
	}
	d := *live - processed
	return &d
}
