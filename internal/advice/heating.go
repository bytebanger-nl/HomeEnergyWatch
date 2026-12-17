package advice

import "math"

// HeatingPrices are the prices of one comparison: the gas price per m³ and the
// electricity price per kWh, both from the same price set and the same period.
type HeatingPrices struct {
	GasEURPerM3   float64 `json:"gas_eur_per_m3"`
	ElecEURPerKWh float64 `json:"elec_eur_per_kwh"`
}

// Case is the verdict under one set of assumptions: the user's figures with
// one of them moved by a sensitivity step.
type Case struct {
	Label   string  `json:"label"`
	COP     float64 `json:"cop"`
	Boiler  float64 `json:"boiler_efficiency"`
	Verdict string  `json:"verdict"`
}

// Heating is the comparison of gas and a heat pump per useful kWh of heat.
type Heating struct {
	Forecast            bool    `json:"forecast,omitempty"`
	GasEURPerUsefulKWh  float64 `json:"gas_eur_per_useful_kwh"`
	PumpEURPerUsefulKWh float64 `json:"pump_eur_per_useful_kwh"`
	// BreakevenElecEUR is the electricity price at which both cost the same
	// with the given COP and boiler efficiency.
	BreakevenElecEUR float64 `json:"breakeven_elec_eur"`
	// BreakevenCOP is the COP at which both cost the same at these prices. Nil
	// when it has no meaning: a free gas or a non-positive electricity price.
	BreakevenCOP *float64 `json:"breakeven_cop"`
	Verdict      string   `json:"verdict"`
	// ContractSwitch: the gas day has more than one contract, so the prices
	// are averages over it.
	ContractSwitch bool               `json:"contract_switch"`
	Cases          []Case             `json:"cases"`
	Assumptions    HeatingAssumptions `json:"assumptions"`
	Prices         HeatingPrices      `json:"prices"`
}

// heatingTolerance: differences below this share of the larger cost are "gelijk".
const heatingTolerance = 0.01

// Sensitivity steps for the verdict cases.
const (
	copStep    = 0.5
	boilerStep = 0.05
)

// CompareHeating prices one useful kWh of heat with gas (gas price ÷ (energy
// content × boiler efficiency)) and with a heat pump (electricity price ÷ COP),
// plus the verdict when the COP and the boiler efficiency move by one step. It
// assumes nothing: the caller passes the user's assumptions, which Validate has
// checked, so no division is by zero.
func CompareHeating(pr HeatingPrices, a HeatingAssumptions) Heating {
	h := Heating{Assumptions: a, Prices: pr}
	h.GasEURPerUsefulKWh = gasPerUseful(pr.GasEURPerM3, a.GasKWhPerM3, a.BoilerEfficiency)
	h.PumpEURPerUsefulKWh = pr.ElecEURPerKWh / a.COP
	h.BreakevenElecEUR = h.GasEURPerUsefulKWh * a.COP
	if pr.GasEURPerM3 > 0 && pr.ElecEURPerKWh > 0 {
		c := pr.ElecEURPerKWh / h.GasEURPerUsefulKWh
		h.BreakevenCOP = &c
	}
	h.Verdict = verdict(h.GasEURPerUsefulKWh, pr.ElecEURPerKWh, a.COP)
	for _, s := range []struct {
		label       string
		cop, boiler float64
	}{
		{"basis", a.COP, a.BoilerEfficiency},
		{"COP lager", a.COP - copStep, a.BoilerEfficiency},
		{"COP hoger", a.COP + copStep, a.BoilerEfficiency},
		{"ketelrendement lager", a.COP, a.BoilerEfficiency - boilerStep},
		{"ketelrendement hoger", a.COP, a.BoilerEfficiency + boilerStep},
	} {
		if s.cop < minCOP || s.boiler < minBoiler || s.boiler > maxBoiler {
			continue // outside the physical limits: no case
		}
		gas := gasPerUseful(pr.GasEURPerM3, a.GasKWhPerM3, s.boiler)
		h.Cases = append(h.Cases, Case{Label: s.label, COP: s.cop, Boiler: s.boiler,
			Verdict: verdict(gas, pr.ElecEURPerKWh, s.cop)})
	}
	return h
}

func gasPerUseful(gasEUR, kWhPerM3, eff float64) float64 {
	return gasEUR / (kWhPerM3 * eff)
}

// verdict says which heat source costs less per useful kWh; "gelijk" when they
// are within the tolerance of the larger cost (or both are free).
func verdict(gasPerUseful, elec, cop float64) string {
	pump := elec / cop
	diff := math.Abs(pump - gasPerUseful)
	if diff <= heatingTolerance*math.Max(math.Abs(gasPerUseful), math.Abs(pump)) {
		return "gelijk"
	}
	if pump < gasPerUseful {
		return "warmtepomp"
	}
	return "gas"
}
