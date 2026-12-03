package main

import (
	"github.com/bytebanger-nl/homeenergywatch/internal/boiler"
	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

// boilerZones returns the plugin devices that report heating demand (tado
// rooms) as the boiler view's zones, with the metric key of their demand.
func boilerZones(plugins *plugin.Manager) func() []boiler.Zone {
	return func() []boiler.Zone {
		var out []boiler.Zone
		for _, d := range plugins.DeviceViews() {
			if !d.HeatDemand || !d.Enabled {
				continue
			}
			metric := plugins.Roles(d.ID)[plugin.RoleDemand]
			if metric == "" {
				metric = "heating" // no reading yet: tado's key
			}
			out = append(out, boiler.Zone{ID: d.ID, Name: d.Name, Metric: metric})
		}
		return out
	}
}
