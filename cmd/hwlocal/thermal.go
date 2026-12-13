package main

import (
	"context"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/advice"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
)

// thermalCost prices the energy of a climate prognosis like the energy
// advice prices a run: the advice's P1 meter and its import-only
// statement, through costs.PriceSet.Run. nil: no meter chosen, or a
// quarter without a known price.
func thermalCost(st *store.Store, calc *costs.Calculator) func(ctx context.Context, start time.Time, kwh []float64) (*float64, error) {
	return func(ctx context.Context, start time.Time, kwh []float64) (*float64, error) {
		set, err := advice.LoadStored(ctx, st)
		if err != nil || set.Settings.Meter == "" || len(kwh) == 0 {
			return nil, err
		}
		prices, err := calc.PriceSet(ctx, set.Settings.Meter, start, start.Add(time.Duration(len(kwh))*costs.SlotStep), set.Settings.ImportOnly)
		if err != nil {
			return nil, err
		}
		run, ok := prices.Run(start, kwh)
		if !ok || !run.Known {
			return nil, nil
		}
		eur := run.EUR
		return &eur, nil
	}
}

// thermalDevices describes the plugin devices for the thermal zones: the
// source kind from the provider's HeatHours, the links, and the stored
// metric keys of their roles (the keys of the last reading, else the usual
// ones of the providers).
func thermalDevices(plugins *plugin.Manager) func() []thermal.Device {
	return func() []thermal.Device {
		var out []thermal.Device
		for _, d := range plugins.DeviceViews() {
			info, ok := plugin.Info(d.PluginType)
			if !ok {
				continue
			}
			roles := plugins.Roles(d.ID)
			role := func(r, fallback string) string {
				if k := roles[r]; k != "" {
					return k
				}
				return fallback
			}
			td := thermal.Device{ID: d.ID, Name: d.Name, Plugin: d.PluginName, RoomSensor: info.IsRoomSensor,
				LinkSensor: info.CanLinkSensor, Sensor: d.Sensor, Meter: d.Meter}
			switch info.HeatHours {
			case plugin.HeatOn:
				td.Kind = thermal.SourceAirco
				td.OnMetric, td.ModeMetric = role(plugin.RoleOn, defaultOnMetric), plugin.ModeMetric
				td.SetpointMetric = role(plugin.RoleSetpoint, "preset")
			case plugin.HeatMeter:
				td.Kind = thermal.SourceRadiator
				td.SetpointMetric = role(plugin.RoleSetpoint, "")
			case plugin.HeatDemand:
				td.Kind = thermal.SourceCV
				td.DemandMetric = role(plugin.RoleDemand, "heating")
				td.SetpointMetric = role(plugin.RoleSetpoint, "target")
			}
			switch {
			case info.CanLinkSensor:
				// the room value: the linked sensor first, else its own
				td.RoomMetric, td.OwnMetric = plugin.RoomMetric, plugin.RoomOwnMetric
			case info.IsRoomSensor:
				td.RoomMetric = role(plugin.RoleRoom, "temp")
			default:
				td.RoomMetric = role(plugin.RoleRoom, "")
			}
			out = append(out, td)
		}
		return out
	}
}
