package server

import (
	"net/http"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

// PricesEvent is the stream event of a change of the prices or of the
// RuneFlow forecast: the open apps load the tariffs again.
const PricesEvent = "prices"

// legacyPricesEvent is the name of PricesEvent before #203, still sent for
// tabs of the previous PWA that stay open across the update. Remove it in a
// later release.
const legacyPricesEvent = "advice_prices"

// PublishPrices tells every open app that the prices or the forecast
// changed.
func PublishPrices(h *gateway.Hub) {
	if h == nil {
		return
	}
	h.Publish(gateway.Event{Type: PricesEvent})
	h.Publish(gateway.Event{Type: legacyPricesEvent})
}

// now is the clock of the price forecast.
func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// runeFlowBody is the answer of /api/settings/runeflow: the setting, and the
// forecast's state and quality while it is on (null when off).
func (s *Server) runeFlowBody(set prices.RuneFlowSetting) map[string]any {
	var forecast *prices.ForecastInfo
	if set.Enabled {
		forecast = prices.NewForecastInfo(s.RuneFlow.Snapshot(), s.now())
	}
	return map[string]any{"enabled": set.Enabled, "forecast": forecast}
}

func (s *Server) getRuneFlowSetting(w http.ResponseWriter, r *http.Request) {
	if s.RuneFlow == nil {
		writeError(w, http.StatusServiceUnavailable, "niet beschikbaar")
		return
	}
	set, err := prices.LoadRuneFlowSetting(r.Context(), s.RuneFlow.Store)
	if err != nil {
		s.Log.Error("runeflow setting", "err", err)
		writeError(w, http.StatusInternalServerError, "instelling niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, s.runeFlowBody(set))
}

// readForecastSetting reads {"enabled": bool}; when that fails it has
// answered the request.
func readForecastSetting(w http.ResponseWriter, r *http.Request) (set prices.ForecastSetting, ok bool) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, &body) {
		return set, false
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled ontbreekt")
		return set, false
	}
	return prices.ForecastSetting{Enabled: *body.Enabled}, true
}

// putRuneFlowSetting stores {"enabled": bool}; the forecast is fetched
// within a minute once it is on.
func (s *Server) putRuneFlowSetting(w http.ResponseWriter, r *http.Request) {
	if s.RuneFlow == nil {
		writeError(w, http.StatusServiceUnavailable, "niet beschikbaar")
		return
	}
	set, ok := readForecastSetting(w, r)
	if !ok {
		return
	}
	if err := prices.SaveRuneFlowSetting(r.Context(), s.RuneFlow.Store, set); err != nil {
		s.Log.Error("runeflow setting", "err", err)
		writeError(w, http.StatusInternalServerError, "instelling niet opgeslagen")
		return
	}
	s.Log.Info("RuneFlow-instelling gewijzigd", "aan", set.Enabled)
	// the dashboard of every open app shows or drops the forecast
	PublishPrices(s.Hub)
	writeJSON(w, http.StatusOK, s.runeFlowBody(set))
}
