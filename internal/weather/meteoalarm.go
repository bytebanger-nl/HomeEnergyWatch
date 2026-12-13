package weather

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// MeteoAlarm fetches the official warnings of the Netherlands from the
// public MeteoAlarm feeds (EUMETNET; the KNMI publishes its warnings there
// as CAP messages). No key. It reads the Atom feed conditionally (ETag,
// If-Modified-Since) and fetches the full CAP message only of a new
// warning for the area; when the Atom feed fails it falls back to the
// (large) JSON feed, at most once an hour.
type MeteoAlarm struct {
	BaseURL string // default https://feeds.meteoalarm.org
	Country string // default "netherlands"
	HTTP    *http.Client
	Now     func() time.Time
	State   Settings // keeps the failed CAP messages across a restart; nil: memory only

	mu       sync.Mutex
	etag     string
	modified string
	atom     []atomGroup        // the messages of the last Atom feed
	details  map[string]*capMsg // full CAP messages by identifier
	json     []capMsg           // the messages of the last JSON feed
	jsonAt   time.Time
	lastOK   time.Time             // CheckedAt of the last answer returned
	feed     string                // version (body hash) of the last Atom feed
	capFail  map[string]capFailure // failed CAP fetches by identifier
	loaded   bool                  // capFail read from State
}

// Settings stores small values by key (the store's settings).
type Settings interface {
	Setting(ctx context.Context, key string) (string, error)
	SaveSetting(ctx context.Context, key, value string) error
}

// capFailure is a CAP message that could not be fetched: when, how often
// in a row, and in which version of the Atom feed.
type capFailure struct {
	At    time.Time `json:"at"`
	Count int       `json:"count"`
	Feed  string    `json:"feed"`
}

// capFailKey is the setting that keeps the failed CAP messages.
const capFailKey = "weather_meteoalarm_capfail"

// capBackoff: after the n-th failure in a row a CAP message is asked
// again no sooner than this, and only when the Atom feed changed since;
// after capDaily it is asked once a day even when the feed did not
// change. Meanwhile the warning comes from its Atom entry.
var capBackoff = []time.Duration{time.Hour, 4 * time.Hour, 12 * time.Hour}

const capDaily = 24 * time.Hour

// retry reports whether a failed CAP message may be asked again.
func (f capFailure) retry(now time.Time, feed string) bool {
	since := now.Sub(f.At)
	if since >= capDaily {
		return true
	}
	wait := capDaily
	if f.Count >= 1 && f.Count <= len(capBackoff) {
		wait = capBackoff[f.Count-1]
	}
	return since >= wait && feed != f.Feed
}

// SourceMeteoAlarm names MeteoAlarm as a source in the store.
const SourceMeteoAlarm = "meteoalarm"

// jsonEvery: the JSON feed (megabytes, with history) at most this often.
const jsonEvery = time.Hour

const capNS = "urn:oasis:names:tc:emergency:cap:1.2"

func (m *MeteoAlarm) base() string {
	if m.BaseURL != "" {
		return strings.TrimRight(m.BaseURL, "/")
	}
	return "https://feeds.meteoalarm.org"
}

func (m *MeteoAlarm) country() string {
	if m.Country != "" {
		return m.Country
	}
	return "netherlands"
}

func (m *MeteoAlarm) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Attribution credits MeteoAlarm and the KNMI.
func (m *MeteoAlarm) Attribution() []Attribution {
	return []Attribution{{Text: "Waarschuwingen: KNMI via MeteoAlarm (EUMETNET, CC BY 4.0)", URL: "https://meteoalarm.org/"}}
}

// atomGroup is one message of the Atom feed (an entry per polygon).
type atomGroup struct {
	msg capMsg
	cap string // URL of the full CAP message
}

type atomFeed struct {
	Entries []struct {
		Polygons    []string `xml:"urn:oasis:names:tc:emergency:cap:1.2 polygon"`
		AreaDesc    string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 areaDesc"`
		Event       string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 event"`
		Sent        string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 sent"`
		Expires     string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 expires"`
		Onset       string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 onset"`
		Severity    string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 severity"`
		Scope       string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 scope"`
		MessageType string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 message_type"`
		Status      string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 status"`
		Identifier  string   `xml:"urn:oasis:names:tc:emergency:cap:1.2 identifier"`
		Geocodes    []struct {
			ValueName string `xml:"valueName"`
			Value     string `xml:"value"`
		} `xml:"urn:oasis:names:tc:emergency:cap:1.2 geocode"`
		Links []struct {
			Type string `xml:"type,attr"`
			Href string `xml:"href,attr"`
		} `xml:"http://www.w3.org/2005/Atom link"`
		Title string `xml:"http://www.w3.org/2005/Atom title"`
	} `xml:"http://www.w3.org/2005/Atom entry"`
}

// parseAtom groups the entries of an Atom feed per message.
func parseAtom(body []byte) ([]atomGroup, error) {
	var f atomFeed
	if err := xml.Unmarshal(body, &f); err != nil {
		return nil, fmt.Errorf("meteoalarm atom: %w (%w)", errUnexpected, err)
	}
	var out []atomGroup
	index := map[string]int{}
	for _, e := range f.Entries {
		if e.Identifier == "" {
			continue
		}
		area := capArea{Desc: e.AreaDesc, Polygons: e.Polygons}
		for _, g := range e.Geocodes {
			if g.ValueName == "EMMA_ID" {
				area.EMMA = append(area.EMMA, strings.TrimSpace(g.Value))
			}
		}
		i, ok := index[e.Identifier]
		if !ok {
			g := atomGroup{msg: capMsg{Identifier: e.Identifier, Sent: e.Sent, Status: e.Status, MsgType: e.MessageType, Scope: e.Scope,
				Infos: []capInfo{{Event: e.Event, Onset: e.Onset, Expires: e.Expires, Severity: e.Severity, Headline: e.Title, Params: map[string]string{}}}}}
			for _, l := range e.Links {
				if l.Type == "application/cap+xml" {
					g.cap = l.Href
				}
			}
			out = append(out, g)
			i = len(out) - 1
			index[e.Identifier] = i
		}
		in := &out[i].msg.Infos[0]
		in.Areas = append(in.Areas, area)
		if len(area.Polygons) > 0 {
			in.Params["use_polygon_over_geocode"] = "True"
		}
	}
	return out, nil
}

type capParam struct {
	ValueName string `xml:"valueName" json:"valueName"`
	Value     string `xml:"value" json:"value"`
}

type capDoc struct {
	Identifier string `xml:"identifier" json:"identifier"`
	Sender     string `xml:"sender" json:"sender"`
	Sent       string `xml:"sent" json:"sent"`
	Status     string `xml:"status" json:"status"`
	MsgType    string `xml:"msgType" json:"msgType"`
	Scope      string `xml:"scope" json:"scope"`
	References string `xml:"references" json:"references"`
	Infos      []struct {
		Language    string     `xml:"language" json:"language"`
		Event       string     `xml:"event" json:"event"`
		Onset       string     `xml:"onset" json:"onset"`
		Effective   string     `xml:"effective" json:"effective"`
		Expires     string     `xml:"expires" json:"expires"`
		SenderName  string     `xml:"senderName" json:"senderName"`
		Headline    string     `xml:"headline" json:"headline"`
		Description string     `xml:"description" json:"description"`
		Instruction string     `xml:"instruction" json:"instruction"`
		Web         string     `xml:"web" json:"web"`
		Severity    string     `xml:"severity" json:"severity"`
		Params      []capParam `xml:"parameter" json:"parameter"`
		Areas       []struct {
			Desc     string     `xml:"areaDesc" json:"areaDesc"`
			Polygons []string   `xml:"polygon" json:"polygon"`
			Geocodes []capParam `xml:"geocode" json:"geocode"`
		} `xml:"area" json:"area"`
	} `xml:"info" json:"info"`
}

func (d *capDoc) msg() capMsg {
	m := capMsg{Identifier: d.Identifier, Sender: d.Sender, Sent: d.Sent, Status: d.Status, MsgType: d.MsgType, Scope: d.Scope, References: d.References}
	for _, i := range d.Infos {
		in := capInfo{Language: i.Language, Event: i.Event, Onset: i.Onset, Effective: i.Effective, Expires: i.Expires, SenderName: i.SenderName,
			Headline: i.Headline, Description: i.Description, Instruction: i.Instruction, Web: i.Web, Severity: i.Severity, Params: map[string]string{}}
		for _, p := range i.Params {
			if _, ok := in.Params[p.ValueName]; !ok {
				in.Params[p.ValueName] = p.Value
			}
		}
		for _, a := range i.Areas {
			area := capArea{Desc: a.Desc, Polygons: a.Polygons}
			for _, g := range a.Geocodes {
				if g.ValueName == "EMMA_ID" {
					area.EMMA = append(area.EMMA, strings.TrimSpace(g.Value))
				}
			}
			in.Areas = append(in.Areas, area)
		}
		m.Infos = append(m.Infos, in)
	}
	return m
}

// Alerts returns the current warnings of the area.
func (m *MeteoAlarm) Alerts(ctx context.Context, area Area) (AlertSet, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set, err := m.fromAtom(ctx, area)
	if err != nil && ctx.Err() == nil && !errors.Is(err, ErrDailyCap) {
		var jerr error
		if set, jerr = m.fromJSON(ctx, area); jerr != nil {
			return AlertSet{}, errors.Join(jerr, err)
		}
		err = nil
	}
	if err == nil {
		m.lastOK = set.CheckedAt
	}
	return set, err
}

func (m *MeteoAlarm) fromAtom(ctx context.Context, area Area) (AlertSet, error) {
	h := http.Header{"Accept": {"application/atom+xml"}}
	if m.atom != nil {
		if m.etag != "" {
			h.Set("If-None-Match", m.etag)
		}
		if m.modified != "" {
			h.Set("If-Modified-Since", m.modified)
		}
	}
	resp, err := get(ctx, m.HTTP, SourceMeteoAlarm, m.base()+"/feeds/meteoalarm-legacy-atom-"+m.country(), h, true)
	if err != nil {
		return AlertSet{}, err
	}
	if resp.StatusCode != http.StatusNotModified {
		body, err := readAll(resp)
		if err != nil {
			return AlertSet{}, err
		}
		groups, err := parseAtom(body)
		if err != nil {
			return AlertSet{}, err
		}
		sum := sha256.Sum256(body)
		m.atom, m.etag, m.modified, m.feed = groups, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"), hex.EncodeToString(sum[:8])
	} else {
		resp.Body.Close()
	}
	checked := m.now()
	m.loadFailures(ctx)
	failed := len(m.capFail)
	changed := false
	if m.details == nil {
		m.details = map[string]*capMsg{}
	}
	keep := map[string]bool{}
	var out []Alert
	for _, g := range m.atom {
		keep[g.msg.Identifier] = true
		a, ok := g.msg.alert(SourceMeteoAlarm, area)
		if !ok {
			continue
		}
		d := m.details[g.msg.Identifier]
		if f, ok := m.capFail[g.msg.Identifier]; d == nil && g.cap != "" && (!ok || f.retry(checked, m.feed)) {
			if full, err := m.detail(ctx, g.cap); err == nil {
				d = full
				m.details[g.msg.Identifier] = d
				delete(m.capFail, g.msg.Identifier)
			} else if ctx.Err() != nil {
				m.saveFailures(ctx, changed)
				return AlertSet{}, ctx.Err()
			} else {
				if m.capFail == nil {
					m.capFail = map[string]capFailure{}
				}
				m.capFail[g.msg.Identifier] = capFailure{At: checked, Count: f.Count + 1, Feed: m.feed}
			}
			changed = true
		}
		if d != nil {
			// the full message decides (e.g. a coastal water region only)
			if a, ok = d.alert(SourceMeteoAlarm, area); !ok {
				continue
			}
		}
		out = append(out, a)
	}
	for id := range m.details {
		if !keep[id] {
			delete(m.details, id)
		}
	}
	for id := range m.capFail {
		if !keep[id] {
			delete(m.capFail, id)
		}
	}
	m.saveFailures(ctx, changed || len(m.capFail) != failed)
	return AlertSet{Alerts: out, CheckedAt: checked}, nil
}

// loadFailures reads the failed CAP messages from State once.
func (m *MeteoAlarm) loadFailures(ctx context.Context) {
	if m.loaded || m.State == nil {
		return
	}
	m.loaded = true
	if v, err := m.State.Setting(ctx, capFailKey); err == nil && v != "" {
		var fails map[string]capFailure
		if json.Unmarshal([]byte(v), &fails) == nil && len(fails) > 0 {
			m.capFail = fails
		}
	}
}

// saveFailures stores the failed CAP messages when they changed; a
// cancelled caller does not stop the write.
func (m *MeteoAlarm) saveFailures(ctx context.Context, changed bool) {
	if !changed || m.State == nil {
		return
	}
	b, _ := json.Marshal(m.capFail)
	_ = m.State.SaveSetting(context.WithoutCancel(ctx), capFailKey, string(b))
}

// detail fetches a full CAP message.
func (m *MeteoAlarm) detail(ctx context.Context, url string) (*capMsg, error) {
	// only ever the feed's own address (the simulator's when configured)
	if !strings.HasPrefix(url, m.base()+"/") {
		i := strings.Index(url, "/api/")
		if i < 0 {
			return nil, fmt.Errorf("meteoalarm cap: %w", errUnexpected)
		}
		url = m.base() + url[i:]
	}
	resp, err := get(ctx, m.HTTP, SourceMeteoAlarm, url, http.Header{"Accept": {"application/cap+xml, application/xml"}}, false)
	if err != nil {
		return nil, err
	}
	body, err := readAll(resp)
	if err != nil {
		return nil, err
	}
	var d capDoc
	if err := xml.Unmarshal(body, &d); err != nil || d.Identifier == "" {
		return nil, fmt.Errorf("meteoalarm cap: %w", errUnexpected)
	}
	msg := d.msg()
	return &msg, nil
}

// errStaleFallback: the JSON feed may not be fetched again yet and what it
// gave is older than the last answer, so it would turn back time.
var errStaleFallback = errors.New("meteoalarm: json fallback older than the last check")

// jsonTimeout bounds the request for the JSON feed (within the two
// minutes of the alerts job).
const jsonTimeout = 90 * time.Second

func (m *MeteoAlarm) fromJSON(ctx context.Context, area Area) (AlertSet, error) {
	if m.json != nil && m.now().Sub(m.jsonAt) < jsonEvery && m.jsonAt.Before(m.lastOK) {
		return AlertSet{}, errStaleFallback
	}
	if m.json == nil || m.now().Sub(m.jsonAt) >= jsonEvery {
		// the feed is about 9 MB and the server takes 15-30 s to send it:
		// more than the usual request timeout
		hc := *clientOr(m.HTTP)
		hc.Timeout = jsonTimeout
		resp, err := get(ctx, &hc, SourceMeteoAlarm, m.base()+"/api/v1/warnings/feeds-"+m.country(), http.Header{"Accept": {"application/json"}}, false)
		if err != nil {
			return AlertSet{}, err
		}
		defer resp.Body.Close()
		var feed struct {
			Warnings []struct {
				Alert capDoc `json:"alert"`
			} `json:"warnings"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&feed); err != nil {
			return AlertSet{}, fmt.Errorf("meteoalarm json: %w (%w)", errUnexpected, err)
		}
		now := m.now()
		msgs := []capMsg{}
		for _, w := range feed.Warnings {
			msg := w.Alert.msg()
			// the feed keeps history: only what has not expired
			if in := msg.info(); in != nil {
				if exp := parseCAPTime(in.Expires); exp != nil && exp.After(now) {
					msgs = append(msgs, msg)
				}
			}
		}
		m.json, m.jsonAt = msgs, now
	}
	var out []Alert
	for _, msg := range m.json {
		if a, ok := msg.alert(SourceMeteoAlarm, area); ok {
			out = append(out, a)
		}
	}
	return AlertSet{Alerts: out, CheckedAt: m.jsonAt}, nil
}

func readAll(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
