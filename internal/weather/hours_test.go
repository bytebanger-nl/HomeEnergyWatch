package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The KNMI script's hours (recorded answer, cut): T in 0.1 °C, Q in J/cm²,
// FH in 0.1 m/s; hour 24 ends at 00:00 UT of the next day; the request asks
// the hours ending in (from, to].
func TestKNMIHours(t *testing.T) {
	var form string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		form = r.Form.Encode()
		if r.Method != http.MethodPost || r.URL.Path != "/klimatologie/uurgegevens" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `[{"station_code":260,"date":"2026-12-10T00:00:00.000Z","hour":1,"T":75,"Q":0,"FH":20,"U":99},
			{"station_code":260,"date":"2026-12-10T00:00:00.000Z","hour":12,"T":86,"Q":36,"FH":30,"U":null},
			{"station_code":260,"date":"2026-12-10T00:00:00.000Z","hour":24,"T":-12,"Q":0,"FH":null,"U":94},
			{"station_code":260,"date":"2026-12-11T00:00:00.000Z","hour":1,"T":null,"Q":null,"FH":null,"U":null}]`)
	}))
	defer srv.Close()
	from := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	obs, err := (&KNMI{BaseURL: srv.URL}).Hours(context.Background(), 260, from, from.Add(25*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(form, "start=2026121001") || !strings.Contains(form, "end=2026121101") || !strings.Contains(form, "vars=T%3AQ%3AFH%3AU") || !strings.Contains(form, "stns=260") {
		t.Fatalf("form %s", form)
	}
	if len(obs) != 3 {
		t.Fatalf("%d hours: %+v", len(obs), obs)
	}
	if o := obs[1]; !o.At.Equal(from.Add(12*time.Hour)) || *o.TempC != 8.6 || *o.RadWM2 != 100 || *o.WindMS != 3 || o.RH != nil || o.Origin != OriginMeasured || o.Source != SourceKNMIScript {
		t.Fatalf("hour 12: %+v", o)
	}
	if o := obs[2]; !o.At.Equal(from.Add(24*time.Hour)) || *o.TempC != -1.2 || o.WindMS != nil {
		t.Fatalf("hour 24: %+v", o)
	}
}

// kdpHourly is a KNMI Data Platform answer (CoverageJSON point series as in
// the EDR API's documentation; values made up): the timestamp ends the hour.
const kdpHourlyBody = `{"type":"Coverage","domain":{"type":"Domain","domainType":"PointSeries",
	"axes":{"x":{"values":[5.18]},"y":{"values":[52.1]},"t":{"values":["2026-12-10T01:00:00Z","2026-12-10T02:00:00Z","2026-12-10T03:00:00Z"]}}},
	"parameters":{"T":{"type":"Parameter","unit":{"symbol":{"value":"°C","type":"http://www.opengis.net/def/uom/UCUM/"}}},
		"Q":{"type":"Parameter","unit":{"symbol":{"value":"J/cm2"}}},"FH":{"type":"Parameter","unit":{"symbol":{"value":"m/s"}}},"U":{"type":"Parameter","unit":{"symbol":{"value":"%"}}}},
	"ranges":{"T":{"type":"NdArray","axisNames":["t","y","x"],"shape":[3,1,1],"values":[7.5,null,8.7]},
		"Q":{"type":"NdArray","values":[0,0,18]},"FH":{"type":"NdArray","values":[2.0,3.0,3.0]},"U":{"type":"NdArray","values":[99,96,null]}}}`

func TestKDPHours(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, kdpHourlyBody)
	}))
	defer srv.Close()
	from := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	k := &KDP{BaseURL: srv.URL, Key: func(context.Context) string { return "geheime-sleutel" }}
	obs, err := k.Hours(context.Background(), 260, from, from.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/edr/v1/collections/hourly-in-situ-meteorological-observations-validated/locations/0-20000-0-06260" ||
		got.URL.Query().Get("datetime") != "2026-12-10T01:00:00Z/2026-12-10T03:00:00Z" || got.URL.Query().Get("parameter-name") != "T,Q,FH,U" ||
		got.Header.Get("Authorization") != "geheime-sleutel" || strings.Contains(got.URL.String(), "geheime") {
		t.Fatalf("request %s %v", got.URL, got.Header)
	}
	if len(obs) != 3 || *obs[0].TempC != 7.5 || obs[1].TempC != nil || *obs[2].RadWM2 != 50 || obs[2].RH != nil || obs[2].Source != SourceKDP {
		t.Fatalf("%+v", obs)
	}
	// no key: no request at all
	got = nil
	if _, err := (&KDP{BaseURL: srv.URL}).Hours(context.Background(), 260, from, from.Add(time.Hour)); !errors.Is(err, ErrNoKey) || got != nil {
		t.Fatalf("without key: %v %v", err, got)
	}
}

// knmiSim answers like the platform and the script, each switchable.
type knmiSim struct {
	srv                   *httptest.Server
	kdpStatus, scriptCode atomic.Int64
	kdpCalls, scriptCalls atomic.Int64
	keySeen               atomic.Value
	emptyBefore           atomic.Int64 // the platform has no hours before this (unix)
}

func newKNMISim(t *testing.T) *knmiSim {
	k := &knmiSim{}
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/edr/") {
			k.kdpCalls.Add(1)
			k.keySeen.Store(r.Header.Get("Authorization"))
			if st := k.kdpStatus.Load(); st != 0 {
				w.WriteHeader(int(st))
				return
			}
			span := strings.Split(r.URL.Query().Get("datetime"), "/")
			from, _ := time.Parse(time.RFC3339, span[0])
			to, _ := time.Parse(time.RFC3339, span[1])
			var ts, vs []string
			for t := from; !t.After(to); t = t.Add(time.Hour) {
				if t.Unix() < k.emptyBefore.Load() {
					continue
				}
				ts = append(ts, `"`+t.Format(time.RFC3339)+`"`)
				vs = append(vs, "5.5")
			}
			fmt.Fprintf(w, `{"type":"Coverage","domain":{"axes":{"t":{"values":[%s]}}},"ranges":{"T":{"values":[%s]}}}`, strings.Join(ts, ","), strings.Join(vs, ","))
			return
		}
		k.scriptCalls.Add(1)
		if c := k.scriptCode.Load(); c != 0 {
			w.WriteHeader(int(c))
			return
		}
		r.ParseForm()
		start, _ := time.Parse("2006010215", r.Form.Get("start"))
		end, _ := time.Parse("2006010215", r.Form.Get("end"))
		var rows []string
		for t := start; !t.After(end); t = t.Add(time.Hour) {
			day := t.Add(-time.Hour).Truncate(24 * time.Hour)
			rows = append(rows, fmt.Sprintf(`{"station_code":%s,"date":"%sT00:00:00.000Z","hour":%d,"T":45}`, r.Form.Get("stns"), day.Format(time.DateOnly), int(t.Sub(day).Hours())))
		}
		io.WriteString(w, "["+strings.Join(rows, ",")+"]")
	}))
	t.Cleanup(k.srv.Close)
	return k
}

// The order of §5.3a: the platform with a key; on its failure the script,
// with the key's problem visible; without a key the script, and once the
// script refuses, needs_key.
func TestMeasuredOrder(t *testing.T) {
	ks := newKNMISim(t)
	key := ""
	m := &Measured{KDP: &KDP{BaseURL: ks.srv.URL, Key: func(context.Context) string { return key }}, Script: &KNMI{BaseURL: ks.srv.URL}}
	ctx := context.Background()
	from := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	obs, err := m.Hours(ctx, 260, from, from.Add(2*time.Hour))
	if err != nil || len(obs) != 2 || obs[0].Source != SourceKNMIScript || ks.kdpCalls.Load() != 0 || *obs[0].TempC != 4.5 {
		t.Fatalf("without key: %+v %v", obs, err)
	}
	key = "k"
	obs, err = m.Hours(ctx, 260, from, from.Add(2*time.Hour))
	if err != nil || len(obs) != 2 || obs[0].Source != SourceKDP || m.KeyError() != "" {
		t.Fatalf("with key: %+v %v", obs, err)
	}
	ks.kdpStatus.Store(401)
	obs, err = m.Hours(ctx, 260, from, from.Add(2*time.Hour))
	if err != nil || obs[0].Source != SourceKNMIScript || m.KeyError() != "sleutel geweigerd (HTTP 401)" {
		t.Fatalf("key refused: %+v %v %q", obs, err, m.KeyError())
	}
	if strings.Contains(fmt.Sprint(err, m.KeyError()), "k\"") {
		t.Fatal("key in error")
	}
	key = ""
	ks.scriptCode.Store(404)
	if _, err = m.Hours(ctx, 260, from, from.Add(2*time.Hour)); !errors.Is(err, ErrNoKey) {
		t.Fatalf("script gone without key: %v", err)
	}
	ks.scriptCode.Store(503)
	if _, err = m.Hours(ctx, 260, from, from.Add(2*time.Hour)); err == nil || errors.Is(err, ErrNoKey) {
		t.Fatalf("script down for a while: %v", err)
	}
}

// hoursService is a weather service with only the measured hours.
func hoursService(t *testing.T, ks *knmiSim, clock *testClock, key *string) *Service {
	st := openStore(t)
	b := &Budget{Name: "knmi-hours", Cap: HoursCap, Store: st, Loc: time.UTC, Now: clock.now}
	return &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now,
		Hours: &Measured{KDP: &KDP{BaseURL: ks.srv.URL, Key: func(context.Context) string { return *key }, HTTP: b.Client()},
			Script: &KNMI{BaseURL: ks.srv.URL, HTTP: b.Client()}}, HoursBudget: b,
		HoursOn: func(context.Context) bool { return true }}
}

// The first run fetches the last 10 days and a chunk of history before
// them; the next run that day only from the last stored hour; corrections
// and new hours are reported once; the history stops at 400 days and the
// daily cap holds.
func TestServiceHours(t *testing.T) {
	ks := newKNMISim(t)
	t0 := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	clock := &testClock{t0}
	key := "k"
	s := hoursService(t, ks, clock, &key)
	var changed []time.Time
	s.OnHours = func(location string, from time.Time) { changed = append(changed, from) }
	ctx := context.Background()
	s.runDue(ctx)
	if n := ks.kdpCalls.Load(); n != 2 {
		t.Fatalf("%d requests (10 days and one chunk)", n)
	}
	loc := s.Location(ctx)
	first, last, _ := s.Store.MeasuredWeatherSpan(ctx, loc.Key)
	to := t0.Truncate(time.Hour)
	if !last.Equal(to) || !first.Equal(to.Add(-hoursLookback-hoursChunk+2*time.Hour)) {
		t.Fatalf("span %v - %v", first, last)
	}
	if len(changed) != 2 || !changed[0].Equal(to.Add(-hoursLookback+time.Hour)) {
		t.Fatalf("changed %v", changed)
	}
	st, _ := s.HoursStatus(ctx)
	if st.State != "ok" || st.Source != SourceKDP || !st.Last.Equal(to) || st.Requests != 2 || st.Cap != HoursCap {
		t.Fatalf("status %+v", st)
	}
	// 6 hours later: from the last stored hour, nothing changed
	changed = nil
	clock.add(6 * time.Hour)
	s.runDue(ctx)
	if n := ks.kdpCalls.Load(); n != 4 {
		t.Fatalf("%d requests", n)
	}
	if len(changed) != 2 || !changed[0].Equal(to.Add(time.Hour)) {
		t.Fatalf("changed after 6 h %v", changed)
	}
	// the cap: 8 a day, a backfill only while 3 are left
	for i := 0; i < 10; i++ {
		clock.add(6 * time.Hour)
		if clock.t.Day() != 12 {
			break
		}
		s.runDue(ctx)
	}
	if used, _ := s.HoursBudget.Used(ctx); used > HoursCap {
		t.Fatalf("%d requests", used)
	}
	// never further back than 400 days before the first run
	for d := 0; d < 10; d++ {
		clock.add(24 * time.Hour)
		for i := 0; i < 4; i++ {
			clock.add(6 * time.Hour)
			s.runDue(ctx)
		}
	}
	first, _, _ = s.Store.MeasuredWeatherSpan(ctx, loc.Key)
	if first.Before(to.Add(-hoursBackfill)) || first.After(to.Add(-300*24*time.Hour)) {
		t.Fatalf("history from %v", first)
	}
}

// Without a key and with the script gone the hours need a key; a refused
// key is visible while the script serves.
func TestHoursNeedsKey(t *testing.T) {
	ks := newKNMISim(t)
	clock := &testClock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	key := ""
	s := hoursService(t, ks, clock, &key)
	ctx := context.Background()
	ks.scriptCode.Store(410)
	s.runDue(ctx)
	if st, _ := s.HoursStatus(ctx); st.State != "needs_key" || st.Error != "KNMI-sleutel nodig" {
		t.Fatalf("status %+v", st)
	}
	ks.scriptCode.Store(0)
	ks.kdpStatus.Store(403)
	key = "fout"
	clock.add(time.Hour)
	s.runDue(ctx)
	st, _ := s.HoursStatus(ctx)
	if st.State != "ok" || st.KeyError != "sleutel geweigerd (HTTP 403)" || st.Source != SourceKNMIScript {
		t.Fatalf("status %+v", st)
	}
	s.HoursOn = func(context.Context) bool { return false }
	if st, _ := s.HoursStatus(ctx); st.State != StateOff {
		t.Fatalf("off: %+v", st)
	}
}

// A model value fills an hour without a measurement and never replaces one;
// a measurement replaces a model value; a late correction is reported.
func TestHourPrecedence(t *testing.T) {
	st := openStore(t)
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC}
	var changed []time.Time
	s.OnHours = func(_ string, from time.Time) { changed = append(changed, from) }
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 5, 0, 0, 0, time.UTC)
	f := &Forecast{Location: "knmi:260", Source: SourceOpenMeteo, FetchedAt: at.Add(10 * time.Minute),
		Hours: []Hour{{ValidAt: at.Add(-2 * time.Hour), TempC: fptr(1)}, {ValidAt: at.Add(-time.Hour), TempC: fptr(2)}, {ValidAt: at, TempC: fptr(3)}, {ValidAt: at.Add(time.Hour), TempC: fptr(4)}}}
	if err := s.afterForecast(ctx, f); err != nil {
		t.Fatal(err)
	}
	obs, _ := s.Observations(ctx, "knmi:260", at.Add(-3*time.Hour), at.Add(2*time.Hour))
	if len(obs) != 2 || obs[0].Origin != OriginModel || *obs[1].TempC != 3 || len(changed) != 0 {
		t.Fatalf("model hours %+v %v", obs, changed)
	}
	measure := func(v float64) {
		if err := s.saveObs(ctx, "knmi:260", []Obs{{At: at, TempC: fptr(v), Origin: OriginMeasured, Source: SourceKDP}}); err != nil {
			t.Fatal(err)
		}
	}
	measure(2.5)
	measure(2.5)
	if err := s.afterForecast(ctx, f); err != nil {
		t.Fatal(err)
	}
	measure(2.7) // corrected
	obs, _ = s.Observations(ctx, "knmi:260", at.Add(-time.Hour), at)
	if len(obs) != 1 || obs[0].Origin != OriginMeasured || *obs[0].TempC != 2.7 || len(changed) != 2 {
		t.Fatalf("after measuring %+v %v", obs, changed)
	}
}

// The as-of reader refuses later data, and a forecast as of a moment is the
// same whether or not later revisions and observations are stored.
func TestReaderAsOf(t *testing.T) {
	st := openStore(t)
	clock := &testClock{time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)}
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: clock.now}
	ctx := context.Background()
	save := func(temp float64) {
		var hours []Hour
		for i := 0; i < 48; i++ {
			hours = append(hours, Hour{ValidAt: clock.t.Truncate(time.Hour).Add(time.Duration(i) * time.Hour), TempC: fptr(temp + float64(i)/10)})
		}
		if _, err := s.saveForecast(ctx, &Forecast{Location: "knmi:260", Source: SourceOpenMeteo, IssuedAt: clock.t, FetchedAt: clock.t, Hours: hours}); err != nil {
			t.Fatal(err)
		}
	}
	save(5)
	asOf := clock.t.Add(30 * time.Minute)
	r := AsOf(s, asOf)
	before, err := r.ForecastAsOf(ctx, "knmi:260", time.Time{})
	if err != nil || before == nil {
		t.Fatal(err)
	}
	clock.add(time.Hour)
	save(9)
	s.saveObs(ctx, "knmi:260", []Obs{{At: asOf.Add(time.Hour), TempC: fptr(1), Origin: OriginMeasured, Source: SourceKDP}})
	after, err := r.ForecastAsOf(ctx, "knmi:260", asOf)
	if err != nil || asJSON(t, after) != asJSON(t, before) {
		t.Fatalf("not the same:\n%s\n%s", asJSON(t, before), asJSON(t, after))
	}
	if _, err := r.ForecastAsOf(ctx, "knmi:260", asOf.Add(time.Second)); !errors.Is(err, ErrAfterAsOf) {
		t.Fatalf("later forecast: %v", err)
	}
	if _, err := r.Observations(ctx, "knmi:260", asOf.Add(-time.Hour), asOf.Add(time.Hour)); !errors.Is(err, ErrAfterAsOf) {
		t.Fatalf("later observations: %v", err)
	}
	if obs, err := r.Observations(ctx, "knmi:260", asOf.Add(-time.Hour), asOf); err != nil || len(obs) != 0 {
		t.Fatalf("observations up to as-of: %v %v", obs, err)
	}
	if _, err := r.ForecastErrors(ctx, "knmi:260", asOf.Add(time.Hour), 24*time.Hour); !errors.Is(err, ErrAfterAsOf) {
		t.Fatalf("later errors: %v", err)
	}
}

func asJSON(t *testing.T, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The forecast error is measured per lead time from stored revisions
// against measured hours only.
func TestForecastErrors(t *testing.T) {
	st := openStore(t)
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// the measurements are stored at as-of: a pair needs both known then
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), Loc: time.UTC, Now: func() time.Time { return t0.Add(30 * time.Hour) }}
	ctx := context.Background()
	var hours []Hour
	for i := 0; i < 48; i++ {
		hours = append(hours, Hour{ValidAt: t0.Add(time.Duration(i) * time.Hour), TempC: fptr(10 + float64(i/24))}) // day 2 one degree off
	}
	if _, err := s.saveForecast(ctx, &Forecast{Location: "knmi:260", Source: SourceOpenMeteo, IssuedAt: t0, FetchedAt: t0, Hours: hours}); err != nil {
		t.Fatal(err)
	}
	var obs []Obs
	for i := 0; i < 48; i++ {
		obs = append(obs, Obs{At: t0.Add(time.Duration(i) * time.Hour), TempC: fptr(10), Origin: OriginMeasured, Source: SourceKDP})
	}
	obs = append(obs, Obs{At: t0.Add(50 * time.Hour), TempC: fptr(0), Origin: OriginModel, Source: SourceOpenMeteo})
	s.saveObs(ctx, "knmi:260", obs)
	e, err := s.ForecastErrors(ctx, "knmi:260", t0.Add(30*time.Hour), 7*24*time.Hour)
	if err != nil || len(e) != 4 {
		t.Fatal(e, err)
	}
	if e[0].N != 6 || e[0].MAE != 0 || e[2].N != 12 || e[3].N != 7 || e[3].MAE != 1 || e[3].Bias != 1 || e[3].P90 != 1 {
		t.Fatalf("%+v", e)
	}
}
