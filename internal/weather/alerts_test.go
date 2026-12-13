package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStationRegions(t *testing.T) {
	for _, st := range Stations() {
		if len(stationRegions[st.ID]) == 0 {
			t.Errorf("station %d %s has no warning region", st.ID, st.Name)
		}
		a := AreaFor(StationLocation(st.ID))
		if len(a.Names) == 0 || a.Lat == 0 {
			t.Errorf("station %d: area %+v", st.ID, a)
		}
		for _, code := range a.Regions {
			if !strings.HasPrefix(code, "NL0") {
				t.Errorf("station %d: region %s is not a land region", st.ID, code)
			}
		}
	}
	if a := AreaFor(StationLocation(260)); fmt.Sprint(a.Regions) != "[NL015]" {
		t.Fatalf("De Bilt %+v", a)
	}
	if a := AreaFor(StationLocation(280)); len(a.Regions) != 0 || !namesMatch("Groningen, Drenthe en delen van: Overijssel", a.Names) {
		t.Fatalf("Eelde %+v", a)
	}
	if namesMatch("Utrecht en delen van: Drenthe", AreaFor(StationLocation(280)).Names) {
		t.Fatal("a region named under 'delen van' counts")
	}
}

func TestInPolygon(t *testing.T) {
	square := "52,5 53,5 53,6 52,6 52,5"
	if !inPolygon(52.5, 5.5, square) || inPolygon(51.9, 5.5, square) || inPolygon(52.5, 6.1, square) || inPolygon(52.5, 5.5, "rommel") {
		t.Fatal("point in polygon")
	}
}

// The recorded KNMI warning (JSON feed, Update of an earlier message, a
// polygon with use_polygon_over_geocode) concerns De Bilt but not
// Eindhoven; the recorded green coastal message never counts.
func TestCAPRecorded(t *testing.T) {
	b, err := os.ReadFile("testdata/meteoalarm-nl.json")
	if err != nil {
		t.Fatal(err)
	}
	var feed struct {
		Warnings []struct {
			Alert capDoc `json:"alert"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(b, &feed); err != nil {
		t.Fatal(err)
	}
	fog, coast := feed.Warnings[0].Alert.msg(), feed.Warnings[1].Alert.msg()
	a, ok := fog.alert(SourceMeteoAlarm, AreaFor(StationLocation(260)))
	if !ok || a.Level != 2 || a.Color != "yellow" || a.Type != "Fog" || a.Event != "Matige Mist" || a.MsgType != "Update" ||
		len(a.Refs) != 1 || !strings.HasSuffix(a.Refs[0], "_8") || a.Web == "" || a.Onset == nil || !strings.HasPrefix(a.AreaDesc, "Noord-Holland") {
		t.Fatalf("De Bilt: %v %+v", ok, a)
	}
	if _, ok := fog.alert(SourceMeteoAlarm, AreaFor(StationLocation(370))); ok {
		t.Fatal("Eindhoven lies outside the polygon")
	}
	for _, st := range Stations() {
		if _, ok := coast.alert(SourceMeteoAlarm, AreaFor(StationLocation(st.ID))); ok {
			t.Fatalf("coastal water region counts for %d", st.ID)
		}
	}
}

// alertMsg is a synthetic CAP message for the fake feeds.
type alertMsg struct {
	id, msgType, refs, severity, level, polygon, emma, areaDesc string
	status, scope                                               string
	onset, expires                                              time.Time
}

func (m alertMsg) capXML() string {
	area := "<areaDesc>" + m.areaDesc + "</areaDesc>"
	if m.polygon != "" {
		area += "<polygon>" + m.polygon + "</polygon>"
	}
	if m.emma != "" {
		area += "<geocode><valueName>EMMA_ID</valueName><value>" + m.emma + "</value></geocode>"
	}
	refs := ""
	if m.refs != "" {
		refs = "<references>noreply@knmi.nl," + m.refs + ",2026-12-12T00:00:00+00:00</references>"
	}
	usePolygon := ""
	if m.polygon != "" {
		usePolygon = "<parameter><valueName>use_polygon_over_geocode</valueName><value>True</value></parameter>"
	}
	return fmt.Sprintf(`<?xml version="1.0"?><alert xmlns="urn:oasis:names:tc:emergency:cap:1.2"><identifier>%s</identifier><sender>noreply@knmi.nl</sender>
<sent>%s</sent><status>%s</status><msgType>%s</msgType><scope>%s</scope>%s
<info><language>en-GB</language><event>Fog</event><headline>Fog</headline><onset>%s</onset><expires>%s</expires><severity>%s</severity></info>
<info><language>nl-NL</language><event>Mist</event><headline>Dichte mist</headline><description>Zicht minder dan 200 m.</description>
<web>https://www.knmi.nl/nederland-nu/weer/waarschuwingen/</web><onset>%s</onset><expires>%s</expires><severity>%s</severity>
<parameter><valueName>awareness_level</valueName><value>%s</value></parameter><parameter><valueName>awareness_type</valueName><value>4; Fog</value></parameter>%s
<area>%s</area></info></alert>`, m.id, m.onset.Format(time.RFC3339), m.status, m.msgType, m.scope, refs,
		m.onset.Format(time.RFC3339), m.expires.Format(time.RFC3339), m.severity,
		m.onset.Format(time.RFC3339), m.expires.Format(time.RFC3339), m.severity, m.level, usePolygon, area)
}

func (m alertMsg) atomEntry(base string) string {
	geo := ""
	if m.emma != "" {
		geo = "<cap:geocode><valueName>EMMA_ID</valueName><value>" + m.emma + "</value></cap:geocode>"
	}
	poly := ""
	if m.polygon != "" {
		poly = "<cap:polygon>" + m.polygon + "</cap:polygon>"
	}
	return fmt.Sprintf(`<entry>%s%s<cap:areaDesc>%s</cap:areaDesc><cap:event>Fog</cap:event><cap:sent>%s</cap:sent><cap:expires>%s</cap:expires>
<cap:onset>%s</cap:onset><cap:severity>%s</cap:severity><cap:scope>%s</cap:scope><cap:message_type>%s</cap:message_type><cap:status>%s</cap:status>
<cap:identifier>%s</cap:identifier><link type="application/cap+xml" href="https://feeds.meteoalarm.org/api/v1/warnings/feeds-netherlands/%s"/>
<title>Warning</title></entry>`, poly, geo, m.areaDesc, m.onset.Format(time.RFC3339), m.expires.Format(time.RFC3339), m.onset.Format(time.RFC3339),
		m.severity, m.scope, m.msgType, m.status, m.id, m.id)
}

// maSim is a fake MeteoAlarm with switchable messages and failures.
type maSim struct {
	srv                                         *httptest.Server
	mu                                          sync.Mutex
	msgs                                        []alertMsg
	version                                     int
	atomStatus, jsonStatus                      atomic.Int64
	capStatus                                   atomic.Int64
	atomCalls, capCalls, jsonCalls, notModified atomic.Int64
}

func newMASim(t *testing.T) *maSim {
	s := &maSim{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case r.URL.Path == "/feeds/meteoalarm-legacy-atom-netherlands":
			s.atomCalls.Add(1)
			if st := s.atomStatus.Load(); st != 0 {
				w.WriteHeader(int(st))
				return
			}
			etag := fmt.Sprintf("\"v%d\"", s.version)
			if r.Header.Get("If-None-Match") == etag {
				s.notModified.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			fmt.Fprint(w, `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom" xmlns:cap="urn:oasis:names:tc:emergency:cap:1.2">`)
			for _, m := range s.msgs {
				fmt.Fprint(w, m.atomEntry(s.srv.URL))
			}
			fmt.Fprint(w, "</feed>")
		case strings.HasPrefix(r.URL.Path, "/api/v1/warnings/feeds-netherlands/"):
			s.capCalls.Add(1)
			if st := s.capStatus.Load(); st != 0 {
				w.WriteHeader(int(st))
				return
			}
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/warnings/feeds-netherlands/")
			for _, m := range s.msgs {
				if m.id == id {
					fmt.Fprint(w, m.capXML())
					return
				}
			}
			http.NotFound(w, r)
		case r.URL.Path == "/api/v1/warnings/feeds-netherlands":
			s.jsonCalls.Add(1)
			if st := s.jsonStatus.Load(); st != 0 {
				w.WriteHeader(int(st))
				return
			}
			b, _ := os.ReadFile("testdata/meteoalarm-nl.json")
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *maSim) set(msgs ...alertMsg) {
	s.mu.Lock()
	s.msgs = msgs
	s.version++
	s.mu.Unlock()
}

// alertService is a weather service with only the warnings, for De Bilt.
func alertService(t *testing.T, ma *maSim, clock *testClock) *Service {
	st := openStore(t)
	b := &Budget{Name: "meteoalarm", Cap: AlertsCap, Store: st, Loc: time.UTC, Now: clock.now}
	return &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now,
		Alerts: &MeteoAlarm{BaseURL: ma.srv.URL, HTTP: b.Client(), Now: clock.now}, AlertsBudget: b}
}

const utrechtSquare = "51.9,4.9 52.3,4.9 52.3,5.5 51.9,5.5 51.9,4.9"

func TestAlerts(t *testing.T) {
	ma := newMASim(t)
	t0 := time.Date(2026, 12, 12, 6, 0, 0, 0, time.UTC)
	clock := &testClock{t0}
	s := alertService(t, ma, clock)
	ctx := context.Background()
	view := func() AlertFeed {
		t.Helper()
		f, err := s.AlertsView(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if f := view(); f.State != AlertsUnknown || len(f.Alerts) != 0 {
		t.Fatalf("never checked: %+v", f)
	}
	base := alertMsg{status: "Actual", scope: "Public", msgType: "Alert", severity: "Moderate", level: "2; yellow; Moderate", areaDesc: "Utrecht",
		onset: t0.Add(-time.Hour), expires: t0.Add(6 * time.Hour)}
	yellow := base
	yellow.id, yellow.polygon = "nl.1", utrechtSquare
	green := base
	green.id, green.emma, green.level, green.severity = "nl.green", "NL015", "1; green; Minor", "Minor"
	coast := base
	coast.id, coast.emma, coast.areaDesc = "nl.coast", "NL807", "IJsselmeergebied"
	elsewhere := base
	elsewhere.id, elsewhere.polygon, elsewhere.level, elsewhere.severity = "nl.south", "50.7,5.6 51.0,5.6 51.0,6.0 50.7,6.0 50.7,5.6", "3; orange; Severe", "Severe"
	exercise := base
	exercise.id, exercise.status, exercise.emma = "nl.exercise", "Exercise", "NL015"
	ma.set(yellow, green, coast, elsewhere, exercise)
	s.runDue(ctx)
	f := view()
	if f.State != AlertsActive || len(f.Alerts) != 1 || f.Alerts[0].ID != "nl.1" || !f.Alerts[0].Active || f.Alerts[0].Event != "Mist" || f.Level != 2 {
		t.Fatalf("active: %+v", f)
	}
	capCalls := ma.capCalls.Load()
	// 15 minutes later: not modified, no new CAP requests
	clock.add(alertsEvery)
	s.runDue(ctx)
	if ma.notModified.Load() != 1 || ma.capCalls.Load() != capCalls || view().State != AlertsActive {
		t.Fatalf("304 path: %d not modified, %d cap", ma.notModified.Load(), ma.capCalls.Load())
	}
	// an Update replaces it with orange, only by EMMA_ID
	update := base
	update.id, update.msgType, update.refs, update.emma, update.level, update.severity = "nl.2", "Update", "nl.1", "NL015", "3; orange; Severe", "Severe"
	ma.set(yellow, update)
	clock.add(alertsEvery)
	s.runDue(ctx)
	if f := view(); len(f.Alerts) != 1 || f.Alerts[0].ID != "nl.2" || f.Alerts[0].Color != "orange" {
		t.Fatalf("update: %+v", f.Alerts)
	}
	// a Cancel removes it: no warnings, and "none" only after a recent check
	cancel := base
	cancel.id, cancel.msgType, cancel.refs, cancel.emma = "nl.3", "Cancel", "nl.2", "NL015"
	ma.set(cancel)
	clock.add(alertsEvery)
	s.runDue(ctx)
	if f := view(); f.State != AlertsNone || len(f.Alerts) != 0 {
		t.Fatalf("cancel: %+v", f)
	}
	// the feeds fail: a failed attempt is never "no warnings", also
	// within the hour of the last successful check (SA #181)
	ma.atomStatus.Store(500)
	ma.jsonStatus.Store(500)
	clock.add(alertsEvery)
	s.runDue(ctx)
	if f := view(); f.State != AlertsUnknown || f.Refresh.Error == "" || f.CheckedAt == nil {
		t.Fatalf("failed within the hour: %+v", f)
	}
	clock.add(time.Hour)
	if f := view(); f.State != AlertsUnknown {
		t.Fatalf("stale: %+v", f)
	}
	// an announced warning (onset later) is shown, not active
	ma.atomStatus.Store(0)
	later := yellow
	later.id, later.onset = "nl.4", clock.t.Add(3*time.Hour)
	ma.set(later)
	clock.add(time.Hour)
	s.runDue(ctx)
	if f := view(); f.State != AlertsActive || len(f.Alerts) != 1 || f.Alerts[0].Active {
		t.Fatalf("announced: %+v", f)
	}
	// expired: gone
	clock.add(12 * time.Hour)
	s.runDue(ctx)
	if f := view(); len(f.Alerts) != 0 {
		t.Fatalf("expired: %+v", f)
	}
	s.AlertsOn = func(context.Context) bool { return false }
	if f := view(); f.State != StateOff {
		t.Fatalf("off: %+v", f)
	}
}

// When the Atom feed fails the JSON feed serves, at most once an hour.
func TestAlertsJSONFallback(t *testing.T) {
	ma := newMASim(t)
	t0 := time.Date(2026, 12, 7, 5, 0, 0, 0, time.UTC) // the recorded fog warning is current
	clock := &testClock{t0}
	s := alertService(t, ma, clock)
	ctx := context.Background()
	ma.atomStatus.Store(500)
	s.runDue(ctx)
	f, _ := s.AlertsView(ctx)
	if f.State != AlertsActive || len(f.Alerts) != 1 || f.Alerts[0].Event != "Matige Mist" || ma.jsonCalls.Load() != 1 {
		t.Fatalf("fallback: %+v, %d", f, ma.jsonCalls.Load())
	}
	for i := 0; i < 3; i++ {
		clock.add(alertsEvery)
		s.runDue(ctx)
	}
	if n := ma.jsonCalls.Load(); n != 1 {
		t.Fatalf("JSON feed %d times within the hour", n)
	}
	if f, _ := s.AlertsView(ctx); f.State != AlertsActive {
		t.Fatalf("%+v", f)
	}
	clock.add(alertsEvery)
	s.runDue(ctx)
	if n := ma.jsonCalls.Load(); n != 2 {
		t.Fatalf("JSON feed %d times after an hour", n)
	}
}

// The daily cap holds; without a successful check it never says "none".
func TestAlertsCap(t *testing.T) {
	ma := newMASim(t)
	clock := &testClock{time.Date(2026, 12, 12, 0, 30, 0, 0, time.UTC)}
	s := alertService(t, ma, clock)
	ctx := context.Background()
	ma.atomStatus.Store(500)
	ma.jsonStatus.Store(500)
	for i := 0; i < 24*4; i++ {
		s.runDue(ctx)
		clock.add(alertsEvery)
	}
	if used, _ := s.AlertsBudget.Used(ctx); used > AlertsCap {
		t.Fatalf("%d requests", used)
	}
	if f, _ := s.AlertsView(ctx); f.State != AlertsUnknown {
		t.Fatalf("%+v", f)
	}
}

// A location without a MeteoAlarm region or region name is never "no
// warnings": no request is made, nothing is stored as checked and the
// state stays unknown with the reason (SA #181).
func TestAlertsUnknownRegion(t *testing.T) {
	if a := AreaFor(Location{Key: "knmi:1", Station: 1}); len(a.Regions) != 0 || len(a.Names) != 0 {
		t.Fatalf("unknown station has an area: %+v", a)
	}
	ma := newMASim(t)
	clock := &testClock{time.Date(2026, 12, 12, 6, 0, 0, 0, time.UTC)}
	s := alertService(t, ma, clock)
	ctx := context.Background()
	loc := Location{Key: "knmi:1", Station: 1}
	if err := s.runAlerts(ctx, loc); !errors.Is(err, ErrNoRegion) {
		t.Fatalf("err %v", err)
	}
	if n := ma.atomCalls.Load() + ma.jsonCalls.Load() + ma.capCalls.Load(); n != 0 {
		t.Fatalf("%d requests without a region", n)
	}
	if c, err := s.Store.WeatherAlertsChecked(ctx, loc.Key); err != nil || !c.IsZero() {
		t.Fatalf("checked %v %v", c, err)
	}
}
