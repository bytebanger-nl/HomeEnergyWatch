package advice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// settingKey is the settings-table key of the advice settings (one JSON value).
const settingKey = "advice"

// Env is what the advice reads: the cost calculator, the energy meter the
// caller resolved, the appliances with their published profiles (one read,
// no measurements), devices and the user's feedback.
type Env struct {
	Forecast prices.Outlook
	Calc     *costs.Calculator
	Meter    string // the P1 meter whose net-metering position prices the energy
	// Appliances returns the appliances with their effective profiles.
	Appliances func(ctx context.Context) ([]appliance.Effective, error)
	// Device looks a device up (nil: device links are not checked).
	Device Devices
	// Feedback returns the user's verdicts by appliance id and day from day
	// on (nil: none).
	Feedback func(ctx context.Context, day string) (map[string]string, error)
	// Climate is the thermal zones of the climate advice (nil: none).
	Climate Climate
	// Log receives what degrades the advice without failing it (nil:
	// slog.Default).
	Log *slog.Logger
}

func (e Env) log() *slog.Logger {
	if e.Log == nil {
		return slog.Default()
	}
	return e.Log
}

// saveMu makes the check of the revision and the write one step.
var saveMu sync.Mutex

// ErrChanged means the settings were saved by someone else since the caller
// read them: the caller reloads and does not overwrite the change.
var ErrChanged = errors.New("instellingen zijn intussen gewijzigd; laad opnieuw")

// revisionOf is the revision of a stored settings JSON: a hash, so a save can
// say which version it was made from.
func revisionOf(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Stored is a settings value with the revision of its stored JSON. Settings
// and revision always come from the same stored value.
type Stored struct {
	Settings Settings `json:"settings"`
	Revision string   `json:"revision"`
}

// LoadStored reads the settings and their revision in one read. None saved
// gives the empty settings.
func LoadStored(ctx context.Context, st *store.Store) (Stored, error) {
	raw, err := st.Setting(ctx, settingKey)
	if err != nil {
		return Stored{}, err
	}
	return decodeStored(raw)
}

func decodeStored(raw string) (Stored, error) {
	s := Stored{Revision: revisionOf(raw)}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.Settings); err != nil {
			return Stored{}, err
		}
	}
	return s, nil
}

// SaveStored validates set against the stored settings and stores it. base is
// the revision the caller read: when the stored settings differ, ErrChanged.
// Profiles are never stored (the appliances own them); until the #143
// profiles are migrated, the stored ones are kept as they are, so a save
// before a successful migration loses none. The check, the
// validation and the write are one step under saveMu. It returns the value written, with its revision, read
// back from the same bytes.
func SaveStored(ctx context.Context, st *store.Store, base string, set Settings, dev Devices) (Stored, error) {
	saveMu.Lock()
	defer saveMu.Unlock()
	cur, err := LoadStored(ctx, st)
	if err != nil {
		return Stored{}, err
	}
	if base != cur.Revision {
		return Stored{}, ErrChanged
	}
	set.Profiles = nil // the appliances own the profiles now
	if done, err := st.Setting(ctx, migratedKey); err != nil {
		return Stored{}, err
	} else if done != migratedFlag {
		set.Profiles = cur.Settings.Profiles
	}
	set.keepDefaults(cur.Settings)
	if err := set.Validate(cur.Settings, dev); err != nil {
		return Stored{}, InvalidError{err}
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return Stored{}, err
	}
	if err := st.SaveSetting(ctx, settingKey, string(raw)); err != nil {
		return Stored{}, err
	}
	return decodeStored(string(raw))
}

// InvalidError means the settings were refused by validation (the user's input).
type InvalidError struct{ Err error }

func (e InvalidError) Error() string { return e.Err.Error() }
func (e InvalidError) Unwrap() error { return e.Err }

// batteryMissing are the data a battery or solar advice would need and that
// the gateway does not have: nothing is assumed for them.
var batteryMissing = []string{
	"laadtoestand (SOC) van de batterij",
	"rendement laden en ontladen",
	"vermogensgrenzen van de batterij",
	"slijtagekosten per kWh",
	"exportcontract en salderingsregels voor zonne-energie",
}

// Result is the advice at one moment. It is valid until ValidUntil, the next
// quarter hour: after that it is recomputed, and must not be shown as current.
type Result struct {
	Forecast *ForecastInfo `json:"forecast,omitempty"`
	Week     []PriceDay    `json:"week,omitempty"`
	// ImportOnly is the assumption the costs rest on: the meter takes power from
	// the grid only. Without it every cost is a scenario.
	ImportOnly bool      `json:"import_only"`
	Now        time.Time `json:"now"`
	ValidUntil time.Time `json:"valid_until"`
	Timezone   string    `json:"timezone"` // IANA name of the zone times and days are in
	// PricesKnownTo: the first moment from now without a known price; nil when
	// every price up to the horizon is known.
	PricesKnownTo *time.Time      `json:"prices_known_to,omitempty"`
	Profiles      []ProfileAdvice `json:"profiles"`
	// Heating compares gas with a heat pump over the gas day HeatingFrom to
	// HeatingTo (the gas day that contains now), as a scenario for an even heat
	// demand over that day.
	Heating       *Heating      `json:"heating,omitempty"`
	HeatingStatus string        `json:"heating_status"` // ok, no_assumptions, no_prices
	HeatingFrom   time.Time     `json:"heating_from"`
	HeatingTo     time.Time     `json:"heating_to"`
	Battery       BatteryStatus `json:"battery"`
	// AppliancesLearning counts the appliances whose profile is still being
	// built; StatusCounts counts the appliances per status.
	AppliancesLearning int            `json:"appliances_learning"`
	StatusCounts       map[string]int `json:"status_counts"`
	// Climate is the climate advice per thermal zone (#181): the prognosis
	// with the own schedule, and a saving advice where the gate allows.
	Climate []ClimateAdvice `json:"climate"`
	// ClimateStatus is "ok", or "error" when the climate advice failed: then
	// Climate is empty, ClimateReason says so and the rest of the advice
	// stands.
	ClimateStatus string `json:"climate_status"`
	ClimateReason string `json:"climate_reason,omitempty"`
}

// Climate status of a Result.
const (
	ClimateStatusOK    = "ok"
	ClimateStatusError = "error"
)

// BatteryStatus says battery and solar advice is not available, and what is missing.
type BatteryStatus struct {
	Status  string   `json:"status"` // always "niet_beschikbaar"
	Missing []string `json:"missing"`
}

// PriceSource says what the amounts of a profile rest on.
type PriceSource struct {
	Contracts     []string  `json:"contracts"`      // contracts that apply in the horizon
	Market        string    `json:"market"`         // "dag-vooruit NL" with a dynamic contract, else "vast tarief"
	KnownQuarters int       `json:"known_quarters"` // quarter hours with a known price
	TotalQuarters int       `json:"total_quarters"`
	KnownTo       time.Time `json:"known_to"`
	// Basis: the energy of the run as import at the contract prices, netted
	// against this year's feed-in where the meter says so. Without fixed costs.
	Basis string `json:"basis"`
}

// Estimate is the learned run of an appliance with a meter: its energy, the
// usable cycles it rests on, their duration, the coverage and the period.
type Estimate struct {
	KWhPerRun    float64   `json:"kwh_per_run"`
	Runs         int       `json:"runs"`
	RunMinutes   int       `json:"run_minutes"`
	Coverage     float64   `json:"coverage"`
	MeasuredFrom time.Time `json:"measured_from"`
	MeasuredTo   time.Time `json:"measured_to"`
}

// EnergySource says where a profile's energy comes from.
type EnergySource struct {
	Kind       string    `json:"kind"`                // manual, measured, derived, default
	DeviceID   string    `json:"device_id,omitempty"` // linked devices
	DeviceName string    `json:"device_name,omitempty"`
	KWhPerRun  float64   `json:"kwh_per_run"`
	Estimate   *Estimate `json:"estimate,omitempty"`
}

// Statuses of a profile's advice.
const (
	StatusOK               = "ok"
	StatusInsufficientData = "insufficient_data" // energy or duration not known well enough yet
	StatusDeviceMissing    = "device_missing"    // the linked meter is gone or cannot be linked
	StatusNoShift          = "no_shift"          // continuous or variable use: no shift is advised
	StatusNotShiftable     = "not_shiftable"     // the user does not allow a shift
)

// ApplianceRef names the appliance of an advice.
type ApplianceRef struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Icon string `json:"icon"`
}

// UsualRef is the usual moment of an appliance: a clock range on a weekday
// (nil: every day), with how many starts fell in it of how many that day.
type UsualRef struct {
	Start   string `json:"start"`
	End     string `json:"end"`
	Weekday *int   `json:"weekday"`
	Count   int    `json:"count"`
	Of      int    `json:"of"`
}

// ProfileAdvice is the advice for one appliance. Profile is its #143 form;
// Status says whether there is an advice and Reason why not.
type ProfileAdvice struct {
	Profile      Profile      `json:"profile"`
	Status       string       `json:"status"`
	Reason       string       `json:"reason,omitempty"`
	Energy       EnergySource `json:"energy"`
	DecidedUntil time.Time    `json:"decided_until"`
	Days         []DayAdvice  `json:"days"`
	Price        PriceSource  `json:"price"`
	Appliance    ApplianceRef `json:"appliance"`
	Confidence   string       `json:"confidence"`
	Usual        *UsualRef    `json:"usual"`
	// MinSavingEUR is the threshold a shift must save (the appliance's own,
	// else the default); left out for an appliance without an advice.
	MinSavingEUR float64 `json:"min_saving_eur,omitempty"`
}

// Build computes the advice at now from one price set: every profile and the
// heating comparison read the same contracts, market prices and measurements.
func Build(ctx context.Context, env Env, set Settings, now time.Time, loc *time.Location) (*Result, error) {
	start := ceilQuarter(now)
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	days := []time.Time{today, today.AddDate(0, 0, 1)}
	// Prices through the last overnight run and back to the
	// start of the gas day (heating compares the gas day)
	if set.RuneFlow {
		for len(days) <= prices.ForecastDays {
			days = append(days, today.AddDate(0, 0, len(days)))
		}
	}
	end := today.AddDate(0, 0, len(days)+1)
	gasFrom := gasDayStart(now, loc)
	gasTo := gasFrom.AddDate(0, 0, 1)
	from := start
	if gasFrom.Before(from) {
		from = gasFrom
	}
	prices, err := env.Calc.PriceSet(ctx, env.Meter, from, end, set.ImportOnly)
	if err != nil {
		return nil, err
	}

	res := &Result{ImportOnly: set.ImportOnly, Now: now, ValidUntil: start.Add(costs.SlotStep), Timezone: loc.String(), Profiles: []ProfileAdvice{},
		Battery: BatteryStatus{Status: "niet_beschikbaar", Missing: batteryMissing}, HeatingFrom: gasFrom, HeatingTo: gasTo}
	if set.RuneFlow {
		res.Forecast = NewForecastInfo(env.Forecast, now)
		if r := env.Forecast.Release; r.Fresh(now) {
			prices = prices.WithForecast(r, now)
			if expiry := r.Expires(); expiry.Before(res.ValidUntil) {
				res.ValidUntil = expiry
			}
		}
	}
	var upcoming []costs.QuarterPrice
	for _, q := range prices.Quarters() {
		if !q.Start.Before(start) {
			upcoming = append(upcoming, q)
		}
	}
	res.PricesKnownTo = firstUnknown(upcoming)
	res.Week = priceDays(days, upcoming, prices, set.Heating)
	// Keep today and tomorrow available as before. Do not offer uncovered
	// trailing days. A partial final day still has its own coverage and gaps.
	for len(days) > 2 && res.Week[len(days)-1].Known == 0 {
		days = days[:len(days)-1]
		res.Week = res.Week[:len(days)]
	}

	apps, err := env.Appliances(ctx)
	if err != nil {
		return nil, err
	}
	var feedback map[string]string
	if env.Feedback != nil {
		if feedback, err = env.Feedback(ctx, days[0].Format("2006-01-02")); err != nil {
			return nil, err
		}
	}
	res.StatusCounts = map[string]int{}
	for _, e := range apps {
		res.StatusCounts[e.Status]++
		if e.Progress != nil {
			res.AppliancesLearning++
		}
		pa := profileAdvice(env, e, set.DefaultSaving(), prices, upcoming, days, now, loc)
		for i := range pa.Days {
			if v, ok := feedback[e.Config.ID+"|"+pa.Days[i].Day]; ok {
				pa.Days[i].Feedback = &v
			}
		}
		res.Profiles = append(res.Profiles, pa)
	}
	res.HeatingStatus = "no_assumptions"
	if set.Heating != nil {
		res.Heating, res.HeatingStatus = heating(prices, *set.Heating, gasFrom, gasTo)
	}
	res.Climate, res.ClimateStatus = []ClimateAdvice{}, ClimateStatusOK
	if env.Climate != nil {
		climate, err := climateAdvice(ctx, env, set, prices, now, loc)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			// the climate advice fails alone: the appliances keep theirs
			env.log().Warn("klimaatadvies niet berekend", "err", err)
			res.ClimateStatus, res.ClimateReason = ClimateStatusError, "Het klimaatadvies kon niet worden berekend."
		default:
			res.Climate = climate
		}
	}
	return res, nil
}

// profileAdvice decides one appliance from its effective profile: its
// energy, duration and shape with their uncertainty, and its runs on the
// days in days.
func profileAdvice(env Env, e appliance.Effective, minSaving float64, prices costs.PriceSet, upcoming []costs.QuarterPrice, days []time.Time, now time.Time, loc *time.Location) ProfileAdvice {
	c := e.Config
	p := derivedProfile(c)
	pa := ProfileAdvice{Profile: p, Status: StatusOK, Price: priceSource(upcoming),
		Appliance: ApplianceRef{ID: c.ID, Type: string(c.Type), Icon: e.Info.Icon}, Confidence: string(e.Confidence)}
	if u := e.Usual; u != nil {
		pa.Usual = &UsualRef{Start: u.From, End: u.Until, Weekday: u.Weekday, Count: u.Count, Of: u.Of}
	}
	pa.Energy = EnergySource{Kind: string(e.Energy.Origin), KWhPerRun: e.Energy.P50}
	if e.Source != nil {
		pa.Energy.DeviceID = e.Source.DeviceID
	}
	refuse := func(status, reason string) ProfileAdvice {
		pa.Status, pa.Reason, pa.Days = status, reason, noDays(days, loc)
		return pa
	}
	if e.Source != nil && !e.Source.Shared {
		info, ok := DeviceInfo{}, false
		if env.Device != nil {
			info, ok = env.Device(e.Source.DeviceID)
		}
		if !ok || (info.Kind != "socket" && info.Kind != "kwh") {
			return refuse(StatusDeviceMissing, "de gekoppelde meter bestaat niet meer of kan niet gekoppeld worden; kies hem opnieuw")
		}
		pa.Energy.DeviceName = info.Name
	}
	switch {
	case c.Usage == appliance.UsageVariable:
		return refuse(StatusNoShift, "Eerder of later verwarmen of koelen adviseren we niet: daarvoor ontbreken comfortgrenzen en het warmteverlies van de woning.")
	case c.Usage == appliance.UsageContinuous:
		return refuse(StatusNoShift, "Voor continu verbruik geven we geen verschuifadvies.")
	case !c.Flex.Shiftable:
		pa.Status, pa.Reason = StatusNotShiftable, "Verschuiven staat uit voor dit apparaat."
		pa.Days = usualDays(e, minSaving, prices, days, now, loc)
		return pa
	case !e.Energy.Known || !e.Duration.Known:
		return refuse(StatusInsufficientData, insufficientReason(e))
	case !withinBounds(e):
		return refuse(StatusInsufficientData, "de energie per cyclus ligt buiten de grenzen (200 kWh, 50 kW)")
	}
	if e.Energy.Origin == appliance.OriginMeasured && e.Profile != nil {
		est := Estimate{KWhPerRun: e.Energy.P50, Runs: e.Cycles, RunMinutes: int(e.Duration.P50), Coverage: e.Profile.Why.Coverage}
		if w := e.Profile.Why; w.From != nil && w.To != nil {
			est.MeasuredFrom, est.MeasuredTo = *w.From, *w.To
		}
		for _, f := range e.Fields {
			if f.Key == appliance.FieldEnergy && f.Period != nil {
				est.MeasuredFrom, est.MeasuredTo = f.Period.From, f.Period.To
			}
		}
		pa.Energy.Estimate = &est
	}
	if pa.Profile.DurationMin == 0 {
		pa.Profile.DurationMin = int(e.Duration.P50)
	}
	job := jobOf(e, minSaving)
	pa.MinSavingEUR = job.MinSaving
	out := Plan(job, prices, days, now, loc)
	pa.DecidedUntil, pa.Days = out.DecidedUntil, out.Days
	return pa
}

// withinBounds reports whether the energy and power of a cycle are
// plausible enough to price.
func withinBounds(e appliance.Effective) bool {
	return e.Energy.P90 <= appliance.MaxEnergyKWh && e.Energy.P90*60/math.Max(e.Duration.P10, float64(ClockStep/time.Minute)) <= appliance.MaxPowerKW
}

// usualDays are the days of an appliance the user does not let shift: only
// its usual start per day, priced by the same Plan when the energy and
// duration are known (Reference, only when it is the usual start), never a
// best run, a saving or an earliest reference: no shift, no invented time.
func usualDays(e appliance.Effective, minSaving float64, prices costs.PriceSet, days []time.Time, now time.Time, loc *time.Location) []DayAdvice {
	j := jobOf(e, minSaving)
	if !e.Energy.Known || !e.Duration.Known || !withinBounds(e) {
		out := noDays(days, loc)
		j.Quarters = [3]int{} // no duration: the start only
		for i, d := range days {
			out[i].Usual = j.usualOn(d, ceilQuarter(now), 0, "", loc)
		}
		return out
	}
	plan := Plan(j, prices, days, now, loc)
	out := make([]DayAdvice, 0, len(plan.Days))
	for _, d := range plan.Days {
		u := DayAdvice{Day: d.Day, Reason: ReasonNoFeasible, Usual: d.Usual, Forecast: d.Forecast, Provisional: d.Provisional}
		if d.ReferenceKind == RefUsual {
			u.Reason, u.Reference, u.ReferenceKind = ReasonOK, d.Reference, RefUsual
		}
		out = append(out, u)
	}
	return out
}

// insufficientReason says what is missing to advise an appliance.
func insufficientReason(e appliance.Effective) string {
	if e.Status == appliance.StatusRelearning {
		return "het profiel wordt opnieuw geanalyseerd na een wijziging"
	}
	if pr := e.Progress; pr != nil {
		return fmt.Sprintf("profiel in opbouw: %d van minstens %d bruikbare %s", pr.Usable, pr.Needed, pr.Unit)
	}
	if !e.Energy.Known {
		return "de energie per cyclus is onbekend; vul een waarde in of koppel een meter"
	}
	return "de duur van een cyclus is onbekend; vul een duur in"
}

// jobOf is the job of an appliance; minSaving is the threshold when the
// appliance has none of its own. Its run lengths are whole quarter hours,
// rounded up (appliance.QuartersFor).
func jobOf(e appliance.Effective, minSaving float64) Job {
	c := e.Config
	j := Job{
		Energy:   [3]float64{e.Energy.P10, e.Energy.P50, e.Energy.P90},
		Quarters: [3]int{appliance.QuartersFor(e.Duration.P10), appliance.QuartersFor(e.Duration.P50), appliance.QuartersFor(e.Duration.P90)},
		Shapes:   e.Shapes, Windows: c.Manual.Windows, QuietFrom: c.Flex.QuietFrom, QuietUntil: c.Flex.QuietUntil,
		Deadline: c.Flex.Deadline, MinSaving: minSaving, UsualStarts: e.UsualStarts,
	}
	if c.MinSavingEUR != nil && *c.MinSavingEUR > 0 {
		j.MinSaving = *c.MinSavingEUR
	}
	if d := c.Flex.MaxDelayMin; d != nil {
		delay := time.Duration(*d) * time.Minute
		j.MaxDelay = &delay
	}
	if e.Usual != nil && e.Profile != nil {
		j.NotUsed = notUsed(e.UsualStarts, e.Profile.Heatmap)
	}
	return j
}

// notUsed marks the weekdays without a usual start on which the pattern
// was measured on at least appliance.MinWeekdayDays whole days and shows no
// start at all, measured or registered. Only called for a profile whose
// usual start was learned from measurements with at least medium
// confidence (Effective.Usual).
func notUsed(usual [7]int, h appliance.Heatmap) [7]bool {
	var out [7]bool
	for wd := range out {
		if usual[wd] != noUsual {
			continue
		}
		measured, started := false, false
		for hr := range h.Starts[wd] {
			if c := h.Starts[wd][hr]; c != nil {
				measured = true
				started = started || *c > 0
			}
			started = started || h.Registered[wd][hr] != nil
		}
		out[wd] = measured && !started && h.FullDays[wd] >= appliance.MinWeekdayDays
	}
	return out
}

func noDays(days []time.Time, loc *time.Location) []DayAdvice {
	out := make([]DayAdvice, 0, len(days))
	for _, d := range days {
		out = append(out, DayAdvice{Day: d.In(loc).Format("2006-01-02"), Reason: ReasonNoFeasible})
	}
	return out
}

// priceSource names the contracts and the price coverage of the horizon.
func priceSource(upcoming []costs.QuarterPrice) PriceSource {
	ps := PriceSource{Market: "vast tarief", Basis: "import, met saldering waar de meter die telt"}
	seen := map[string]bool{}
	for _, q := range upcoming {
		ps.TotalQuarters++
		if q.Known {
			ps.KnownQuarters++
		}
		if q.Dynamic && ps.Market == "vast tarief" {
			ps.Market = "dag-vooruit NL"
		}
		if q.Forecast {
			ps.Market = "dag-vooruit NL en RuneFlow (uurgemiddelden)"
		}
		if q.Contract != "" && !seen[q.Contract] {
			seen[q.Contract] = true
			ps.Contracts = append(ps.Contracts, q.Contract)
		}
	}
	switch {
	case firstUnknown(upcoming) != nil:
		ps.KnownTo = *firstUnknown(upcoming)
	case len(upcoming) > 0:
		ps.KnownTo = upcoming[len(upcoming)-1].Start.Add(costs.SlotStep)
	}
	if len(ps.Contracts) == 0 {
		ps.Market = "onbekend"
	}
	return ps
}

// firstUnknown is the start of the first quarter hour without a known price,
// nil when all are known.
func firstUnknown(qs []costs.QuarterPrice) *time.Time {
	for _, q := range qs {
		if !q.Known {
			at := q.Start
			return &at
		}
	}
	return nil
}

// gasDayStart is the start of the gas day that contains t: 06:00 local time.
func gasDayStart(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	s := time.Date(l.Year(), l.Month(), l.Day(), 6, 0, 0, 0, loc)
	if l.Hour() < 6 {
		s = s.AddDate(0, 0, -1)
	}
	return s
}

// heating compares gas with the heat pump over [from, to), one period for both:
// the electricity price averaged over the quarter hours of the period, and the
// gas price averaged over its hours (a contract change inside the gas day
// therefore counts in both). Without a gas price, or without a known
// electricity price for every quarter hour, there is no comparison.
func heating(prices costs.PriceSet, a HeatingAssumptions, from, to time.Time) (*Heating, string) {
	var gasSum float64
	gasN := 0
	for t := from; t.Before(to); t = t.Add(time.Hour) {
		g, ok := prices.Gas(t)
		if !ok {
			return nil, "no_prices" // no gas contract or no gas price for that hour
		}
		gasSum += g
		gasN++
	}
	var elecSum float64
	elecN := 0
	forecast := false
	contracts := map[int64]bool{}
	for _, q := range prices.Quarters() {
		if q.Start.Before(from) || !q.Start.Before(to) {
			continue
		}
		if !q.Known {
			return nil, "no_prices"
		}
		forecast = forecast || q.Forecast
		elecSum += q.EURPerKWh
		elecN++
		contracts[q.ContractID] = true
	}
	if elecN == 0 || gasN == 0 {
		return nil, "no_prices"
	}
	h := CompareHeating(HeatingPrices{GasEURPerM3: gasSum / float64(gasN), ElecEURPerKWh: elecSum / float64(elecN)}, a)
	h.Forecast = forecast
	h.ContractSwitch = len(contracts) > 1
	return &h, "ok"
}
