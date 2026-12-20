package prices

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// runeFlowKey is the settings-table key of the RuneFlow setting (one JSON
// value). legacyAdviceKey is the key of the settings of the removed energy
// advice, which held the switch before (#203); it is read once and never
// changed or removed.
const (
	runeFlowKey     = "runeflow"
	legacyAdviceKey = "advice"
)

// RuneFlowSetting is the user's choice for the RuneFlow price forecast; off
// by default.
type RuneFlowSetting struct {
	Enabled bool `json:"enabled"`
}

// LoadRuneFlowSetting reads the setting; none saved is off.
func LoadRuneFlowSetting(ctx context.Context, st *store.Store) (RuneFlowSetting, error) {
	var set RuneFlowSetting
	raw, err := st.Setting(ctx, runeFlowKey)
	if err != nil || raw == "" {
		return set, err
	}
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return RuneFlowSetting{}, fmt.Errorf("RuneFlow-instelling: %w", err)
	}
	return set, nil
}

// SaveRuneFlowSetting stores the setting.
func SaveRuneFlowSetting(ctx context.Context, st *store.Store, set RuneFlowSetting) error {
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return st.SaveSetting(ctx, runeFlowKey, string(raw))
}

// MigrateRuneFlowSetting takes the switch over from the settings of the
// removed energy advice, once: only when no RuneFlow setting exists yet and
// the advice settings have a "runeflow" field. An existing RuneFlow setting
// is never overwritten (the write only inserts), and the advice settings
// stay as they are. It reports whether it wrote the setting; running it
// again changes nothing.
func MigrateRuneFlowSetting(ctx context.Context, st *store.Store) (bool, error) {
	if cur, err := st.Setting(ctx, runeFlowKey); err != nil || cur != "" {
		return false, err
	}
	raw, err := st.Setting(ctx, legacyAdviceKey)
	if err != nil || raw == "" {
		return false, err
	}
	var legacy struct {
		RuneFlow *bool `json:"runeflow"`
	}
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		return false, fmt.Errorf("adviesinstellingen: %w", err)
	}
	if legacy.RuneFlow == nil {
		return false, nil
	}
	b, err := json.Marshal(RuneFlowSetting{Enabled: *legacy.RuneFlow})
	if err != nil {
		return false, err
	}
	return st.InsertSetting(ctx, runeFlowKey, string(b))
}

// Enabled reports whether the forecast is switched on; a setting that cannot
// be read is off.
func (s *RuneFlow) Enabled(ctx context.Context) bool {
	set, err := LoadRuneFlowSetting(ctx, s.Store)
	return err == nil && set.Enabled
}
