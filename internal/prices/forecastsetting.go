package prices

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// gasForecastKey is the settings-table key of the gas forecast's switch.
const gasForecastKey = "gas_forecast"

// ForecastSetting is the user's choice for a price forecast; off by default.
// Each forecast has its own key in the settings table (one JSON value).
type ForecastSetting struct {
	Enabled bool `json:"enabled"`
}

func loadForecastSetting(ctx context.Context, st *store.Store, key string) (ForecastSetting, error) {
	var set ForecastSetting
	raw, err := st.Setting(ctx, key)
	if err != nil || raw == "" {
		return set, err
	}
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return ForecastSetting{}, fmt.Errorf("instelling %s: %w", key, err)
	}
	return set, nil
}

func saveForecastSetting(ctx context.Context, st *store.Store, key string, set ForecastSetting) error {
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return st.SaveSetting(ctx, key, string(raw))
}

// Setting reads the switch of the gas forecast; none saved is off.
func (g *GasForecast) Setting(ctx context.Context) (ForecastSetting, error) {
	return loadForecastSetting(ctx, g.Store, gasForecastKey)
}

// SaveSetting stores the switch of the gas forecast. Switching it on (also
// from a setting that could not be read) has Run fetch at its next step.
func (g *GasForecast) SaveSetting(ctx context.Context, set ForecastSetting) error {
	was := g.Enabled(ctx)
	if err := saveForecastSetting(ctx, g.Store, gasForecastKey, set); err != nil {
		return err
	}
	if set.Enabled && !was {
		g.renew.Store(true)
	}
	return nil
}

// Enabled reports whether the gas forecast is switched on; a setting that
// cannot be read is off.
func (g *GasForecast) Enabled(ctx context.Context) bool {
	set, err := g.Setting(ctx)
	return err == nil && set.Enabled
}
