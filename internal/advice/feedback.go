package advice

import (
	"context"
	"errors"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/appliance"
	"github.com/bytebanger-nl/homeenergywatch/internal/prices"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// Verdicts of the user on an advice. Nothing is derived from clicks: only
// these explicit verdicts are kept.
const (
	VerdictRelevant    = "relevant"
	VerdictNotRelevant = "not_relevant"
	VerdictPlanned     = "planned"
	VerdictDone        = "done"
)

// FeedbackRetention is how long a verdict is kept.
const FeedbackRetention = 400 * 24 * time.Hour

var verdicts = map[string]bool{VerdictRelevant: true, VerdictNotRelevant: true, VerdictPlanned: true, VerdictDone: true}

// FeedbackStore is where verdicts are kept.
type FeedbackStore interface {
	SaveAdviceFeedback(ctx context.Context, f store.AdviceFeedback, pruneBefore string) error
	AdviceFeedbackSince(ctx context.Context, day string) ([]store.AdviceFeedback, error)
}

// SaveFeedback checks and stores the user's verdict on the advice of an
// appliance for a local day (the last verdict counts) and forgets verdicts
// older than FeedbackRetention. appliance.ErrNotFound for an unknown
// appliance; an InvalidError for wrong input.
func SaveFeedback(ctx context.Context, st FeedbackStore, applianceID, day, verdict string, now time.Time, loc *time.Location) error {
	if !verdicts[verdict] {
		return InvalidError{errors.New("Het oordeel is relevant, not_relevant, planned of done.")}
	}
	d, err := time.ParseInLocation("2006-01-02", day, loc)
	if err != nil {
		return InvalidError{errors.New("De dag is JJJJ-MM-DD.")}
	}
	floor := now.Add(-FeedbackRetention).In(loc).Format("2006-01-02")
	if day < floor || d.After(now.In(loc).AddDate(0, 0, prices.ForecastDays)) {
		return InvalidError{errors.New("De dag ligt buiten de periode van het advies.")}
	}
	err = st.SaveAdviceFeedback(ctx, store.AdviceFeedback{ApplianceID: applianceID, Day: day, Verdict: verdict, At: now}, floor)
	if errors.Is(err, store.ErrNotFound) {
		return appliance.ErrNotFound
	}
	return err
}

// FeedbackSince returns the verdicts from day on, keyed id|day, for Env.
func FeedbackSince(st FeedbackStore) func(ctx context.Context, day string) (map[string]string, error) {
	return func(ctx context.Context, day string) (map[string]string, error) {
		fs, err := st.AdviceFeedbackSince(ctx, day)
		if err != nil {
			return nil, err
		}
		out := make(map[string]string, len(fs))
		for _, f := range fs {
			out[f.ApplianceID+"|"+f.Day] = f.Verdict
		}
		return out, nil
	}
}
