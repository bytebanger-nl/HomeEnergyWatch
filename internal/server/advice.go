package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/advice"
	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
	"github.com/bytebanger-nl/homeenergywatch/internal/homewizard"
)

// routeAdvice registers the price advice and its settings. Nothing here
// switches a device or activates a rule.
func (s *Server) routeAdvice(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/advice", s.getAdvice)
	mux.HandleFunc("GET /api/advice/settings", s.getAdviceSettings)
	mux.HandleFunc("PUT /api/advice/settings", s.putAdviceSettings)
	mux.HandleFunc("POST /api/advice/feedback", s.postAdviceFeedback)
}

// adviceEnv builds the sources of the advice for the settings: the energy meter
// is the one the settings name, or the only P1 meter of the gateway; several
// meters without a choice are refused, never picked at random.
func (s *Server) adviceEnv(set advice.Settings) (advice.Env, int, string) {
	env := advice.Env{
		Calc:       s.Costs,
		Forecast:   s.RuneFlow.Snapshot(),
		Appliances: s.applianceList,
		Device:     s.deviceLookup(),
		Feedback:   advice.FeedbackSince(s.Costs.Store),
		Log:        s.Log,
	}
	if s.Thermal != nil {
		env.Climate = s.Thermal // the climate advice of the thermal zones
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

// applianceList is the appliances for the advice; none without the service.
func (s *Server) applianceList(ctx context.Context) ([]appliance.Effective, error) {
	if s.Appliances == nil {
		return nil, nil
	}
	return s.Appliances.List(ctx)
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
	res, err := advice.Build(r.Context(), env, st.Settings, s.now(), loc)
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
	body, err := s.adviceSettingsBody(r.Context(), st)
	if err != nil {
		s.Log.Error("advice settings", "err", err)
		writeError(w, http.StatusInternalServerError, "instellingen niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// profilesMoved refuses a change of the deprecated profiles (report §4.6a).
const profilesMoved = "Profielen worden nu beheerd onder Apparaten en profielen; herlaad de app."

// adviceSettingsBody is the settings with the revision they were read at, the
// limits the form shows, and for one release the profiles derived from the
// appliances (read only, deprecated).
func (s *Server) adviceSettingsBody(ctx context.Context, st advice.Stored) (map[string]any, error) {
	apps, err := s.applianceList(ctx)
	if err != nil {
		return nil, err
	}
	set := st.Settings.WithDefaults()
	set.Profiles = advice.DerivedProfiles(apps)
	return map[string]any{
		"settings":            set,
		"revision":            st.Revision,
		"profiles_deprecated": true,
		"limits": map[string]any{
			"max_profiles":           appliance.MaxAppliances,
			"default_min_saving_eur": advice.DefaultMinSaving,
			"measure_days":           int(appliance.BaseWindow / (24 * time.Hour)),
			"notice_lead_minutes":    int(advice.NoticeLead / time.Minute),
		},
	}, nil
}

// putAdviceSettings stores {"revision": "...", "settings": {...}}. The revision
// is the one the client read; when the settings changed since, the answer is
// 409 and nothing is written. The answer is the value written, with its own
// revision, read back from the same stored bytes.
// now is the clock of the advice.
func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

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
	if body.Settings.Profiles != nil {
		// an old app sends the profiles it read: unchanged they are ignored,
		// a change is refused rather than silently dropped
		apps, err := s.applianceList(r.Context())
		if err != nil {
			s.Log.Error("advice settings", "err", err)
			writeError(w, http.StatusInternalServerError, "instellingen niet opgeslagen")
			return
		}
		if !advice.SameProfiles(body.Settings.Profiles, advice.DerivedProfiles(apps)) {
			writeError(w, http.StatusConflict, profilesMoved)
			return
		}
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
	out, err := s.adviceSettingsBody(r.Context(), st)
	if err != nil {
		s.Log.Error("advice settings", "err", err)
		writeError(w, http.StatusInternalServerError, "instellingen niet beschikbaar")
		return
	}
	// the advice of every open app rests on these settings (import-only,
	// meter): they load it again, as after a change of an appliance
	if s.Hub != nil {
		s.Hub.Publish(gateway.Event{Type: "appliances", Data: map[string]any{"settings": true}})
	}
	writeJSON(w, http.StatusOK, out)
}

// postAdviceFeedback stores the user's verdict on an advice:
// {"appliance_id", "day", "verdict"}.
func (s *Server) postAdviceFeedback(w http.ResponseWriter, r *http.Request) {
	if s.Costs == nil {
		writeError(w, http.StatusServiceUnavailable, "Kosten zijn niet beschikbaar.")
		return
	}
	var body struct {
		ApplianceID string `json:"appliance_id"`
		Day         string `json:"day"`
		Verdict     string `json:"verdict"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	loc := s.Costs.Loc
	if loc == nil {
		loc = time.Local
	}
	err := advice.SaveFeedback(r.Context(), s.Costs.Store, body.ApplianceID, body.Day, body.Verdict, s.now(), loc)
	var invalid advice.InvalidError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, appliance.ErrNotFound):
		writeError(w, http.StatusNotFound, msgApplianceNotFnd)
	case err != nil:
		s.Log.Error("advice feedback", "err", err)
		writeError(w, http.StatusInternalServerError, "Het oordeel is niet opgeslagen.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
