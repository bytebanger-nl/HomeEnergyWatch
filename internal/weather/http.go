package weather

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// requestTimeout bounds every request to a weather source (§5.3).
const requestTimeout = 20 * time.Second

// userAgent names the application, never the installation or its owner.
const userAgent = "hwlocal (Home Energy Watch; https://github.com/bytebanger-nl/HomeEnergyWatch)"

// maxBody bounds what is read of an answer (the MeteoAlarm JSON feed is
// about 9 MB).
const maxBody = 32 << 20

// HTTPError is an answer other than 2xx (or 304 where asked for).
// RetryAfter is the source's Retry-After, 0 when it gave none.
type HTTPError struct {
	Source     string
	Status     int
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.Source, e.Status) }

// httpError returns the HTTPError of an answer.
func httpError(source string, resp *http.Response) *HTTPError {
	return &HTTPError{Source: source, Status: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
}

// retryAfter parses a Retry-After header: seconds or an HTTP date.
func retryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	// at most a day (maxWait); a larger number would also overflow
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
		return min(time.Duration(min(n, int64(maxWait/time.Second)))*time.Second, maxWait)
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return min(t.Sub(now), maxWait)
	}
	return 0
}

// ErrNoKey: the source needs a key (the KNMI Data Platform) and none is
// set.
var ErrNoKey = errors.New("geen sleutel")

// ErrDailyCap is returned instead of a request once a source's daily cap
// is reached.
var ErrDailyCap = errors.New("daglimiet bereikt")

// Budget is the hard daily cap of requests to one source (§5.3): every
// request, automatic, manual or a retry, takes one; at the cap the request
// is not sent (ErrDailyCap) until the next local day. With a Store the count
// survives a restart.
type Budget struct {
	Name  string // store key, e.g. "openmeteo"
	Cap   int
	Store *store.Store
	Loc   *time.Location
	Now   func() time.Time

	mu  sync.Mutex
	day string
	n   int // without a Store
}

func (b *Budget) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Budget) today() string {
	loc := b.Loc
	if loc == nil {
		loc = time.Local
	}
	return b.now().In(loc).Format(time.DateOnly)
}

// Take counts one request, or returns ErrDailyCap.
func (b *Budget) Take(ctx context.Context) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	day := b.today()
	if b.Store == nil {
		if b.day != day {
			b.day, b.n = day, 0
		}
		if b.n >= b.Cap {
			return ErrDailyCap
		}
		b.n++
		return nil
	}
	n, err := b.Store.WeatherRequests(ctx, b.Name, day)
	if err != nil {
		return err
	}
	if n >= b.Cap {
		return ErrDailyCap
	}
	return b.Store.AddWeatherRequest(ctx, b.Name, day)
}

// Used returns the requests of today and the cap.
func (b *Budget) Used(ctx context.Context) (used, limit int) {
	if b == nil {
		return 0, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	day := b.today()
	if b.Store == nil {
		if b.day != day {
			return 0, b.Cap
		}
		return b.n, b.Cap
	}
	n, _ := b.Store.WeatherRequests(ctx, b.Name, day)
	return n, b.Cap
}

// Remaining returns the requests left today.
func (b *Budget) Remaining(ctx context.Context) int {
	if b == nil {
		return 1 << 30
	}
	n, c := b.Used(ctx)
	return c - n
}

// Client returns an HTTP client whose every request takes from the budget
// (nil: no cap), with the request timeout and HEW's User-Agent.
func (b *Budget) Client() *http.Client {
	return &http.Client{Timeout: requestTimeout, Transport: &budgetTransport{budget: b, next: http.DefaultTransport}}
}

type budgetTransport struct {
	budget *Budget
	next   http.RoundTripper
}

func (t *budgetTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := t.budget.Take(r.Context()); err != nil {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", userAgent)
	return t.next.RoundTrip(r)
}

// clientOr returns c, or a client without cap.
func clientOr(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return (*Budget)(nil).Client()
}

// get sends a GET with the headers and returns the answer of a 2xx (and
// 304 when notModified is allowed); anything else is an HTTPError.
func get(ctx context.Context, hc *http.Client, source, url string, header http.Header, notModified bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := clientOr(hc).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 2 || (notModified && resp.StatusCode == http.StatusNotModified) {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(resp.Body, maxBody), resp.Body}
		return resp, nil
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return nil, httpError(source, resp)
}
