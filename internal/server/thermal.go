package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
)

// routeThermal registers the thermal zones of the climate advice (#181):
// their configuration, the learned response profile and its learning
// state. Nothing here switches a device.
func (s *Server) routeThermal(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/thermal/zones", s.listZones)
	mux.HandleFunc("POST /api/thermal/zones", s.createZone)
	mux.HandleFunc("GET /api/thermal/zones/suggest", s.suggestZones)
	mux.HandleFunc("GET /api/thermal/zones/{id}", s.getZone)
	mux.HandleFunc("PUT /api/thermal/zones/{id}", s.updateZone)
	mux.HandleFunc("DELETE /api/thermal/zones/{id}", s.deleteZone)
	mux.HandleFunc("GET /api/thermal/zones/{id}/profile", s.zoneProfile)
	mux.HandleFunc("POST /api/thermal/zones/{id}/learning", s.zoneLearning)
	mux.HandleFunc("GET /api/thermal/zones/{id}/quality", s.zoneQuality)
	mux.HandleFunc("GET /api/thermal/zones/{id}/comfort/suggest", s.suggestComfort)
	mux.HandleFunc("GET /api/thermal/zones/{id}/forecasts", s.zoneForecasts)
}

// Messages of the thermal API.
const (
	msgNoThermal     = "Klimaatzones zijn niet beschikbaar."
	msgZoneNotFound  = "Zone niet gevonden."
	msgZoneStale     = "De zone is intussen gewijzigd; laad haar opnieuw."
	msgZoneNoRevison = "De revisie ontbreekt; laad de zone opnieuw."
	msgThermalFailed = "De klimaatzone kon niet worden gelezen of opgeslagen; probeer het opnieuw."
)

// thermalReady answers 503 without the thermal service.
func (s *Server) thermalReady(w http.ResponseWriter) bool {
	if s.Thermal == nil {
		writeError(w, http.StatusServiceUnavailable, msgNoThermal)
		return false
	}
	return true
}

// thermalError answers the error of a zone operation.
func (s *Server) thermalError(w http.ResponseWriter, err error) {
	var invalid thermal.InvalidError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, invalid.Msg)
	case errors.Is(err, thermal.ErrNotFound):
		writeError(w, http.StatusNotFound, msgZoneNotFound)
	case errors.Is(err, thermal.ErrStale):
		writeError(w, http.StatusConflict, msgZoneStale)
	default:
		s.Log.Error("thermal", "err", err)
		writeError(w, http.StatusInternalServerError, msgThermalFailed)
	}
}

// listZones lists the zones with their profile state, the devices the
// editor offers and the limits.
func (s *Server) listZones(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	zones, err := s.Thermal.Zones(r.Context())
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"zones":   zones,
		"devices": s.Thermal.DeviceChoices(),
		"limits": map[string]int{"max_zones": thermal.MaxZones, "max_sources": thermal.MaxSources,
			"max_schedule": thermal.MaxSchedule, "max_flex_min": thermal.MaxFlexMinutes},
	})
}

// suggestZones proposes zones from the existing links.
func (s *Server) suggestZones(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	out, err := s.Thermal.Suggestions(r.Context())
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": out})
}

func (s *Server) createZone(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	var body struct {
		Zone thermal.Config `json:"zone"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	v, err := s.Thermal.Create(r.Context(), body.Zone)
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) getZone(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	v, err := s.Thermal.ZoneView(r.Context(), r.PathValue("id"))
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// updateZone changes a zone; the body names the revision it was based on
// (409 when it moved).
func (s *Server) updateZone(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	var body struct {
		Revision *int64         `json:"revision"`
		Zone     thermal.Config `json:"zone"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Revision == nil {
		writeError(w, http.StatusBadRequest, msgZoneNoRevison)
		return
	}
	v, err := s.Thermal.Update(r.Context(), r.PathValue("id"), *body.Revision, body.Zone)
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// deleteZone removes a zone (?revision=, 409 when it moved).
func (s *Server) deleteZone(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	rev, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, msgZoneNoRevison)
		return
	}
	if err := s.Thermal.Delete(r.Context(), r.PathValue("id"), rev); err != nil {
		s.thermalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// zoneProfile serves the published profile (the user's values applied),
// its backtest and the latest episodes; it reads no history.
func (s *Server) zoneProfile(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	v, err := s.Thermal.Profile(r.Context(), r.PathValue("id"))
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// zoneLearning pauses, resumes, re-analyses or resets a zone's learning
// ({"action": "pause"|"resume"|"reanalyse"|"reset", "clear_manual": bool}).
func (s *Server) zoneLearning(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	var body struct {
		Action      string `json:"action"`
		ClearManual bool   `json:"clear_manual"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	if err := s.Thermal.Learn(r.Context(), id, body.Action, body.ClearManual); err != nil {
		s.thermalError(w, err)
		return
	}
	v, err := s.Thermal.ZoneView(r.Context(), id)
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// zoneQuality serves how the recorded prognoses of a zone turned out and
// whether they are calibrated.
func (s *Server) zoneQuality(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	q, err := s.Thermal.Quality(r.Context(), r.PathValue("id"))
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, q)
}

// zoneForecasts lists the recorded forecasts of a zone issued in
// [from, to) (RFC 3339; default the last 48 hours, at most 31 days) with
// their evaluation.
func (s *Server) zoneForecasts(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	to, from := time.Now(), time.Time{}
	q := r.URL.Query()
	for _, p := range []struct {
		key string
		t   *time.Time
	}{{"from", &from}, {"to", &to}} {
		if v := q.Get(p.key); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, "Ongeldige tijd: "+p.key)
				return
			}
			*p.t = t
		}
	}
	if from.IsZero() {
		from = to.Add(-48 * time.Hour)
	}
	out, err := s.Thermal.Forecasts(r.Context(), r.PathValue("id"), from, to)
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from.UTC(), "to": to.UTC(), "forecasts": out})
}

// suggestComfort proposes a comfort schedule from the setpoint history of
// the zone's devices. Read-only: the user takes it over by saving the zone.
func (s *Server) suggestComfort(w http.ResponseWriter, r *http.Request) {
	if !s.thermalReady(w) {
		return
	}
	out, err := s.Thermal.SuggestComfort(r.Context(), r.PathValue("id"))
	if err != nil {
		s.thermalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
