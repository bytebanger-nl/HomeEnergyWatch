package server

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/weather"
)

func (s *Server) routeWeather(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/weather", s.getWeather)
	mux.HandleFunc("POST /api/weather/refresh", s.refreshWeather)
	mux.HandleFunc("GET /api/weather/history", s.weatherHistory)
	mux.HandleFunc("GET /api/settings/knmi", s.getKNMI)
	mux.HandleFunc("PUT /api/settings/knmi", s.putKNMI)
}

// knmiStatus is the KNMI setting as the API shows it: whether a key is set
// (never the key) and how the days and hours are fetched.
func (s *Server) knmiStatus(r *http.Request) (map[string]any, error) {
	st, err := s.Weather.Status(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"configured": s.Weather.HasKDPKey(r.Context()), "day_data": st.DayData, "hours": st.Hours}, nil
}

func (s *Server) getKNMI(w http.ResponseWriter, r *http.Request) {
	if s.Weather == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	st, err := s.knmiStatus(r)
	if err != nil {
		s.Log.Error("knmi status", "err", err)
		writeError(w, http.StatusInternalServerError, "status niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// putKNMI sets the KNMI Data Platform key ({"key": "..."}; "" removes it).
func (s *Server) putKNMI(w http.ResponseWriter, r *http.Request) {
	if s.Weather == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	var body struct {
		Key *string `json:"key"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Key == nil {
		writeError(w, http.StatusBadRequest, "key ontbreekt")
		return
	}
	if err := s.Weather.SetKDPKey(r.Context(), *body.Key); err != nil {
		if errors.Is(err, weather.ErrBadKey) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.Log.Error("knmi key", "err", err)
		writeError(w, http.StatusInternalServerError, "sleutel niet opgeslagen")
		return
	}
	st, err := s.knmiStatus(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "status niet beschikbaar")
		return
	}
	s.Log.Info("KNMI-sleutel gewijzigd", "configured", st["configured"])
	writeJSON(w, http.StatusOK, st)
}

// weatherHistory serves the hourly history of the weather location
// (from/to RFC 3339, default the last 48 hours, at most 400 days): measured
// hours and, where nothing is measured, model values (origin).
func (s *Server) weatherHistory(w http.ResponseWriter, r *http.Request) {
	if s.Weather == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	q := r.URL.Query()
	to, from := time.Now().UTC(), time.Time{}
	var err error
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			writeError(w, http.StatusBadRequest, "ongeldige 'to' (RFC 3339 verwacht)")
			return
		}
	}
	from = to.Add(-48 * time.Hour)
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			writeError(w, http.StatusBadRequest, "ongeldige 'from' (RFC 3339 verwacht)")
			return
		}
	}
	if !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		writeError(w, http.StatusBadRequest, "ongeldige periode")
		return
	}
	loc := s.Weather.Location(r.Context())
	obs, err := s.Weather.Observations(r.Context(), loc.Key, from, to)
	if err != nil {
		s.Log.Error("weather history", "err", err)
		writeError(w, http.StatusInternalServerError, "historie niet beschikbaar")
		return
	}
	if obs == nil {
		obs = []weather.Obs{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"location": loc, "from": from.UTC(), "to": to.UTC(), "hours": obs})
}

// getWeather serves the last forecast of the weather location, read from
// the store only: opening a screen never asks a weather source.
func (s *Server) getWeather(w http.ResponseWriter, r *http.Request) {
	if s.Weather == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	v, err := s.Weather.View(r.Context())
	if err != nil {
		s.Log.Error("weather view", "err", err)
		writeError(w, http.StatusInternalServerError, "weer niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// refreshWeather fetches the forecast now ("Nu verversen"). Too soon after
// the previous one, after 6 today or at the daily cap it answers 429 with
// retry_after (seconds) and the reason.
func (s *Server) refreshWeather(w http.ResponseWriter, r *http.Request) {
	if s.Weather == nil {
		writeError(w, http.StatusNotFound, "niet beschikbaar")
		return
	}
	err := s.Weather.Refresh(r.Context())
	var re *weather.RefreshError
	switch {
	case errors.As(err, &re):
		secs := int(math.Ceil(time.Until(re.RetryAt).Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": re.Reason, "retry_after": max(secs, 1)})
		return
	case errors.Is(err, weather.ErrForecastOff):
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	v, verr := s.Weather.View(r.Context())
	if verr != nil {
		s.Log.Error("weather view", "err", verr)
		writeError(w, http.StatusInternalServerError, "weer niet beschikbaar")
		return
	}
	if err != nil {
		// the status in the view says why (without URLs or keys)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "weersverwachting niet opgehaald: " + v.Forecast.Error, "weather": v})
		return
	}
	writeJSON(w, http.StatusOK, v)
}
