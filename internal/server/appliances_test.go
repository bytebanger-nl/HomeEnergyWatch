package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/advice"
	"github.com/bytebanger-nl/homeenergywatch/internal/history"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func TestAppliancesCRUD(t *testing.T) {
	_, _, h := adviceServer(t)
	id, rev := createAppliance(t, h, vaatwasser)
	w := do(h, "GET", "/api/appliances", "127.0.0.1:1", "", nil)
	var list struct {
		Appliances []map[string]any `json:"appliances"`
		Types      []map[string]any `json:"types"`
		Limits     map[string]int   `json:"limits"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if len(list.Appliances) != 1 || list.Appliances[0]["status"] != "manual" || len(list.Types) != 6 || list.Limits["max_appliances"] != 20 ||
		list.Limits["max_windows"] != 4 || list.Limits["max_registrations_per_day"] != 48 {
		t.Fatalf("list %s", w.Body)
	}
	// a second appliance with the same name, an unknown type, a P1 as meter
	for _, body := range []string{
		vaatwasser,
		`{"appliance":{"name":"X","type":"toaster"}}`,
		`{"appliance":{"name":"Y","type":"dryer","source":{"device_id":"p1"}}}`,
	} {
		if w := do(h, "POST", "/api/appliances", "127.0.0.1:1", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", body, w.Code, w.Body)
		}
	}
	upd := `{"revision":` + strconv.FormatInt(rev, 10) + `,"appliance":{"name":"Vaatwasser","type":"dishwasher","notify":true,"manual":{"power_kw":1.2,"duration_min":60},"pinned":["energy_kwh"],"flex":{"shiftable":true}}}`
	if w := do(h, "PUT", "/api/appliances/"+id, "127.0.0.1:1", upd, nil); w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/appliances/"+id, "127.0.0.1:1", upd, nil); w.Code != http.StatusConflict {
		t.Fatalf("stale update: %d, want 409", w.Code)
	}
	if w := do(h, "GET", "/api/appliances/missing", "127.0.0.1:1", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/appliances/"+id, "127.0.0.1:1", "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("delete without revision: %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/appliances/"+id+"?revision="+strconv.FormatInt(rev, 10), "127.0.0.1:1", "", nil); w.Code != http.StatusConflict {
		t.Fatalf("stale delete: %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/appliances/"+id+"?revision="+strconv.FormatInt(rev+1, 10), "127.0.0.1:1", "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
}

func TestApplianceEventsAndProfile(t *testing.T) {
	_, _, h := adviceServer(t)
	id, _ := createAppliance(t, h, `{"appliance":{"name":"Droger","type":"dryer"}}`)
	base := time.Now().UTC().Truncate(time.Hour).Add(-60 * 24 * time.Hour)
	var first string
	for i := 0; i < 55; i++ {
		start := base.Add(time.Duration(i) * 24 * time.Hour).Format(time.RFC3339)
		w := do(h, "POST", "/api/appliances/"+id+"/events", "127.0.0.1:1", `{"start":"`+start+`","duration_min":90,"kwh":2.5}`, nil)
		if w.Code != http.StatusCreated {
			t.Fatalf("register %d: %d %s", i, w.Code, w.Body)
		}
		if i == 0 {
			var ev struct {
				ID string `json:"id"`
			}
			json.Unmarshal(w.Body.Bytes(), &ev)
			first = ev.ID
		}
	}
	over := base.Add(30 * time.Minute).Format(time.RFC3339)
	w := do(h, "POST", "/api/appliances/"+id+"/events", "127.0.0.1:1", `{"start":"`+over+`","duration_min":30}`, nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), first) {
		t.Fatalf("overlap: %d %s", w.Code, w.Body)
	}
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if w := do(h, "POST", "/api/appliances/"+id+"/events", "127.0.0.1:1", `{"start":"`+future+`","duration_min":30}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("future: %d", w.Code)
	}
	var page struct {
		Events     []map[string]any `json:"events"`
		NextBefore *string          `json:"next_before"`
	}
	w = do(h, "GET", "/api/appliances/"+id+"/profile", "127.0.0.1:1", "", nil)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 50 || page.NextBefore == nil {
		t.Fatalf("first page: %d %d events", w.Code, len(page.Events))
	}
	w = do(h, "GET", "/api/appliances/"+id+"/profile?before="+*page.NextBefore, "127.0.0.1:1", "", nil)
	page.Events, page.NextBefore = nil, nil
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 5 || page.NextBefore != nil {
		t.Fatalf("second page: %d %d events", w.Code, len(page.Events))
	}
	if w := do(h, "PUT", "/api/appliances/"+id+"/events/"+first, "127.0.0.1:1", `{"action":"correct","kwh":2}`, nil); w.Code != http.StatusOK {
		t.Fatalf("correct: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/appliances/"+id+"/events/"+first, "127.0.0.1:1", `{"action":"confirm"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("confirm a registration: %d", w.Code)
	}
	if w := do(h, "PUT", "/api/appliances/"+id+"/events/missing", "127.0.0.1:1", `{"action":"reject"}`, nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown event: %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/appliances/"+id+"/events/"+first, "127.0.0.1:1", "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete event: %d %s", w.Code, w.Body)
	}
	w = do(h, "POST", "/api/appliances/"+id+"/learning", "127.0.0.1:1", `{"action":"pause"}`, nil)
	var sum map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &sum) != nil || sum["learning"] != "paused" {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/appliances/"+id+"/learning", "127.0.0.1:1", `{"action":"forget"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown action: %d", w.Code)
	}
}

// Without the appliance service the routes say so.
func TestAppliancesUnavailable(t *testing.T) {
	s, _, _ := adviceServer(t)
	s.Appliances = nil
	if w := do(s.Handler(), "GET", "/api/appliances", "127.0.0.1:1", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("no service: %d", w.Code)
	}
}

// UI-10: the appliance defaults of the advice settings: shown with their
// defaults, kept by a PUT that does not send them, validated, and used for
// what a new appliance leaves open.
func TestAdviceApplianceDefaults(t *testing.T) {
	_, _, h := adviceServer(t)
	rev, set, _ := readSettings(t, h)
	if set["learn_new"] != true || set["notify_default"] != false || set["min_saving_eur"] != 0.05 {
		t.Fatalf("defaults %v", set)
	}
	body := `{"revision":"` + rev + `","settings":{"learn_new":false,"notify_default":true,"min_saving_eur":0.2}}`
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", body, nil); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	rev, _, _ = readSettings(t, h)
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", `{"revision":"`+rev+`","settings":{"import_only":true}}`, nil); w.Code != http.StatusOK {
		t.Fatalf("save without defaults: %d %s", w.Code, w.Body)
	}
	rev, set, _ = readSettings(t, h)
	if set["learn_new"] != false || set["notify_default"] != true || set["min_saving_eur"] != 0.2 {
		t.Fatalf("defaults after a PUT without them %v", set)
	}
	if w := do(h, "PUT", "/api/advice/settings", "127.0.0.1:1", `{"revision":"`+rev+`","settings":{"min_saving_eur":50}}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("threshold 50: %d", w.Code)
	}
	w := do(h, "POST", "/api/appliances", "127.0.0.1:1", `{"appliance":{"name":"Droger","type":"dryer","source":{"device_id":"skt"}}}`, nil)
	var got struct {
		Appliance struct {
			Learning string `json:"learning"`
			Notify   bool   `json:"notify"`
		} `json:"appliance"`
	}
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Appliance.Learning != "paused" || !got.Appliance.Notify {
		t.Fatalf("new appliance with the defaults: %d %s", w.Code, w.Body)
	}
	w = do(h, "POST", "/api/appliances", "127.0.0.1:1", `{"appliance":{"name":"Boiler","type":"other","learning":"on","notify":false}}`, nil)
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Appliance.Learning != "on" || got.Appliance.Notify {
		t.Fatalf("explicit values: %d %s", w.Code, w.Body)
	}
}

// UI-11: refusals are sentences; UI-B2: a profile before any analysis has
// no period (null, not year 1).
func TestApplianceMessagesAndEmptyPeriod(t *testing.T) {
	_, _, h := adviceServer(t)
	id, _ := createAppliance(t, h, `{"appliance":{"name":"Droger","type":"dryer"}}`)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/appliances", `{"appliance":{"name":"X","type":"toaster"}}`},
		{"POST", "/api/appliances/" + id + "/events", `{"duration_min":30}`},
		{"DELETE", "/api/appliances/" + id, ""},
		{"GET", "/api/appliances/" + id + "/profile?before=x", ""},
	} {
		w := do(h, c.method, c.path, "127.0.0.1:1", c.body, nil)
		var e struct {
			Error string `json:"error"`
		}
		json.Unmarshal(w.Body.Bytes(), &e)
		if w.Code != http.StatusBadRequest || e.Error == "" || strings.ToUpper(e.Error[:1]) != e.Error[:1] || !strings.HasSuffix(e.Error, ".") {
			t.Errorf("%s %s: %d %q", c.method, c.path, w.Code, e.Error)
		}
	}
	w := do(h, "GET", "/api/appliances/"+id+"/profile", "127.0.0.1:1", "", nil)
	var p struct {
		Why map[string]any `json:"why"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &p) != nil {
		t.Fatalf("profile: %d %s", w.Code, w.Body)
	}
	if v, ok := p.Why["from"]; !ok || v != nil || p.Why["to"] != nil {
		t.Fatalf("why before analysis %v", p.Why)
	}
}

// R1: the API shows what a migration kept: "attention" in every summary
// (never null) and "migration" in the profile (null when nothing), until
// the user dismisses it with the learning action dismiss_migration.
func TestApplianceMigrationAttention(t *testing.T) {
	_, st, h := adviceServer(t)
	ctx := context.Background()
	raw := `{"profiles":[{"id":"a1","name":"Oud","duration_min":60,"energy_kwh":1,"from":"10:00","until":"10:00"},
 {"id":"b2","name":"Goed","duration_min":60,"energy_kwh":1}]}`
	if err := st.SaveSetting(ctx, "advice", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := advice.MigrateProfiles(ctx, st, slog.New(slog.DiscardHandler), time.Now()); err != nil {
		t.Fatal(err)
	}
	w := do(h, "GET", "/api/appliances", "127.0.0.1:1", "", nil)
	var list struct {
		Appliances []struct {
			ID        string          `json:"id"`
			Attention json.RawMessage `json:"attention"`
		} `json:"appliances"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Appliances) != 2 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	want := map[string]string{"a1": `["migration"]`, "b2": `[]`}
	for _, a := range list.Appliances {
		if string(a.Attention) != want[a.ID] {
			t.Errorf("%s attention %s, want %s", a.ID, a.Attention, want[a.ID])
		}
	}
	var prof struct {
		Migration *struct {
			Kept []struct {
				Field  string          `json:"field"`
				Value  json.RawMessage `json:"value"`
				Reason string          `json:"reason"`
			} `json:"kept"`
		} `json:"migration"`
	}
	w = do(h, "GET", "/api/appliances/a1/profile", "127.0.0.1:1", "", nil)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &prof) != nil || prof.Migration == nil || len(prof.Migration.Kept) != 2 ||
		prof.Migration.Kept[0].Field != "from" || string(prof.Migration.Kept[0].Value) != `"10:00"` || prof.Migration.Kept[0].Reason == "" {
		t.Fatalf("profile: %d %s", w.Code, w.Body)
	}
	w = do(h, "GET", "/api/appliances/b2/profile", "127.0.0.1:1", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"migration":null`) {
		t.Fatalf("profile without migration: %d %s", w.Code, w.Body)
	}
	w = do(h, "POST", "/api/appliances/a1/learning", "127.0.0.1:1", `{"action":"dismiss_migration"}`, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"attention":[]`) || !strings.Contains(w.Body.String(), `"revision":2`) {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}
	// SF3: shifting stays off with its reason after the dismissal, in the
	// profile and in the list, until the user turns it on
	for _, path := range []string{"/api/appliances/a1/profile", "/api/appliances"} {
		if w := do(h, "GET", path, "127.0.0.1:1", "", nil); !strings.Contains(w.Body.String(), `"shift_off_reason":"migration"`) {
			t.Fatalf("%s after the dismissal: %s", path, w.Body)
		}
	}
	if w := do(h, "GET", "/api/appliances/b2/profile", "127.0.0.1:1", "", nil); strings.Contains(w.Body.String(), "shift_off_reason") {
		t.Fatalf("b2 has a reason: %s", w.Body)
	}
}

// The editor asks since when a meter measured, to say the app learns from it
// after saving: a meter without quarters has no history, one with two years
// learns from at most the learning year; an unknown meter is 404.
func TestApplianceMeterHistory(t *testing.T) {
	_, st, h := adviceServer(t)
	get := func(dev string) (int, map[string]any) {
		w := do(h, "GET", "/api/appliances/meter-history?device="+dev, "127.0.0.1:1", "", nil)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, out := get("skt"); code != http.StatusOK || out["from"] != nil || out["learn_from"] != nil || out["days"] != 0.0 {
		t.Fatalf("no history: %d %v", code, out)
	}
	one := 0.1
	first := time.Now().UTC().Truncate(time.Hour).Add(-2 * 365 * 24 * time.Hour)
	if err := st.SaveQuarters(context.Background(), []store.Quarter{{DeviceID: "skt", Start: first, ImportKWh: &one, Quality: history.QualityComplete, Coverage: 1}}); err != nil {
		t.Fatal(err)
	}
	code, out := get("skt")
	if code != http.StatusOK || out["from"] != first.Format(time.RFC3339) || out["days"].(float64) < 729 {
		t.Fatalf("history: %d %v", code, out)
	}
	learn, err := time.Parse(time.RFC3339, out["learn_from"].(string))
	if err != nil || time.Since(learn) > 367*24*time.Hour || !learn.After(first) {
		t.Fatalf("learn_from %v (%v)", out["learn_from"], err)
	}
	if code, _ := get("nope"); code != http.StatusNotFound {
		t.Fatalf("unknown meter: %d", code)
	}
	if code, _ := get(""); code != http.StatusBadRequest {
		t.Fatalf("no meter: %d", code)
	}
}
