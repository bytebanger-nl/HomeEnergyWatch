package server

import (
	"net/http"

	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
)

// DashboardLayout holds the layout of the dashboard below its fixed top
// card, chosen with "Aanpassen" there: the order of the tiles and the
// standard tiles the user hid. It is stored as JSON in a file in the data
// directory (keyFile) and shared by every client: a change is published as a
// "dashboard_layout" stream event. Empty lists mean the default layout.
// Keys are the standard tiles (dashboardTiles) and "tile:<id>" for the
// user's own tiles (/api/dashboard/tiles); the PWA places tiles missing from
// the order (a new tile) at their default spot and skips keys of tiles that
// no longer exist.
type DashboardLayout struct {
	*keyFile
}

// dashboardTiles are the standard tiles of the dashboard; the PWA
// (dashboard.js) defines what each shows.
var dashboardTiles = []string{
	"import", "export", "gas", "water", "tariff", "peak",
	"costs-energy", "costs-electricity", "costs-gas", "costs-water", "heating",
	"prices", "devices",
}

// maxDashboardKeys bounds each list: standard tiles plus own tiles, with
// room for keys of deleted tiles.
const maxDashboardKeys = 80

// LoadDashboardLayout reads path; a missing file means the default layout.
// On a damaged file the layout is the default one and the error is
// returned, so the caller can warn and carry on.
func LoadDashboardLayout(path string) (*DashboardLayout, error) {
	f, err := loadKeyFile(path, checkDashboardLayout)
	return &DashboardLayout{f}, err
}

func checkDashboardLayout(l keyLists) error {
	if err := checkKeys(l.Order, dashboardTiles, "tile:", maxDashboardKeys, "tegel", "tegels"); err != nil {
		return err
	}
	return checkKeys(l.Hidden, dashboardTiles, "tile:", maxDashboardKeys, "tegel", "tegels")
}

// layout returns the stored lists (empty: the default layout).
func (d *DashboardLayout) layout() keyLists {
	if d == nil {
		return keyLists{Order: []string{}, Hidden: []string{}}
	}
	return d.get()
}

func (s *Server) getDashboardLayout(w http.ResponseWriter, r *http.Request) {
	if s.DashboardLayout == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, s.DashboardLayout.layout())
}

// putDashboardLayout stores {"order": [...], "hidden": [...]}; empty lists
// restore the default.
func (s *Server) putDashboardLayout(w http.ResponseWriter, r *http.Request) {
	if s.DashboardLayout == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	var l keyLists
	if !readJSON(w, r, &l) {
		return
	}
	if l.Order == nil {
		l.Order = []string{}
	}
	if l.Hidden == nil {
		l.Hidden = []string{}
	}
	if err := checkDashboardLayout(l); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.DashboardLayout.set(l); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.Hub != nil {
		s.Hub.Publish(gateway.Event{Type: "dashboard_layout", Data: l})
	}
	writeJSON(w, http.StatusOK, l)
}
