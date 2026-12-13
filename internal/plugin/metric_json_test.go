package plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// The role of a metric reaches the PWA (Klimaat reads it instead of
// guessing); a metric without a role has no role field, and Mode stays
// internal.
func TestMetricJSONRole(t *testing.T) {
	b, err := json.Marshal([]Metric{
		{Key: "target", Label: "Ingesteld", Kind: MetricNumber, Value: 20.0, Unit: "°C", Role: RoleSetpoint},
		{Key: "mode", Label: "Modus", Kind: MetricText, Value: "Verwarmen", Role: RoleMode, Mode: ModeHeat},
		{Key: "fan", Label: "Ventilator", Kind: MetricText, Value: "Stil"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got[0]["role"] != "setpoint" || got[1]["role"] != "mode" {
		t.Fatalf("roles: %s", b)
	}
	if _, ok := got[2]["role"]; ok {
		t.Fatalf("empty role sent: %s", b)
	}
	if strings.Contains(string(b), "heat") {
		t.Fatalf("mode kind sent: %s", b)
	}
}
