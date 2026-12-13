package ista

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// A room's costs are its own radiators' units at the address's price per
// unit (one calculation with the address's), without the fixed part; the
// rooms together make up the address's variable costs, and a room without
// readings is unknown, never zero or the address's total.
func TestRoomCostRange(t *testing.T) {
	f, ctx := roomCostFixture(t)
	from, to := day("2026-03-01"), day("2026-11-10")
	whole, err := f.svc.CostRange(ctx, "", from, to, BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	if whole.Scope != nil || whole.Total.Fixed == nil || len(whole.Total.Rooms) != 4 || len(whole.Prices) != 2 ||
		whole.Prices[0].Unit != 0.207304 || whole.Prices[1].Unit != 0.25 || whole.Prices[1].Source != "contract" {
		t.Fatalf("address %+v prices %+v", whole.Total, whole.Prices)
	}
	addrs, _ := f.svc.Addresses(ctx)
	rooms := addrs[0].Rooms

	sum := 0.0
	seen := map[float64]bool{}
	for i, r := range rooms {
		c, err := f.svc.RoomCostRange(ctx, "", []int64{r.ID}, from, to, BucketMonth)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Scope) != 1 || c.Scope[0].ID != r.ID || len(c.Buckets) != len(whole.Buckets) {
			t.Fatalf("%s: scope %+v, %d buckets", r.Name, c.Scope, len(c.Buckets))
		}
		for _, b := range append(c.Buckets, c.Total) {
			if b.Fixed != nil || b.Rooms != nil {
				t.Fatalf("%s: fixed part or rooms in a room's bucket %+v", r.Name, b)
			}
			if b.Variable == nil || b.Total == nil || *b.Total != *b.Variable || b.Missing != 0 {
				t.Fatalf("%s: bucket %+v", r.Name, b)
			}
		}
		// the same as the address's variable part per room
		if math.Abs(*c.Total.Variable-*whole.Total.Rooms[i]) > 0.005 {
			t.Fatalf("%s: %v, address says %v", r.Name, *c.Total.Variable, *whole.Total.Rooms[i])
		}
		// units per period at that period's price
		u, err := f.svc.Usage(ctx, "", from, to, BucketPeriod)
		if err != nil {
			t.Fatal(err)
		}
		want := *u.Buckets[0].Units[i]*0.207304 + *u.Buckets[1].Units[i]*0.25
		if math.Abs(*c.Total.Variable-want) > 0.01 {
			t.Fatalf("%s: %v, want %v over the tariff change", r.Name, *c.Total.Variable, want)
		}
		if seen[*c.Total.Variable] {
			t.Fatalf("%s: same costs as another room", r.Name)
		}
		seen[*c.Total.Variable] = true
		sum += *c.Total.Variable
	}
	// the rooms plus what no room has add up to the address's variable part
	rest := *whole.Total.Variable - sum
	if math.Abs(rest) > 0.005*float64(len(rooms)) {
		t.Fatalf("rooms %v, address %v: %v unassigned in the simulator", sum, *whole.Total.Variable, rest)
	}

	// a room with two radiators counts each once
	a, b := rooms[0], rooms[3]
	two, err := f.svc.RoomCostRange(ctx, "", []int64{a.ID, b.ID, a.ID}, from, to, BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := f.svc.RoomCostRange(ctx, "", []int64{a.ID}, from, to, BucketMonth)
	cb, _ := f.svc.RoomCostRange(ctx, "", []int64{b.ID}, from, to, BucketMonth)
	if len(two.Scope) != 2 || math.Abs(*two.Total.Units-(*ca.Total.Units+*cb.Total.Units)) > 1e-6 ||
		math.Abs(*two.Total.Variable-(*ca.Total.Variable+*cb.Total.Variable)) > 0.01 {
		t.Fatalf("two radiators %+v, apart %v + %v", two.Total, *ca.Total.Variable, *cb.Total.Variable)
	}

	// a radiator of another address, or none, is refused
	var inv ErrInvalid
	if _, err := f.svc.RoomCostRange(ctx, "", []int64{42}, from, to, BucketMonth); !errors.As(err, &inv) {
		t.Fatalf("unknown room: %v", err)
	}
	if _, err := f.svc.RoomCostRange(ctx, "", nil, from, to, BucketMonth); !errors.As(err, &inv) {
		t.Fatalf("no room: %v", err)
	}

	// a radiator without readings: unknown, not zero and not the address
	addAttic(t, f.st, ctx)
	attic, err := f.svc.RoomCostRange(ctx, "", []int64{atticID}, from, to, BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	if attic.Total.Units != nil || attic.Total.Variable != nil || attic.Total.Total != nil || attic.Total.Missing != attic.Total.Days || attic.Total.Days == 0 {
		t.Fatalf("room without readings %+v", attic.Total)
	}
	// and with another radiator: the days it misses are missing for the room
	both, err := f.svc.RoomCostRange(ctx, "", []int64{a.ID, atticID}, from, to, BucketMonth)
	if err != nil || both.Total.Variable != nil || both.Total.Missing != both.Total.Days {
		t.Fatalf("room with a radiator without readings %+v %v", both.Total, err)
	}
	// the address is unchanged by it
	again, _ := f.svc.CostRange(ctx, "", from, to, BucketMonth)
	if *again.Total.Total != *whole.Total.Total || *again.Total.Fixed != *whole.Total.Fixed {
		t.Fatalf("address changed: %+v, was %+v", again.Total, whole.Total)
	}
}

// roomCostFixture is an address that moved in on 2025-06-01 (the days of
// June 2025 are in a period without prices), with a tariff change at the
// period boundary: the settlement of 2025/26, then a contract with its own
// price for 2026/27.
func roomCostFixture(t *testing.T) (*fixture, context.Context) {
	t.Helper()
	f := newFixture(t, "2025-06-01")
	ctx := context.Background()
	f.addAccount(t, f.sim.Password)
	f.svc.tick(ctx)
	final := Contract{Y: 2026, AreaDM2: 7100, Final: &Settlement{
		VariableEnergy: 15748.88, FixedEnergy: 8480.16, Other: 5006.84, Services: 2686.25,
		UnitsComplex: 75970, AreaComplexDM2: 170400}}
	if _, err := f.svc.SaveContract(ctx, "", final); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SaveContract(ctx, "", Contract{Y: 2027, AreaDM2: 7100, UnitPrice: ptr(0.25), AreaPrice: ptr(0.1)}); err != nil {
		t.Fatal(err)
	}
	return f, ctx
}

// A day without a price per unit still counts the room's measured units;
// only its costs are unknown.
func TestRoomCostRangeUnpriced(t *testing.T) {
	f, ctx := roomCostFixture(t)
	addrs, _ := f.svc.Addresses(ctx)
	room := addrs[0].Rooms[0]
	// June 2025 (from the move-in) up to two days in July, which have a price
	from, to := day("2025-06-01"), day("2025-07-02")
	c, err := f.svc.RoomCostRange(ctx, "", []int64{room.ID}, from, to, BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	u, err := f.svc.Usage(ctx, "", from, to, BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	units, priced, pricedUnits := 0.0, 0.0, 0.0
	for i, d := range u.Buckets {
		if d.Units[0] == nil {
			t.Fatalf("no reading on %s", d.Start)
		}
		units += *d.Units[0]
		b := c.Buckets[i]
		if b.Units == nil || math.Abs(*b.Units-*d.Units[0]) > 1e-9 {
			t.Fatalf("%s: units %v, measured %v", d.Start, b.Units, *d.Units[0])
		}
		if d.Start < "2025-07-01" {
			if b.Unpriced != 1 || b.Missing != 0 || b.Variable != nil || b.Total != nil {
				t.Fatalf("%s without a price: %+v", d.Start, b)
			}
		} else {
			if b.Unpriced != 0 || b.Variable == nil {
				t.Fatalf("%s with a price: %+v", d.Start, b)
			}
			priced += *b.Variable
			pricedUnits += *b.Units
		}
	}
	tt := c.Total
	if tt.Units == nil || math.Abs(*tt.Units-units) > 1e-6 || tt.Unpriced != 30 || tt.Missing != 0 || tt.Days != 32 {
		t.Fatalf("total %+v, measured %v", tt, units)
	}
	// PricedUnits holds only the units the costs value
	if tt.PricedUnits == nil || math.Abs(*tt.PricedUnits-pricedUnits) > 1e-6 || *tt.PricedUnits >= *tt.Units {
		t.Fatalf("priced units %v, want %v of %v", tt.PricedUnits, pricedUnits, *tt.Units)
	}
	// the costs are only those of the priced days, and say they are not complete
	if tt.Variable == nil || math.Abs(*tt.Variable-priced) > 0.01 {
		t.Fatalf("costs %v, priced days %v", tt.Variable, priced)
	}
	// the address counts the units of those days too (its costs stay
	// unknown), so a room never has more units than its address
	a, err := f.svc.CostRange(ctx, "", from, to, BucketDay)
	if err != nil {
		t.Fatal(err)
	}
	all := 0.0
	for i, d := range u.Buckets {
		ab, rb := a.Buckets[i], c.Buckets[i]
		if d.Total == nil || ab.Units == nil || math.Abs(*ab.Units-*d.Total) > 1e-9 || *ab.Units < *rb.Units-1e-9 {
			t.Fatalf("%s: address units %v, ista total %v, room %v", d.Start, ab.Units, d.Total, *rb.Units)
		}
		if d.Start < "2025-07-01" && (ab.Unpriced != 1 || ab.Variable != nil || ab.Fixed != nil || ab.Total != nil) {
			t.Fatalf("%s without a price: %+v", d.Start, ab)
		}
		all += *d.Total
	}
	if a.Total.Units == nil || math.Abs(*a.Total.Units-all) > 1e-6 || *a.Total.Units < *tt.Units || a.Total.Unpriced != 30 {
		t.Fatalf("address total %+v, ista %v, room %v", a.Total, all, *tt.Units)
	}
}

// The address's units of a day can be more than its radiators': that rest
// is priced too, and the rooms plus the rest make up the address's costs.
func TestAddressCostRest(t *testing.T) {
	f, ctx := roomCostFixture(t)
	from, to := day("2026-10-01"), day("2026-10-31")
	before, err := f.svc.CostRange(ctx, "", from, to, BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	// ista's day total for 15 October is 10 units more than its radiators
	// (the cumulative total of that day and every later day of the period)
	days, err := f.st.IstaDays(ctx, SimCuid, "2026-10-15", "2027-06-30")
	if err != nil || len(days) == 0 {
		t.Fatal(days, err)
	}
	for _, d := range days {
		d.TotalNow += 10
		if err := f.st.SaveIstaDay(ctx, d, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	after, err := f.svc.CostRange(ctx, "", from, to, BucketMonth)
	if err != nil {
		t.Fatal(err)
	}
	b, a := before.Total, after.Total
	if math.Abs(*a.Units-*b.Units-10) > 1e-6 {
		t.Fatalf("units %v, were %v", *a.Units, *b.Units)
	}
	// rest = the difference × the price of that day (the 2026/27 contract)
	was := 0.0
	if b.Rest != nil {
		was = *b.Rest
	}
	if a.Rest == nil || math.Abs(*a.Rest-was-10*0.25) > 0.01 {
		t.Fatalf("rest %v, was %v, want +%v", a.Rest, was, 10*0.25)
	}
	// the rooms are unchanged, and rooms + rest = the address's variable part
	sum := *a.Rest
	for i, r := range a.Rooms {
		if *r != *b.Rooms[i] {
			t.Fatalf("room %d: %v, was %v", i, *r, *b.Rooms[i])
		}
		sum += *r
	}
	if math.Abs(sum-*a.Variable) > 0.01 {
		t.Fatalf("rooms + rest %v, address variable %v", sum, *a.Variable)
	}
}

// Radiators in the same room are one room to pick, each once; ista gives
// only the room name, so that groups them.
func TestRoomGroups(t *testing.T) {
	got := roomGroups([]Room{{ID: 1, Name: "Woonkamer"}, {ID: 2, Name: "Keuken"}, {ID: 3, Name: " woonkamer "}, {ID: 4, Name: ""}, {ID: 5, Name: ""}, {ID: 1, Name: "Woonkamer"},
		{ID: 6, Name: "  Slaap   kamer"}, {ID: 7, Name: "slaap kamer\t"}, {ID: 8, Name: "Slaapkamer"}, {ID: 9, Name: "   "}})
	// case and surrounding or repeated spaces do not count (as the PWA's roomKey)
	want := []RoomGroup{{"Woonkamer", []int64{1, 3, 1}}, {"Keuken", []int64{2}}, {"", []int64{4}}, {"", []int64{5}},
		{"Slaap kamer", []int64{6, 7}}, {"Slaapkamer", []int64{8}}, {"", []int64{9}}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i].Name != want[i].Name || fmt.Sprint(got[i].IDs) != fmt.Sprint(want[i].IDs) {
			t.Fatalf("group %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	// an address's groups cover every radiator once
	f, ctx := roomCostFixture(t)
	addrs, _ := f.svc.Addresses(ctx)
	n := 0
	for _, g := range addrs[0].RoomGroups {
		n += len(g.IDs)
	}
	if n != len(addrs[0].Rooms) {
		t.Fatalf("groups %+v, rooms %+v", addrs[0].RoomGroups, addrs[0].Rooms)
	}
}

const atticID = 9000099

// addAttic adds a radiator that has no readings (yet).
func addAttic(t *testing.T, st *store.Store, ctx context.Context) {
	t.Helper()
	addrs, _ := st.IstaAddresses(ctx)
	periods, _ := st.IstaPeriods(ctx, SimCuid)
	services, _ := st.IstaServices(ctx, SimCuid)
	meters, _ := st.IstaMeters(ctx, SimCuid)
	meters = append(meters, store.IstaMeter{MeterID: atticID, Cuid: SimCuid, ServiceID: 1, RadNr: 9, Position: "Zolder", MeterNr: 200000099})
	if err := st.SaveIstaMeta(ctx, store.IstaMeta{Address: addrs[0], Periods: periods, Services: services, Meters: meters}); err != nil {
		t.Fatal(err)
	}
}
