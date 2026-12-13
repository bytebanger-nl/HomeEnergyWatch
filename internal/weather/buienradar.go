package weather

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SourceBuienradar names the rain nowcast of Buienradar.
const SourceBuienradar = "buienradar"

// Buienradar fetches the rain nowcast of Buienradar's free weather data
// ("Buienradar widget (1.0) Neerslagdata op basis van coördinaten" on
// buienradar.nl/overbuienradar/gratis-weerdata): per 5 minutes for the
// next 2 hours a line "VVV|HH:MM", VVV the radar value 0–255 and HH:MM the
// local time in the Netherlands. It asks the URL that page documents
// (gps.buienradar.nl/getrr.php), not the one it redirects to, as the page
// asks. The terms allow non-commercial use only, with credit to
// Buienradar.nl and a link; mobile or commercial use needs Buienradar's
// permission. So the nowcast is off until the user switches it on
// (forecast setting weather_nowcast).
type Buienradar struct {
	BaseURL string // default https://gps.buienradar.nl; HWLOCAL_BUIENRADAR_URL points it at the simulator
	HTTP    *http.Client
	// Now is the clock the times of the answer are placed by (nil:
	// time.Now).
	Now func() time.Time
}

// Attribution: Buienradar asks for its name and a link.
func (b *Buienradar) Attribution() []Attribution {
	return []Attribution{{Text: "Neerslagverwachting: Buienradar.nl", URL: "https://www.buienradar.nl"}}
}

// Nowcast fetches the nowcast for the location's rounded coordinates.
func (b *Buienradar) Nowcast(ctx context.Context, loc Location) (*Nowcast, error) {
	if loc.Lat == 0 && loc.Lon == 0 {
		return nil, fmt.Errorf("buienradar: geen coördinaten voor station %d", loc.Station)
	}
	base := b.BaseURL
	if base == "" {
		base = "https://gps.buienradar.nl"
	}
	// at most two decimals, as the rounded location has
	q := url.Values{"lat": {strconv.FormatFloat(round2(loc.Lat), 'f', 2, 64)}, "lon": {strconv.FormatFloat(round2(loc.Lon), 'f', 2, 64)}}
	resp, err := get(ctx, b.HTTP, "buienradar", base+"/getrr.php?"+q.Encode(), nil, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	now := time.Now()
	if b.Now != nil {
		now = b.Now()
	}
	slots, err := ParseRaintext(resp.Body, now, nlZone())
	if err != nil {
		return nil, err
	}
	return &Nowcast{Source: SourceBuienradar, Slots: slots}, nil
}

// nlZone is the zone of Buienradar's times (Europe/Amsterdam; a fixed
// CET/CEST guess when the zone data is missing, as on a bare system).
func nlZone() *time.Location {
	if z, err := time.LoadLocation("Europe/Amsterdam"); err == nil {
		return z
	}
	return time.FixedZone("CET", 3600)
}

// ErrNoNowcast: the answer held no usable slot.
var ErrNoNowcast = errors.New("geen neerslagverwachting in het antwoord")

// RadarMMH converts Buienradar's value (0–255) to an intensity in mm/h:
// 10^((value-109)/32); 0 is no rain at all. ok is false for a value out of
// range.
func RadarMMH(value int) (mmh float64, ok bool) {
	switch {
	case value < 0 || value > 255:
		return 0, false
	case value == 0:
		return 0, true
	}
	return math.Round(math.Pow(10, float64(value-109)/32)*1000) / 1000, true
}

// ParseRaintext reads Buienradar's raintext: the lines "VVV|HH:MM" become
// slots in UTC, placed on the day that puts the first line nearest to now
// and every next line after the one before (across midnight and the DST
// change: a repeated hour is taken as the second one). A value that is no
// number in range leaves its slot unknown; slots between two given times
// that the answer lacks are unknown too. A line without a valid time, or
// times out of order, reject the whole answer (it is not Buienradar's
// format). Two lines in one slot: the later one counts.
func ParseRaintext(r io.Reader, now time.Time, zone *time.Location) ([]RainSlot, error) {
	type line struct {
		at  time.Time
		mmh *float64
	}
	var lines []line
	var prev time.Time
	sc := bufio.NewScanner(io.LimitReader(r, 64<<10))
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		val, clock, ok := strings.Cut(raw, "|")
		if !ok {
			return nil, fmt.Errorf("buienradar: onverwachte regel")
		}
		hh, mm, ok := parseClock(strings.TrimSpace(clock))
		if !ok {
			return nil, fmt.Errorf("buienradar: onverwachte tijd")
		}
		at := placeClock(hh, mm, prev, now, zone)
		if at.IsZero() {
			return nil, fmt.Errorf("buienradar: tijden niet op volgorde")
		}
		prev = at
		l := line{at: at.UTC().Truncate(SlotLen)}
		if v, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			if mmh, ok := RadarMMH(v); ok {
				l.mmh = &mmh
			}
		}
		lines = append(lines, l)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, ErrNoNowcast
	}
	byAt := map[int64]*float64{}
	for _, l := range lines {
		byAt[l.at.Unix()] = l.mmh
	}
	first, last := lines[0].at, lines[len(lines)-1].at
	var out []RainSlot
	for at := first; !at.After(last) && len(out) < 4*NowcastSlots; at = at.Add(SlotLen) {
		out = append(out, NewRainSlot(at, byAt[at.Unix()]))
	}
	return out, nil
}

func parseClock(s string) (hh, mm int, ok bool) {
	h, m, found := strings.Cut(s, ":")
	if !found {
		return 0, 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	return hh, mm, err1 == nil && err2 == nil && hh >= 0 && hh < 24 && mm >= 0 && mm < 60
}

// placeClock returns the instant of a local clock time: for the first line
// (prev zero) the one nearest to now (within 3 hours, else zero); after
// that the first one after prev within 2 hours (else zero).
func placeClock(hh, mm int, prev, now time.Time, zone *time.Location) time.Time {
	ref := now
	if !prev.IsZero() {
		ref = prev
	}
	y, m, d := ref.In(zone).Date()
	var best time.Time
	for _, day := range []int{-1, 0, 1} {
		t := time.Date(y, m, d+day, hh, mm, 0, 0, zone)
		cands := []time.Time{t}
		// the hour that repeats when DST ends: the same clock an hour
		// earlier or later
		for _, shift := range []time.Duration{-time.Hour, time.Hour} {
			if l := t.Add(shift).In(zone); l.Hour() == hh && l.Minute() == mm {
				cands = append(cands, t.Add(shift))
			}
		}
		for _, c := range cands {
			if prev.IsZero() {
				if (best.IsZero() || absDur(c.Sub(now)) < absDur(best.Sub(now))) && absDur(c.Sub(now)) <= 3*time.Hour {
					best = c
				}
			} else if c.After(prev) && c.Sub(prev) <= 2*time.Hour && (best.IsZero() || c.Before(best)) {
				best = c
			}
		}
	}
	return best
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
