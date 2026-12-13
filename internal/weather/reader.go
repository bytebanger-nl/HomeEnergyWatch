package weather

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// Reader is the read port of the weather for the other domains (thermal,
// advice): what the weather service stored, never a request to a source.
// *Service implements it.
//
// As-of semantics (§5.5, SA R2): a forecast "as of" a moment is the last
// revision that was fetched and issued at or before it (IssuedAt is the
// fetch time, so it contains nothing that was not known then); an
// observation as of a moment is an hour ending at or before it that was
// stored (fetched) at or before it. A prognosis built at AsOf reads
// through AsOf(reader, asOf), which refuses every read of data after
// AsOf with ErrAfterAsOf and leaves out hours stored later (a backfill,
// a correction), so the same prognosis with or without later data in the
// store comes out bit for bit the same. A correction overwrites the hour
// with its own fetch time: reads as of before it then miss that hour
// rather than seeing the corrected value early. Learning and model
// backtests read through ObservedAsOf instead, which gates on valid time
// only (see AsOf for which mode to use where).
//
// Observations are measured (a KNMI station) or model values (the first
// hours of a forecast run where nothing is measured): Obs.Origin tells
// which. A late KNMI correction is reported through Service.OnHours; the
// stored value then is the corrected one.
//
// The location the reads take is a measurement source (Location.
// MeasureKey; a forecast key is read as its source): the history of that
// station and the forecasts fetched for it, whether for the station or a
// point it was moved to. So a learner keyed on the source keeps its
// forecasts and errors when only the point changes.
type Reader interface {
	// Location returns the weather location (the chosen KNMI station,
	// maybe moved to the user's point).
	Location(ctx context.Context) Location
	// ForecastAsOf returns the revision of a measurement source known at
	// asOf with all its hours (zero asOf: the last one): the last one
	// fetched for the source or any point of it; nil when there is none.
	ForecastAsOf(ctx context.Context, location string, asOf time.Time) (*Forecast, error)
	// Observations returns the hours of a source ending in (from, to].
	Observations(ctx context.Context, location string, from, to time.Time) ([]Obs, error)
	// ForecastErrors returns the measured forecast error of the outdoor
	// temperature per lead time (HorizonBuckets), from the revisions
	// fetched in [asOf-window, asOf) against measured hours ending at or
	// before asOf.
	ForecastErrors(ctx context.Context, location string, asOf time.Time, window time.Duration) ([]HorizonError, error)
}

var _ Reader = (*Service)(nil)

// ErrAfterAsOf is returned by an as-of reader for a read after its moment.
var ErrAfterAsOf = errors.New("weather: read after as-of")

// ForecastAsOf returns the revision of a measurement source known at asOf
// with all its hours; nil when there is none (see Reader).
func (s *Service) ForecastAsOf(ctx context.Context, location string, asOf time.Time) (*Forecast, error) {
	return s.forecastAsOf(ctx, location, true, asOf, minTime, maxTime)
}

// HorizonBuckets are the lead times the forecast error is measured in.
var HorizonBuckets = []time.Duration{0, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 48 * time.Hour}

// HorizonError is the forecast error of the outdoor temperature for lead
// times in [From, To): N pairs, the mean absolute error, the bias
// (forecast minus measured) and the 90th percentile of the absolute error
// (°C).
type HorizonError struct {
	From time.Duration `json:"from"`
	To   time.Duration `json:"to"`
	N    int           `json:"n"`
	MAE  float64       `json:"mae"`
	Bias float64       `json:"bias"`
	P90  float64       `json:"p90"`
}

// ForecastErrors measures the forecast error per lead time (see Reader).
func (s *Service) ForecastErrors(ctx context.Context, location string, asOf time.Time, window time.Duration) ([]HorizonError, error) {
	pairs, err := s.Store.WeatherForecastPairs(ctx, MeasureKeyOf(location), asOf.Add(-window), asOf, asOf)
	if err != nil {
		return nil, err
	}
	out := make([]HorizonError, 0, len(HorizonBuckets)-1)
	for i := 0; i+1 < len(HorizonBuckets); i++ {
		e := HorizonError{From: HorizonBuckets[i], To: HorizonBuckets[i+1]}
		var abs []float64
		for _, p := range pairs {
			if p.Lead < e.From || p.Lead >= e.To {
				continue
			}
			d := p.Forecast - p.Measured
			abs = append(abs, math.Abs(d))
			e.Bias += d
		}
		if e.N = len(abs); e.N > 0 {
			for _, a := range abs {
				e.MAE += a
			}
			e.MAE /= float64(e.N)
			e.Bias /= float64(e.N)
			slices.Sort(abs)
			e.P90 = abs[min(e.N-1, int(math.Ceil(0.9*float64(e.N)))-1)]
		}
		out = append(out, e)
	}
	return out, nil
}

// The two as-of modes of the Reader (design §4, §5.5):
//
//   - AsOf (strict, the default): gates on valid time and on fetch time.
//     Use it for everything operational: a prognosis or advice made at
//     asOf, its registration and evaluation, and forecast-error pairs.
//     An observation stored after asOf (a backfill, a late KNMI
//     correction) is left out, so nothing is used that was not known then.
//   - ObservedAsOf: gates on valid time only. Use it for learning the
//     thermal profile and for model backtests, which measure the error of
//     the model with the weather as it was measured, also when those
//     measurements were fetched later (the backfill of the history). Never
//     use it for an operational prognosis or for forecast errors.
//
// In both modes forecasts are the revisions fetched at or before asOf and
// the forecast errors are the strict ones.

// AsOf returns the strict reader: it only reads what was known at asOf. A
// later forecast, observation or error measurement is refused with
// ErrAfterAsOf, and observations stored after asOf are left out. A
// forecast asked for at the zero time means "as of asOf".
func AsOf(r Reader, asOf time.Time) Reader { return &asOfReader{r: r, asOf: asOf, strict: true} }

// ObservedAsOf returns the reader for learning and model backtests: like
// AsOf it refuses reads after asOf (ErrAfterAsOf), but it reads every
// observation of an hour ending at or before asOf, whenever it was stored.
func ObservedAsOf(r Reader, asOf time.Time) Reader { return &asOfReader{r: r, asOf: asOf} }

type asOfReader struct {
	r      Reader
	asOf   time.Time
	strict bool // also gate observations on their fetch time
}

func (a *asOfReader) Location(ctx context.Context) Location { return a.r.Location(ctx) }

func (a *asOfReader) refuse(what string, t time.Time) error {
	return fmt.Errorf("%w: %s %s after %s", ErrAfterAsOf, what, t.UTC().Format(time.RFC3339), a.asOf.UTC().Format(time.RFC3339))
}

func (a *asOfReader) ForecastAsOf(ctx context.Context, location string, asOf time.Time) (*Forecast, error) {
	if asOf.IsZero() {
		asOf = a.asOf
	}
	if asOf.After(a.asOf) {
		return nil, a.refuse("forecast", asOf)
	}
	return a.r.ForecastAsOf(ctx, location, asOf)
}

// Observations reads only hours ending at or before as-of; the strict mode
// only those stored by then, when the reader can tell (ObservationsAsOf).
func (a *asOfReader) Observations(ctx context.Context, location string, from, to time.Time) ([]Obs, error) {
	if to.After(a.asOf) {
		return nil, a.refuse("observations to", to)
	}
	if r, ok := a.r.(interface {
		ObservationsAsOf(ctx context.Context, location string, from, to, asOf time.Time) ([]Obs, error)
	}); ok && a.strict {
		return r.ObservationsAsOf(ctx, location, from, to, a.asOf)
	}
	return a.r.Observations(ctx, location, from, to)
}

func (a *asOfReader) ForecastErrors(ctx context.Context, location string, asOf time.Time, window time.Duration) ([]HorizonError, error) {
	if asOf.After(a.asOf) {
		return nil, a.refuse("forecast errors", asOf)
	}
	return a.r.ForecastErrors(ctx, location, asOf, window)
}
