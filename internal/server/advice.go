package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/advice"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// routeAdvice registers the price advice and its settings. Nothing here
// switches a device or activates a rule.
func (s *Server) routeAdvice(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/advice", s.getAdvice)
	mux.HandleFunc("GET /api/advice/settings", s.getAdviceSettings)
	mux.HandleFunc("PUT /api/advice/settings", s.putAdviceSettings)
}

// adviceEnv builds the sources of the advice for the settings: the energy meter
// is the one the settings name, or the only P1 meter of the gateway; several
// meters without a choice are refused, never picked at random.
func (s *Server) adviceEnv(set advice.Settings) (advice.Env, int, string) {
	env := advice.Env{
		Calc: s.Costs,
		Quarters: func(ctx context.Context, id string, from, to time.Time) ([]store.Quarter, error) {
			return s.Costs.Store.Quarters(ctx, id, from, to)
		},
		Device: s.deviceLookup(),
	}
	if set.Meter != "" {
		if d, ok := env.Device(set.Meter); ok && d.Kind == string(homewizard.KindP1) {
			env.Meter = set.Meter
			return env, 0, ""
		}
		return env, http.StatusConflict, "de gekozen P1-meter bestaat niet meer; kies een andere in de instellingen"
	}
	var p1 []string
	for _, d := range s.Manager.Views() {
		if d.Kind == homewizard.KindP1 {
			p1 = append(p1, d.ID)
		}
	}
	switch len(p1) {
	case 0:
		return env, http.StatusNotFound, "geen P1-meter gevonden"
	case 1:
		env.Meter = p1[0]
		return env, 0, ""
	default:
		return env, http.StatusConflict, "meerdere P1-meters: kies er één in de instellingen"
	}
}

// deviceLookup reports a device's kind and name for the advice settings.
func (s *Server) deviceLookup() advice.Devices {
	return func(id string) (advice.DeviceInfo, bool) {
		v, ok := s.Manager.View(id)
		if !ok {
			return advice.DeviceInfo{}, false
		}
		return advice.DeviceInfo{Kind: string(v.Kind), Name: v.Name}, true
	}
}

func (s *Server) getAdvice(w http.ResponseWriter, r *http.Request) {
	if s.Costs == nil {
		writeError(w, http.StatusServiceUnavailable, "kosten niet beschikbaar")
		return
	}
	st, err := advice.LoadStored(r.Context(), s.Costs.Store)
	if err != nil {
		s.Log.Error("advice settings", "err", err)
		writeError(w, http.StatusInternalServerError, "instellingen niet beschikbaar")
		return
	}
	env, status, msg := s.adviceEnv(st.Settings)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	loc := s.Costs.Loc
	if loc == nil {
		loc = time.Local
	}
	res, err := advice.Build(r.Context(), env, st.Settings, time.Now(), loc)
	if err != nil {
		s.Log.Error("advice", "err", err)
		writeError(w, http.StatusInternalServerError, "energieadvies niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) getAdviceSettings(w http.ResponseWriter, r *http.Request) {
	if s.Costs == nil {
		writeError(w, http.StatusServiceUnavailable, "kosten niet beschikbaar")
		return
	}
	st, err := advice.LoadStored(r.Context(), s.Costs.Store)
	if err != nil {
		s.Log.Error("advice settings", "err", err)
		writeError(w, http.StatusInternalServerError, "instellingen niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, adviceSettingsBody(st))
}

// adviceSettingsBody is the settings with the revision they were read at, and
// the limits the form shows.
func adviceSettingsBody(st advice.Stored) map[string]any {
	return map[string]any{
		"settings": st.Settings,
		"revision": st.Revision,
		"limits": map[string]any{
			"max_profiles":           advice.MaxProfiles,
			"default_min_saving_eur": advice.DefaultMinSaving,
			"measure_days":           advice.MeasureDays,
			"notice_lead_minutes":    int(advice.NoticeLead / time.Minute),
		},
	}
}

// putAdviceSettings stores {"revision": "...", "settings": {...}}. The revision
// is the one the client read; when the settings changed since, the answer is
// 409 and nothing is written. The answer is the value written, with its own
// revision, read back from the same stored bytes.
func (s *Server) putAdviceSettings(w http.ResponseWriter, r *http.Request) {
	if s.Costs == nil {
		writeError(w, http.StatusServiceUnavailable, "kosten niet beschikbaar")
		return
	}
	var body struct {
		Revision string          `json:"revision"`
		Settings advice.Settings `json:"settings"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Revision == "" {
		writeError(w, http.StatusBadRequest, "revisie ontbreekt; laad de instellingen opnieuw")
		return
	}
	st, err := advice.SaveStored(r.Context(), s.Costs.Store, body.Revision, body.Settings, s.deviceLookup())
	var invalid advice.InvalidError
	switch {
	case errors.Is(err, advice.ErrChanged):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		s.Log.Error("advice settings", "err", err)
		writeError(w, http.StatusInternalServerError, "instellingen niet opgeslagen")
		return
	}
	writeJSON(w, http.StatusOK, adviceSettingsBody(st))
}
