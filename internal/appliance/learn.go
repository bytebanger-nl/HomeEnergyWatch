package appliance

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

// Learning windows and evidence thresholds (report §3.3).
const (
	RecentWindow = 28 * 24 * time.Hour  // frequency and behaviour shift
	BaseWindow   = 90 * 24 * time.Hour  // energy, duration, spread, pattern
	YearWindow   = 365 * 24 * time.Hour // months and season only
	// HalfLife is the recency weight of the base window.
	HalfLife = 28 * 24 * time.Hour
	// ShiftP: a recent frequency this unlikely under the earlier one is a
	// change of behaviour.
	ShiftP = 0.05

	// energy and duration: cycles for medium and high confidence, and the
	// largest spread (IQR / median) for high
	MinCyclesMedium = 5
	MinCyclesHigh   = 15
	MaxIQRHigh      = 0.3
	// frequency and daily energy: observed days and coverage
	// MinDaysLow: a frequency needs this much observed time (days) and at
	// least one whole observed local day (FullDay); less would extrapolate
	// a run in the first hours to hundreds a week
	MinDaysLow        = 1.0
	MinDaysMedium     = 14
	MinCoverageMedium = 0.8
	MinDaysHigh       = 28
	MinCoverageHigh   = 0.9
	// time pattern: moments for medium and high confidence
	MinPatternMedium = 10
	MinPatternHigh   = 25
	// MinWeekdayDays: a weekday counts as "not used" only when at least
	// this many whole days of it were measured in the base window
	// (Heatmap.FullDays) and the pattern shows no start on it; fewer, or
	// fragments of days, say nothing about non-use.
	MinWeekdayDays = 3
	// UsualQuantile: a pattern cell at or above this quantile of the used
	// cells is a usual start.
	UsualQuantile = 0.75
	// temperature relation: measured days and the spread of the daily mean
	MinTempDays   = 20
	MinTempSpread = 8.0
	// FullDay: a day counts as measured for daily energy at this coverage;
	// a month is complete at it.
	FullDay = 0.9
	// MonthsShown is the number of months of the month chart.
	MonthsShown = 12
	// daysPerWeek turns a rate per day into one per week.
	daysPerWeek = 7
	// valueDigits: profile values are rounded to this many digits.
	valueDigits = 3
	// durationDigits: learned durations are shown to the whole minute; the
	// advice plans them in whole quarter hours (QuartersFor).
	durationDigits = 0
	// quarterEpsilon (in quarter hours) absorbs float noise in a duration,
	// so 60.0000001 minutes still needs four quarter hours, not five.
	quarterEpsilon = 1e-6
)

// LearnInput is what a profile is learned from: the events and the coverage
// of the last YearWindow before Now.
type LearnInput struct {
	Type     Type
	Usage    Usage
	Events   []Event
	Coverage []Coverage
	Now      time.Time
	Loc      *time.Location
	// Temps is the daily mean outdoor temperature by local day (nil: none).
	Temps map[string]float64
	// LearnFrom: nothing before it is learned (after a reset). Only
	// measured coverage counts as observed: registrations are evidence of
	// use, never of non-use, so time with registrations alone stays
	// unknown.
	LearnFrom time.Time
	StandbyW  *float64
	// Activity: the appliance has an activity source. Its moments are the
	// periods it was on (observed like measured cycles), its coverage the
	// time the source's samples stood for; energy only from its own meter.
	Activity bool
}

// learner holds the per-day exposure shared by the fields.
type learner struct {
	in    LearnInput
	frac  map[string]float64 // observed share of each local day
	efrac map[string]float64 // share of each local day its own meter measured
	cov   map[string]Coverage
	meter map[string]bool // days with meter coverage
	days  []time.Time     // local midnights of the year window, oldest first
}

// Learn computes the learned profile: each field with its origin,
// confidence, sample, period and spread, the weekday × hour pattern
// normalised by exposure, the months and, for variable appliances, the
// relation with the outdoor temperature.
func Learn(in LearnInput) Profile {
	l := newLearner(in)
	p := Profile{Usage: in.Usage, AnalysedAt: in.Now, Fields: map[string]Field{}}
	for wd := range p.UsualStarts {
		p.UsualStarts[wd] = -1
	}
	moments := l.moments()
	baseFrom := l.from(BaseWindow)
	base := l.within(moments, baseFrom)
	p.Cycles, p.Days = len(base), l.observedDays(baseFrom, in.Now)
	if in.Usage == UsageCycle {
		l.cycleFields(&p, base, moments)
	} else {
		l.dailyFields(&p, base)
	}
	if in.Activity {
		l.activityFields(&p, moments)
	}
	l.heatmap(&p, base)
	l.months(&p, moments)
	l.why(&p, moments)
	return p
}

func newLearner(in LearnInput) *learner {
	l := &learner{in: in, frac: map[string]float64{}, efrac: map[string]float64{}, cov: map[string]Coverage{}, meter: map[string]bool{}}
	for _, c := range in.Coverage {
		l.cov[c.Day] = c
	}
	start := localMidnight(in.Now.Add(-YearWindow), in.Loc)
	for d := start; d.Before(in.Now); d = d.AddDate(0, 0, 1) {
		if !in.LearnFrom.IsZero() && !d.AddDate(0, 0, 1).After(in.LearnFrom) {
			continue
		}
		key := d.Format(time.DateOnly)
		l.days = append(l.days, d)
		length := d.AddDate(0, 0, 1).Sub(d)
		if c, ok := l.cov[key]; ok && c.measuredMinutes() > 0 {
			l.frac[key] = math.Min(1, float64(c.measuredMinutes())*float64(time.Minute)/float64(length))
			l.meter[key] = true
		}
		if c, ok := l.cov[key]; ok {
			l.efrac[key] = math.Min(1, float64(c.meteredMinutes())*float64(time.Minute)/float64(length))
		}
	}
	return l
}

// covered reports whether the meter measured in the hour of t.
func (l *learner) covered(t time.Time) bool {
	key := dayOf(t, l.in.Loc)
	c, ok := l.cov[key]
	return ok && l.meter[key] && c.Measured[t.In(l.in.Loc).Hour()] > 0
}

// registeredOnly reports whether a moment rests on registrations alone,
// outside measured coverage: evidence that the appliance ran, while the
// time around it was not observed.
func (l *learner) registeredOnly(m Moment) bool {
	return !m.Measured && !l.covered(m.Start)
}

// split divides moments into those within measured coverage and those that
// rest on registrations alone.
func (l *learner) split(ms []Moment) (measured, registered []Moment) {
	for _, m := range ms {
		if l.registeredOnly(m) {
			registered = append(registered, m)
		} else {
			measured = append(measured, m)
		}
	}
	return measured, registered
}

// from is the start of a window that ends now, never before LearnFrom.
func (l *learner) from(window time.Duration) time.Time {
	f := l.in.Now.Add(-window)
	if l.in.LearnFrom.After(f) {
		f = l.in.LearnFrom
	}
	return f
}

// weight is the recency weight of a moment at t.
func (l *learner) weight(t time.Time) float64 {
	return math.Pow(0.5, float64(l.in.Now.Sub(t))/float64(HalfLife))
}

// moments are the moments of the year window, oldest first: those on
// measured days and the registered ones (evidence of use, also on a day
// without measurement).
func (l *learner) moments() []Moment {
	var out []Moment
	if len(l.days) == 0 {
		return nil
	}
	first := l.days[0]
	for _, m := range Moments(l.in.Events) {
		day := localMidnight(m.Start, l.in.Loc)
		if !day.Before(first) && m.Start.Before(l.in.Now) && (l.frac[dayOf(m.Start, l.in.Loc)] > 0 || !m.Measured) {
			out = append(out, m)
		}
	}
	return out
}

func (l *learner) within(ms []Moment, from time.Time) []Moment {
	var out []Moment
	for _, m := range ms {
		if !m.Start.Before(from) {
			out = append(out, m)
		}
	}
	return out
}

// observedDays sums the observed share of the days in [from, to).
func (l *learner) observedDays(from, to time.Time) float64 {
	sum := 0.0
	for _, d := range l.days {
		if !d.AddDate(0, 0, 1).After(from) || !d.Before(to) {
			continue
		}
		sum += l.frac[d.Format(time.DateOnly)]
	}
	return sum
}

// fullDay reports whether a local day of [from, to) was observed whole
// (FullDay).
func (l *learner) fullDay(from, to time.Time) bool {
	for _, d := range l.days {
		if d.AddDate(0, 0, 1).After(from) && d.Before(to) && l.frac[d.Format(time.DateOnly)] >= FullDay {
			return true
		}
	}
	return false
}

// spanDays is the number of days of [from, to) from the first observed day.
func (l *learner) spanDays(from, to time.Time) float64 {
	for _, d := range l.days {
		if d.AddDate(0, 0, 1).After(from) && l.frac[d.Format(time.DateOnly)] > 0 {
			return to.Sub(maxTime(d, from)).Hours() / 24
		}
	}
	return 0
}

// sample is a learned value with its weight and moment.
type sample struct {
	v, w float64
	at   time.Time
}

// field makes a learned field from weighted samples: the weighted median as
// value, p10 and p90 as spread, the confidence of the cycle table.
func cycleField(key, unit string, ss []sample, origin Origin, now time.Time, digits int) (Field, *Quantiles) {
	f := Field{Key: key, Unit: unit, Origin: OriginUnknown, Confidence: ConfidenceNone, Sample: len(ss)}
	if len(ss) == 0 {
		return f, nil
	}
	q := Quantiles{P10: wquantile(ss, 0.1), P50: wquantile(ss, 0.5), P90: wquantile(ss, 0.9)}
	f.Value = round(q.P50, digits)
	f.Origin = origin
	f.Spread = &Spread{P10: round(q.P10, digits), P90: round(q.P90, digits)}
	f.Period = periodOf(ss)
	at := now
	f.UpdatedAt = &at
	iqr := wquantile(ss, 0.75) - wquantile(ss, 0.25)
	switch {
	case len(ss) >= MinCyclesHigh && q.P50 > 0 && iqr/q.P50 <= MaxIQRHigh:
		f.Confidence = ConfidenceHigh
	case len(ss) >= MinCyclesMedium:
		f.Confidence = ConfidenceMedium
	default:
		f.Confidence = ConfidenceLow
	}
	return f, &q
}

func periodOf(ss []sample) *Period {
	if len(ss) == 0 {
		return nil
	}
	p := Period{From: ss[0].at, To: ss[0].at}
	for _, s := range ss {
		p.From, p.To = minTime(p.From, s.at), maxTime(p.To, s.at)
	}
	return &p
}

// cycleFields learns energy, duration, shape, frequency and the average
// power of a cyclic appliance.
func (l *learner) cycleFields(p *Profile, base, all []Moment) {
	var energy, dur []sample
	meterE, meterD := 0, 0
	for _, m := range base {
		w := l.weight(m.Start)
		day := dayOf(m.Start, l.in.Loc)
		if m.KWh != nil {
			switch {
			case m.KWhKind != EventRegistered:
				energy = append(energy, sample{*m.KWh, w, m.Start})
				meterE++
			case !l.meter[day]:
				// a registration's energy only where no meter measured
				energy = append(energy, sample{*m.KWh, w, m.Start})
			}
		}
		dur = append(dur, sample{m.End.Sub(m.Start).Minutes(), w, m.Start})
		if m.Kind != EventRegistered {
			meterD++
		}
	}
	ef, eq := cycleField(FieldEnergy, "kWh", energy, majority(meterE, len(energy)), l.in.Now, valueDigits)
	df, dq := cycleField(FieldDuration, "min", dur, majority(meterD, len(dur)), l.in.Now, durationDigits)
	if dq != nil {
		dq.P10, dq.P50, dq.P90 = round(dq.P10, durationDigits), round(dq.P50, durationDigits), round(dq.P90, durationDigits)
		df.Value = int(dq.P50)
		df.Spread = &Spread{P10: dq.P10, P90: dq.P90}
	}
	p.Fields[FieldEnergy], p.Fields[FieldDuration] = ef, df
	p.Energy, p.Duration = eq, dq
	if eq != nil && dq != nil && dq.P50 > 0 {
		pf := Field{Key: FieldPower, Unit: "kW", Origin: OriginDerived, Confidence: minConfidence(ef.Confidence, df.Confidence),
			Sample: min(ef.Sample, df.Sample), Value: round(eq.P50*60/dq.P50, valueDigits), Period: ef.Period, UpdatedAt: ef.UpdatedAt}
		p.Fields[FieldPower] = pf
	}
	if dq != nil {
		p.Shapes = l.shapes(base, QuartersFor(dq.P50))
	}
	p.Fields[FieldPerWeek], p.Shift = l.perWeek(all)
}

// majority is measured when most samples come from the meter, else derived.
func majority(meter, n int) Origin {
	if meter*2 >= n {
		return OriginMeasured
	}
	return OriginDerived
}

// quarterMinutes is the length in minutes of the whole quarter hours a run
// of m minutes needs (QuartersFor).
func quarterMinutes(m float64) float64 {
	return float64(QuartersFor(m)) * QuarterStep.Minutes()
}

// QuartersFor is the number of whole quarter hours a run of m minutes
// occupies: rounded up (50 minutes need 4, 61 need 5), at least one. Every
// planned run length goes through it; a shorter count would let a run
// overrun its window, the quiet hours or its deadline.
func QuartersFor(m float64) int {
	return max(1, int(math.Ceil(m/QuarterStep.Minutes()-quarterEpsilon)))
}

// shapes are the median, the front- and the back-loaded normalised shape of
// the measured cycles, resampled to k quarter hours.
func (l *learner) shapes(base []Moment, k int) *Shapes {
	if k <= 0 {
		return nil
	}
	type shaped struct {
		v     []float64
		front float64
	}
	var all []shaped
	for _, m := range base {
		v := normalise(m.Shape)
		if v == nil {
			continue
		}
		v = Resample(v, k)
		front := 0.0
		for i := 0; i < len(v); i++ {
			switch {
			case 2*i+1 < len(v):
				front += v[i]
			case 2*i+1 == len(v):
				front += v[i] / 2
			}
		}
		all = append(all, shaped{v, front})
	}
	if len(all) == 0 {
		return nil
	}
	mid := make([]float64, k)
	col := make([]float64, len(all))
	for i := range mid {
		for j, s := range all {
			col[j] = s.v[i]
		}
		sort.Float64s(col)
		mid[i] = col[len(col)/2]
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].front < all[j].front })
	pick := func(q float64) []float64 { return roundAll(all[int(math.Round(q*float64(len(all)-1)))].v) }
	return &Shapes{Mid: roundAll(normalise(mid)), Front: pick(0.9), Back: pick(0.1)}
}

func roundAll(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = round(x, valueDigits+1)
	}
	return out
}

// normalise scales v to sum 1; nil when it sums to nothing.
func normalise(v []float64) []float64 {
	sum := 0.0
	for _, x := range v {
		sum += math.Max(0, x)
	}
	if sum <= 0 {
		return nil
	}
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = math.Max(0, x) / sum
	}
	return out
}

// Resample spreads a normalised shape over k quarter hours, keeping its
// cumulative course: the share of energy by each point of the run stays.
func Resample(v []float64, k int) []float64 {
	if k <= 0 {
		return nil
	}
	n := len(v)
	if n == 0 {
		out := make([]float64, k)
		for i := range out {
			out[i] = 1 / float64(k)
		}
		return out
	}
	if n == k {
		return append([]float64(nil), v...)
	}
	cum := make([]float64, n+1)
	for i, x := range v {
		cum[i+1] = cum[i] + x
	}
	at := func(x float64) float64 { // cumulative share at fraction x of the run
		pos := x * float64(n)
		i := int(math.Floor(pos))
		if i >= n {
			return cum[n]
		}
		return cum[i] + (pos-float64(i))*v[i]
	}
	out := make([]float64, k)
	for i := range out {
		out[i] = at(float64(i+1)/float64(k)) - at(float64(i)/float64(k))
	}
	return out
}

// perWeek learns the frequency: measured moments per measured week over the
// base window, or over the recent window when it differs significantly from
// the weeks before it (Poisson test): then the behaviour changed. Only
// measured coverage is exposure; with measured coverage, registrations
// outside it neither add exposure nor count (the measured rate already
// estimates the unmeasured time). Without any measured coverage the
// frequency comes from the registrations alone (registeredRate).
func (l *learner) perWeek(all []Moment) (Field, bool) {
	f := Field{Key: FieldPerWeek, Unit: "per_week", Origin: OriginUnknown, Confidence: ConfidenceNone}
	now := l.in.Now
	baseFrom, recentFrom := l.from(BaseWindow), l.from(RecentWindow)
	measured, registered := l.split(all)
	count := func(from, to time.Time) int {
		n := 0
		for _, m := range measured {
			if !m.Start.Before(from) && m.Start.Before(to) {
				n++
			}
		}
		return n
	}
	days := l.observedDays(baseFrom, now)
	if days <= 0 {
		return l.registeredRate(f, registered), false
	}
	if days < MinDaysLow || !l.fullDay(baseFrom, now) {
		// a few observed hours would extrapolate one use to hundreds a
		// week: unknown until a whole day was observed
		return f, false
	}
	n := count(baseFrom, now)
	rate := float64(n) / days * daysPerWeek
	f.Value, f.Origin, f.Sample = round(rate, valueDigits), OriginMeasured, n
	at := now
	f.UpdatedAt = &at
	f.Period = &Period{From: baseFrom, To: now}
	recentDays, priorDays := l.observedDays(recentFrom, now), l.observedDays(baseFrom, recentFrom)
	k, prior := count(recentFrom, now), count(baseFrom, recentFrom)
	f.Detail = map[string]float64{"base": round(rate, valueDigits)}
	shift := false
	if recentDays > 0 {
		recent := float64(k) / recentDays * daysPerWeek
		f.Detail["recent"] = round(recent, valueDigits)
		if recentDays >= MinDaysMedium && priorDays >= MinDaysMedium &&
			poissonTwoSided(k, float64(prior)/priorDays*recentDays) < ShiftP {
			shift = true
			f.Value, f.Sample = round(recent, valueDigits), k
			f.Period = &Period{From: recentFrom, To: now}
		}
	}
	span := l.spanDays(baseFrom, now)
	cov := 0.0
	if span > 0 {
		cov = days / span
	}
	f.Confidence = dayConfidence(days, cov)
	return f, shift
}

// registeredRate is the frequency of an appliance without measured
// coverage: its registrations per week of the base window (from LearnFrom
// when that is later). A registration proves a use, but a day without one
// proves no non-use, so the value is a lower bound (BoundMin) with at most
// low confidence.
func (l *learner) registeredRate(f Field, registered []Moment) Field {
	now := l.in.Now
	from := l.from(BaseWindow)
	n := len(l.within(registered, from))
	span := float64(now.Sub(from)) / float64(24*time.Hour)
	if n == 0 {
		return f
	}
	if span < MinDaysLow {
		// too short a span would turn a registration into a high rate: no
		// value yet, but the bound says registrations are what count
		f.Bound, f.Sample = BoundMin, n
		return f
	}
	rate := round(float64(n)/span*daysPerWeek, valueDigits)
	at := now
	f.Value, f.Origin, f.Confidence, f.Sample, f.Bound = rate, OriginDerived, ConfidenceLow, n, BoundMin
	f.UpdatedAt, f.Period = &at, &Period{From: from, To: now}
	f.Detail = map[string]float64{"base": rate}
	return f
}

// dayConfidence is the confidence of a value learned per day (table §3.3).
func dayConfidence(days, cov float64) Confidence {
	switch {
	case days < MinDaysLow:
		return ConfidenceNone
	case days >= MinDaysHigh && cov >= MinCoverageHigh:
		return ConfidenceHigh
	case days >= MinDaysMedium && cov >= MinCoverageMedium:
		return ConfidenceMedium
	}
	return ConfidenceLow
}

// poissonTwoSided is the two-sided p-value of k under a Poisson mean mu.
func poissonTwoSided(k int, mu float64) float64 {
	if mu <= 0 {
		if k == 0 {
			return 1
		}
		return 0
	}
	lower, upper := 0.0, 0.0
	for i := 0; i <= k; i++ {
		lower += poissonPMF(i, mu)
	}
	upper = 1 - lower + poissonPMF(k, mu)
	return math.Min(1, 2*math.Min(lower, upper))
}

func poissonPMF(k int, mu float64) float64 {
	lg, _ := math.Lgamma(float64(k + 1))
	return math.Exp(float64(k)*math.Log(mu) - mu - lg)
}

// dailyFields learns the energy per day and the power while active of a
// continuous or variable appliance from the days its own meter measured
// fully, and its relation with the outdoor temperature (per mode with an
// activity source).
func (l *learner) dailyFields(p *Profile, base []Moment) {
	now := l.in.Now
	baseFrom := l.from(BaseWindow)
	first := localMidnight(baseFrom, l.in.Loc)
	modeKWh := l.modeEnergy(base)
	var perDay []sample
	activeMin, activeKWh := 0.0, 0.0
	var points []TempPoint
	perMode := map[string][]TempPoint{}
	for _, d := range l.days {
		key := d.Format(time.DateOnly)
		c, ok := l.cov[key]
		if !ok || d.Before(first) || l.efrac[key] < FullDay {
			continue
		}
		perDay = append(perDay, sample{c.KWh, l.weight(d), d})
		full := l.frac[key] >= FullDay // its activity was observed too
		if full {
			activeMin += float64(total(c.Active))
			activeKWh += c.KWh
		}
		t, ok := l.in.Temps[key]
		if !ok {
			continue
		}
		points = append(points, TempPoint{TempC: t, KWh: c.KWh})
		if l.in.Activity && full {
			for _, m := range tempModes {
				perMode[m] = append(perMode[m], TempPoint{TempC: t, KWh: round(modeKWh[key][m], valueDigits)})
			}
		}
	}
	f := Field{Key: FieldKWhPerDay, Unit: "kWh/dag", Origin: OriginUnknown, Confidence: ConfidenceNone, Sample: len(perDay)}
	if len(perDay) > 0 {
		f.Value = round(wmean(perDay), valueDigits)
		f.Origin = OriginMeasured
		f.Spread = &Spread{P10: round(wquantile(perDay, 0.1), valueDigits), P90: round(wquantile(perDay, 0.9), valueDigits)}
		f.Period = periodOf(perDay)
		at := now
		f.UpdatedAt = &at
		f.Confidence = dayConfidence(float64(len(perDay)), l.dayCoverage(len(perDay), baseFrom))
	}
	p.Fields[FieldKWhPerDay] = f
	pw := Field{Key: FieldPower, Unit: "kW", Origin: OriginUnknown, Confidence: ConfidenceNone}
	if activeMin > 0 {
		pw = f
		pw.Key, pw.Unit, pw.Spread, pw.Origin = FieldPower, "kW", nil, OriginDerived
		pw.Value = round(activeKWh/(activeMin/60), valueDigits)
	}
	p.Fields[FieldPower] = pw
	tf := Field{Key: FieldTemperature, Unit: "kWh/°C", Origin: OriginUnknown, Confidence: ConfidenceNone, Sample: len(points)}
	if l.in.Usage == UsageVariable {
		l.temperature(p, &tf, points, perMode)
	}
	p.Fields[FieldTemperature] = tf
}

// tempModes are the modes a temperature relation is learned for.
var tempModes = []string{ModeHeat, ModeCool}

// dayCoverage is the share of the days of the base window from the first
// observed one that n days are.
func (l *learner) dayCoverage(n int, baseFrom time.Time) float64 {
	if span := l.spanDays(baseFrom, l.in.Now); span > 0 {
		return float64(n) / span
	}
	return 0
}

// modeEnergy is per local day the energy of the observed moments per mode
// (activity moments with a meter; empty otherwise).
func (l *learner) modeEnergy(ms []Moment) map[string]map[string]float64 {
	out := map[string]map[string]float64{}
	for _, m := range ms {
		if m.Mode == "" || m.KWh == nil || m.KWhKind == EventRegistered {
			continue
		}
		day := dayOf(m.Start, l.in.Loc)
		if out[day] == nil {
			out[day] = map[string]float64{}
		}
		out[day][m.Mode] += *m.KWh
	}
	return out
}

// temperature learns the relation of the daily energy with the outdoor
// temperature: per mode (heat, cool) when the moments have one, Temp being
// the relation of the mode that used the most energy; else of the total
// daily energy, without a mode.
func (l *learner) temperature(p *Profile, tf *Field, total []TempPoint, perMode map[string][]TempPoint) {
	best, bestKWh := -1, 0.0
	for _, m := range tempModes {
		pts := perMode[m]
		sum := 0.0
		for _, pt := range pts {
			sum += pt.KWh
		}
		slope, ok := relation(pts)
		if sum <= 0 || !ok {
			continue
		}
		mode := m
		p.Temps = append(p.Temps, Temperature{Points: pts, Slope: round(slope, valueDigits), Mode: &mode})
		if sum > bestKWh {
			best, bestKWh = len(p.Temps)-1, sum
		}
	}
	var t Temperature
	switch {
	case best >= 0:
		t = p.Temps[best]
	default:
		slope, ok := relation(total)
		if !ok {
			return
		}
		t = Temperature{Points: total, Slope: round(slope, valueDigits)}
	}
	at := l.in.Now
	tf.Value, tf.Origin, tf.Confidence, tf.Sample, tf.UpdatedAt = t.Slope, OriginMeasured, ConfidenceMedium, len(t.Points), &at
	p.Temp = &t
}

// relation is the slope of energy per degree of the days, when there are
// enough of them over a wide enough range of temperatures.
func relation(pts []TempPoint) (float64, bool) {
	if len(pts) < MinTempDays {
		return 0, false
	}
	lo, hi := pts[0].TempC, pts[0].TempC
	for _, pt := range pts {
		lo, hi = math.Min(lo, pt.TempC), math.Max(hi, pt.TempC)
	}
	if hi-lo < MinTempSpread {
		return 0, false
	}
	return slopeOf(pts), true
}

// activityFields learns, from the activity source's observed days, the
// hours the appliance is on per day and per week, and the frequency of its
// periods of activity.
func (l *learner) activityFields(p *Profile, all []Moment) {
	baseFrom := l.from(BaseWindow)
	first := localMidnight(baseFrom, l.in.Loc)
	var hours []sample
	for _, d := range l.days {
		key := d.Format(time.DateOnly)
		c, ok := l.cov[key]
		if !ok || d.Before(first) || l.frac[key] < FullDay {
			continue
		}
		// the share of the observed time it was on, over the whole day
		day := d.AddDate(0, 0, 1).Sub(d).Hours()
		hours = append(hours, sample{float64(total(c.Active)) / float64(c.measuredMinutes()) * day, l.weight(d), d})
	}
	perDay := Field{Key: FieldActiveHoursDay, Unit: units[FieldActiveHoursDay], Origin: OriginUnknown, Confidence: ConfidenceNone, Sample: len(hours)}
	perWeek := Field{Key: FieldActiveHoursWeek, Unit: units[FieldActiveHoursWeek], Origin: OriginUnknown, Confidence: ConfidenceNone, Sample: len(hours)}
	if len(hours) > 0 {
		v, p10, p90 := wmean(hours), wquantile(hours, 0.1), wquantile(hours, 0.9)
		at := l.in.Now
		perDay.Value, perDay.Origin, perDay.UpdatedAt, perDay.Period = round(v, valueDigits), OriginMeasured, &at, periodOf(hours)
		perDay.Spread = &Spread{P10: round(p10, valueDigits), P90: round(p90, valueDigits)}
		perDay.Confidence = dayConfidence(float64(len(hours)), l.dayCoverage(len(hours), baseFrom))
		perWeek.Value, perWeek.Origin, perWeek.UpdatedAt, perWeek.Period = round(v*daysPerWeek, valueDigits), OriginMeasured, &at, perDay.Period
		perWeek.Spread = &Spread{P10: round(p10*daysPerWeek, valueDigits), P90: round(p90*daysPerWeek, valueDigits)}
		perWeek.Confidence = perDay.Confidence
	}
	p.Fields[FieldActiveHoursDay], p.Fields[FieldActiveHoursWeek] = perDay, perWeek
	p.Fields[FieldPerWeek], p.Shift = l.perWeek(all)
}

// slopeOf is the least-squares slope of energy per degree.
func slopeOf(pts []TempPoint) float64 {
	n := float64(len(pts))
	var sx, sy, sxx, sxy float64
	for _, p := range pts {
		sx += p.TempC
		sy += p.KWh
		sxx += p.TempC * p.TempC
		sxy += p.TempC * p.KWh
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0
	}
	return (n*sxy - sx*sy) / den
}

// heatmap fills the weekday × hour pattern of the base window and the usual
// starts. Starts and Active come from measured coverage only, normalised by
// its exposure: an hour that was never measured stays unknown (nil), also
// when a registration falls in it. Registered counts the registered starts
// outside measured coverage (nil where none): evidence of use, never of
// non-use.
func (l *learner) heatmap(p *Profile, base []Moment) {
	baseFrom := l.from(BaseWindow)
	var expo, activeMin, measuredMin, starts [7][24]float64
	for _, d := range l.days {
		key := d.Format(time.DateOnly)
		c, ok := l.cov[key]
		if !ok || !l.meter[key] || !d.AddDate(0, 0, 1).After(baseFrom) {
			continue
		}
		w := l.weight(d)
		wd := weekday(d)
		for h := 0; h < 24; h++ {
			expo[wd][h] += w * float64(c.Measured[h]) / 60
			measuredMin[wd][h] += w * float64(c.Measured[h])
			activeMin[wd][h] += w * float64(c.Active[h])
		}
		if l.frac[key] >= FullDay && !d.AddDate(0, 0, 1).After(l.in.Now) {
			p.Heatmap.FullDays[wd]++
		}
	}
	measured, registered := l.split(base)
	for _, m := range measured {
		lt := m.Start.In(l.in.Loc)
		starts[weekday(lt)][lt.Hour()] += l.weight(m.Start)
	}
	var counts [7][24]int
	for _, m := range registered {
		lt := m.Start.In(l.in.Loc)
		counts[weekday(lt)][lt.Hour()]++
	}
	for wd := 0; wd < 7; wd++ {
		for h := 0; h < 24; h++ {
			if n := counts[wd][h]; n > 0 {
				p.Heatmap.Registered[wd][h] = &n
			}
			if expo[wd][h] <= 0 {
				continue
			}
			s := round(starts[wd][h]/expo[wd][h], valueDigits+1)
			a := round(math.Min(1, activeMin[wd][h]/measuredMin[wd][h]), valueDigits)
			p.Heatmap.Starts[wd][h], p.Heatmap.Active[wd][h] = &s, &a
		}
	}
	p.Fields[FieldUsualStart] = l.usualStart(p, measured, registered)
}

// usualStart learns the usual start from the pattern: from the measured
// cells when any has a start, else from the registered counts. Those only
// show where use was seen, not where it was not, so a usual start from
// registrations alone has at most low confidence and never becomes a
// usual start per weekday (that needs medium).
func (l *learner) usualStart(p *Profile, measured, registered []Moment) Field {
	f := Field{Key: FieldUsualStart, Unit: "", Origin: OriginUnknown, Confidence: ConfidenceNone, Sample: len(measured)}
	if l.in.Usage != UsageCycle {
		return f
	}
	grid, src, origin := p.Heatmap.Starts, measured, OriginMeasured
	used := positive(grid)
	if len(used) == 0 {
		grid, src, origin = registeredGrid(p.Heatmap.Registered), registered, OriginDerived
		used = positive(grid)
		f.Sample = len(registered)
	}
	if len(used) == 0 {
		return f
	}
	f.Confidence = ConfidenceLow
	switch {
	case len(src) >= MinPatternHigh:
		f.Confidence = ConfidenceHigh
	case len(src) >= MinPatternMedium:
		f.Confidence = ConfidenceMedium
	}
	if origin != OriginMeasured {
		f.Confidence = minConfidence(f.Confidence, ConfidenceLow)
	}
	byCell := map[[2]int][]int{} // start minutes of the moments per cell
	for _, m := range src {
		lt := m.Start.In(l.in.Loc)
		byCell[[2]int{weekday(lt), lt.Hour()}] = append(byCell[[2]int{weekday(lt), lt.Hour()}], lt.Hour()*60+lt.Minute())
	}
	sort.Float64s(used)
	thr := used[int(math.Floor(UsualQuantile*float64(len(used)-1)))]
	usual := func(wd, h int) bool { c := grid[wd][h]; return c != nil && *c > 0 && *c >= thr }
	bw, bh, best := -1, -1, 0.0
	for wd := 0; wd < 7; wd++ {
		dayBest := -1
		for h := 0; h < 24; h++ {
			if !usual(wd, h) {
				continue
			}
			if dayBest < 0 || *grid[wd][h] > *grid[wd][dayBest] {
				dayBest = h
			}
			if *grid[wd][h] > best {
				bw, bh, best = wd, h, *grid[wd][h]
			}
		}
		if dayBest >= 0 && f.Confidence.AtLeast(ConfidenceMedium) {
			p.UsualStarts[wd] = medianMinute(byCell[[2]int{wd, dayBest}], dayBest*60)
		}
	}
	a, b := bh, bh+1
	for a > 0 && usual(bw, a-1) {
		a--
	}
	for b < 24 && usual(bw, b) {
		b++
	}
	u := Usual{Weekday: &bw, From: clockOf(medianMinute(byCell[[2]int{bw, a}], a*60)), Until: clockOf(b * 60)}
	for _, m := range src {
		lt := m.Start.In(l.in.Loc)
		if weekday(lt) != bw {
			continue
		}
		u.Of++
		if lt.Hour() >= a && lt.Hour() < b {
			u.Count++
		}
	}
	p.Usual = &u
	at := l.in.Now
	f.Value, f.Origin, f.UpdatedAt = u, origin, &at
	f.Period = &Period{From: l.from(BaseWindow), To: l.in.Now}
	return f
}

// positive are the values above zero of a pattern.
func positive(grid [7][24]*float64) []float64 {
	var out []float64
	for wd := range grid {
		for _, c := range grid[wd] {
			if c != nil && *c > 0 {
				out = append(out, *c)
			}
		}
	}
	return out
}

// registeredGrid is the pattern of the registered counts.
func registeredGrid(counts [7][24]*int) [7][24]*float64 {
	var out [7][24]*float64
	for wd := range counts {
		for h, n := range counts[wd] {
			if n != nil {
				v := float64(*n)
				out[wd][h] = &v
			}
		}
	}
	return out
}

// medianMinute is the median of minutes of the day on a quarter hour;
// fallback when there are none.
func medianMinute(ms []int, fallback int) int {
	if len(ms) == 0 {
		return fallback
	}
	s := append([]int(nil), ms...)
	sort.Ints(s)
	q := int(QuarterStep / time.Minute)
	return s[len(s)/2] / q * q
}

// weekday is 0 for Monday .. 6 for Sunday.
func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// months fills the use per local month of the last MonthsShown months; the
// coverage is measured coverage only.
func (l *learner) months(p *Profile, all []Moment) {
	now := l.in.Now.In(l.in.Loc)
	first := time.Date(now.Year(), now.Month()-MonthsShown+1, 1, 0, 0, 0, 0, l.in.Loc)
	for i := 0; i < MonthsShown; i++ {
		ms := first.AddDate(0, i, 0)
		me := ms.AddDate(0, 1, 0)
		end := minTime(me, l.in.Now)
		span := end.Sub(ms).Hours() / 24
		obs := l.observedDays(ms, end)
		m := Month{Month: ms.Format("2006-01")}
		if span > 0 {
			m.Coverage = round(math.Min(1, obs/span), valueDigits)
		}
		m.Complete = !me.After(l.in.Now) && m.Coverage >= FullDay
		if obs > 0 {
			p.Why.MonthsCovered++
		}
		n, kwh, known := 0, 0.0, false
		cycle := l.in.Usage == UsageCycle
		if cycle || l.in.Activity {
			// the registered moments count too: a month with registrations
			// alone shows them with coverage 0, so never as complete
			for _, mo := range all {
				if !mo.Start.Before(ms) && mo.Start.Before(me) {
					n++
					if cycle && mo.KWh != nil {
						kwh += *mo.KWh
						known = true
					}
				}
			}
			if obs > 0 || n > 0 {
				m.Count = &n
			}
		}
		if !cycle {
			// the energy of the days its own meter measured
			for d := ms; d.Before(end); d = d.AddDate(0, 0, 1) {
				if c, ok := l.cov[d.Format(time.DateOnly)]; ok && c.meteredMinutes() > 0 {
					kwh += c.KWh
					known = true
				}
			}
		}
		if known {
			v := round(kwh, valueDigits)
			m.KWh = &v
		}
		p.Months = append(p.Months, m)
	}
}

// why explains the profile.
func (l *learner) why(p *Profile, all []Moment) {
	now := l.in.Now
	baseFrom := l.from(BaseWindow)
	w := &p.Why
	w.From, w.To, w.StandbyW = &baseFrom, &now, l.in.StandbyW
	w.Usable = p.Cycles
	switch {
	case l.in.Activity:
		w.Usable = p.Fields[FieldActiveHoursDay].Sample
	case l.in.Usage != UsageCycle:
		w.Usable = p.Fields[FieldKWhPerDay].Sample
	}
	if span := l.spanDays(baseFrom, now); span > 0 {
		w.Coverage = round(math.Min(1, p.Days/span), valueDigits)
	}
	for key, c := range l.cov {
		if d, err := time.ParseInLocation(time.DateOnly, key, l.in.Loc); err == nil && !d.Before(localMidnight(baseFrom, l.in.Loc)) {
			w.DroppedGaps += c.Dropped
		}
	}
	for _, m := range l.within(all, baseFrom) {
		if m.Measured || m.Kind == StateCorrected {
			continue
		}
		lt := m.Start.In(l.in.Loc)
		if c, ok := l.cov[dayOf(m.Start, l.in.Loc)]; ok && c.Measured[lt.Hour()] > 0 {
			w.Unmeasured++
		}
	}
	for _, e := range l.in.Events {
		if e.Orphan && !e.Start.Before(baseFrom) {
			w.Orphans++
		}
	}
	w.Rule = ruleText(l.in.Type, l.in.Usage, l.in.StandbyW, l.in.Activity)
}

// ruleText is the detection rule in words.
func ruleText(t Type, u Usage, standbyW *float64, activity bool) string {
	if activity {
		return fmt.Sprintf("Een gebruiksperiode loopt zolang de bron van activiteit aan staat; een meetgat van meer dan %d keer het meetinterval "+
			"splitst haar en telt als onbekend. Verwarmen en koelen worden gescheiden met de modus tijdens het aan staan. "+
			"Energie komt alleen van een eigen meter; zonder meter is het verbruik een aanname uit het vermogen en de uren aan.", plugin.OnGapFactor)
	}
	sb := "het sluimerverbruik"
	if standbyW != nil {
		sb = fmt.Sprintf("het sluimerverbruik (ca. %.0f W)", *standbyW)
	}
	switch u {
	case UsageCycle:
		s := "Een cyclus loopt van het eerste kwartier boven " + sb + " tot het eerste kwartier zonder verbruik"
		if mp := MaxPause(t); mp > 0 {
			s += fmt.Sprintf("; een pauze van hoogstens %d minuten zonder stilstand hoort erbij (alleen met minuutmetingen)", int(mp/time.Minute))
		}
		return s + ". Een cyclus met een meetgat telt niet mee."
	case UsageVariable:
		return "Verbruik per dag uit volledig gemeten dagen; een kwartier boven " + sb + " telt als actief. Verwarmen en koelen worden niet gescheiden zonder gemeten modus."
	}
	return "Verbruik per dag uit volledig gemeten dagen; een kwartier boven " + sb + " telt als actief."
}

// wquantile is the weighted quantile q of the samples.
func wquantile(ss []sample, q float64) float64 {
	s := append([]sample(nil), ss...)
	sort.SliceStable(s, func(i, j int) bool { return s[i].v < s[j].v })
	total := 0.0
	for _, x := range s {
		total += x.w
	}
	if total <= 0 {
		return s[len(s)/2].v
	}
	acc := 0.0
	for _, x := range s {
		acc += x.w
		if acc >= q*total {
			return x.v
		}
	}
	return s[len(s)-1].v
}

func wmean(ss []sample) float64 {
	var sw, sv float64
	for _, s := range ss {
		sw += s.w
		sv += s.w * s.v
	}
	if sw == 0 {
		return 0
	}
	return sv / sw
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
