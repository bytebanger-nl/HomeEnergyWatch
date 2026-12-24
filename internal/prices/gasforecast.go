package prices

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

const (
	eexURL = "https://gasandregistry.eex.com"
	eexNGP = "/Gas/NGP/TTF_NGP_15_Mins.csv"

	// kWhPerM3 converts the wholesale price per MWh to the price per m³ of
	// Dutch low-calorific gas (35.17 MJ/m³), as the suppliers bill it.
	kWhPerM3 = 9.7694

	gasRefresh = time.Hour        // a day price needs no more
	gasRetry   = 15 * time.Minute // after a failed fetch
	// gasMaxAge is a local freshness policy: EEX recalculates every quarter
	// hour, also at night and in the weekend.
	gasMaxAge = 24 * time.Hour

	// The band of an estimate holds gasBandShare of the changes the stored
	// prices of the last gasBandDays made over the same number of days.
	gasBandShare = 0.8
	gasBandDays  = 365
	gasBandMin   = 60 // fewer comparisons: no band
)

// GasRelease is one version of EEX's TTF Neutral Gas Price file: the
// volume-weighted price of the trades so far for the running gas day and the
// next two.
type GasRelease struct {
	Generated time.Time // EEX's own time of the file
	Fetched   time.Time
	Days      map[int64]float64 // start of the gas day (unix) -> EUR/m³
}

// Expires is when the release is no longer used.
func (r *GasRelease) Expires() time.Time { return r.Generated.Add(gasMaxAge) }

// Fresh reports whether the release may be used at now.
func (r *GasRelease) Fresh(now time.Time) bool { return r != nil && now.Before(r.Expires()) }

// parseNGP reads EEX's semicolon-separated file. A day without trades has
// volume 0 and price 0.000: that is unknown, not free gas, and is left out.
func parseNGP(data []byte, now time.Time) (*GasRelease, error) {
	rd := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	rd.Comma = ';'
	rows, err := rd.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("EEX: %w", err)
	}
	// the euro sign in the header is not matched: only its encoding could differ
	if len(rows) < 2 || len(rows[0]) < 5 || rows[0][0] != "Gasday" || !strings.HasPrefix(rows[0][1], "IndexValue") ||
		!strings.HasSuffix(rows[0][1], "/MWh)") || rows[0][2] != "IndexVolume (MWh)" || rows[0][3] != "Status" || !strings.HasPrefix(rows[0][4], "Timestamp") {
		return nil, errors.New("EEX: unexpected header")
	}
	r := &GasRelease{Fetched: now.UTC(), Days: map[int64]float64{}}
	seen := map[int64]bool{}
	for _, row := range rows[1:] {
		day, e1 := time.ParseInLocation("02/01/2006", row[0], Amsterdam)
		value, e2 := strconv.ParseFloat(row[1], 64)
		volume, e3 := strconv.ParseFloat(row[2], 64)
		at, e4 := ngpTime(row[4], now)
		if err := errors.Join(e1, e2, e3, e4); err != nil {
			return nil, fmt.Errorf("EEX: %w", err)
		}
		// written so that NaN is refused too
		if !(math.Abs(value) <= 1000) || !(volume >= 0) {
			return nil, errors.New("EEX: price or volume out of range")
		}
		start, _ := GasDayBounds(day)
		if seen[start.Unix()] {
			return nil, errors.New("EEX: duplicate gas day")
		}
		seen[start.Unix()] = true
		if at.After(r.Generated) {
			r.Generated = at.UTC()
		}
		if volume > 0 {
			r.Days[start.Unix()] = value * kWhPerM3 / 1000
		}
	}
	// an hour of slack for the clock
	if r.Generated.After(now.Add(time.Hour)) {
		return nil, errors.New("EEX: file from the future")
	}
	return r, nil
}

// ngpTime reads EEX's local time of the file. The hour that autumn repeats
// names two moments: it is the later one, unless that is still to come at now
// (with some minutes of slack for the clock). Versions then stay in order.
func ngpTime(s string, now time.Time) (time.Time, error) {
	const layout = "02/01/2006 15:04"
	first, err := time.ParseInLocation(layout, s, Amsterdam)
	if err != nil {
		return time.Time{}, err
	}
	// which of the two ParseInLocation gives is not guaranteed
	if t := first.Add(-time.Hour); t.Format(layout) == s {
		first = t
	}
	if t := first.Add(time.Hour); t.Format(layout) == s && !t.After(now.Add(5*time.Minute)) {
		return t, nil
	}
	return first, nil
}

// GasDay is the expected price of a gas day without a published price.
type GasDay struct {
	Start, End time.Time
	Value      float64 // EUR/m³, the market price like NL-GAS
	// Estimate: no trades known, so the last known price is carried on.
	Estimate bool
	Band     *[2]float64 // of an estimate, when the history is long enough
}

// gasOutlook gives the gas days from the running one up to limit that have
// no published price: EEX's price where there were trades, else the last
// price before that day. Prices from before the running gas day are too old
// to carry on. known holds the published gas days, oldest first.
func gasOutlook(known []store.MarketPrice, r *GasRelease, now, limit time.Time) []GasDay {
	published := make(map[int64]float64, len(known))
	for _, p := range known {
		published[p.Start.Unix()] = p.Value
	}
	start, end := GasDayBounds(now)
	if now.Before(start) { // before 06:00 the gas day of yesterday runs
		start, end = GasDayBounds(now.In(Amsterdam).AddDate(0, 0, -1))
	}
	var out []GasDay
	last, ahead := math.NaN(), 0 // the last known price and the days since
	for ; start.Before(limit); start, end = GasDayBounds(end) {
		ahead++
		if v, ok := published[start.Unix()]; ok {
			last, ahead = v, 0
			continue
		}
		if r.Fresh(now) {
			if v, ok := r.Days[start.Unix()]; ok {
				last, ahead = v, 0
				out = append(out, GasDay{Start: start, End: end, Value: v})
				continue
			}
		}
		if math.IsNaN(last) {
			continue
		}
		d := GasDay{Start: start, End: end, Value: last, Estimate: true}
		if m, ok := gasMargin(known, ahead); ok {
			d.Band = &[2]float64{last - m, last + m}
		}
		out = append(out, d)
	}
	return out
}

// gasMargin is the change over a number of days that gasBandShare of the
// published prices stayed within.
func gasMargin(known []store.MarketPrice, days int) (float64, bool) {
	var diffs []float64
	for i := days; i < len(known); i++ {
		a, b := known[i-days], known[i]
		// only pairs without a missing day between them
		if then, _ := GasDayBounds(b.Start.In(Amsterdam).AddDate(0, 0, -days)); then.Equal(a.Start) {
			diffs = append(diffs, math.Abs(b.Value-a.Value))
		}
	}
	if len(diffs) < gasBandMin {
		return 0, false
	}
	sort.Float64s(diffs)
	return diffs[int(math.Ceil(gasBandShare*float64(len(diffs))))-1], true
}

// GasForecast keeps the latest EEX release in memory. It never writes to the
// prices table: costs, rules and reports only know published prices. It has
// one writer (Run); requests read immutable snapshots.
type GasForecast struct {
	HTTP     *http.Client
	BaseURL  string // default https://gasandregistry.eex.com
	Store    *store.Store
	OnChange func()
	Log      *slog.Logger // optional
	current  atomic.Pointer[gasState]
	renew    atomic.Bool // switched on: fetch without waiting for the next time
}

type gasState struct {
	release *GasRelease
	checked time.Time
	failed  bool
}

// GasForecastInfo is what the app shows of the source of the gas forecast.
type GasForecastInfo struct {
	Generated *time.Time `json:"generated_at,omitempty"`
	Fetched   *time.Time `json:"fetched_at,omitempty"`
	Expires   *time.Time `json:"expires_at,omitempty"`
	Checked   *time.Time `json:"checked_at,omitempty"`
	Failed    bool       `json:"failed"`
	Stale     bool       `json:"stale"`
}

func (g *GasForecast) state() gasState {
	if p := g.current.Load(); p != nil {
		return *p
	}
	return gasState{}
}

// Info describes the source at now.
func (g *GasForecast) Info(now time.Time) *GasForecastInfo { return g.state().info(now) }

func (st gasState) info(now time.Time) *GasForecastInfo {
	f := &GasForecastInfo{Failed: st.failed}
	if !st.checked.IsZero() {
		f.Checked = &st.checked
	}
	if r := st.release; r != nil {
		expires := r.Expires()
		f.Generated, f.Fetched, f.Expires, f.Stale = &r.Generated, &r.Fetched, &expires, !r.Fresh(now)
	}
	return f
}

// Outlook gives the expected gas days up to limit (see gasOutlook) and the
// source they came from, both of the same release: a fetch that finishes
// meanwhile shows in the next answer.
func (g *GasForecast) Outlook(ctx context.Context, now, limit time.Time) (*GasForecastInfo, []GasDay, error) {
	st := g.state()
	known, err := g.Store.Prices(ctx, GasMarket, now.AddDate(0, 0, -gasBandDays), limit)
	if err != nil {
		return nil, nil, err
	}
	return st.info(now), gasOutlook(known, st.release, now, limit), nil
}

func (g *GasForecast) fetch(ctx context.Context) (*GasRelease, error) {
	base := g.BaseURL
	if base == "" {
		base = eexURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+eexNGP, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HomeEnergyWatch/1.0")
	client := g.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("EEX: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	return parseNGP(data, time.Now())
}

// check fetches once. A failed, older or already expired file leaves the
// release as it was.
func (g *GasForecast) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	st := g.state()
	r, err := g.fetch(ctx)
	switch {
	case err != nil:
	case !r.Fresh(time.Now()):
		err = errors.New("EEX: stale file")
	case st.release != nil && r.Generated.Before(st.release.Generated):
		err = errors.New("EEX: older file")
	default:
		st.release = r
	}
	st.checked, st.failed = time.Now().UTC(), err != nil
	g.current.Store(&st)
	if g.OnChange != nil {
		g.OnChange()
	}
	return err
}

// Run fetches while the forecast is switched on; switching it on takes
// effect within a minute.
func (g *GasForecast) Run(ctx context.Context) {
	var next time.Time
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		next = g.step(ctx, time.Now(), next)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// step fetches when the forecast is on and it is time (next) or it was just
// switched on, and gives the next time.
func (g *GasForecast) step(ctx context.Context, now, next time.Time) time.Time {
	if !g.Enabled(ctx) || (!g.renew.Swap(false) && now.Before(next)) {
		return next
	}
	if err := g.check(ctx); err != nil {
		if g.Log != nil && ctx.Err() == nil {
			g.Log.Warn("gas forecast not fetched", "err", err)
		}
		return now.Add(gasRetry)
	}
	return now.Add(gasRefresh)
}
