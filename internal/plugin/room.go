package plugin

import (
	"time"
)

// RoomMetric is the room temperature of a device that can have an external
// sensor (CanLinkSensor: an air conditioner, a Tuya radiator): the linked
// sensor's (tado) while it is online and recent, else the device's own
// (Metric.Room). Reports, automations, the dashboard and manual control all
// read this one value. RoomOwnMetric is stored next to it in the history:
// 1 when it came from the device's own sensor.
const (
	RoomMetric    = "room"
	RoomOwnMetric = "room_own"
)

// roomOwnLabel is the label of a room temperature of the device's own sensor.
const roomOwnLabel = "Kamer · eigen sensor"

// roomMaxAge: an external sensor's reading older than this is not used.
const roomMaxAge = 30 * time.Minute

// withRoom adds RoomMetric to a reading of a device that can have an
// external sensor; called with m.mu held.
func (m *Manager) withRoom(v DeviceView, r Reading, now time.Time) Reading {
	if !v.CanLinkSensor || !r.Online {
		return r
	}
	out := r
	out.Metrics = append([]Metric(nil), r.Metrics...)
	if v.Sensor != "" {
		if s, ok := m.latest[v.Sensor]; ok && s.Reading != nil && s.Reading.Online && s.LastSeen != nil && now.Sub(*s.LastSeen) <= roomMaxAge {
			if t, ok := roomOf(*s.Reading); ok {
				out.Metrics = append(out.Metrics, Metric{Key: RoomMetric, Label: "Kamer · " + s.Name, Kind: MetricNumber, Value: t, Unit: "°C"})
				return out
			}
		}
	}
	if t, ok := roomOf(r); ok {
		out.Metrics = append(out.Metrics, Metric{Key: RoomMetric, Label: roomOwnLabel, Kind: MetricNumber, Value: t, Unit: "°C"})
	}
	return out
}

// roomOf returns a reading's own room temperature (Metric.Room).
func roomOf(r Reading) (float64, bool) {
	for _, mt := range r.Metrics {
		if mt.Room {
			return Number(mt.Value)
		}
	}
	return 0, false
}
