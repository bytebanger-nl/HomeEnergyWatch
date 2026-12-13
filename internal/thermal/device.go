package thermal

import "sort"

// Device is a plugin device as the thermal model sees it (neutral: no
// plugin types). The wiring (cmd/hwlocal) fills it from the plugin manager:
// the kind from the provider's HeatHours, the links and the stored metric
// keys of its roles.
type Device struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Plugin string `json:"plugin"`
	// Kind is the source kind the device can be (SourceAirco,
	// SourceRadiator, SourceCV for a thermostat zone with heating demand);
	// "" when it heats nothing itself.
	Kind string `json:"kind"`
	// RoomSensor: the device measures a room itself (a thermostat).
	// LinkSensor: it may have an external sensor (Sensor, "" none), whose
	// value goes before its own in the stored "room" value.
	RoomSensor bool   `json:"room_sensor"`
	LinkSensor bool   `json:"link_sensor"`
	Sensor     string `json:"sensor,omitempty"`
	// Meter is the HomeWizard meter linked to the device ("" none).
	Meter string `json:"meter,omitempty"`
	// The stored metric keys: on/off, mode (heat 1, cool -1), the room
	// temperature series of the zone ("room" for a device with LinkSensor,
	// else its own RoleRoom key; "" none), heating demand and setpoint.
	OnMetric       string `json:"-"`
	ModeMetric     string `json:"-"`
	RoomMetric     string `json:"-"`
	OwnMetric      string `json:"-"` // 1 when RoomMetric came from the device's own sensor ("" never)
	DemandMetric   string `json:"-"`
	SetpointMetric string `json:"-"`
}

// ownClass is the class of the device's own sensor.
func (d Device) ownClass() string {
	switch {
	case d.RoomSensor:
		return SensorRoom
	case d.Kind == SourceAirco:
		return SensorReturnAir
	}
	return SensorInDevice
}

// SensorClass is the class of the zone sensor that device is now: its
// linked external sensor when it has one, else its own.
func (d Device) SensorClass() string {
	if d.LinkSensor && d.Sensor != "" {
		return SensorRoom
	}
	return d.ownClass()
}

// Suggestion is a zone HEW proposes from the existing links: the user
// confirms or corrects it. Exists: a zone already uses this sensor.
type Suggestion struct {
	Name        string   `json:"name"`
	Sensor      string   `json:"sensor"`
	SensorClass string   `json:"sensor_class"`
	Sources     []Source `json:"sources"`
	Exists      bool     `json:"exists"`
	// Note explains a sensor that is not a room sensor.
	Note string `json:"note,omitempty"`
}

// Suggest proposes zones from the plugin devices (§5.4): every climate
// device that may have an external sensor (an air conditioner, a radiator)
// with its linked sensor (else its own) and, when that sensor is a
// thermostat zone with heating demand, the central heating beside it;
// every thermostat zone not linked to such a device. used are the sensors
// zones already have.
func Suggest(devices []Device, used map[string]bool) []Suggestion {
	byID := map[string]Device{}
	linked := map[string]bool{}
	for _, d := range devices {
		byID[d.ID] = d
		if d.LinkSensor && d.Sensor != "" {
			linked[d.Sensor] = true
		}
	}
	var out []Suggestion
	for _, d := range devices {
		switch {
		case d.LinkSensor && (d.Kind == SourceAirco || d.Kind == SourceRadiator):
			s := Suggestion{Name: d.Name, Sensor: d.ID, SensorClass: d.SensorClass(), Sources: []Source{{Kind: d.Kind, DeviceID: d.ID}}}
			if t, ok := byID[d.Sensor]; ok && t.Kind == SourceCV {
				s.Sources = append(s.Sources, Source{Kind: SourceCV, DeviceID: t.ID})
			}
			out = append(out, s)
		case d.RoomSensor && !linked[d.ID]:
			s := Suggestion{Name: d.Name, Sensor: d.ID, SensorClass: SensorRoom, Sources: []Source{}}
			if d.Kind == SourceCV {
				s.Sources = append(s.Sources, Source{Kind: SourceCV, DeviceID: d.ID})
			}
			out = append(out, s)
		}
	}
	for i := range out {
		out[i].Exists = used[out[i].Sensor]
		switch out[i].SensorClass {
		case SensorReturnAir:
			out[i].Note = "Alleen de retourluchtsensor van de airco: niet representatief. Koppel een kamersensor voor een betrouwbaar profiel."
		case SensorInDevice:
			out[i].Note = "Sensor in het apparaat: bruikbaar, hoogstens redelijk betrouwbaar."
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
