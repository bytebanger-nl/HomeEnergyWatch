package advice

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/costs"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// B2: a gas day with a contract change inside it prices gas and electricity
// over the same period, and says so.
func TestBuildHeatingOverAContractChange(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	contracts := &costs.Contracts{Store: st}
	for _, c := range []costs.Contract{
		{Name: "Dynamisch", Start: "2026-01-01", Type: costs.TypeDynamic,
			Electricity: costs.Electricity{MarkupCt: 2, TaxCt: 10}, Gas: costs.Gas{MarkupCt: 5, TaxCt: 60}},
		{Name: "Vast", Start: "2026-06-11", Type: costs.TypeFixed,
			Electricity: costs.Electricity{RateCt: 30, TaxCt: 10}, Gas: costs.Gas{RateCt: 80, TaxCt: 60}},
	} {
		if _, err := contracts.Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 6, 10, 10, 0, 0, 0, ams)
	// market prices for 36 hours from midnight, and the gas days around now
	var market []store.MarketPrice
	for i := 0; i < 36*4; i++ {
		market = append(market, store.MarketPrice{Start: now.Truncate(24 * time.Hour).Add(time.Duration(i) * costs.SlotStep), Duration: costs.SlotStep, Value: 100, Source: "test"})
	}
	if err := st.SavePrices(ctx, prices.Market, market); err != nil {
		t.Fatal(err)
	}
	gasFrom, _ := prices.GasDayBounds(now.AddDate(0, 0, -1))
	if err := st.SavePrices(ctx, prices.GasMarket, []store.MarketPrice{
		{Start: gasFrom, Duration: 24 * time.Hour, Value: 0.5, Source: "test"},
		{Start: gasFrom.AddDate(0, 0, 1), Duration: 24 * time.Hour, Value: 0.6, Source: "test"},
		{Start: gasFrom.AddDate(0, 0, 2), Duration: 24 * time.Hour, Value: 0.6, Source: "test"},
	}); err != nil {
		t.Fatal(err)
	}
	calc := &costs.Calculator{Store: st, Contracts: contracts, Loc: ams}
	env := Env{Calc: calc, Meter: "p1", Appliances: manualApps(manualApp("w", "Wasmachine", 60, 1))}
	set := Settings{Heating: &HeatingAssumptions{GasKWhPerM3: 9.77, BoilerEfficiency: 0.9, COP: 3}}
	res, err := Build(ctx, env, set, now, ams)
	if err != nil {
		t.Fatal(err)
	}
	if res.HeatingStatus != "ok" || res.Heating == nil {
		t.Fatalf("heating status %s", res.HeatingStatus)
	}
	if !res.Heating.ContractSwitch {
		t.Fatal("contract change inside the gas day not reported")
	}
	if got := res.Profiles[0].Price.Contracts; len(got) != 2 || got[0] != "Dynamisch" || got[1] != "Vast" {
		t.Fatalf("contracts of the horizon %v", got)
	}
	if res.Profiles[0].Price.KnownQuarters == 0 || res.Profiles[0].Price.TotalQuarters == 0 {
		t.Fatalf("price coverage %+v", res.Profiles[0].Price)
	}
}

// Without electricity prices up to the end of the gas day there is no heating
// comparison, and the status says why.
func TestBuildHeatingNeedsAllPrices(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	contracts := &costs.Contracts{Store: st}
	if _, err := contracts.Save(ctx, costs.Contract{Name: "Dynamisch", Start: "2026-01-01", Type: costs.TypeDynamic,
		Electricity: costs.Electricity{MarkupCt: 2, TaxCt: 10}, Gas: costs.Gas{MarkupCt: 5, TaxCt: 60}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 10, 10, 0, 0, 0, ams)
	gasFrom, _ := prices.GasDayBounds(now)
	if err := st.SavePrices(ctx, prices.GasMarket, []store.MarketPrice{{Start: gasFrom, Duration: 24 * time.Hour, Value: 0.5, Source: "test"}}); err != nil {
		t.Fatal(err)
	}
	env := Env{Calc: &costs.Calculator{Store: st, Contracts: contracts, Loc: ams}, Meter: "p1", Appliances: manualApps()}
	res, err := Build(ctx, env, Settings{Heating: &HeatingAssumptions{GasKWhPerM3: 9.77, BoilerEfficiency: 0.9, COP: 3}}, now, ams)
	if err != nil {
		t.Fatal(err)
	}
	if res.HeatingStatus != "no_prices" || res.Heating != nil {
		t.Fatalf("status %s, want no_prices", res.HeatingStatus)
	}
}

// manualApp is an appliance with a pinned manual energy and duration.
func manualApp(id, name string, durationMin int, kwh float64) appliance.Effective {
	c := appliance.Config{ID: id, Name: name, Type: appliance.TypeOther, Flex: appliance.Flex{Shiftable: true},
		Manual: appliance.Manual{EnergyKWh: &kwh, DurationMin: &durationMin}, Pinned: []string{appliance.FieldEnergy, appliance.FieldDuration}}
	if err := c.Normalize(); err != nil {
		panic(err)
	}
	return appliance.Resolve(appliance.Appliance{Config: c, Revision: 1}, nil, 0)
}

// manualApps is an Env.Appliances of fixed appliances.
func manualApps(apps ...appliance.Effective) func(context.Context) ([]appliance.Effective, error) {
	return func(context.Context) ([]appliance.Effective, error) { return apps, nil }
}
