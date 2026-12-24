package prices

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

const ngpHeader = "Gasday;IndexValue (€/MWh);IndexVolume (MWh);Status;Timestamp Let\n"

// The file as EEX publishes it: the last day has no trades yet.
const ngpFile = ngpHeader +
	"23/12/2026;69.160;3992776;Final NGP;24/12/2026 07:00\n" +
	"24/12/2026;66.377;3304960;Temporary NGP;24/12/2026 07:00\n" +
	"25/12/2026;66.884;732624;Temporary NGP;24/12/2026 07:00\n" +
	"26/12/2026;0.000;0;Temporary NGP;24/12/2026 07:00\n"

func gasStart(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 6, 0, 0, 0, Amsterdam)
}

func TestParseNGP(t *testing.T) {
	now := time.Date(2026, 12, 24, 7, 9, 0, 0, Amsterdam)
	for _, bom := range []string{"", "\xef\xbb\xbf"} {
		r, err := parseNGP([]byte(bom+ngpFile), now)
		if err != nil {
			t.Fatal(err)
		}
		if !r.Generated.Equal(time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)) || len(r.Days) != 3 {
			t.Fatalf("%+v", r)
		}
		if v := r.Days[gasStart(2026, 12, 25).Unix()]; math.Abs(v-0.6534) > 0.0001 {
			t.Fatalf("EUR/m³ %v", v)
		}
		if _, ok := r.Days[gasStart(2026, 12, 26).Unix()]; ok {
			t.Fatal("a day without trades became free gas")
		}
	}
	row := "25/12/2026;66.884;732624;Temporary NGP;24/12/2026 07:00\n"
	for name, body := range map[string]string{
		"empty": "", "header only": ngpHeader, "html": "<html>\n<body>\n",
		"unit":      strings.Replace(ngpFile, "€/MWh", "€/GJ", 1),
		"price":     ngpHeader + strings.Replace(row, "66.884", "n.a.", 1),
		"NaN":       ngpHeader + strings.Replace(row, "66.884", "NaN", 1),
		"range":     ngpHeader + strings.Replace(row, "66.884", "66884", 1),
		"volume":    ngpHeader + strings.Replace(row, "732624", "-1", 1),
		"date":      ngpHeader + strings.Replace(row, "25/12/2026", "2026-12-25", 1),
		"duplicate": ngpHeader + row + row,
		"columns":   ngpHeader + "25/12/2026;66.884\n",
		"future":    ngpHeader + strings.Replace(row, "24/12/2026", "26/12/2026", 1),
	} {
		if r, err := parseNGP([]byte(body), now); err == nil {
			t.Errorf("%s: accepted %+v", name, r)
		}
	}
}

func gasPrices(from time.Time, values ...float64) []store.MarketPrice {
	var out []store.MarketPrice
	for i, v := range values {
		s, e := GasDayBounds(from.AddDate(0, 0, i))
		out = append(out, store.MarketPrice{Start: s, Duration: e.Sub(s), Value: v})
	}
	return out
}

func TestGasOutlook(t *testing.T) {
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, Amsterdam)
	limit := time.Date(2027, 1, 1, 0, 0, 0, 0, Amsterdam)
	r, err := parseNGP([]byte(ngpFile), now)
	if err != nil {
		t.Fatal(err)
	}
	known := gasPrices(gasStart(2026, 12, 23), .67, .64)
	days := gasOutlook(known, r, now, limit)
	if len(days) != 7 || days[0].Estimate || !days[0].Start.Equal(gasStart(2026, 12, 25)) {
		t.Fatalf("%+v", days)
	}
	for i, d := range days[1:] {
		if !d.Estimate || d.Value != days[0].Value || !d.Start.Equal(days[i].End) || d.Band != nil {
			t.Fatalf("%d: %+v", i, d)
		}
	}
	// a published price wins and becomes what is carried on
	days = gasOutlook(gasPrices(gasStart(2026, 12, 23), .67, .64, .7), r, now, limit)
	if len(days) != 6 || !days[0].Estimate || days[0].Value != .7 {
		t.Fatalf("published: %+v", days)
	}
	// without EEX, and with an expired file, the published price is carried on
	old := *r
	old.Generated = now.Add(-gasMaxAge)
	for _, rel := range []*GasRelease{nil, &old} {
		days = gasOutlook(known, rel, now, limit)
		if len(days) != 7 || !days[0].Estimate || days[0].Value != .64 {
			t.Fatalf("without EEX: %+v", days)
		}
	}
	// no price for the running gas day: nothing to carry on
	if days = gasOutlook(gasPrices(gasStart(2026, 12, 23), .67), nil, now, limit); len(days) != 0 {
		t.Fatalf("carried on an old price: %+v", days)
	}
	// before 06:00 the gas day of the day before still runs
	early := time.Date(2026, 12, 25, 5, 59, 0, 0, Amsterdam)
	if days = gasOutlook(known, nil, early, limit); len(days) != 7 || !days[0].Start.Equal(gasStart(2026, 12, 25)) {
		t.Fatalf("early: %+v", days)
	}
}

// Gas days of 23 and 25 hours join up, and still find their price.
func TestGasOutlookDST(t *testing.T) {
	for _, c := range []struct {
		day   time.Time
		hours float64
	}{{gasStart(2026, 3, 28), 23}, {gasStart(2026, 10, 24), 25}} {
		known := gasPrices(c.day.AddDate(0, 0, -1), .5)
		r := &GasRelease{Generated: c.day.Add(-time.Hour), Days: map[int64]float64{c.day.Unix(): .6}}
		days := gasOutlook(known, r, c.day.Add(-time.Hour), c.day.AddDate(0, 0, 3))
		if len(days) != 3 || days[0].Estimate || days[0].Value != .6 || days[0].End.Sub(days[0].Start).Hours() != c.hours {
			t.Fatalf("%+v", days)
		}
		for i := 1; i < len(days); i++ {
			if !days[i].Start.Equal(days[i-1].End) || days[i].Start.In(Amsterdam).Hour() != 6 {
				t.Fatalf("gap: %+v", days)
			}
		}
	}
}

// The band widens with the horizon, needs enough history and skips pairs
// around a missing day.
func TestGasMargin(t *testing.T) {
	var v []float64
	for i := range 100 {
		v = append(v, float64(i)/100) // every day a cent more
	}
	known := gasPrices(gasStart(2026, 1, 1), v...)
	for _, days := range []int{1, 7} {
		if m, ok := gasMargin(known, days); !ok || math.Abs(m-float64(days)/100) > 1e-9 {
			t.Fatalf("%d days: %v %v", days, m, ok)
		}
	}
	if _, ok := gasMargin(known[:gasBandMin], 1); ok {
		t.Fatal("band from too little history")
	}
	gap := append(append([]store.MarketPrice(nil), known[:50]...), known[60:]...)
	if m, _ := gasMargin(gap, 1); math.Abs(m-.01) > 1e-9 {
		t.Fatalf("across the gap: %v", m)
	}
	now := known[99].Start.Add(time.Hour)
	out := gasOutlook(known, nil, now, now.AddDate(0, 0, 3))
	if len(out) == 0 || out[0].Band == nil || out[1].Band[1] <= out[0].Band[1] {
		t.Fatalf("%+v", out)
	}
}

// A failed, stale or older file keeps the release that is in use and shows
// as failed; the next good file recovers. Nothing reaches the prices table.
func TestGasForecastFetch(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().In(Amsterdam)
	file := func(at time.Time, price string) string {
		return ngpHeader + now.AddDate(0, 0, 1).Format("02/01/2006") + ";" + price + ";1000;Temporary NGP;" + at.Format("02/01/2006 15:04") + "\n"
	}
	body, code := file(now.Add(-time.Hour), "50"), 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != eexNGP {
			t.Errorf("path %s", r.URL.Path)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	changes := 0
	g := &GasForecast{Store: st, BaseURL: srv.URL, OnChange: func() { changes++ }}
	if i := g.Info(now); i.Checked != nil || i.Generated != nil || i.Failed || i.Stale {
		t.Fatalf("before the first fetch: %+v", i)
	}
	if err := g.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := g.state().release
	for name, bad := range map[string]struct {
		body string
		code int
	}{
		"http":  {body, 503},
		"html":  {"<html>", 200},
		"large": {body + strings.Repeat("x", 1<<20), 200},
		"stale": {file(now.Add(-25*time.Hour), "60"), 200},
		"older": {file(now.Add(-61*time.Minute), "60"), 200}, // a minute is enough
	} {
		body, code = bad.body, bad.code
		if err := g.check(t.Context()); err == nil || g.state().release != first || !g.Info(now).Failed {
			t.Errorf("%s: %v %+v", name, err, g.Info(now))
		}
	}
	body, code = file(now, "60"), 200
	if err := g.check(t.Context()); err != nil || g.state().release == first || g.Info(now).Failed || changes != 7 {
		t.Fatal("no recovery", err, changes)
	}
	if !g.Info(now.Add(25 * time.Hour)).Stale {
		t.Fatal("never stale")
	}
	_, days, err := g.Outlook(t.Context(), now, now.AddDate(0, 0, 3))
	if err != nil || len(days) == 0 || days[0].Estimate {
		t.Fatalf("%+v %v", days, err)
	}
	if rows, _ := st.Prices(t.Context(), GasMarket, now.AddDate(0, 0, -5), now.AddDate(0, 0, 9)); len(rows) != 0 {
		t.Fatalf("forecast stored as a price: %+v", rows)
	}
}

// publishCtx publishes a new release as soon as the database looks at the
// context: in the middle of Outlook.
type publishCtx struct {
	context.Context
	publish func()
}

func (c publishCtx) Done() <-chan struct{} { c.publish(); return c.Context.Done() }

// The days and the source of one answer belong to the same release, also when
// a fetch finishes in between.
func TestGasOutlookOneRelease(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, Amsterdam)
	limit := now.AddDate(0, 0, 3)
	release := func(at time.Time, v float64) *gasState {
		return &gasState{checked: at, release: &GasRelease{Generated: at, Fetched: at, Days: map[int64]float64{gasStart(2026, 12, 25).Unix(): v}}}
	}
	older, newer := release(now.Add(-time.Hour), .5), release(now, .6)
	g := &GasForecast{Store: st}
	g.current.Store(older)
	var published atomic.Bool // the database asks from its own goroutine too
	ctx := publishCtx{t.Context(), func() { published.Store(true); g.current.Store(newer) }}
	info, days, err := g.Outlook(ctx, now, limit)
	if err != nil || !published.Load() {
		t.Fatal("nothing published in between", err)
	}
	if !info.Generated.Equal(older.release.Generated) || len(days) == 0 || days[0].Value != .5 {
		t.Fatalf("mixed: %v %+v", info.Generated, days)
	}
	info, days, err = g.Outlook(t.Context(), now, limit)
	if err != nil || !info.Generated.Equal(now) || days[0].Value != .6 {
		t.Fatalf("next answer: %v %+v %v", info.Generated, days, err)
	}
	// the very first release: estimates stay without a source
	g.current.Store(nil)
	if info, _, err = g.Outlook(ctx, now, limit); err != nil || info.Generated != nil {
		t.Fatalf("first release: %+v %v", info, err)
	}
}

// Files of the hour that autumn repeats stay in the order they came.
func TestNGPTimeRepeatedHour(t *testing.T) {
	first := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC) // 02:00 summer time
	var last time.Time
	for i := -4; i < 12; i++ { // 01:00 summer time up to 03:45 winter time, a file every quarter
		at := first.Add(time.Duration(i) * 15 * time.Minute)
		got, err := ngpTime(at.In(Amsterdam).Format("02/01/2006 15:04"), at.Add(9*time.Minute))
		if err != nil || !got.Equal(at) || !got.After(last) {
			t.Fatalf("%v read as %v (%v)", at, got.UTC(), err)
		}
		last = got
	}
	// the last file of the first pass, read just after the clock went back
	if got, _ := ngpTime("25/10/2026 02:45", first.Add(65*time.Minute)); !got.Equal(first.Add(45 * time.Minute)) {
		t.Fatalf("read as %v", got.UTC())
	}
	// spring and an ordinary day have one reading
	for _, at := range []time.Time{time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)} {
		if got, _ := ngpTime(at.In(Amsterdam).Format("02/01/2006 15:04"), at.Add(2*time.Hour)); !got.Equal(at) {
			t.Fatalf("%v read as %v", at, got.UTC())
		}
	}
}

// Switching on fetches at the next step, whatever was planned before; while
// off nothing is fetched.
func TestGasForecastSwitchOn(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	calls, code := 0, 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		now := time.Now().In(Amsterdam)
		w.WriteHeader(code)
		_, _ = io.WriteString(w, ngpHeader+now.Format("02/01/2006")+";50;1000;Temporary NGP;"+now.Format("02/01/2006 15:04")+"\n")
	}))
	defer srv.Close()
	g := &GasForecast{Store: st, BaseURL: srv.URL}
	set := func(on bool) {
		t.Helper()
		if err := g.SaveSetting(t.Context(), ForecastSetting{Enabled: on}); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, Amsterdam)
	var next time.Time
	step := func(minute, wantCalls int, wantNext time.Duration) {
		t.Helper()
		now := t0.Add(time.Duration(minute) * time.Minute)
		next = g.step(t.Context(), now, next)
		if calls != wantCalls || (wantNext > 0 && !next.Equal(now.Add(wantNext))) {
			t.Fatalf("minute %d: %d calls, next %v", minute, calls, next)
		}
	}
	step(0, 0, 0) // off
	set(true)
	step(1, 1, gasRefresh)
	step(2, 1, 0)
	set(true) // was on already
	step(3, 1, 0)
	set(false)
	step(4, 1, 0)
	code = 503
	set(true)
	step(5, 2, gasRetry)
	step(6, 2, 0)
	set(false) // off and on within one step
	set(true)
	step(7, 3, gasRetry)
	code = 200
	step(22, 4, gasRefresh) // recovers on its own
	_ = st.SaveSetting(t.Context(), gasForecastKey, "{kapot")
	step(23, 4, 0)
	set(true) // repaired
	step(24, 5, gasRefresh)
}

func TestGasForecastSetting(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	g := &GasForecast{Store: st}
	if g.Enabled(t.Context()) {
		t.Fatal("on by default")
	}
	if err := g.SaveSetting(t.Context(), ForecastSetting{Enabled: true}); err != nil || !g.Enabled(t.Context()) {
		t.Fatal(err)
	}
	if set, err := LoadRuneFlowSetting(t.Context(), st); err != nil || set.Enabled {
		t.Fatal("RuneFlow switched along", err)
	}
	_ = st.SaveSetting(t.Context(), gasForecastKey, "{kapot")
	if _, err := g.Setting(t.Context()); err == nil || g.Enabled(t.Context()) {
		t.Fatal("unreadable setting")
	}
}

// The real file, only when asked for: HEW_TEST_EEX=1.
func TestGasForecastLive(t *testing.T) {
	if os.Getenv("HEW_TEST_EEX") == "" {
		t.Skip("HEW_TEST_EEX not set")
	}
	r, err := (&GasForecast{}).fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !r.Fresh(time.Now()) || len(r.Days) == 0 {
		t.Fatalf("%+v", r)
	}
	for day, v := range r.Days {
		t.Logf("%s %.4f EUR/m³ (EEX %s)", time.Unix(day, 0).In(Amsterdam).Format(time.DateOnly), v, r.Generated)
	}
}
