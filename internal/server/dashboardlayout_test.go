package server

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The dashboard layout is stored, survives a restart, rejects unknown keys
// and is part of the stream's snapshot.
func TestDashboardLayout(t *testing.T) {
	s := newServer(t)
	d, err := LoadDashboardLayout(filepath.Join(t.TempDir(), "dashboard-layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.DashboardLayout = d
	h := s.Handler()
	hdr := map[string]string{"Content-Type": "application/json"}
	const client = "192.168.1.20:5000"

	if w := do(h, "GET", "/api/dashboard/layout", client, "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"order":[]`) {
		t.Fatalf("default: %d %s", w.Code, w.Body)
	}
	order := []string{"costs-gas", "tile:4", "import", "devices", "advice"}
	hidden := []string{"peak", "tile:7"}
	w := do(h, "PUT", "/api/dashboard/layout", client, `{"order":["costs-gas","tile:4","import","devices","advice"],"hidden":["peak","tile:7"]}`, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	again, err := LoadDashboardLayout(d.path)
	if l := again.layout(); err != nil || !slices.Equal(l.Order, order) || !slices.Equal(l.Hidden, hidden) {
		t.Fatalf("reload: %+v %v", l, err)
	}

	for _, body := range []string{
		`{"order":["import","import"]}`,
		`{"order":["nope"]}`,
		`{"hidden":["tab:3"]}`,
		`{"order":["tile:0"]}`,
	} {
		if w := do(h, "PUT", "/api/dashboard/layout", client, body, hdr); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if l := d.layout(); !slices.Equal(l.Order, order) {
		t.Fatalf("changed by a refused request: %+v", l)
	}

	// empty lists restore the default (the advice tile stays hidden)
	if w := do(h, "PUT", "/api/dashboard/layout", client, `{}`, hdr); w.Code != http.StatusOK || len(d.layout().Order) != 0 || !slices.Equal(d.layout().Hidden, defaultHidden) {
		t.Fatalf("reset: %d %+v", w.Code, d.layout())
	}
}

// A layout saved before the advice tile existed does not list it: it is hidden
// (the user did not choose it yet). Once the PWA saves a layout that lists it,
// the choice is kept, shown or hidden. The PUT answers the effective layout.
func TestDashboardLayoutAdviceMigration(t *testing.T) {
	old := keyLists{Order: []string{"import", "devices"}, Hidden: []string{"peak"}}
	if l := effectiveLayout(old); !slices.Equal(l.Hidden, []string{"peak", "advice"}) {
		t.Fatalf("saved before the tile: hidden %v", l.Hidden)
	}
	shown := keyLists{Order: []string{"import", "advice"}, Hidden: []string{}}
	if l := effectiveLayout(shown); slices.Contains(l.Hidden, "advice") {
		t.Fatalf("chosen visible, hidden %v", l.Hidden)
	}
	hid := keyLists{Order: []string{"import"}, Hidden: []string{"advice"}}
	if l := effectiveLayout(hid); !slices.Equal(l.Hidden, []string{"advice"}) {
		t.Fatalf("chosen hidden: %v", l.Hidden)
	}
	if l := effectiveLayout(keyLists{}); !slices.Equal(l.Hidden, defaultHidden) {
		t.Fatalf("default: %v", l.Hidden)
	}
}

// The weather tile (#181) is visible by default: neither the default layout
// nor a layout saved before the tile existed hides it, a stored choice to hide
// it is kept, and the layout check accepts its key.
func TestDashboardLayoutWeatherTile(t *testing.T) {
	if l := effectiveLayout(keyLists{}); slices.Contains(l.Hidden, "weather") {
		t.Fatalf("default hides weather: %v", l.Hidden)
	}
	old := keyLists{Order: []string{"import", "devices"}, Hidden: []string{"peak"}}
	if l := effectiveLayout(old); slices.Contains(l.Hidden, "weather") {
		t.Fatalf("old layout hides weather: %v", l.Hidden)
	}
	hid := keyLists{Order: []string{"import", "weather"}, Hidden: []string{"weather"}}
	if err := checkDashboardLayout(hid); err != nil {
		t.Fatalf("weather key refused: %v", err)
	}
	if l := effectiveLayout(hid); !slices.Contains(l.Hidden, "weather") {
		t.Fatalf("hidden choice lost: %v", l.Hidden)
	}
}
