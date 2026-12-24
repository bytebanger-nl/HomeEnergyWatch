package server

import (
	"context"
	"net/http"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
)

// gasOutlook is the gas forecast for the dashboard while it is switched on:
// the state of its source and the expected gas days up to limit. A failure
// gives a reason instead and never blocks the known tariffs.
func (s *Server) gasOutlook(ctx context.Context, now, limit time.Time) (*prices.GasForecastInfo, []prices.GasDay, string) {
	set, err := s.GasForecast.Setting(ctx)
	if err != nil {
		s.Log.Error("gas forecast setting", "err", err)
		return nil, nil, "Instelling van de gasprijsverwachting onleesbaar. Sla haar opnieuw op onder Instellingen › Gasprijsverwachting."
	}
	if !set.Enabled {
		return nil, nil, ""
	}
	info, days, err := s.GasForecast.Outlook(ctx, now, limit)
	if err != nil {
		s.Log.Error("gas forecast", "err", err)
		return nil, nil, "Gasprijsverwachting niet beschikbaar."
	}
	return info, days, ""
}

// gasForecastBody is the answer of /api/settings/gas-forecast: the setting,
// and the state of the source while it is on (null when off).
func (s *Server) gasForecastBody(set prices.ForecastSetting) map[string]any {
	var forecast *prices.GasForecastInfo
	if set.Enabled {
		forecast = s.GasForecast.Info(s.now())
	}
	return map[string]any{"enabled": set.Enabled, "forecast": forecast}
}

func (s *Server) getGasForecastSetting(w http.ResponseWriter, r *http.Request) {
	if s.GasForecast == nil {
		writeError(w, http.StatusServiceUnavailable, "niet beschikbaar")
		return
	}
	set, err := s.GasForecast.Setting(r.Context())
	if err != nil {
		s.Log.Error("gas forecast setting", "err", err)
		writeError(w, http.StatusInternalServerError, "instelling niet beschikbaar")
		return
	}
	writeJSON(w, http.StatusOK, s.gasForecastBody(set))
}

// putGasForecastSetting stores {"enabled": bool}; EEX is asked within a
// minute once it is on.
func (s *Server) putGasForecastSetting(w http.ResponseWriter, r *http.Request) {
	if s.GasForecast == nil {
		writeError(w, http.StatusServiceUnavailable, "niet beschikbaar")
		return
	}
	set, ok := readForecastSetting(w, r)
	if !ok {
		return
	}
	if err := s.GasForecast.SaveSetting(r.Context(), set); err != nil {
		s.Log.Error("gas forecast setting", "err", err)
		writeError(w, http.StatusInternalServerError, "instelling niet opgeslagen")
		return
	}
	s.Log.Info("Instelling gasprijsverwachting gewijzigd", "aan", set.Enabled)
	PublishPrices(s.Hub)
	writeJSON(w, http.StatusOK, s.gasForecastBody(set))
}
