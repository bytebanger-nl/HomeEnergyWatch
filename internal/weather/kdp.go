package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// KDP fetches measured station data from the KNMI Data Platform (EDR API,
// CoverageJSON) with the user's free API key. The key is a secret: it goes
// only in the Authorization header, never in a URL, a log line or an
// error.
type KDP struct {
	BaseURL string // default https://api.dataplatform.knmi.nl
	// Key returns the API key; "" means none is set (ErrNoKey).
	Key  func(ctx context.Context) string
	HTTP *http.Client
}

// SourceKDP names the KNMI Data Platform as a source in the store.
const SourceKDP = "kdp"

// The validated station collections of the EDR API and their parameters
// (dataset documentation: T, Q (J/cm²), FH and U per hour; TG per day,
// °C). A timestamp is the end of the interval it covers.
const (
	kdpHourly = "hourly-in-situ-meteorological-observations-validated"
	kdpDaily  = "daily-in-situ-meteorological-observations-validated"
)

// errUnexpected marks an answer that is not what the source documents.
var errUnexpected = errors.New("onverwacht antwoord")

// kdpLocation is the WIGOS identifier of a KNMI station.
func kdpLocation(station int) string { return fmt.Sprintf("0-20000-0-06%03d", station) }

func (k *KDP) key(ctx context.Context) string {
	if k == nil || k.Key == nil {
		return ""
	}
	return strings.TrimSpace(k.Key(ctx))
}

// coverage is the part of a CoverageJSON point series HEW reads.
type coverage struct {
	Type   string `json:"type"`
	Domain struct {
		Axes struct {
			T struct {
				Values []string `json:"values"`
			} `json:"t"`
		} `json:"axes"`
	} `json:"domain"`
	Parameters map[string]struct {
		Unit struct {
			Symbol json.RawMessage `json:"symbol"`
		} `json:"unit"`
	} `json:"parameters"`
	Ranges map[string]struct {
		Values []*float64 `json:"values"`
	} `json:"ranges"`
	Coverages []coverage `json:"coverages"`
}

// series returns the values of a parameter per time, in °C for a
// temperature given in kelvin.
func (c *coverage) series(name string) map[time.Time]*float64 {
	out := map[time.Time]*float64{}
	r, ok := c.Ranges[name]
	if !ok {
		return out
	}
	kelvin := false
	if p, ok := c.Parameters[name]; ok {
		var sym struct {
			Value string `json:"value"`
		}
		var s string
		if json.Unmarshal(p.Unit.Symbol, &sym) == nil {
			s = sym.Value
		} else {
			_ = json.Unmarshal(p.Unit.Symbol, &s)
		}
		kelvin = s == "K"
	}
	for i, ts := range c.Domain.Axes.T.Values {
		t, err := time.Parse(time.RFC3339, ts)
		if err != nil || i >= len(r.Values) || r.Values[i] == nil || math.IsNaN(*r.Values[i]) {
			continue
		}
		v := *r.Values[i]
		if kelvin {
			v -= 273.15
		}
		out[t.UTC()] = &v
	}
	return out
}

// query asks a collection for a station's parameters over [from, to].
func (k *KDP) query(ctx context.Context, collection string, station int, from, to time.Time, params ...string) (*coverage, error) {
	key := k.key(ctx)
	if key == "" {
		return nil, ErrNoKey
	}
	base := k.BaseURL
	if base == "" {
		base = "https://api.dataplatform.knmi.nl"
	}
	q := url.Values{
		"datetime":       {from.UTC().Format(time.RFC3339) + "/" + to.UTC().Format(time.RFC3339)},
		"parameter-name": {strings.Join(params, ",")},
	}
	u := fmt.Sprintf("%s/edr/v1/collections/%s/locations/%s?%s", strings.TrimRight(base, "/"), collection, kdpLocation(station), q.Encode())
	resp, err := get(ctx, k.HTTP, SourceKDP, u, http.Header{"Authorization": {key}, "Accept": {"application/prs.coverage+json, application/json"}}, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var c coverage
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil {
		return nil, fmt.Errorf("kdp: %w (%w)", errUnexpected, err)
	}
	if c.Type == "CoverageCollection" {
		if len(c.Coverages) == 0 {
			return &coverage{}, nil
		}
		return &c.Coverages[0], nil
	}
	return &c, nil
}

// Hours returns the measured hours of the station ending in (from, to].
func (k *KDP) Hours(ctx context.Context, station int, from, to time.Time) ([]Obs, error) {
	c, err := k.query(ctx, kdpHourly, station, from.UTC().Truncate(time.Hour).Add(time.Hour), to, "T", "Q", "FH", "U")
	if err != nil {
		return nil, err
	}
	temp, rad, wind, rh := c.series("T"), c.series("Q"), c.series("FH"), c.series("U")
	var out []Obs
	for _, ts := range c.Domain.Axes.T.Values {
		at, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			continue
		}
		at = at.UTC()
		o := Obs{At: at, TempC: temp[at], WindMS: wind[at], RH: rh[at], Origin: OriginMeasured, Source: SourceKDP}
		if q := rad[at]; q != nil {
			o.RadWM2 = fptr(round2(*q * jcm2ToWm2))
		}
		if !at.After(from) || at.After(to) || (o.TempC == nil && o.RadWM2 == nil && o.WindMS == nil && o.RH == nil) {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}

// Days returns the days of [from, to] (YYYY-MM-DD, both included) that the
// station has a validated daily mean temperature (TG) for, oldest first.
// A day's timestamp is its end: day D is D+1 00:00 UTC.
func (k *KDP) Days(ctx context.Context, station int, from, to string) ([]Day, error) {
	f, err1 := time.Parse(time.DateOnly, from)
	t, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("kdp: bad dates %q %q", from, to)
	}
	c, err := k.query(ctx, kdpDaily, station, f.AddDate(0, 0, 1), t.AddDate(0, 0, 1), "TG")
	if err != nil {
		return nil, err
	}
	tg := c.series("TG")
	var out []Day
	for _, ts := range c.Domain.Axes.T.Values {
		at, err := time.Parse(time.RFC3339, ts)
		if err != nil || tg[at.UTC()] == nil {
			continue
		}
		day := at.UTC().Add(-time.Nanosecond).Format(time.DateOnly)
		if day < from || day > to {
			continue
		}
		out = append(out, Day{Date: day, TempC: round2(*tg[at.UTC()])})
	}
	return out, nil
}

// Attribution credits the KNMI.
func (k *KDP) Attribution() []Attribution {
	return []Attribution{{Text: "Metingen: KNMI (CC BY 4.0)", URL: "https://dataplatform.knmi.nl/"}}
}

// Measured is the measured history of the KNMI in the order of §5.3a: the
// KNMI Data Platform when a key is set; the script endpoint without a key
// (or when the platform fails) while that still works; without either the
// error wraps ErrNoKey (needs_key).
type Measured struct {
	KDP    *KDP
	Script *KNMI

	mu     sync.Mutex
	keyErr string // why the platform failed with the key ("" when it worked)
}

// KeyError tells why the KNMI Data Platform failed with the key at the last
// request ("" when it worked or no key is set).
func (m *Measured) KeyError() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keyErr
}

// HasKey reports whether a key is set.
func (m *Measured) HasKey(ctx context.Context) bool { return m.KDP.key(ctx) != "" }

// scriptGone reports whether the script endpoint no longer serves data:
// it refuses (4xx other than 429) or answers something else than data.
func scriptGone(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status >= 400 && he.Status < 500 && he.Status != http.StatusTooManyRequests
	}
	return errors.Is(err, errUnexpected)
}

// try runs the platform with the key first, else the script.
func try[T any](ctx context.Context, m *Measured, kdp func() (T, error), script func() (T, error)) (T, error) {
	var zero T
	hasKey := m.HasKey(ctx)
	if hasKey {
		v, err := kdp()
		m.mu.Lock()
		m.keyErr = errText(err)
		m.mu.Unlock()
		if err == nil || ctx.Err() != nil || errors.Is(err, ErrDailyCap) {
			return v, err
		}
	} else {
		m.mu.Lock()
		m.keyErr = ""
		m.mu.Unlock()
	}
	if m.Script == nil {
		return zero, ErrNoKey
	}
	v, err := script()
	if err != nil && !hasKey && scriptGone(err) {
		return zero, fmt.Errorf("%w: %w", ErrNoKey, err)
	}
	return v, err
}

// Hours returns the measured hours of the station ending in (from, to].
func (m *Measured) Hours(ctx context.Context, station int, from, to time.Time) ([]Obs, error) {
	return try(ctx, m, func() ([]Obs, error) { return m.KDP.Hours(ctx, station, from, to) },
		func() ([]Obs, error) { return m.Script.Hours(ctx, station, from, to) })
}

// Days returns the daily means of the station for [from, to] (DaySource).
func (m *Measured) Days(ctx context.Context, station int, from, to string) ([]Day, error) {
	days, _, err := m.DaysFrom(ctx, station, from, to)
	return days, err
}

// DaysFrom returns the daily means with the source that served them
// (SourceKDP or SourceKNMIScript), so the store records where a day came
// from.
func (m *Measured) DaysFrom(ctx context.Context, station int, from, to string) ([]Day, string, error) {
	type res struct {
		days []Day
		src  string
	}
	r, err := try(ctx, m, func() (res, error) {
		d, err := m.KDP.Days(ctx, station, from, to)
		return res{d, SourceKDP}, err
	}, func() (res, error) {
		d, err := m.Script.Days(ctx, station, from, to)
		return res{d, SourceKNMIScript}, err
	})
	return r.days, r.src, err
}

// Attribution credits the KNMI.
func (m *Measured) Attribution() []Attribution { return m.KDP.Attribution() }
