package report

import (
	"bytes"
	"context"
	"log/slog"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/compare"
	"github.com/bytebanger-nl/homeenergywatch/internal/ista"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// TestComparison: the report's comparison is package compare's, up to the
// end of the report, and it renders.
func TestComparison(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	from, to := MonthPeriod(time.Date(2026, 10, 10, 0, 0, 0, 0, ams), ams)
	r, err := fx.b.Build(ctx, Request{From: from, To: to, Sections: []string{SecCompare}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Comparison == nil || len(r.Comparison.Parts) != 3 { // no water contract: no water costs
		t.Fatalf("parts %+v", r.Comparison)
	}
	usage := r.Comparison.Parts[0].Res
	// the contract starts on 1 January: January – October, up to the end of the report
	if usage.From != "2026-01-01" || usage.To != "2026-10-31" || len(usage.Months) != 10 {
		t.Fatalf("period %s – %s, %d months", usage.From, usage.To, len(usage.Months))
	}
	want, err := fx.b.Costs.Calculate(ctx, "p1", from, to, "month")
	if err != nil {
		t.Fatal(err)
	}
	oct := usage.Years[0].Cells[9]
	if oct.Values[0] == nil || math.Abs(*oct.Values[0]-want.Total.ImportKWh) > 1e-3 || !oct.Complete {
		t.Errorf("October import %+v, want %v", oct, want.Total.ImportKWh)
	}
	costs := r.Comparison.Parts[1].Res
	if c := costs.Years[0].Cells[9]; c.Values[0] == nil || math.Abs(*c.Values[0]-want.Total.TotalEUR) > 1e-3 {
		t.Errorf("October costs %+v, want %v", c, want.Total.TotalEUR)
	}
	var buf bytes.Buffer
	if err := r.PDF(&buf); err != nil || buf.Len() == 0 {
		t.Fatal(err)
	}
}

func ptrF(v float64) *float64 { return &v }

// TestComparisonHeating: ista's heating from the running settlement period
// up to the last day ista measured, next to the same days a year earlier.
func TestComparisonHeating(t *testing.T) {
	fx := newFixture(t)
	fx.now = time.Date(2026, 11, 20, 9, 0, 0, 0, ams)
	ctx := context.Background()
	sim := &ista.Sim{Username: "sim@example.org", Password: "sim", MoveIn: time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC),
		Now: func() time.Time { return fx.now }, Stale: 5}
	srv := httptest.NewServer(sim.Handler())
	t.Cleanup(srv.Close)
	if err := fx.st.SavePlugin(ctx, store.PluginInstance{ID: "acc1", Type: ista.PluginType, Name: "ista",
		Config: map[string]string{"username": sim.Username, "password": sim.Password}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	fx.b.Ista = &ista.Service{Store: fx.st, Loc: ams, BaseURL: srv.URL, Pace: -1, Now: func() time.Time { return fx.now },
		Log: slog.New(slog.DiscardHandler)}
	fx.b.Ista.SyncDue(ctx)
	fx.b.Compare.Ista = fx.b.Ista

	addrs, err := fx.b.Ista.Addresses(ctx)
	if err != nil || len(addrs) != 1 {
		t.Fatal(addrs, err)
	}
	a := addrs[0]
	res, err := fx.b.Compare.Heating(ctx, "", nil, compare.ViewUsage, fx.now)
	if err != nil {
		t.Fatal(err)
	}
	if res.To != a.LastMeasured {
		t.Errorf("ends %s, ista measured up to %s", res.To, a.LastMeasured)
	}
	if len(res.Years) != 2 || res.Years[0].Total[0] == nil || res.Years[1].Total[0] == nil {
		t.Fatalf("years %+v", res.Years)
	}
	// the period's start is the start of a settlement period
	found := false
	for _, p := range a.Periods {
		found = found || p.Start == res.From
	}
	if !found {
		t.Errorf("starts %s, not a settlement period %+v", res.From, a.Periods)
	}
	// the same as ista's own usage over those days
	from, _ := time.Parse(ista.DayLayout, res.From)
	to, _ := time.Parse(ista.DayLayout, res.To)
	u, err := fx.b.Ista.Usage(ctx, "", from, to, ista.BucketPeriod)
	if err != nil {
		t.Fatal(err)
	}
	if u.Total.Total == nil || math.Abs(*u.Total.Total-*res.Years[0].Total[0]) > 0.01 {
		t.Errorf("total %v, ista %v", *res.Years[0].Total[0], u.Total.Total)
	}
	cost, err := fx.b.Compare.Heating(ctx, "", []int64{a.Rooms[0].ID}, compare.ViewCosts, fx.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(cost.Series) != 1 || cost.Series[0].Key != "variable_eur" {
		t.Errorf("room costs %+v", cost.Series)
	}
	// a room with two radiators: the sum of both, each once, in units and
	// in costs the same as ista's cost range for that room
	ids := []int64{a.Rooms[0].ID, a.Rooms[1].ID}
	total := func(rooms []int64, view string) float64 {
		t.Helper()
		res, err := fx.b.Compare.Heating(ctx, "", rooms, view, fx.now)
		if err != nil || res.Years[0].Total[0] == nil {
			t.Fatalf("%v %s: %+v %v", rooms, view, res, err)
		}
		return *res.Years[0].Total[0]
	}
	two := total([]int64{ids[0], ids[1], ids[0]}, compare.ViewUsage)
	if one := total(ids[:1], compare.ViewUsage) + total(ids[1:], compare.ViewUsage); math.Abs(two-one) > 0.01 {
		t.Errorf("two radiators %v, apart %v", two, one)
	}
	if _, err := fx.b.Ista.SaveContract(ctx, "", ista.Contract{Y: 2027, AreaDM2: 7100, UnitPrice: ptrF(0.25), AreaPrice: ptrF(0.1)}); err != nil {
		t.Fatal(err)
	}
	twoCost, err := fx.b.Compare.Heating(ctx, "", ids, compare.ViewCosts, fx.now)
	if err != nil {
		t.Fatal(err)
	}
	cf, _ := time.Parse(ista.DayLayout, twoCost.From)
	ct, _ := time.Parse(ista.DayLayout, twoCost.To)
	rc, err := fx.b.Ista.RoomCostRange(ctx, "", ids, cf, ct, ista.BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	if v := twoCost.Years[0].Total[0]; v == nil || rc.Total.Variable == nil || math.Abs(*v-*rc.Total.Variable) > 0.05 {
		t.Errorf("Vergelijk %v, cost range %v", v, rc.Total.Variable)
	}
	r, err := fx.b.Build(ctx, Request{From: time.Date(2026, 10, 1, 0, 0, 0, 0, ams), To: time.Date(2026, 11, 1, 0, 0, 0, 0, ams), Sections: []string{SecCompare}})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range r.Comparison.Parts {
		if strings.HasPrefix(p.Title, "Verwarming") {
			n++
		}
	}
	if n == 0 {
		t.Errorf("no heating in the report: %+v", r.Comparison.Parts)
	}
	if _, err := r.Bytes(); err != nil {
		t.Fatal(err)
	}
}
