package prices

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func settingStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// The switch of the removed energy advice is taken over once: true and false
// as they were, never over an existing RuneFlow setting, idempotent, and the
// advice settings stay as they are.
func TestMigrateRuneFlowSetting(t *testing.T) {
	ctx := context.Background()
	const legacy = `{"meter":"p1","import_only":true,"runeflow":%s}`
	for _, tc := range []struct {
		name, advice, existing string
		moved, want            bool
	}{
		{name: "legacy on", advice: strings.Replace(legacy, "%s", "true", 1), moved: true, want: true},
		{name: "legacy off", advice: strings.Replace(legacy, "%s", "false", 1), moved: true, want: false},
		{name: "legacy without the switch", advice: `{"meter":"p1"}`},
		{name: "no advice settings"},
		{name: "new setting kept (off)", advice: strings.Replace(legacy, "%s", "true", 1), existing: `{"enabled":false}`},
		{name: "new setting kept (on)", advice: strings.Replace(legacy, "%s", "false", 1), existing: `{"enabled":true}`, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := settingStore(t)
			if tc.advice != "" {
				if err := st.SaveSetting(ctx, legacyAdviceKey, tc.advice); err != nil {
					t.Fatal(err)
				}
			}
			if tc.existing != "" {
				if err := st.SaveSetting(ctx, runeFlowKey, tc.existing); err != nil {
					t.Fatal(err)
				}
			}
			moved, err := MigrateRuneFlowSetting(ctx, st)
			if err != nil || moved != tc.moved {
				t.Fatalf("first run: moved %v %v, want %v", moved, err, tc.moved)
			}
			set, err := LoadRuneFlowSetting(ctx, st)
			if err != nil || set.Enabled != tc.want {
				t.Fatalf("setting %+v %v, want enabled %v", set, err, tc.want)
			}
			raw, _ := st.Setting(ctx, runeFlowKey)
			if tc.existing != "" && raw != tc.existing {
				t.Fatalf("existing setting overwritten: %s", raw)
			}
			// a second start changes nothing, also after the user changed it
			if err := SaveRuneFlowSetting(ctx, st, RuneFlowSetting{Enabled: !tc.want}); err != nil {
				t.Fatal(err)
			}
			if moved, err := MigrateRuneFlowSetting(ctx, st); err != nil || moved {
				t.Fatalf("second run: moved %v %v", moved, err)
			}
			if set, _ := LoadRuneFlowSetting(ctx, st); set.Enabled == tc.want {
				t.Fatal("the user's later choice was overwritten")
			}
			if adv, _ := st.Setting(ctx, legacyAdviceKey); adv != tc.advice {
				t.Fatalf("advice settings changed: %q", adv)
			}
		})
	}
}

// Damaged advice settings are reported and leave RuneFlow off; nothing is
// written, so the next start tries again.
func TestMigrateRuneFlowSettingDamaged(t *testing.T) {
	ctx := context.Background()
	st := settingStore(t)
	if err := st.SaveSetting(ctx, legacyAdviceKey, "{"); err != nil {
		t.Fatal(err)
	}
	if moved, err := MigrateRuneFlowSetting(ctx, st); err == nil || moved {
		t.Fatalf("moved %v %v", moved, err)
	}
	if raw, _ := st.Setting(ctx, runeFlowKey); raw != "" {
		t.Fatalf("written: %s", raw)
	}
	if (&RuneFlow{Store: st}).Enabled(ctx) {
		t.Fatal("enabled")
	}
}

// The RuneFlow setting is stored as {"enabled": bool}, off without one.
func TestRuneFlowSettingRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := settingStore(t)
	flow := &RuneFlow{Store: st}
	if flow.Enabled(ctx) {
		t.Fatal("on by default")
	}
	if err := SaveRuneFlowSetting(ctx, st, RuneFlowSetting{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := st.Setting(ctx, runeFlowKey); raw != `{"enabled":true}` || !flow.Enabled(ctx) {
		t.Fatalf("stored %s", raw)
	}
}

// ForecastInfo keeps the JSON the app reads: the outlook's fields and the
// validity of its release.
func TestForecastInfoJSON(t *testing.T) {
	gen := time.Date(2027, 1, 1, 7, 0, 0, 0, time.UTC)
	r := &Release{Generated: gen, Fetched: gen.Add(time.Minute), Model: "m1",
		Hours: []ForecastHour{{Start: gen.Add(time.Hour), Value: .1}, {Start: gen.Add(2 * time.Hour), Value: .2}}}
	checked := gen.Add(2 * time.Minute)
	b, err := json.Marshal(NewForecastInfo(Outlook{Release: r, Checked: &checked}, gen.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"expires_at", "failed", "checked_at", "quality", "generated_at", "fetched_at", "model", "until", "stale"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing %s in %s", k, b)
		}
	}
	if string(got["until"]) != `"2027-01-01T10:00:00Z"` || string(got["stale"]) != "false" || string(got["model"]) != `"m1"` {
		t.Fatalf("%s", b)
	}
	if b, _ := json.Marshal(NewForecastInfo(Outlook{}, gen)); strings.Contains(string(b), "generated_at") || !strings.Contains(string(b), `"quality"`) {
		t.Fatalf("without a release: %s", b)
	}
	if !NewForecastInfo(Outlook{Release: r}, gen.Add(20*time.Hour)).Stale {
		t.Fatal("expired release not stale")
	}
}
