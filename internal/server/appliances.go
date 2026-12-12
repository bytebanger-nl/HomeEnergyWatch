package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/advice"
	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
)

// routeAppliances registers the appliances of the energy advice: their
// configuration, learned profile, moments of use and learning state.
// Nothing here switches a device.
func (s *Server) routeAppliances(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/appliances", s.listAppliances)
	mux.HandleFunc("GET /api/appliances/meter-history", s.applianceMeterHistory)
	mux.HandleFunc("POST /api/appliances", s.createAppliance)
	mux.HandleFunc("GET /api/appliances/{id}", s.getAppliance)
	mux.HandleFunc("PUT /api/appliances/{id}", s.updateAppliance)
	mux.HandleFunc("DELETE /api/appliances/{id}", s.deleteAppliance)
	mux.HandleFunc("GET /api/appliances/{id}/profile", s.applianceProfile)
	mux.HandleFunc("POST /api/appliances/{id}/events", s.registerApplianceEvent)
	mux.HandleFunc("PUT /api/appliances/{id}/events/{eid}", s.judgeApplianceEvent)
	mux.HandleFunc("DELETE /api/appliances/{id}/events/{eid}", s.deleteApplianceEvent)
	mux.HandleFunc("POST /api/appliances/{id}/learning", s.applianceLearning)
}

// Messages of the appliance API.
const (
	msgNoAppliances    = "Apparaten zijn niet beschikbaar."
	msgApplianceNotFnd = "Apparaat niet gevonden."
	msgEventNotFound   = "Gebruiksmoment niet gevonden."
	msgApplianceStale  = "Het apparaat is intussen gewijzigd; laad het opnieuw."
	msgNoRevision      = "De revisie ontbreekt; laad het apparaat opnieuw."
)

// applianceDevice names the meters for the appliances.
func (s *Server) applianceDevice(id string) (appliance.DeviceInfo, bool) {
	d, ok := s.deviceLookup()(id)
	return appliance.DeviceInfo{Kind: d.Kind, Name: d.Name}, ok
}

// appliancesReady answers 503 without the appliance service.
func (s *Server) appliancesReady(w http.ResponseWriter) bool {
	if s.Appliances == nil {
		writeError(w, http.StatusServiceUnavailable, msgNoAppliances)
		return false
	}
	return true
}

// applianceError answers the error of an appliance operation; notFound is
// the message for a missing appliance or event.
func (s *Server) applianceError(w http.ResponseWriter, err error, notFound string) {
	var invalid appliance.InvalidError
	var overlap appliance.OverlapError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, invalid.Msg)
	case errors.As(err, &overlap):
		writeJSON(w, http.StatusConflict, map[string]any{"error": overlap.Error(), "event": appliance.ViewOf(overlap.Existing, false)})
	case errors.Is(err, appliance.ErrNotFound):
		writeError(w, http.StatusNotFound, notFound)
	case errors.Is(err, appliance.ErrStale):
		writeError(w, http.StatusConflict, msgApplianceStale)
	default:
		s.Log.Error("appliances", "err", err)
		writeError(w, http.StatusInternalServerError, msgNoAppliances)
	}
}

// applianceMeterHistory answers since when a meter has measured, so the
// editor can say what the app will learn from after saving
// (?device=<meter id>).
func (s *Server) applianceMeterHistory(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	id := r.URL.Query().Get("device")
	if id == "" {
		writeError(w, http.StatusBadRequest, "Geef een meter op.")
		return
	}
	if _, ok := s.applianceDevice(id); !ok {
		writeError(w, http.StatusNotFound, "Meter niet gevonden.")
		return
	}
	h, err := s.Appliances.MeterHistory(r.Context(), id, time.Now())
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) listAppliances(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	apps, err := s.Appliances.List(r.Context())
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	out := make([]appliance.Summary, 0, len(apps))
	for _, e := range apps {
		out = append(out, appliance.Summarise(e, s.applianceDevice, s.Appliances.ActivityName))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"appliances": out,
		"types":      appliance.Types(),
		// the plugin devices the editor offers as activity source, with
		// the meter linked to each (the meter it suggests)
		"activity_sources": s.Appliances.ActivitySources(),
		"limits": map[string]int{
			"max_appliances":            appliance.MaxAppliances,
			"max_windows":               appliance.MaxWindows,
			"max_registrations_per_day": appliance.MaxRegistrationsPerDay,
		},
	})
}

// applianceBody is a configuration with its revision.
func applianceBody(a appliance.Appliance) map[string]any {
	return map[string]any{"appliance": a.Config, "revision": a.Revision}
}

func (s *Server) createAppliance(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	var body struct {
		Appliance json.RawMessage `json:"appliance"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	var c appliance.Config
	var given map[string]json.RawMessage
	if err := json.Unmarshal(body.Appliance, &c); err != nil || json.Unmarshal(body.Appliance, &given) != nil {
		writeError(w, http.StatusBadRequest, "Ongeldig apparaat.")
		return
	}
	// what the request leaves open follows the advice settings (mockup B3)
	if s.Costs != nil {
		set, err := advice.LoadStored(r.Context(), s.Costs.Store)
		if err != nil {
			s.applianceError(w, err, msgApplianceNotFnd)
			return
		}
		if c.Learning == "" && !set.Settings.LearnNewOn() {
			c.Learning = appliance.LearningPaused
		}
		if _, ok := given["notify"]; !ok {
			c.Notify = set.Settings.NotifyNew()
		}
	}
	a, err := s.Appliances.Create(r.Context(), c)
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusCreated, applianceBody(a))
}

func (s *Server) getAppliance(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	a, err := s.Appliances.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusOK, applianceBody(a))
}

// updateAppliance stores {"revision": N, "appliance": {...}}; a revision
// that is no longer the stored one gives 409 and nothing is written.
func (s *Server) updateAppliance(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	var body struct {
		Revision  int64            `json:"revision"`
		Appliance appliance.Config `json:"appliance"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Revision <= 0 {
		writeError(w, http.StatusBadRequest, msgNoRevision)
		return
	}
	a, err := s.Appliances.Update(r.Context(), r.PathValue("id"), body.Revision, body.Appliance)
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusOK, applianceBody(a))
}

func (s *Server) deleteAppliance(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	rev, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
	if err != nil || rev <= 0 {
		writeError(w, http.StatusBadRequest, msgNoRevision)
		return
	}
	if err := s.Appliances.Delete(r.Context(), r.PathValue("id"), rev); err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) applianceProfile(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	v, err := s.Appliances.ProfileView(r.Context(), r.PathValue("id"), r.URL.Query().Get("before"))
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// registerApplianceEvent stores a moment of use: {"start", "end" or
// "duration_min", "kwh"}.
func (s *Server) registerApplianceEvent(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	var body struct {
		Start       *time.Time `json:"start"`
		End         *time.Time `json:"end"`
		DurationMin *int       `json:"duration_min"`
		KWh         *float64   `json:"kwh"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Start == nil {
		writeError(w, http.StatusBadRequest, "Het begin ontbreekt.")
		return
	}
	ev, err := s.Appliances.Register(r.Context(), r.PathValue("id"),
		appliance.Registration{Start: *body.Start, End: body.End, DurationMin: body.DurationMin, KWh: body.KWh})
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusCreated, appliance.ViewOf(ev, false))
}

// judgeApplianceEvent applies the user's verdict on a moment:
// {"action": "confirm|correct|reject|split|merge", "start", "end", "kwh",
// "at", "with"}.
func (s *Server) judgeApplianceEvent(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	var body struct {
		Action string     `json:"action"`
		Start  *time.Time `json:"start"`
		End    *time.Time `json:"end"`
		KWh    *float64   `json:"kwh"`
		At     *time.Time `json:"at"`
		With   string     `json:"with"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	evs, err := s.Appliances.Judge(r.Context(), r.PathValue("id"), r.PathValue("eid"),
		appliance.Judgement{Action: body.Action, Start: body.Start, End: body.End, KWh: body.KWh, At: body.At, With: body.With})
	if err != nil {
		s.applianceError(w, err, msgEventNotFound)
		return
	}
	out := make([]appliance.EventView, 0, len(evs))
	for _, e := range evs {
		out = append(out, appliance.ViewOf(e, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out})
}

func (s *Server) deleteApplianceEvent(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	if err := s.Appliances.DeleteEvent(r.Context(), r.PathValue("id"), r.PathValue("eid")); err != nil {
		s.applianceError(w, err, msgEventNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// applianceLearning pauses, resumes, re-analyses or resets the learning,
// or dismisses what a migration kept for checking:
// {"action": "pause|resume|reanalyse|reset|dismiss_migration",
// "keep_manual": bool}. The
// answer is the appliance's summary.
func (s *Server) applianceLearning(w http.ResponseWriter, r *http.Request) {
	if !s.appliancesReady(w) {
		return
	}
	var body struct {
		Action     string `json:"action"`
		KeepManual bool   `json:"keep_manual"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	if err := s.Appliances.Learn(r.Context(), id, body.Action, body.KeepManual); err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	e, err := s.Appliances.Effective(r.Context(), id)
	if err != nil {
		s.applianceError(w, err, msgApplianceNotFnd)
		return
	}
	writeJSON(w, http.StatusOK, appliance.Summarise(e, s.applianceDevice, s.Appliances.ActivityName))
}
