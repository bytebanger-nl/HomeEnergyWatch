package weather

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Area is where the official warnings are looked for: the public, rounded
// coordinates of the station (never the home address), the EMMA_IDs of
// its region and the region's names (a fallback for regions without a
// known code).
type Area struct {
	Lat, Lon float64
	Regions  []string
	Names    []string
}

// Alert is an official weather warning (a CAP message, §5.3b). HEW never
// makes one itself.
type Alert struct {
	ID         string     `json:"id"` // CAP identifier
	Source     string     `json:"source"`
	Sender     string     `json:"sender,omitempty"`
	SenderName string     `json:"sender_name,omitempty"`
	MsgType    string     `json:"msg_type"` // Alert, Update or Cancel
	Sent       time.Time  `json:"sent"`
	Onset      *time.Time `json:"onset,omitempty"`
	Expires    time.Time  `json:"expires"`
	// Level 1 green (no warning), 2 yellow, 3 orange, 4 red; Color the
	// same as a word.
	Level       int    `json:"level"`
	Color       string `json:"color"`
	Type        string `json:"type,omitempty"` // awareness type, e.g. "Fog"
	Event       string `json:"event,omitempty"`
	Headline    string `json:"headline,omitempty"`
	Description string `json:"description,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	AreaDesc    string `json:"area,omitempty"`
	Web         string `json:"web,omitempty"`
	// Refs are the identifiers this message replaces (Update) or cancels.
	Refs []string `json:"-"`
	// Active: onset ≤ now < expires; else it is announced (onset within
	// 48 hours).
	Active bool `json:"active"`
}

// AlertSet is what an alert source returned, and when the source said so.
type AlertSet struct {
	Alerts    []Alert
	CheckedAt time.Time
}

// AlertSource returns the current official warnings of an area: every
// Actual, Public message that concerns it (also Update and Cancel messages
// and green ones that replace a warning; the service shows only level 2
// and up).
type AlertSource interface {
	Alerts(ctx context.Context, area Area) (AlertSet, error)
}

var levelColors = map[int]string{1: "green", 2: "yellow", 3: "orange", 4: "red"}

// severityLevel is the level of a CAP severity, for messages without an
// awareness_level.
var severityLevel = map[string]int{"minor": 1, "moderate": 2, "severe": 3, "extreme": 4}

// capMsg is a CAP message in the form both feeds (Atom + CAP XML, JSON)
// are turned into.
type capMsg struct {
	Identifier, Sender, Sent, Status, MsgType, Scope, References string
	Infos                                                        []capInfo
}

type capInfo struct {
	Language, Event, Onset, Effective, Expires, SenderName string
	Headline, Description, Instruction, Web, Severity      string
	Params                                                 map[string]string
	Areas                                                  []capArea
}

type capArea struct {
	Desc     string
	Polygons []string
	EMMA     []string
}

// info returns the Dutch info, else the first.
func (m *capMsg) info() *capInfo {
	for i := range m.Infos {
		if strings.HasPrefix(strings.ToLower(m.Infos[i].Language), "nl") {
			return &m.Infos[i]
		}
	}
	if len(m.Infos) > 0 {
		return &m.Infos[0]
	}
	return nil
}

func parseCAPTime(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// alert turns a message into an Alert when it is Actual, Public and
// concerns the area.
func (m *capMsg) alert(source string, area Area) (Alert, bool) {
	if !strings.EqualFold(m.Status, "Actual") || !strings.EqualFold(m.Scope, "Public") {
		return Alert{}, false
	}
	in := m.info()
	if in == nil || !in.concerns(area) {
		return Alert{}, false
	}
	sent, expires := parseCAPTime(m.Sent), parseCAPTime(in.Expires)
	if sent == nil || expires == nil {
		return Alert{}, false
	}
	a := Alert{ID: m.Identifier, Source: source, Sender: m.Sender, SenderName: in.SenderName, MsgType: m.MsgType,
		Sent: *sent, Expires: *expires, Event: in.Event, Headline: in.Headline, Description: in.Description,
		Instruction: in.Instruction, Web: in.Web}
	if a.Onset = parseCAPTime(in.Onset); a.Onset == nil {
		a.Onset = parseCAPTime(in.Effective)
	}
	// "2; yellow; Moderate", "4; Fog"
	if lv := strings.Split(in.Params["awareness_level"], ";"); len(lv) > 0 {
		a.Level, _ = strconv.Atoi(strings.TrimSpace(lv[0]))
	}
	if a.Level == 0 {
		a.Level = severityLevel[strings.ToLower(in.Severity)]
	}
	a.Color = levelColors[a.Level]
	if ty := strings.SplitN(in.Params["awareness_type"], ";", 2); len(ty) == 2 {
		a.Type = strings.TrimSpace(ty[1])
	}
	var descs []string
	for _, ar := range in.Areas {
		if ar.Desc != "" && !contains(descs, ar.Desc) {
			descs = append(descs, ar.Desc)
		}
	}
	a.AreaDesc = strings.Join(descs, "; ")
	// "sender,identifier,sent sender,identifier,sent"
	for _, ref := range strings.Fields(m.References) {
		if p := strings.Split(ref, ","); len(p) >= 2 {
			a.Refs = append(a.Refs, p[1])
		}
	}
	return a, true
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// concerns reports whether the info is about the area: by polygon when
// the message has one and prefers it (use_polygon_over_geocode) or has no
// region codes; else by EMMA_ID, never a coastal water region (NL8xx);
// else, without either, by region name.
func (in *capInfo) concerns(area Area) bool {
	usePolygon := strings.EqualFold(in.Params["use_polygon_over_geocode"], "true")
	for _, ar := range in.Areas {
		if len(ar.Polygons) > 0 && (usePolygon || len(ar.EMMA) == 0) {
			for _, p := range ar.Polygons {
				if inPolygon(area.Lat, area.Lon, p) {
					return true
				}
			}
			continue
		}
		if len(ar.EMMA) > 0 {
			for _, code := range ar.EMMA {
				if !strings.HasPrefix(code, "NL8") && contains(area.Regions, code) {
					return true
				}
			}
			continue
		}
		if namesMatch(ar.Desc, area.Names) {
			return true
		}
	}
	return false
}

// inPolygon reports whether a point lies in a CAP polygon ("lat,lon
// lat,lon ..."), by ray casting.
func inPolygon(lat, lon float64, polygon string) bool {
	var ys, xs []float64
	for _, pt := range strings.Fields(polygon) {
		la, lo, ok := strings.Cut(pt, ",")
		y, err1 := strconv.ParseFloat(la, 64)
		x, err2 := strconv.ParseFloat(lo, 64)
		if !ok || err1 != nil || err2 != nil {
			return false
		}
		ys, xs = append(ys, y), append(xs, x)
	}
	in := false
	for i, j := 0, len(ys)-1; i < len(ys); j, i = i, i+1 {
		if (ys[i] > lat) != (ys[j] > lat) && lon < (xs[j]-xs[i])*(lat-ys[i])/(ys[j]-ys[i])+xs[i] {
			in = !in
		}
	}
	return in
}
