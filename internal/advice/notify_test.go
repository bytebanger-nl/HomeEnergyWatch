package advice

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// notifyResult is an advice with one profile that has a final shift at start.
func notifyResult(now, start time.Time, provisional, conditional, notify bool) *Result {
	best := &Window{Start: start, End: start.Add(time.Hour), EUR: 0.20}
	return &Result{Profiles: []ProfileAdvice{{
		Profile: Profile{ID: "p", Name: "Wasmachine", Notify: notify}, Status: "ok",
		Days: []DayAdvice{{Day: start.In(ams).Format("2006-01-02"), Reason: ReasonOK, Best: best,
			Reference: &Window{Start: now, EUR: 0.30}, SavingEUR: 0.10,
			Provisional: provisional, Conditional: conditional, ShiftAdvised: !provisional && !conditional}},
	}}}
}

func TestNoticeWhenTheShiftIsFinalAndNear(t *testing.T) {
	now := day(2027, 6, 10).Add(9 * time.Hour)
	start := now.Add(time.Hour)
	n := Notices(notifyResult(now, start, false, false, true), now, ams, map[string]bool{})
	if len(n) != 1 || n[0].Key != "p|2027-06-10" {
		t.Fatalf("due notice: %+v", n)
	}
	if !strings.Contains(n[0].Body, "Start om 10:00") || !strings.Contains(n[0].Body, "€ 0,10") || !strings.Contains(n[0].Body, "alleen stroom van het net") {
		t.Fatalf("text %q", n[0].Body)
	}
}

// A notice is never based on a provisional or conditional cost, and never sent
// for a profile that does not ask for one.
func TestNoNoticeForProvisionalConditionalOrOff(t *testing.T) {
	now := day(2027, 6, 10).Add(9 * time.Hour)
	start := now.Add(time.Hour)
	for name, res := range map[string]*Result{
		"provisional": notifyResult(now, start, true, false, true),
		"conditional": notifyResult(now, start, false, true, true),
		"notify off":  notifyResult(now, start, false, false, false),
	} {
		if n := Notices(res, now, ams, map[string]bool{}); len(n) != 0 {
			t.Errorf("%s: notice sent %+v", name, n)
		}
	}
}

func TestNoticeOncePerProfileAndDay(t *testing.T) {
	now := day(2027, 6, 10).Add(9 * time.Hour)
	start := now.Add(time.Hour)
	res := notifyResult(now, start, false, false, true)
	if n := Notices(res, now, ams, map[string]bool{"p|2027-06-10": true}); len(n) != 0 {
		t.Fatal("already sent for that start day")
	}
}

// A run that starts just after midnight is found on the evening before: the
// advice covers tomorrow too.
func TestNoticeForARunJustAfterMidnight(t *testing.T) {
	now := day(2027, 6, 10).Add(23*time.Hour + 30*time.Minute)
	start := day(2027, 6, 11).Add(10 * time.Minute)
	res := notifyResult(now, start, false, false, true)
	res.Profiles[0].Days[0].Day = "2027-06-11"
	if n := Notices(res, now, ams, map[string]bool{}); len(n) != 1 || n[0].Key != "p|2027-06-11" {
		t.Fatalf("run at 00:10 tomorrow, now 23:30: %+v", n)
	}
}

func TestNoNoticeFarAhead(t *testing.T) {
	now := day(2027, 6, 10).Add(9 * time.Hour)
	res := notifyResult(now, now.Add(NoticeLead+time.Hour), false, false, true)
	if n := Notices(res, now, ams, map[string]bool{}); len(n) != 0 {
		t.Fatal("start far ahead: notice sent")
	}
}

// notifierFixture is a store with one profile that asks for a notice at 11:00.
func notifierFixture(t *testing.T, notify bool, now time.Time) (*store.Store, *Notifier, *[]Notice) {
	t.Helper()
	ctx := context.Background()
	d := day(2027, 6, 10)
	values := make([]float64, 3*96) // the horizon of the advice: three days
	for i := range values {
		values[i] = 300 // expensive, except 11:00-11:30
	}
	values[44], values[45] = 50, 50
	st, calc := worldStore(t, d, values...)
	cur, err := LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveStored(ctx, st, cur.Revision, Settings{Profiles: []Profile{
		{Name: "Wasmachine", DurationMin: 30, EnergyKWh: 1, Notify: notify},
	}, ImportOnly: true}, nil); err != nil {
		t.Fatal(err)
	}
	var sent []Notice
	n := &Notifier{
		Env: func(Settings) (Env, error) {
			return Env{Calc: calc, Meter: "p1", Quarters: func(context.Context, string, time.Time, time.Time) ([]store.Quarter, error) { return nil, nil }}, nil
		},
		Store: st,
		Send: func(_ context.Context, nt Notice) error {
			sent = append(sent, nt)
			return nil
		},
		Loc: ams,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now },
	}
	return st, n, &sent
}

func TestNotifierSendsOnceAndNotAfterARestart(t *testing.T) {
	ctx := context.Background()
	now := day(2027, 6, 10).Add(9*time.Hour + 30*time.Minute)
	st, n, sent := notifierFixture(t, true, now)
	if err := n.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 {
		t.Fatalf("first pass sent %d notices", len(*sent))
	}
	if err := n.Tick(ctx); err != nil || len(*sent) != 1 {
		t.Fatalf("second pass sent again: %d", len(*sent))
	}
	// a restarted gateway reads what was recorded: nothing is sent again
	restarted := &Notifier{Env: n.Env, Store: st, Send: n.Send, Loc: ams, Log: n.Log, Now: n.Now}
	if err := restarted.Tick(ctx); err != nil || len(*sent) != 1 {
		t.Fatalf("after a restart sent again: %d", len(*sent))
	}
}

// A failed delivery is logged and not retried by itself: the notice is
// recorded before it is sent (at most once, never twice after a crash).
func TestNotifierFailedDeliveryIsNotRetried(t *testing.T) {
	ctx := context.Background()
	now := day(2027, 6, 10).Add(9*time.Hour + 30*time.Minute)
	_, n, sent := notifierFixture(t, true, now)
	calls := 0
	n.Send = func(_ context.Context, nt Notice) error {
		calls++
		*sent = append(*sent, nt)
		return errors.New("geen abonnees bereikbaar")
	}
	if err := n.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("delivery attempted %d times, want once", calls)
	}
}

// A profile whose notifications were switched off is not sent for, even when
// the pass built its advice before the switch.
func TestNotifierSkipsASwitchedOffProfile(t *testing.T) {
	ctx := context.Background()
	now := day(2027, 6, 10).Add(9*time.Hour + 30*time.Minute)
	st, n, sent := notifierFixture(t, true, now)
	off, err := LoadStored(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	off.Settings.Profiles[0].Notify = false
	raw := `{"profiles":[{"id":"` + off.Settings.Profiles[0].ID + `","name":"Wasmachine","duration_min":30,"energy_kwh":1}]}`
	if err := st.SaveSetting(ctx, settingKey, raw); err != nil {
		t.Fatal(err)
	}
	if err := n.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 0 {
		t.Fatalf("switched off: %d notices sent", len(*sent))
	}
}

func TestPruneKeepsTodayAndTomorrow(t *testing.T) {
	now := day(2027, 6, 10).Add(9 * time.Hour)
	sent := map[string]bool{"a|2027-06-08": true, "a|2027-06-09": true, "a|2027-06-10": true, "a|2027-06-11": true}
	pruneNotified(sent, now, ams)
	if sent["a|2027-06-08"] || !sent["a|2027-06-09"] || !sent["a|2027-06-10"] || !sent["a|2027-06-11"] {
		t.Fatalf("after pruning: %v", sent)
	}
}
