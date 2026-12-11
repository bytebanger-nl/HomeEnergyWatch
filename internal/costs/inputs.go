package costs

import (
	"context"
	"sort"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// inputs is everything one calculation prices, read once from one store
// snapshot: the contracts, the quarter hours and prices from the start of the
// year of the period, and when the measurements start. A scenario changes the
// timeline (the tariff context), never these measurements.
type inputs struct {
	deviceID string
	gen      uint64 // the cache generation before the snapshot: a write since then keeps the days from being cached
	// direct: every day is calculated from these inputs, the day cache is
	// neither read nor written (Compare: actual and scenarios share one revision)
	direct   bool
	timeline Timeline
	// first is when the measurements start: before it no quarter hour is
	// expected, so the days before a device was added (or before the oldest
	// imported export) are not counted as missing; zero when there are none
	first    time.Time
	quarters []store.Quarter
	power    []store.MarketPrice
	gas      []store.MarketPrice
}

// tariffs are the contracts and the market prices of one window.
type tariffs struct {
	timeline   Timeline
	power, gas []store.MarketPrice
}

// readTariffs reads the contracts and, unless water is priced, the market
// prices of [from, to) from snap, so that they are one consistent set.
func (c *Calculator) readTariffs(ctx context.Context, snap *store.ReadTx, from, to time.Time) (tariffs, error) {
	var t tariffs
	var err error
	if t.timeline, err = c.Contracts.listFrom(ctx, snap); err != nil {
		return t, err
	}
	if c.water() {
		return t, nil
	}
	if t.power, err = snap.Prices(ctx, prices.Market, from, to); err != nil {
		return t, err
	}
	t.gas, err = snap.Prices(ctx, prices.GasMarket, from, to)
	return t, err
}

// tariffsAt reads the tariffs of [from, to) in one snapshot, for the price
// functions that need no quarter hours.
func (c *Calculator) tariffsAt(ctx context.Context, from, to time.Time) (tariffs, error) {
	snap, err := c.Store.BeginRead(ctx)
	if err != nil {
		return tariffs{}, err
	}
	defer snap.Close()
	return c.readTariffs(ctx, snap, from, to)
}

// load reads the inputs of a calculation over [from, to) in one snapshot.
// Net metering runs per calendar year, so the quarter hours and prices start
// at 1 January of the year of from.
func (c *Calculator) load(ctx context.Context, deviceID string, from, to time.Time) (*inputs, error) {
	c.mu.Lock()
	gen := c.gen // read before the snapshot, so a write during the reads is seen
	c.mu.Unlock()
	snap, err := c.Store.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	in := &inputs{deviceID: deviceID, gen: gen}
	start := floor(from, BucketYear, c.loc())
	tar, err := c.readTariffs(ctx, snap, start, to)
	if err != nil {
		return nil, err
	}
	in.timeline, in.power, in.gas = tar.timeline, tar.power, tar.gas
	first, ok, err := snap.MeasuredFrom(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	if ok {
		in.first = first
	}
	if in.quarters, err = snap.Quarters(ctx, deviceID, start, to); err != nil {
		return nil, err
	}
	return in, nil
}

// quartersIn returns the loaded quarter hours with from <= start < to.
func (in *inputs) quartersIn(from, to time.Time) []store.Quarter {
	lo := sort.Search(len(in.quarters), func(i int) bool { return !in.quarters[i].Start.Before(from) })
	hi := sort.Search(len(in.quarters), func(i int) bool { return !in.quarters[i].Start.Before(to) })
	return in.quarters[lo:hi]
}
