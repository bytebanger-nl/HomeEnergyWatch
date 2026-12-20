package server

import (
	"net/http"
	"os"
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
	order := []string{"costs-gas", "tile:4", "import", "devices", "weather"}
	hidden := []string{"peak", "tile:7"}
	w := do(h, "PUT", "/api/dashboard/layout", client, `{"order":["costs-gas","tile:4","import","devices","weather"],"hidden":["peak","tile:7"]}`, hdr)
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

	// empty lists restore the default: every standard tile shown
	if w := do(h, "PUT", "/api/dashboard/layout", client, `{}`, hdr); w.Code != http.StatusOK || len(d.layout().Order) != 0 || len(d.layout().Hidden) != 0 {
		t.Fatalf("reset: %d %+v", w.Code, d.layout())
	}
}

// The energy advice tile was retired in #203: a layout stored before still
// loads, and a PUT of an app from before still succeeds; "advice" is dropped
// from both lists, the rest is kept, and it never comes back in the layout.
func TestDashboardLayoutRetiredAdvice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard-layout.json")
	if err := os.WriteFile(path, []byte(`{"order":["import","advice","devices"],"hidden":["advice","peak"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := LoadDashboardLayout(path)
	if err != nil {
		t.Fatalf("stored layout with advice refused: %v", err)
	}
	if l := d.layout(); !slices.Equal(l.Order, []string{"import", "devices"}) || !slices.Equal(l.Hidden, []string{"peak"}) {
		t.Fatalf("stored layout: %+v", l)
	}

	s := newServer(t)
	s.DashboardLayout = d
	h := s.Handler()
	hdr := map[string]string{"Content-Type": "application/json"}
	const client = "192.168.1.20:5000"
	w := do(h, "PUT", "/api/dashboard/layout", client, `{"order":["advice","weather","import"],"hidden":["advice"]}`, hdr)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "advice") {
		t.Fatalf("old app's put: %d %s", w.Code, w.Body)
	}
	if l := d.layout(); !slices.Equal(l.Order, []string{"weather", "import"}) || len(l.Hidden) != 0 {
		t.Fatalf("after put: %+v", l)
	}
	again, err := LoadDashboardLayout(path)
	if l := again.layout(); err != nil || !slices.Equal(l.Order, []string{"weather", "import"}) || len(l.Hidden) != 0 {
		t.Fatalf("reload: %+v %v", l, err)
	}
	if w := do(h, "GET", "/api/dashboard/layout", client, "", nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "advice") {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	// other unknown keys are still refused
	if w := do(h, "PUT", "/api/dashboard/layout", client, `{"order":["advice","nope"]}`, hdr); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown key: %d", w.Code)
	}
	if l := effectiveLayout(keyLists{}); len(l.Hidden) != 0 {
		t.Fatalf("default hides %v", l.Hidden)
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
