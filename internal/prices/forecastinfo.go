package prices

import "time"

// ForecastInfo is what the app shows of the RuneFlow forecast: the outlook
// (state and quality) with the validity of the release it rests on.
type ForecastInfo struct {
	Expires *time.Time `json:"expires_at,omitempty"`
	Outlook
	Generated *time.Time `json:"generated_at,omitempty"`
	Fetched   *time.Time `json:"fetched_at,omitempty"`
	Model     string     `json:"model,omitempty"`
	Until     *time.Time `json:"until,omitempty"`
	Stale     bool       `json:"stale"`
}

// NewForecastInfo describes outlook o at now; without a release only the
// outlook's state and quality.
func NewForecastInfo(o Outlook, now time.Time) *ForecastInfo {
	f := &ForecastInfo{Outlook: o}
	if r := o.Release; r != nil && len(r.Hours) > 0 {
		expiry := r.Expires()
		f.Expires = &expiry
		end := r.Hours[len(r.Hours)-1].Start.Add(time.Hour)
		f.Generated, f.Fetched, f.Model, f.Until, f.Stale = &r.Generated, &r.Fetched, r.Model, &end, !r.Fresh(now)
	}
	return f
}
