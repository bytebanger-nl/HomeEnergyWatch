package appliance

import "time"

// Band is a typical range of a type: energy per cycle and duration in
// minutes. It is only an estimate, offered on request and shown as such.
type Band struct {
	KWhMin         float64 `json:"kwh_min"`
	KWhMax         float64 `json:"kwh_max"`
	DurationMinMin int     `json:"duration_min_min"`
	DurationMinMax int     `json:"duration_min_max"`
}

// TypeInfo describes an appliance type: its label, how it uses energy, its
// icon and its typical band (nil: none is given).
type TypeInfo struct {
	Type  Type   `json:"type"`
	Label string `json:"label"`
	Usage Usage  `json:"usage"`
	Icon  string `json:"icon"`
	Band  *Band  `json:"band"`
	// maxPause is the longest pause inside one cycle that minute data may
	// bridge (report §3.1); zero: never bridged.
	maxPause time.Duration
}

// washerPause is the longest pause of a washer or dishwasher inside one
// programme (soaking, drum pause) that may be bridged with minute evidence.
const washerPause = 15 * time.Minute

// types is the type table. The bands are typical ranges, an estimate (bron:
// typische bandbreedte, schatting): a washer at 40-60 °C 0.5-1.2 kWh in
// 1.5-3 h; a condenser dryer 1.5-4 kWh, a heat-pump dryer from 0.8 kWh, in
// 1-3 h; a dishwasher 0.9-1.3 kWh in 2-3.5 h. Air conditioners, boilers and
// other appliances vary too much for a band.
var types = []TypeInfo{
	{Type: TypeWasher, Label: "Wasmachine", Usage: UsageCycle, Icon: "washer",
		Band: &Band{KWhMin: 0.5, KWhMax: 1.2, DurationMinMin: 90, DurationMinMax: 180}, maxPause: washerPause},
	{Type: TypeDryer, Label: "Droger", Usage: UsageCycle, Icon: "dryer",
		Band: &Band{KWhMin: 0.8, KWhMax: 4.0, DurationMinMin: 60, DurationMinMax: 180}},
	{Type: TypeDishwasher, Label: "Vaatwasser", Usage: UsageCycle, Icon: "dishwasher",
		Band: &Band{KWhMin: 0.9, KWhMax: 1.3, DurationMinMin: 120, DurationMinMax: 210}, maxPause: washerPause},
	{Type: TypeAirco, Label: "Airco", Usage: UsageVariable, Icon: "airco"},
	{Type: TypeBoiler, Label: "Boiler", Usage: UsageContinuous, Icon: "boiler"},
	{Type: TypeOther, Label: "Overig", Usage: UsageCycle, Icon: "plug"},
}

// Types returns the type table in display order.
func Types() []TypeInfo { return append([]TypeInfo(nil), types...) }

// Info returns the description of a type; false for an unknown type.
func Info(t Type) (TypeInfo, bool) {
	for _, ti := range types {
		if ti.Type == t {
			return ti, true
		}
	}
	return TypeInfo{}, false
}

// MaxPause is the longest pause of a type that minute data may bridge.
func MaxPause(t Type) time.Duration {
	ti, _ := Info(t)
	return ti.maxPause
}

// usageFixed reports whether the type fixes its usage (only "other" lets the
// user choose).
func usageFixed(t Type) bool { return t != TypeOther }
