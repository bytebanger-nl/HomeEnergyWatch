package advice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// settingKey is the settings-table key of the advice settings (one JSON value).
const settingKey = "advice"

// Env is what the advice reads: the cost calculator, the energy meter the
// caller resolved, the measured quarter hours of linked devices and devices.
type Env struct {
	Calc  *costs.Calculator
	Meter string // the P1 meter whose net-metering position prices the energy
	// Quarters returns the measured quarter hours of a device in [from, to).
	Quarters func(ctx context.Context, deviceID string, from, to time.Time) ([]store.Quarter, error)
	// Device looks a device up (nil: device links are not checked).
	Device Devices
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
	s := Stored{Settings: Settings{Profiles: []Profile{}}, Revision: revisionOf(raw)}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.Settings); err != nil {
			return Stored{}, err
		}
		if s.Settings.Profiles == nil {
			s.Settings.Profiles = []Profile{}
		}
	}
	return s, nil
}

// SaveStored validates set against the stored settings and stores it. base is
// the revision the caller read: when the stored settings differ, ErrChanged.
// Profiles without an id get one. The check, the validation and the write are
// one step under saveMu. It returns the value written, with its revision, read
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
	if set.Profiles == nil {
		set.Profiles = []Profile{}
	}
	for i := range set.Profiles {
		if set.Profiles[i].ID == "" {
			id, err := newID()
			if err != nil {
				return Stored{}, err
			}
			set.Profiles[i].ID = id
		}
	}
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

// newID is a random profile id.
func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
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
}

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

// EnergySource says where a profile's energy comes from.
type EnergySource struct {
	Kind       string    `json:"kind"`                // manual, measured
	DeviceID   string    `json:"device_id,omitempty"` // linked devices
	DeviceName string    `json:"device_name,omitempty"`
	KWhPerRun  float64   `json:"kwh_per_run"`
	Estimate   *Estimate `json:"estimate,omitempty"`
}

// ProfileAdvice is the advice for one profile. Status: ok, insufficient_data
// (a linked device has too few measured runs; Reason says why) or
// device_missing (the linked device is gone or cannot be linked).
type ProfileAdvice struct {
	Profile      Profile      `json:"profile"`
	Status       string       `json:"status"`
	Reason       string       `json:"reason,omitempty"`
	Energy       EnergySource `json:"energy"`
	DecidedUntil time.Time    `json:"decided_until"`
	Days         []DayAdvice  `json:"days"`
	Price        PriceSource  `json:"price"`
}

// Build computes the advice at now from one price set: every profile and the
// heating comparison read the same contracts, market prices and measurements.
func Build(ctx context.Context, env Env, set Settings, now time.Time, loc *time.Location) (*Result, error) {
	start := ceilQuarter(now)
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	days := []time.Time{today, today.AddDate(0, 0, 1)}
	// prices to the last moment a run of tomorrow can end, and back to the
	// start of the gas day (heating compares the gas day)
	end := today.AddDate(0, 0, 3)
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
	var upcoming []costs.QuarterPrice
	for _, q := range prices.Quarters() {
		if !q.Start.Before(start) {
			upcoming = append(upcoming, q)
		}
	}
	res.PricesKnownTo = firstUnknown(upcoming)

	for _, p := range set.Profiles {
		pa, err := profileAdvice(ctx, env, p, prices, upcoming, days, now, loc)
		if err != nil {
			return nil, err
		}
		res.Profiles = append(res.Profiles, pa)
	}
	res.HeatingStatus = "no_assumptions"
	if set.Heating != nil {
		res.Heating, res.HeatingStatus = heating(prices, *set.Heating, gasFrom, gasTo)
	}
	return res, nil
}

// profileAdvice decides one profile: its energy (given, or measured for a linked
// device) and its runs on the days in days.
func profileAdvice(ctx context.Context, env Env, p Profile, prices costs.PriceSet, upcoming []costs.QuarterPrice, days []time.Time, now time.Time, loc *time.Location) (ProfileAdvice, error) {
	pa := ProfileAdvice{Profile: p, Status: "ok", Price: priceSource(upcoming)}
	planned := p
	if p.DeviceID == "" {
		pa.Energy = EnergySource{Kind: "manual", KWhPerRun: p.Energy()}
	} else {
		pa.Energy = EnergySource{Kind: "measured", DeviceID: p.DeviceID}
		info, ok := DeviceInfo{}, false
		if env.Device != nil {
			info, ok = env.Device(p.DeviceID)
		}
		if !ok || !linkable[info.Kind] {
			pa.Status, pa.Reason = "device_missing", "het gekoppelde apparaat bestaat niet meer of kan niet gekoppeld worden; kies het opnieuw"
			pa.Days = noDays(days, loc)
			return pa, nil
		}
		pa.Energy.DeviceName = info.Name
		from := now.AddDate(0, 0, -MeasureDays)
		qs, err := env.Quarters(ctx, p.DeviceID, from, now)
		if err != nil {
			return pa, err
		}
		est, reason := EstimateRun(qs, p.DurationMin, from, now)
		if reason == "" && (est.KWhPerRun > MaxEnergyKWh || est.KWhPerRun*60/float64(p.DurationMin) > MaxPowerKW) {
			reason = "de gemeten energie per run ligt buiten de grenzen (200 kWh, 50 kW)"
		}
		if reason != "" {
			pa.Status, pa.Reason = "insufficient_data", reason
			pa.Days = noDays(days, loc)
			return pa, nil
		}
		pa.Energy.KWhPerRun = est.KWhPerRun
		pa.Energy.Estimate = &est
		planned.EnergyKWh, planned.PowerKW = est.KWhPerRun, 0
	}
	out := Plan(planned, prices, days, now, loc)
	pa.DecidedUntil, pa.Days = out.DecidedUntil, out.Days
	return pa, nil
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
		if q.Dynamic {
			ps.Market = "dag-vooruit NL"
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
	contracts := map[int64]bool{}
	for _, q := range prices.Quarters() {
		if q.Start.Before(from) || !q.Start.Before(to) {
			continue
		}
		if !q.Known {
			return nil, "no_prices"
		}
		elecSum += q.EURPerKWh
		elecN++
		contracts[q.ContractID] = true
	}
	if elecN == 0 || gasN == 0 {
		return nil, "no_prices"
	}
	h := CompareHeating(HeatingPrices{GasEURPerM3: gasSum / float64(gasN), ElecEURPerKWh: elecSum / float64(elecN)}, a)
	h.ContractSwitch = len(contracts) > 1
	return &h, "ok"
}
