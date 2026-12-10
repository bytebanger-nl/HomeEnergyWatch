package homekit

import (
	"fmt"
	"math"
	"strconv"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

// Target heating/cooling states of a HAP thermostat.
const (
	stateOff  = 0
	stateHeat = 1
	stateAuto = 3
)

// Current heating/cooling state: 2 means the boiler is asked for heat right now.
const curHeating = 2

// Setpoint range and step of a HomeKit thermostat (HAP reports the exact range;
// these match the bridge's values and keep the PWA slider sane).
const (
	setpointMin  = 5.0
	setpointMax  = 25.0
	setpointStep = 0.5
)

// stateLabels are the labels of the "mode" metric and the select control.
var stateLabels = map[int]string{
	stateOff:  "Uit",
	stateHeat: "Verwarmen",
	stateAuto: "Automatisch",
}

// stateValues maps the select control's values to HAP target states.
var stateValues = map[string]int{
	"off":  stateOff,
	"heat": stateHeat,
	"auto": stateAuto,
}

// thermostat is one thermostat accessory of a bridge, as the provider sees it.
type thermostat struct {
	aid    uint64
	serial string
	name   string
	svc    service
}

// thermostats lists the thermostat accessories of a bridge: the devices that
// drive a central heating boiler. Other accessories (the bridge itself,
// sensors, plugs) are left out.
func thermostats(accs []accessory) []thermostat {
	var out []thermostat
	for _, a := range accs {
		svc := a.service(svcThermostat)
		if svc == nil {
			continue
		}
		t := thermostat{aid: a.Aid, svc: *svc}
		if info := a.service(svcAccessoryInfo); info != nil {
			t.serial = str(info.char(chrSerial))
			t.name = str(info.char(chrName))
		}
		if t.name == "" {
			t.name = fmt.Sprintf("Thermostaat %d", a.Aid)
		}
		out = append(out, t)
	}
	return out
}

// str returns a characteristic's value as text ("" if missing).
func str(c *characteristic) string {
	if c == nil {
		return ""
	}
	s, _ := c.Value.(string)
	return s
}

// num returns a characteristic's value as a number, ok false if missing.
func num(c *characteristic) (float64, bool) {
	if c == nil {
		return 0, false
	}
	return plugin.Number(c.Value)
}

// reading builds the generic reading of a thermostat. Heating is binary: the
// boiler is asked for heat (100) or not (0). It is not a modulation level.
func (t thermostat) reading() plugin.Reading {
	svc := t.svc
	var m []plugin.Metric
	if v, ok := num(svc.char(chrCurrentTemperature)); ok {
		m = append(m, plugin.Metric{Key: "temp", Label: "Temperatuur", Kind: plugin.MetricNumber,
			Value: round1(v), Unit: "°C", Role: plugin.RoleRoom})
	}
	target, hasTarget := num(svc.char(chrTargetTemperature))
	if hasTarget {
		m = append(m, plugin.Metric{Key: "target", Label: "Ingesteld", Kind: plugin.MetricNumber,
			Value: round1(target), Unit: "°C", Role: plugin.RoleSetpoint})
	}
	if v, ok := num(svc.char(chrCurrentRelHumidity)); ok {
		m = append(m, plugin.Metric{Key: "humidity", Label: "Luchtvochtigheid", Kind: plugin.MetricNumber,
			Value: math.Round(v), Unit: "%"})
	}
	cur, hasCur := num(svc.char(chrCurrentHeatingCooling))
	heating := 0.0
	if hasCur && int(cur) == curHeating {
		heating = 100
	}
	if hasCur {
		m = append(m, plugin.Metric{Key: "heating", Label: "Verwarming", Kind: plugin.MetricNumber,
			Value: heating, Unit: "%", Role: plugin.RoleDemand})
	}
	mode, hasMode := num(svc.char(chrTargetHeatingCooling))
	if hasMode {
		st := int(mode)
		label := stateLabels[st]
		if label == "" {
			label = "Onbekend"
		}
		on := st != stateOff
		m = append(m, plugin.Metric{Key: "power", Label: "Aan", Kind: plugin.MetricBool, Value: on, Role: plugin.RoleOn})
		modeMetric := plugin.Metric{Key: "mode", Label: "Stand", Kind: plugin.MetricText, Value: label, Role: plugin.RoleMode}
		if on {
			modeMetric.Mode = plugin.ModeHeat
		}
		m = append(m, modeMetric)
	}
	return plugin.Reading{Online: true, Metrics: m}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Controls: a temperature (setpoint) and a mode (off, heat, auto). The
// control's metric keys point at the readings above.
func (t thermostat) controls() []plugin.Control {
	return []plugin.Control{
		{Key: "target", Label: "Temperatuur", Kind: plugin.ControlSetpoint, Metric: "target",
			Min: setpointMin, Max: setpointMax, Step: setpointStep, Unit: "°C"},
		{Key: "mode", Label: "Stand", Kind: plugin.ControlSelect, Metric: "mode",
			Options: []plugin.Option{
				{Value: "off", Label: stateLabels[stateOff]},
				{Value: "heat", Label: stateLabels[stateHeat]},
				{Value: "auto", Label: stateLabels[stateAuto]},
			}},
	}
}

// wire converts a checked control value to what the characteristic takes,
// and names the characteristic type it writes.
func wire(key string, value any) (chr string, v any, err error) {
	switch key {
	case "target":
		f, ok := plugin.Number(value)
		if !ok {
			return "", nil, fmt.Errorf("homekit: temperatuur verwacht")
		}
		return chrTargetTemperature, f, nil
	case "mode":
		s, ok := value.(string)
		if !ok {
			return "", nil, fmt.Errorf("homekit: stand verwacht")
		}
		st, ok := stateValues[s]
		if !ok {
			return "", nil, fmt.Errorf("homekit: onbekende stand %q", s)
		}
		return chrTargetHeatingCooling, float64(st), nil
	}
	return "", nil, fmt.Errorf("homekit: onbekende bediening %q", key)
}

// sameValue reports whether a read-back value equals what was written.
func sameValue(written any, read *characteristic) bool {
	w, ok1 := plugin.Number(written)
	r, ok2 := num(read)
	if !ok1 || !ok2 {
		return false
	}
	return math.Abs(w-r) < 0.05
}

// formatValue is used in error text.
func formatValue(v any) string {
	if f, ok := plugin.Number(v); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}
