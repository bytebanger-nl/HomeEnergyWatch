package server

import (
	"net/http"

	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
)

// TabOrder holds the order of the PWA's tab row, chosen under Instellingen.
// It is stored as JSON in a file in the data directory (keyFile) and shared
// by every client: a change is published as a "tab_order" stream event. An
// empty order means the default one. Keys are the fixed routes (fixedTabs)
// and "tab:<id>" for the user's own plugin tabs; the PWA places tabs missing
// from the order (a new own tab) at their default spot and skips keys of
// tabs that no longer exist.
type TabOrder struct {
	*keyFile
}

// fixedTabs are the routes of the tab row besides the own plugin tabs.
var fixedTabs = []string{"dashboard", "verbruik", "meldingen", "automatisering", "apparaten", "klimaat", "weer", "instellingen"}

// maxTabOrder bounds the order's length (fixed tabs plus own tabs, with room
// for keys of deleted tabs).
const maxTabOrder = 40

// LoadTabOrder reads path; a missing file means the default order. On a
// damaged file the order is the default one and the error is returned, so
// the caller can warn and carry on.
func LoadTabOrder(path string) (*TabOrder, error) {
	f, err := loadKeyFile(path, checkTabOrder, nil)
	return &TabOrder{f}, err
}

// Order returns the stored order (empty: the default one).
func (t *TabOrder) Order() []string {
	if t == nil {
		return []string{}
	}
	return t.get().Order
}

// checkTabOrder accepts fixed routes and "tab:<id>", each at most once.
func checkTabOrder(l keyLists) error {
	return checkKeys(l.Order, fixedTabs, "tab:", maxTabOrder, "tabblad", "tabbladen")
}

func (s *Server) getTabOrder(w http.ResponseWriter, r *http.Request) {
	if s.TabOrder == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": s.TabOrder.Order()})
}

// putTabOrder stores {"order": [...]}; an empty list restores the default.
func (s *Server) putTabOrder(w http.ResponseWriter, r *http.Request) {
	if s.TabOrder == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	var body struct {
		Order []string `json:"order"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Order == nil {
		body.Order = []string{}
	}
	l := keyLists{Order: body.Order}
	if err := checkTabOrder(l); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.TabOrder.set(l); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.Hub != nil {
		s.Hub.Publish(gateway.Event{Type: "tab_order", Data: body.Order})
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": body.Order})
}
