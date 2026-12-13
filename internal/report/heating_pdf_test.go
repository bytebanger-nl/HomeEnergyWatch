package report

import (
	"strings"
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/ista"
)

// #175 review: units of days without a price stay in the report, but the
// amount beside them only covers the priced part, and the table says so.
func TestHeatingCostRowsUnpricedUnits(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	// 300 units measured, 200 on priced days at € 0.50, 10 days unpriced
	tt := ista.CostBucket{Units: f(300), PricedUnits: f(200), Variable: f(100), Fixed: f(20), Total: f(120), Days: 30, Unpriced: 10}
	rows, bold, note := heatingCostRows(tt, "eenheden")
	if len(rows) != 6 {
		t.Fatalf("rows %v", rows)
	}
	want := [][]string{
		{"Verwarming: verbruik met prijs", "200 eenheden", eur(100)},
		{"Verwarming: verbruik zonder prijs", "100 eenheden", "nog geen prijs"},
		{"Verwarming: verbruik totaal", "300 eenheden", ""},
	}
	for i, w := range want {
		if strings.Join(rows[i], "|") != strings.Join(w, "|") {
			t.Fatalf("row %d %v, want %v", i, rows[i], w)
		}
	}
	if rows[3][0] != "Variabele kosten" || rows[5][0] != "Totaal" || !bold[3] || !bold[5] || bold[0] {
		t.Fatalf("rows %v bold %v", rows, bold)
	}
	if !strings.Contains(note, "10 dagen") || !strings.Contains(note, "100 eenheden") || !strings.Contains(note, "niet in de kosten") {
		t.Fatalf("note %q", note)
	}

	// every day priced: one usage row, no note
	all := ista.CostBucket{Units: f(300), PricedUnits: f(300), Variable: f(150), Fixed: f(20), Total: f(170), Days: 30}
	rows, bold, note = heatingCostRows(all, "eenheden")
	if len(rows) != 4 || rows[0][0] != "Verwarming: verbruik" || rows[0][1] != "300 eenheden" || !bold[1] || !bold[3] || note != "" {
		t.Fatalf("rows %v bold %v note %q", rows, bold, note)
	}
}
