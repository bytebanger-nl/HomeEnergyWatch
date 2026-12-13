package main

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"time"
)

// alertSim fakes the MeteoAlarm feeds of the Netherlands: the Atom feed,
// the full CAP message and the JSON feed, with one warning of the chosen
// level for the whole country (-alert 0: none). -alert-atom-down makes the
// Atom feed answer HTTP 500 (as it did for a while), so the gateway falls
// back to the JSON feed.
type alertSim struct {
	level    int
	atomDown bool
	id, uuid string
}

func newAlertSim(level int, atomDown bool) *alertSim {
	start := time.Now().UTC()
	return &alertSim{level: level, atomDown: atomDown,
		id:   "2.49.0.0.528.0.NL." + start.Format("20060102150405") + ".hwsim_1",
		uuid: fmt.Sprintf("00000000-0000-4000-8000-%012d", start.Unix())}
}

// The whole country and a bit around it.
const nlPolygon = "50.70,3.30 53.60,3.30 53.60,7.30 50.70,7.30 50.70,3.30"

type simWarning struct {
	color, severity, typ, eventNL, eventEN, headlineNL, headlineEN string
}

var simWarnings = map[int]simWarning{
	2: {"yellow", "Moderate", "4; Fog", "Matige mist", "Moderate fog", "Plaatselijk dichte mist", "Locally dense fog"},
	3: {"orange", "Severe", "1; Wind", "Zware windstoten", "Severe gusts", "Zware windstoten in het hele land", "Severe gusts across the country"},
	4: {"red", "Extreme", "1; Wind", "Zeer zware windstoten", "Very severe gusts", "Zeer zware windstoten, blijf binnen", "Very severe gusts, stay inside"},
}

func (a *alertSim) times() (sent, onset, expires string) {
	h := time.Now().UTC().Truncate(time.Hour)
	f := func(t time.Time) string { return t.Format("2006-01-02T15:04:05+00:00") }
	return f(h.Add(-time.Hour)), f(h.Add(-time.Hour)), f(h.Add(11 * time.Hour))
}

func (a *alertSim) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /feeds/meteoalarm-legacy-atom-netherlands", a.atom)
	mux.HandleFunc("GET /api/v1/warnings/feeds-netherlands/{uuid}", a.cap)
	mux.HandleFunc("GET /api/v1/warnings/feeds-netherlands", a.json)
}

func (a *alertSim) atom(w http.ResponseWriter, r *http.Request) {
	if a.atomDown {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	etag := fmt.Sprintf("\"hwsim-%d-%s\"", a.level, time.Now().UTC().Format("2006010215"))
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", "application/atom+xml")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:cap="urn:oasis:names:tc:emergency:cap:1.2">
  <title>MeteoAlarm - Alerting Europe for Extreme Weather (hwsim)</title>
`)
	if sw, ok := simWarnings[a.level]; ok {
		sent, onset, expires := a.times()
		fmt.Fprintf(w, `  <entry>
    <cap:polygon>%s</cap:polygon>
    <cap:areaDesc>Nederland</cap:areaDesc>
    <cap:event>%s</cap:event>
    <cap:sent>%s</cap:sent>
    <cap:expires>%s</cap:expires>
    <cap:onset>%s</cap:onset>
    <cap:severity>%s</cap:severity>
    <cap:scope>Public</cap:scope>
    <cap:message_type>Alert</cap:message_type>
    <cap:status>Actual</cap:status>
    <cap:identifier>%s</cap:identifier>
    <link type="application/cap+xml" href="https://feeds.meteoalarm.org/api/v1/warnings/feeds-netherlands/%s"/>
    <title>%s</title>
  </entry>
`, nlPolygon, sw.eventEN, sent, expires, onset, sw.severity, a.id, a.uuid, xmlText(sw.headlineEN))
	}
	fmt.Fprint(w, "</feed>\n")
}

func xmlText(s string) string {
	var b []byte
	b, _ = xml.Marshal(struct {
		XMLName xml.Name `xml:"x"`
		V       string   `xml:",chardata"`
	}{V: s})
	return string(b[3 : len(b)-4])
}

func (a *alertSim) cap(w http.ResponseWriter, r *http.Request) {
	sw, ok := simWarnings[a.level]
	if !ok || r.PathValue("uuid") != a.uuid {
		http.NotFound(w, r)
		return
	}
	sent, onset, expires := a.times()
	w.Header().Set("Content-Type", "application/cap+xml")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>
<alert xmlns="urn:oasis:names:tc:emergency:cap:1.2">
  <identifier>%s</identifier>
  <sender>noreply@knmi.nl</sender>
  <sent>%s</sent>
  <status>Actual</status>
  <msgType>Alert</msgType>
  <scope>Public</scope>
`, a.id, sent)
	for _, lang := range []struct{ code, event, headline string }{{"nl-NL", sw.eventNL, sw.headlineNL}, {"en-GB", sw.eventEN, sw.headlineEN}} {
		fmt.Fprintf(w, `  <info>
    <language>%s</language>
    <event>%s</event>
    <severity>%s</severity>
    <onset>%s</onset>
    <expires>%s</expires>
    <senderName>KNMI (hwsim)</senderName>
    <headline>%s</headline>
    <description>Gesimuleerde waarschuwing van hwsim.</description>
    <instruction>Dit is een test.</instruction>
    <web>https://www.knmi.nl/nederland-nu/weer/waarschuwingen/</web>
    <parameter><valueName>awareness_level</valueName><value>%d; %s; %s</value></parameter>
    <parameter><valueName>awareness_type</valueName><value>%s</value></parameter>
    <parameter><valueName>use_polygon_over_geocode</valueName><value>True</value></parameter>
    <area><areaDesc>Nederland</areaDesc><polygon>%s</polygon></area>
  </info>
`, lang.code, xmlText(lang.event), sw.severity, onset, expires, xmlText(lang.headline), a.level, sw.color, sw.severity, sw.typ, nlPolygon)
	}
	fmt.Fprint(w, "</alert>\n")
}

func (a *alertSim) json(w http.ResponseWriter, r *http.Request) {
	warnings := []any{}
	if sw, ok := simWarnings[a.level]; ok {
		sent, onset, expires := a.times()
		info := func(lang, event, headline string) map[string]any {
			return map[string]any{"language": lang, "event": event, "severity": sw.severity, "onset": onset, "expires": expires,
				"senderName": "KNMI (hwsim)", "headline": headline, "description": "Gesimuleerde waarschuwing van hwsim.",
				"web": "https://www.knmi.nl/nederland-nu/weer/waarschuwingen/",
				"parameter": []map[string]string{{"valueName": "awareness_level", "value": fmt.Sprintf("%d; %s; %s", a.level, sw.color, sw.severity)},
					{"valueName": "awareness_type", "value": sw.typ}, {"valueName": "use_polygon_over_geocode", "value": "True"}},
				"area": []map[string]any{{"areaDesc": "Nederland", "polygon": []string{nlPolygon}}}}
		}
		warnings = append(warnings, map[string]any{"uuid": a.uuid, "alert": map[string]any{
			"identifier": a.id, "sender": "noreply@knmi.nl", "sent": sent, "status": "Actual", "msgType": "Alert", "scope": "Public",
			"info": []any{info("en-GB", sw.eventEN, sw.headlineEN), info("nl-NL", sw.eventNL, sw.headlineNL)}}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings})
}
