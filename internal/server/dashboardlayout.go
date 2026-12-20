package server

import (
	"net/http"
	"slices"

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
// no longer exist. Keys of retired standard tiles (retiredTiles) in a stored
// layout or a PUT are dropped silently.
type DashboardLayout struct {
	*keyFile
}

// dashboardTiles are the standard tiles of the dashboard; the PWA
// (dashboard.js) defines what each shows.
var dashboardTiles = []string{
	"import", "export", "gas", "water", "tariff", "peak",
	"costs-energy", "costs-electricity", "costs-gas", "costs-water", "heating",
	"prices", "devices", "weather",
}

// retiredTiles are former standard tiles: "advice", the energy advice
// removed in #203. Layouts saved before still list them, so they are
// dropped rather than refused.
var retiredTiles = []string{"advice"}

// maxDashboardKeys bounds each list: standard tiles plus own tiles, with
// room for keys of deleted tiles.
const maxDashboardKeys = 80

// LoadDashboardLayout reads path; a missing file means the default layout.
// On a damaged file the layout is the default one and the error is
// returned, so the caller can warn and carry on.
func LoadDashboardLayout(path string) (*DashboardLayout, error) {
	f, err := loadKeyFile(path, checkDashboardLayout, dropRetiredTiles)
	return &DashboardLayout{f}, err
}

// dropRetiredTiles removes the keys of retired tiles from both lists.
func dropRetiredTiles(l keyLists) keyLists {
	retired := func(k string) bool { return slices.Contains(retiredTiles, k) }
	l.Order = slices.DeleteFunc(slices.Clone(l.Order), retired)
	l.Hidden = slices.DeleteFunc(slices.Clone(l.Hidden), retired)
	return l
}

func checkDashboardLayout(l keyLists) error {
	if err := checkKeys(l.Order, dashboardTiles, "tile:", maxDashboardKeys, "tegel", "tegels"); err != nil {
		return err
	}
	return checkKeys(l.Hidden, dashboardTiles, "tile:", maxDashboardKeys, "tegel", "tegels")
}

// layout returns the effective lists: the stored ones, or the default layout
// when nothing is stored.
func (d *DashboardLayout) layout() keyLists {
	l := keyLists{Order: []string{}, Hidden: []string{}}
	if d != nil {
		l = d.get()
	}
	return effectiveLayout(l)
}

// effectiveLayout is the layout the PWA and the API use for stored lists l,
// never with nil lists. Nothing stored (both lists empty) is the default
// layout, in which every standard tile is shown.
func effectiveLayout(l keyLists) keyLists {
	if l.Order == nil {
		l.Order = []string{}
	}
	if l.Hidden == nil {
		l.Hidden = []string{}
	}
	return l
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
	l = dropRetiredTiles(l) // an app from before #203 still sends "advice"
	if err := checkDashboardLayout(l); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.DashboardLayout.set(l); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// publish and answer the effective layout, the one GET returns
	l = s.DashboardLayout.layout()
	if s.Hub != nil {
		s.Hub.Publish(gateway.Event{Type: "dashboard_layout", Data: l})
	}
	writeJSON(w, http.StatusOK, l)
}
