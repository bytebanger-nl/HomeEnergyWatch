package prices

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

const tariffURL = "https://runeflow.eu/NL/wholesale/tariff."
const refresh = 15 * time.Minute

// Full export jobs at 08:05, 14:30 and 20:05 Amsterdam time.
// Allow the 13-hour autumn night plus three hours for publication delays.
// This is a local freshness policy, not a provider SLA.
const maxAge = 16 * time.Hour

// ForecastDays counts future Amsterdam calendar days, excluding today.
const ForecastDays = 7

type ForecastHour struct {
	Start time.Time
	Value float64     // wholesale EUR/kWh
	Band  *[2]float64 `json:",omitempty"`
}

type Release struct {
	// Non-nil only for captures recording which hours were already known.
	// Legacy payloads remain readable but cannot prove eligibility.
	Confirmed []int64        `json:"confirmed"`
	Generated time.Time      `json:"generated_at"`
	Fetched   time.Time      `json:"fetched_at"`
	Model     string         `json:"model_version"`
	Hours     []ForecastHour `json:"hours"`
}

type Score struct {
	Excluded         int     `json:"excluded"` // confirmed at capture or outside the pre-auction window
	MissingForecast  int     `json:"missing_forecast"`
	MissingReference int     `json:"missing_reference"` // elapsed without a full reference
	Pending          int     `json:"pending"`
	Expected         int     `json:"expected"`
	Count            int     `json:"count"`
	MAE              float64 `json:"mae"`
	Bias             float64 `json:"bias"`
}

type Outlook struct {
	Release *Release            `json:"-"`
	Failed  bool                `json:"failed"`
	Checked *time.Time          `json:"checked_at,omitempty"`
	Quality [ForecastDays]Score `json:"quality"`
}

func (r *Release) Expires() time.Time {
	end := r.Hours[len(r.Hours)-1].Start.Add(time.Hour)
	if expiry := r.Generated.Add(maxAge); expiry.Before(end) {
		return expiry
	}
	return end
}

func (r *Release) Fresh(now time.Time) bool {
	return r != nil && len(r.Hours) > 0 && !now.Before(r.Generated) && now.Before(r.Expires())
}

func parseTariff(data []byte, now time.Time) (*Release, error) {
	var doc struct {
		Type, Provider, Zone, Currency, Unit string
		Generated                            time.Time `json:"generated_at"`
		Model                                string    `json:"model_version"`
		Rates                                []struct {
			Start, End time.Time
			Value      *float64
			Actual     *bool `json:"is_actual"`
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Type != "forecast" || doc.Provider != "wholesale" || doc.Zone != "NL" || doc.Currency != "EUR" || doc.Unit != "kWh" || doc.Generated.IsZero() || doc.Generated.After(now) || doc.Model == "" {
		return nil, errors.New("invalid RuneFlow metadata")
	}
	r := &Release{Confirmed: []int64{}, Generated: doc.Generated.UTC(), Fetched: now.UTC(), Model: doc.Model}
	for _, p := range doc.Rates {
		if p.Actual == nil || p.Start.Before(doc.Generated) || p.Start.After(now.Add(10*24*time.Hour)) {
			continue
		}
		if !p.Start.Equal(p.Start.Truncate(time.Hour)) || p.End.Sub(p.Start) != time.Hour || (p.Value != nil && math.Abs(*p.Value) > 1000) {
			return nil, errors.New("invalid RuneFlow hour")
		}
		if *p.Actual {
			r.Confirmed = append(r.Confirmed, p.Start.Unix())
			continue
		}
		if p.Value == nil {
			continue
		}
		r.Hours = append(r.Hours, ForecastHour{Start: p.Start.UTC(), Value: *p.Value})
	}
	sort.Slice(r.Hours, func(i, j int) bool { return r.Hours[i].Start.Before(r.Hours[j].Start) })
	for i, h := range r.Hours {
		if i > 0 && h.Start.Equal(r.Hours[i-1].Start) {
			return nil, errors.New("duplicate RuneFlow hour")
		}
	}
	if len(r.Hours) == 0 {
		return nil, errors.New("empty RuneFlow forecast")
	}
	return r, nil
}

// The CSV has no model revision. Only attach matching intervals with
// exactly the same point estimate. Missing bounds remain unknown.
func (r *Release) bounds(src io.Reader) {
	rows, err := csv.NewReader(src).ReadAll()
	if err != nil || len(rows) == 0 || len(rows[0]) < 7 || rows[0][0] != "start" || rows[0][1] != "end" || rows[0][2] != "price_eur_kwh" || rows[0][3] != "is_actual" || rows[0][5] != "lower_eur_kwh" || rows[0][6] != "upper_eur_kwh" {
		return
	}
	byTime := map[int64]*ForecastHour{}
	for i, h := range r.Hours {
		byTime[h.Start.Unix()] = &r.Hours[i]
	}
	for _, row := range rows[1:] {
		t, _ := time.Parse(time.RFC3339, row[0])
		end, _ := time.Parse(time.RFC3339, row[1])
		h := byTime[t.Unix()]
		if h == nil || row[3] != "false" || !t.Equal(h.Start) || end.Sub(t) != time.Hour {
			continue
		}
		v, e := strconv.ParseFloat(row[2], 64)
		lo, a := strconv.ParseFloat(row[5], 64)
		hi, b := strconv.ParseFloat(row[6], 64)
		if e == nil && a == nil && b == nil && v == h.Value && lo >= -1000 && lo <= v && hi >= v && hi <= 1000 {
			h.Band = &[2]float64{lo, hi}
		}
	}
}

func (s *RuneFlow) download(ctx context.Context, ext string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tariffURL+ext, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HomeEnergyWatch/1.0")
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("RuneFlow HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<10))
}

// RuneFlow has one writer. Advice requests only read immutable snapshots.
type RuneFlow struct {
	HTTP     *http.Client
	Store    *store.Store
	OnChange func()
	current  atomic.Pointer[Outlook]
}

func (s *RuneFlow) Snapshot() Outlook {
	if s != nil {
		if p := s.current.Load(); p != nil {
			return *p
		}
	}
	return Outlook{}
}

func (s *RuneFlow) update(ctx context.Context, now time.Time, prev *Release) error {
	data, err := s.download(ctx, "json")
	if err != nil {
		return err
	}
	r, err := parseTariff(data, now)
	if err != nil {
		return err
	}
	if prev != nil && r.Generated.Before(prev.Generated) {
		return errors.New("older RuneFlow release")
	}
	if prev != nil && r.Generated.Equal(prev.Generated) {
		return nil
	}
	if !r.Fresh(now) {
		return errors.New("stale RuneFlow release")
	}
	// Reserve time to persist the JSON even if the optional CSV stalls.
	boundsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if b, e := s.download(boundsCtx, "csv"); e == nil {
		r.bounds(bytes.NewReader(b))
	}
	// Eligibility uses completed receipt, never the request start. Freeze
	// any local publication (including partial hours) in the same archive.
	r.Fetched = time.Now().UTC()
	known, err := s.Store.Prices(ctx, Market, r.Fetched.Truncate(time.Hour), r.Fetched.AddDate(0, 0, ForecastDays+1))
	if err != nil {
		return err
	}
	for _, p := range known {
		r.Confirmed = append(r.Confirmed, p.Start.Truncate(time.Hour).Unix())
	}
	payload, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.Store.SaveRuneFlow(ctx, r.Generated, r.Fetched, r.Generated.In(Amsterdam).Format("2006-01-02"), payload)
}

func (s *RuneFlow) load(ctx context.Context, now time.Time) (Outlook, error) {
	var out Outlook
	since, _ := DayBounds(now.In(Amsterdam).AddDate(0, 0, -39))
	rows, err := s.Store.RuneFlowDays(ctx, since)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	actual, err := s.Store.Prices(ctx, Market, since, now.AddDate(0, 0, 2))
	if err != nil {
		return out, err
	}
	lastDay := ""
	for _, b := range rows {
		var r Release
		if err := json.Unmarshal(b, &r); err != nil {
			return out, err
		}
		out.Release = &r
		day := r.Generated.In(Amsterdam).Format("2006-01-02")
		if day == lastDay {
			continue
		}
		lastDay = day
		out.measure(&r, actual, now)
	}
	for i, q := range out.Quality {
		if q.Count > 0 {
			out.Quality[i].MAE /= float64(q.Count)
			out.Quality[i].Bias /= float64(q.Count)
		}
	}
	return out, nil
}

// Compare the first archived generation per local day once. SDAC orders
// close at noon on D-1. Require both generation and completed capture on
// the issue day, strictly before local noon on the day before delivery.
// Never use today's reference availability to infer what was known then.
func (o *Outlook) measure(r *Release, actual []store.MarketPrice, now time.Time) {
	if r.Confirmed == nil || r.Fetched.Before(r.Generated) || r.Fetched.After(now) || !r.Fresh(r.Fetched) {
		return
	}
	start, _ := DayBounds(r.Generated)
	day := start.In(Amsterdam)
	if !r.Fetched.Before(day.AddDate(0, 0, 1)) {
		return
	}
	values := map[int64]float64{}
	for _, h := range r.Hours {
		values[h.Start.Unix()] = h.Value
	}
	confirmed := map[int64]bool{}
	for _, at := range r.Confirmed {
		confirmed[at] = true
	}
	for i := range o.Quality {
		cutoff := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, Amsterdam)
		day = day.AddDate(0, 0, 1)
		end := day.AddDate(0, 0, 1)
		q := &o.Quality[i]
		for t := day; t.Before(end); t = t.Add(time.Hour) {
			if !r.Fetched.Before(cutoff) || confirmed[t.Unix()] {
				q.Excluded++
				continue
			}
			q.Expected++
			v, ok := values[t.Unix()]
			if !ok {
				q.MissingForecast++
				continue
			}
			avg, known := HourAverage(actual, t)
			if !known {
				if t.Add(time.Hour).After(now) {
					q.Pending++
				} else {
					q.MissingReference++
				}
				continue
			}
			delta := v - avg/1000
			q.Count++
			q.MAE += math.Abs(delta)
			q.Bias += delta
		}
	}
}

func (s *RuneFlow) check(ctx context.Context, now time.Time, old Outlook) bool {
	req, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := s.update(req, now, old.Release)
	out, e := s.load(ctx, time.Now())
	if e != nil {
		out = old
	}
	checked := time.Now().UTC()
	out.Checked = &checked
	out.Failed = err != nil || e != nil
	s.current.Store(&out)
	if s.OnChange != nil {
		s.OnChange()
	}
	return !out.Failed
}

func (s *RuneFlow) Run(ctx context.Context, enabled func(context.Context) bool) {
	var next time.Time
	delay := refresh
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		now := time.Now()
		if !now.Before(next) && enabled(ctx) {
			old := s.Snapshot()
			if old.Release == nil {
				if cached, e := s.load(ctx, now); e == nil {
					old = cached
					s.current.Store(&old)
					if s.OnChange != nil && old.Release != nil {
						s.OnChange()
					}
				}
			}
			if old.Release != nil && now.Before(old.Release.Fetched.Add(refresh)) {
				next = old.Release.Fetched.Add(refresh)
			} else {
				if !s.check(ctx, now, old) {
					delay = min(time.Hour, delay*2)
				} else {
					delay = refresh
				}
				next = now.Add(delay)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
