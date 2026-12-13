package weather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var ams = func() *time.Location { z, _ := time.LoadLocation("Europe/Amsterdam"); return z }()

// Buienradar's value becomes mm/h by 10^((v-109)/32); 0 is no rain at all,
// a value out of range is not a value. The amount of a slot is mm/h / 12.
func TestRadarMMH(t *testing.T) {
	for v, want := range map[int]float64{0: 0, 77: 0.1, 109: 1, 141: 10, 125: 3.162} {
		if got, ok := RadarMMH(v); !ok || got != want {
			t.Errorf("RadarMMH(%d) = %v %v, want %v", v, got, ok, want)
		}
	}
	for _, v := range []int{-1, 256} {
		if _, ok := RadarMMH(v); ok {
			t.Errorf("RadarMMH(%d) accepted", v)
		}
	}
	if got := AmountMM(1.2); got < 0.0999 || got > 0.1001 {
		t.Errorf("AmountMM(1.2) = %v, want 0.1 mm per 5 minutes", got)
	}
	s := NewRainSlot(time.Unix(0, 0), fptr(6))
	if *s.MMH != 6 || *s.MM != 0.5 {
		t.Errorf("slot %v mm/h %v mm", *s.MMH, *s.MM)
	}
	if u := NewRainSlot(time.Unix(0, 0), nil); u.MMH != nil || u.MM != nil {
		t.Errorf("unknown slot %+v", u)
	}
}

func raintext(start time.Time, values ...string) string {
	var b strings.Builder
	for i, v := range values {
		if v == "-" {
			continue // a line the answer lacks
		}
		fmt.Fprintf(&b, "%s|%s\r\n", v, start.Add(time.Duration(i)*SlotLen).In(ams).Format("15:04"))
	}
	return b.String()
}

// The lines become UTC slots in order; a value that is no number or out
// of range and a line the answer lacks are unknown slots, never 0.
func TestParseRaintext(t *testing.T) {
	now := time.Date(2026, 12, 13, 7, 12, 0, 0, time.UTC)
	start := now.Truncate(SlotLen)
	body := raintext(start, "000", "109", "abc", "-", "300", "077")
	slots, err := ParseRaintext(strings.NewReader(body), now, ams)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 6 || !slots[0].At.Equal(start) || !slots[5].At.Equal(start.Add(5*SlotLen)) {
		t.Fatalf("slots %+v", slots)
	}
	if *slots[0].MMH != 0 || *slots[1].MMH != 1 || slots[2].MMH != nil || slots[3].MMH != nil || slots[4].MMH != nil || *slots[5].MMH != 0.1 {
		t.Fatalf("values %+v", slots)
	}
	if _, err := ParseRaintext(strings.NewReader(""), now, ams); !errors.Is(err, ErrNoNowcast) {
		t.Errorf("empty: %v", err)
	}
	for _, bad := range []string{"<html>", "000|25:00", "000|08:10\n000|08:05"} {
		if _, err := ParseRaintext(strings.NewReader(bad), now, ams); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Times are local: across midnight the day goes on, and on the night DST
// ends the repeated hour is placed after the first one, 5 minutes apart.
func TestParseRaintextDST(t *testing.T) {
	midnight := time.Date(2026, 12, 13, 22, 50, 0, 0, time.UTC) // 23:50 local
	slots, err := ParseRaintext(strings.NewReader(raintext(midnight, "000", "000", "000", "000")), midnight.Add(time.Minute), ams)
	if err != nil || len(slots) != 4 || !slots[3].At.Equal(midnight.Add(15*time.Minute)) {
		t.Fatalf("midnight %v %+v", err, slots)
	}
	// 25 October 2026: 03:00 CEST becomes 02:00 CET (00:55 UTC to 01:05 UTC)
	end := time.Date(2026, 10, 25, 0, 50, 0, 0, time.UTC)
	var b strings.Builder
	for i := range 6 {
		at := end.Add(time.Duration(i) * SlotLen)
		fmt.Fprintf(&b, "000|%s\n", at.In(ams).Format("15:04"))
	}
	slots, err = ParseRaintext(strings.NewReader(b.String()), end, ams)
	if err != nil || len(slots) != 6 {
		t.Fatalf("dst %v %d", err, len(slots))
	}
	for i, s := range slots {
		if want := end.Add(time.Duration(i) * SlotLen); !s.At.Equal(want) {
			t.Errorf("slot %d at %v, want %v", i, s.At, want)
		}
	}
}

func make24(v any) []any {
	out := make([]any, NowcastSlots)
	for i := range out {
		out[i] = v
	}
	return out
}

func slotsFrom(start time.Time, mmh ...any) []RainSlot {
	out := []RainSlot{}
	for i, v := range mmh {
		var p *float64
		if f, ok := v.(float64); ok {
			p = &f
		}
		out = append(out, NewRainSlot(start.Add(time.Duration(i)*SlotLen), p))
	}
	return out
}

// The outlook finds every shower and dry period; an unknown slot is its own
// period, never dry; "until" only before a known dry slot; the total is a
// lower bound while slots are unknown.
func TestOutlook(t *testing.T) {
	now := time.Date(2026, 12, 13, 14, 2, 0, 0, time.UTC)
	start := now.Truncate(SlotLen)
	vals := make([]any, NowcastSlots)
	for i := range vals {
		vals[i] = 0.0
	}
	vals[0], vals[1] = 1.2, 2.4 // raining now, until 14:10
	vals[4], vals[5], vals[6] = 0.6, 6.0, 0.6
	vals[10] = 0.05 // drizzle below the threshold: dry
	vals[12] = nil  // unknown
	n := &Nowcast{Slots: slotsFrom(start, vals...)}
	o := Outlook(n, now)
	if len(o.Slots) != NowcastSlots || o.Complete {
		t.Fatalf("%d slots, complete %v", len(o.Slots), o.Complete)
	}
	kinds := []string{}
	for _, p := range o.Periods {
		kinds = append(kinds, p.Kind)
	}
	if got := strings.Join(kinds, ","); got != "rain,dry,rain,dry,unknown,dry" {
		t.Fatalf("periods %s", got)
	}
	if o.RainNow == nil || !*o.RainNow || o.RainUntil == nil || !o.RainUntil.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("now %v until %v", o.RainNow, o.RainUntil)
	}
	if o.NextRain == nil || !o.NextRain.Equal(start.Add(20*time.Minute)) {
		t.Fatalf("next %v", o.NextRain)
	}
	if p := o.Periods[2]; *p.MM != 0.6 || *p.MaxMMH != 6 || !p.End.Equal(start.Add(35*time.Minute)) {
		t.Fatalf("shower %+v mm %v max %v", p, *p.MM, *p.MaxMMH)
	}
	if *o.MaxMMH != 6 || *o.TotalMM < 0.904 || *o.TotalMM > 0.906 {
		t.Fatalf("max %v total %v", *o.MaxMMH, *o.TotalMM)
	}

	// raining up to an unknown slot: the end is not known
	o = Outlook(&Nowcast{Slots: slotsFrom(start, 2.0, nil)}, now)
	if o.RainNow == nil || !*o.RainNow || o.RainUntil != nil {
		t.Fatalf("until unknown: %v", o.RainUntil)
	}
	// nothing known: no rain now is unknown, not false; no total
	o = Outlook(nil, now)
	if o.RainNow != nil || o.TotalMM != nil || o.MaxMMH != nil || o.NextRain != nil || len(o.Periods) != 1 || o.Periods[0].Kind != RainKindUnknown {
		t.Fatalf("unknown %+v", o)
	}
	// the slots of a nowcast that passed are dropped; the end of the
	// horizon it does not cover is unknown
	o = Outlook(&Nowcast{Slots: slotsFrom(start, 0.0, 0.0, 0.0, 0.0)}, now.Add(10*time.Minute))
	if o.RainNow == nil || *o.RainNow || o.Periods[0].End != start.Add(20*time.Minute) || o.Periods[1].Kind != RainKindUnknown {
		t.Fatalf("shifted %+v", o.Periods)
	}
	// as the nowcast ages its window shrinks to what it covers: 7 minutes
	// after a fetch of 24 dry slots it is 23 known slots, complete; an
	// answer cut short leaves the rest of its 2 hours unknown
	fetched := &Nowcast{FetchedAt: now, Slots: slotsFrom(start, make24(0.0)...)}
	o = Outlook(fetched, now.Add(7*time.Minute))
	if len(o.Slots) != NowcastSlots-1 || !o.Complete || !o.Until.Equal(start.Add(2*time.Hour)) || len(o.Periods) != 1 {
		t.Fatalf("aged: %d slots, complete %v, until %v", len(o.Slots), o.Complete, o.Until)
	}
	cut := &Nowcast{FetchedAt: now, Slots: slotsFrom(start, 0.0, 0.0, 0.0)}
	if o = Outlook(cut, now); len(o.Slots) != NowcastSlots || o.Complete || o.Periods[1].Kind != RainKindUnknown {
		t.Fatalf("cut short: %+v", o.Periods)
	}
	// all known and dry: complete, no rain
	dry := make([]any, NowcastSlots)
	for i := range dry {
		dry[i] = 0.0
	}
	o = Outlook(&Nowcast{Slots: slotsFrom(start, dry...)}, now)
	if !o.Complete || *o.TotalMM != 0 || o.NextRain != nil || len(o.Periods) != 1 || o.Periods[0].Kind != RainKindDry {
		t.Fatalf("dry %+v", o)
	}
}

// brSim serves Buienradar's raintext from the clock's current 5 minutes
// and counts the requests.
type brSim struct {
	srv      *httptest.Server
	clock    *testClock
	requests atomic.Int64
	status   atomic.Int64
	retry    atomic.Value // Retry-After of an error
	lastQ    atomic.Value
	value    string
}

func newBRSim(t *testing.T, clock *testClock) *brSim {
	s := &brSim{clock: clock, value: "000"}
	s.retry.Store("")
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.lastQ.Store(r.URL.Path + "?" + r.URL.RawQuery)
		if st := s.status.Load(); st != 0 {
			if ra := s.retry.Load().(string); ra != "" {
				w.Header().Set("Retry-After", ra)
			}
			w.WriteHeader(int(st))
			return
		}
		vals := make([]string, NowcastSlots)
		for i := range vals {
			vals[i] = s.value
		}
		fmt.Fprint(w, raintext(s.clock.now().Truncate(SlotLen), vals...))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// nowcastService is a weather service with only the rain nowcast, on a
// fake clock.
func nowcastService(t *testing.T, sim *brSim, clock *testClock) *Service {
	st := openStore(t)
	b := &Budget{Name: "buienradar", Cap: NowcastCap, Store: st, Loc: time.UTC, Now: clock.now}
	return &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now,
		Rain: &Buienradar{BaseURL: sim.srv.URL, HTTP: b.Client(), Now: clock.now}, RainBudget: b}
}

// The nowcast is fetched every 5 minutes with the rounded coordinates, is
// fresh for 15 minutes, stale up to 30 and then expired: every slot
// unknown, never dry. Reading it never asks the source.
func TestNowcastStates(t *testing.T) {
	clock := &testClock{time.Date(2026, 12, 13, 9, 2, 0, 0, time.UTC)}
	sim := newBRSim(t, clock)
	s := nowcastService(t, sim, clock)
	ctx := context.Background()
	v, _ := s.RainView(ctx)
	if v.State != StateError || !v.Refresh.Loading || v.RainNow != nil || len(v.Slots) != NowcastSlots {
		t.Fatalf("before: %+v", v)
	}
	s.runDue(ctx)
	if q := sim.lastQ.Load().(string); q != "/getrr.php?lat=52.10&lon=5.20" {
		t.Fatalf("request %s", q)
	}
	v, _ = s.RainView(ctx)
	if v.State != StateFresh || !v.Complete || v.RainNow == nil || *v.RainNow || v.Source != SourceBuienradar || len(v.Attribution) != 1 {
		t.Fatalf("fresh: %+v", v)
	}
	clock.add(2 * time.Minute)
	s.runDue(ctx) // not due yet
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("%d requests within 5 minutes", n)
	}
	for range 3 {
		s.View(ctx)
		s.Summary(ctx)
	}
	if n := sim.requests.Load(); n != 1 {
		t.Fatalf("reading asked the source: %d", n)
	}
	sim.status.Store(503)
	clock.add(4 * time.Minute)
	s.runDue(ctx)
	clock.add(14 * time.Minute) // 20 minutes after the fetch; the backoff waits
	v, _ = s.RainView(ctx)
	// 09:22: the window runs from the slot of now to 2 hours after the
	// slot of the fetch (09:00-11:00), all known
	if v.State != StateStale || v.Refresh.Error == "" || v.RainNow == nil || !v.Complete || len(v.Slots) != 20 || !v.Until.Equal(time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("stale: %+v", v)
	}
	clock.add(11 * time.Minute)
	v, _ = s.RainView(ctx)
	if v.State != StateExpired || v.RainNow != nil || v.TotalMM != nil || v.Periods[0].Kind != RainKindUnknown {
		t.Fatalf("expired: %+v", v)
	}
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), `"mm_h":null`) || strings.Contains(string(b), `"mm_h":0`) {
		t.Fatalf("expired json %s", b)
	}
}

// A failure backs off 5, 10, 20 minutes (a longer Retry-After wins); the
// job state survives a restart, so a new service neither asks again at once
// nor forgets the wait; the requests count toward the daily cap.
func TestNowcastBackoff(t *testing.T) {
	clock := &testClock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	sim := newBRSim(t, clock)
	s := nowcastService(t, sim, clock)
	ctx := context.Background()
	sim.status.Store(500)
	s.runDue(ctx)
	if next := s.live.nowcast.next; !next.Equal(clock.t.Add(5 * time.Minute)) {
		t.Fatalf("first backoff until %v", next)
	}
	clock.add(5 * time.Minute)
	sim.retry.Store("1800")
	s.runDue(ctx)
	if next := s.live.nowcast.next; !next.Equal(clock.t.Add(30 * time.Minute)) {
		t.Fatalf("retry-after: next %v", next)
	}
	// a restart: the stored state holds the wait
	s2 := &Service{Store: s.Store, Log: s.Log, Loc: time.UTC, Now: clock.now, Rain: s.Rain, RainBudget: s.RainBudget}
	clock.add(10 * time.Minute)
	s2.runDue(ctx)
	if n := sim.requests.Load(); n != 2 {
		t.Fatalf("restart asked during the wait: %d requests", n)
	}
	if used, limit := s.RainBudget.Used(ctx); used != 2 || limit != NowcastCap {
		t.Fatalf("budget %d/%d", used, limit)
	}
	// at the cap no request goes out
	capped := &Budget{Name: "br-cap", Cap: 0, Store: s.Store, Loc: time.UTC, Now: clock.now}
	s3 := nowcastService(t, sim, clock)
	s3.Rain.(*Buienradar).HTTP = capped.Client()
	sim.status.Store(0)
	s3.runDue(ctx)
	if n := sim.requests.Load(); n != 2 || !s3.live.nowcast.capped {
		t.Fatalf("cap: %d requests, capped %v", n, s3.live.nowcast.capped)
	}
}

// pdokSim fakes the PDOK Locatieserver: one address, all else not found.
func pdokSim(t *testing.T, requests *atomic.Int64, lastQ *atomic.Value) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		lastQ.Store(r.URL.RawQuery)
		fq := strings.Join(r.URL.Query()["fq"], "&")
		if fq == "type:adres&postcode:1234AB&huisnummer:7" {
			fmt.Fprint(w, `{"response":{"numFound":1,"docs":[{"centroide_ll":"POINT(5.12345678 52.08765432)"}]}}`)
			return
		}
		fmt.Fprint(w, `{"response":{"numFound":0,"docs":[]}}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A postcode is looked up once; only the coordinates rounded to 0.01° are
// stored. The postcode and house number appear nowhere: not in the store,
// the log or the API. Every coordinate source then asks for the place, the
// measurements stay with the station, and clearing goes back to the
// station's coordinates.
func TestPlace(t *testing.T) {
	clock := &testClock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	br := newBRSim(t, clock)
	var lookups atomic.Int64
	var lastQ atomic.Value
	pdok := pdokSim(t, &lookups, &lastQ)
	var logs bytes.Buffer
	st := openStore(t)
	om := newOMSim(t, clock.t, 24)
	ob := &Budget{Name: "openmeteo", Cap: ForecastCap, Store: st, Loc: time.UTC, Now: clock.now}
	rb := &Budget{Name: "buienradar", Cap: NowcastCap, Store: st, Loc: time.UTC, Now: clock.now}
	station := 260
	s := &Service{Store: st, Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), Loc: time.UTC, Now: clock.now,
		Station:   func(context.Context) int { return station },
		Forecasts: &OpenMeteo{BaseURL: om.srv.URL, HTTP: ob.Client()}, ForecastBudget: ob,
		Rain: &Buienradar{BaseURL: br.srv.URL, HTTP: rb.Client(), Now: clock.now}, RainBudget: rb,
		Geocoder: &PDOK{BaseURL: pdok.URL}}
	ma := newMASim(t)
	ab := &Budget{Name: "meteoalarm", Cap: AlertsCap, Store: st, Loc: time.UTC, Now: clock.now}
	s.Alerts, s.AlertsBudget = &MeteoAlarm{BaseURL: ma.srv.URL, HTTP: ab.Client(), Now: clock.now}, ab
	ctx := context.Background()
	s.runDue(ctx)
	if c, _ := st.WeatherAlertsChecked(ctx, "knmi:260"); c.IsZero() {
		t.Fatal("warnings of the station not checked")
	}
	if s.Location(ctx).Key != "knmi:260" {
		t.Fatalf("key %s", s.Location(ctx).Key)
	}

	// invalid input and an unknown address: no place, nothing stored
	if _, err := s.SetPlace(ctx, "12AB", 7); err == nil || lookups.Load() != 0 {
		t.Fatalf("bad postcode: %v, %d lookups", err, lookups.Load())
	}
	var pe *PlaceError
	if _, err := s.SetPlace(ctx, "1234 AB", 8); !errors.As(err, &pe) || !pe.NotFound {
		t.Fatalf("not found: %v", err)
	}
	ps, err := s.SetPlace(ctx, " 1234 ab ", 7)
	if err != nil {
		t.Fatal(err)
	}
	if q := lastQ.Load().(string); !strings.Contains(q, "postcode%3A1234AB") || !strings.Contains(q, "huisnummer%3A7") {
		t.Fatalf("lookup %s", q)
	}
	loc := ps.Location
	if !loc.Point || loc.Lat != 52.09 || loc.Lon != 5.12 || loc.Key != "knmi:260@52.09,5.12" || loc.MeasureKey() != "knmi:260" {
		t.Fatalf("location %+v", loc)
	}
	if ps.Suggested == nil || ps.Suggested.ID == 0 || ps.Suggested.Name == "" {
		t.Fatalf("suggested %+v", ps.Suggested)
	}
	v, _ := st.Setting(ctx, placeKey)
	if v != `{"lat":52.09,"lon":5.12}` {
		t.Fatalf("stored %s", v)
	}
	api, _ := json.Marshal(ps)
	view, _ := s.View(ctx)
	vj, _ := json.Marshal(view)
	status, _ := s.Status(ctx)
	sj, _ := json.Marshal(status)
	for name, text := range map[string]string{"log": logs.String(), "api": string(api), "view": string(vj), "status": string(sj), "store": dumpSettings(t, st)} {
		if strings.Contains(text, "1234") || strings.Contains(strings.ToUpper(text), "AB\"") || strings.Contains(text, "huisnummer") {
			t.Errorf("%s holds the address: %s", name, text)
		}
	}

	// the new location is fetched at once with its rounded coordinates; the
	// old location's data is not shown as current
	if view.Status != StateError || !view.Forecast.Loading || view.Rain.State != StateError || !view.Rain.Refresh.Loading || view.Alerts.State == "none" {
		t.Fatalf("before the fetch for the place: forecast %s rain %s alerts %s", view.Status, view.Rain.State, view.Alerts.State)
	}
	s.runDue(ctx)
	if c, _ := st.WeatherAlertsChecked(ctx, loc.Key); c.IsZero() {
		t.Fatal("warnings of the place not checked")
	}
	if q := br.lastQ.Load().(string); q != "/getrr.php?lat=52.09&lon=5.12" || om.lastLat.Load() != "52.09,5.12" {
		t.Fatalf("requests %s %v", q, om.lastLat.Load())
	}
	view, _ = s.View(ctx)
	if view.Status != StateFresh || view.Rain.State != StateFresh || view.Location.Key != loc.Key {
		t.Fatalf("after: %s %s", view.Status, view.Rain.State)
	}
	// a learner reads by measurement source: the station's forecast is now
	// the place's (Reader), another station has none
	if f, _ := s.ForecastAsOf(ctx, "knmi:260", time.Time{}); f == nil || f.Location != loc.Key {
		t.Fatalf("forecast of the source: %+v", f)
	}
	if f, _ := s.ForecastAsOf(ctx, "knmi:26", time.Time{}); f != nil {
		t.Fatalf("forecast of another source: %s", f.Location)
	}
	// the model hours of the place's forecast go to the station's history
	if obs, _ := s.Observations(ctx, loc.Key, clock.t.Add(-3*time.Hour), clock.t.Add(time.Hour)); len(obs) == 0 {
		t.Fatal("no history under the place's key")
	}
	if span, _, _ := st.MeasuredWeatherSpan(ctx, "knmi:260@52.09,5.12"); !span.IsZero() {
		t.Fatal("history stored under the place")
	}

	// a restart reads the place back
	s2 := &Service{Store: st, Log: s.Log, Loc: time.UTC, Now: clock.now, Station: s.Station}
	if s2.Location(ctx).Key != loc.Key {
		t.Fatalf("restart: %s", s2.Location(ctx).Key)
	}

	// clearing: the station's coordinates again
	ps, err = s.ClearPlace(ctx)
	if err != nil || ps.Location.Point || ps.Location.Key != "knmi:260" || ps.Suggested != nil {
		t.Fatalf("cleared %+v %v", ps, err)
	}
	if v, _ := st.Setting(ctx, placeKey); v != "" {
		t.Fatalf("still stored %q", v)
	}
}

func dumpSettings(t *testing.T, st interface {
	Setting(context.Context, string) (string, error)
}) string {
	var all []string
	for _, k := range []string{placeKey, nowcastKey, jobKey(jobNowcast), jobKey(jobForecast)} {
		v, _ := st.Setting(context.Background(), k)
		all = append(all, v)
	}
	return strings.Join(all, "\n")
}

// The station nearest to a point is suggested, with its distance.
func TestNearestStation(t *testing.T) {
	n := NearestStation(Point{Lat: 52.10, Lon: 5.18})
	if n.ID != 260 || n.KM != 0 || n.Name != "De Bilt" {
		t.Fatalf("%+v", n)
	}
	if n := NearestStation(Point{Lat: 50.9, Lon: 5.7}); n.ID != 380 {
		t.Fatalf("south: %+v", n)
	}
	if !(Point{Lat: 52.1, Lon: 5.1}).InNL() || (Point{Lat: 48.8, Lon: 2.3}).InNL() {
		t.Fatal("InNL")
	}
	if p := (Point{Lat: 52.08765432, Lon: 5.12345678}).Rounded(); p.Lat != 52.09 || p.Lon != 5.12 {
		t.Fatalf("rounded %+v", p)
	}
}

// With a place set, a measured hour goes to the station's history and is
// reported under the station's measurement key (the zones' key); the
// tile is published again when the nowcast goes from fresh to stale to
// expired, without a new fetch.
func TestNowcastPublishAndHistoryKey(t *testing.T) {
	clock := &testClock{time.Date(2026, 12, 13, 9, 2, 0, 0, time.UTC)}
	sim := newBRSim(t, clock)
	s := nowcastService(t, sim, clock)
	ctx := context.Background()
	if err := s.savePlace(ctx, &Point{Lat: 52.09, Lon: 5.12}); err != nil {
		t.Fatal(err)
	}
	var reported string
	s.OnHours = func(location string, _ time.Time) { reported = location }
	at := clock.t.Truncate(time.Hour)
	if err := s.saveObs(ctx, "knmi:260", []Obs{{At: at, TempC: fptr(4), Origin: OriginMeasured, Source: "knmi"}}); err != nil {
		t.Fatal(err)
	}
	if reported != "knmi:260" {
		t.Fatalf("reported under %q", reported)
	}
	if obs, _ := s.Observations(ctx, "knmi:260@52.09,5.12", at.Add(-time.Hour), at); len(obs) != 1 {
		t.Fatalf("history %+v", obs)
	}

	changes := 0
	s.OnChange = func() { changes++ }
	s.runDue(ctx)
	if changes != 1 {
		t.Fatalf("%d changes after the fetch", changes)
	}
	s.publish(ctx)
	clock.add(16 * time.Minute)
	s.publish(ctx)
	clock.add(15 * time.Minute)
	s.publish(ctx)
	if changes != 3 {
		t.Fatalf("%d changes, want fresh, stale and expired", changes)
	}
}

// Off (the default of the forecast settings, see forecast.Defaults): not
// one request to Buienradar, by the schedule, a refresh or a read, and the
// view says off, never dry. The rest of the weather is not affected.
func TestNowcastOff(t *testing.T) {
	clock := &testClock{time.Date(2026, 12, 13, 9, 2, 0, 0, time.UTC)}
	sim := newBRSim(t, clock)
	s := nowcastService(t, sim, clock)
	ctx := context.Background()
	on := false
	s.RainOn = func(context.Context) bool { return on }
	for range 3 {
		s.runDue(ctx)
		s.refreshExtra(ctx)
		clock.add(nowcastEvery)
	}
	v, err := s.RainView(ctx)
	if err != nil || sim.requests.Load() != 0 {
		t.Fatalf("%d requests while off (%v)", sim.requests.Load(), err)
	}
	if v.State != StateOff || v.RainNow != nil || v.Complete || len(v.Periods) > 0 && v.Periods[0].Kind == RainKindDry {
		t.Fatalf("off: %+v", v)
	}
	// switched on by the user: fetched
	on = true
	s.runDue(ctx)
	if sim.requests.Load() != 1 {
		t.Fatalf("%d requests after switching on", sim.requests.Load())
	}
}
