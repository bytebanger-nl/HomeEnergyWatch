package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/compare"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
)

// compareYears sets the running contract period next to the same dates of
// every earlier year, per month (package compare):
// ?kind=energy|water|heating&view=verbruik|kosten, with ?device (energy and
// water; default the P1 meter or the water meter) or ?cuid&room (heating).
func (s *Server) compareYears(w http.ResponseWriter, r *http.Request) {
	if s.Compare == nil {
		writeError(w, http.StatusServiceUnavailable, "vergelijking niet beschikbaar")
		return
	}
	q := r.URL.Query()
	view := q.Get("view")
	if view == "" {
		view = compare.ViewUsage
	}
	if view != compare.ViewUsage && view != compare.ViewCosts {
		writeError(w, http.StatusBadRequest, "view moet verbruik of kosten zijn")
		return
	}
	var res *compare.Result
	var err error
	switch kind := q.Get("kind"); kind {
	case "heating":
		if !s.istaReady(w) {
			return
		}
		var room int64
		if v := q.Get("room"); v != "" {
			if room, err = strconv.ParseInt(v, 10, 64); err != nil {
				writeError(w, http.StatusBadRequest, "ongeldige kamer")
				return
			}
		}
		res, err = s.Compare.Heating(r.Context(), q.Get("cuid"), room, view, time.Now())
		if errors.Is(err, compare.ErrUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "vergelijking niet beschikbaar")
			return
		}
		if err != nil {
			s.istaError(w, err)
			return
		}
	case "", "energy", "water":
		tl := s.energy()
		if kind == "water" {
			tl = s.water()
		}
		id, ok := s.costDevice(w, q.Get("device"), tl)
		if !ok {
			return
		}
		v, _ := s.Manager.View(id)
		if (kind == "water") != (v.Kind == homewizard.KindWater) {
			writeError(w, http.StatusBadRequest, "kies kind=water voor de watermeter, en alleen daarvoor")
			return
		}
		if view == compare.ViewCosts {
			switch {
			case tl.calc == nil:
				writeError(w, http.StatusServiceUnavailable, "kosten niet beschikbaar")
				return
			case v.Kind != homewizard.KindP1 && v.Kind != homewizard.KindWater && v.Kind != homewizard.KindSocket && v.Kind != homewizard.KindKWH:
				writeError(w, http.StatusBadRequest, "geen kosten voor dit apparaat")
				return
			}
		}
		res, err = s.Compare.Meter(r.Context(), id, v.Kind, view, time.Now())
		if errors.Is(err, compare.ErrUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "vergelijking niet beschikbaar")
			return
		}
		if err != nil {
			s.Log.Error("compare", "err", err)
			writeError(w, http.StatusInternalServerError, "vergelijking niet beschikbaar")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "kind moet energy, water of heating zijn")
		return
	}
	writeJSON(w, http.StatusOK, res)
}
