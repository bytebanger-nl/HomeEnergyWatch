package main

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// rainSim fakes Buienradar's rain nowcast (gps.buienradar.nl/getrr.php,
// answered directly instead of with Buienradar's redirect): 24 lines
// "VVV|HH:MM" (local time) from the current 5 minutes. mode "showers"
// (default) repeats every 3 hours: a shower of half an hour peaking at
// about 4 mm/h, a dry hour, a light shower and dry again; "dry" is always
// dry; "down" answers HTTP 503.
type rainSim struct {
	mode string
}

// mmh returns the simulated intensity (mm/h) of the 5 minutes from t.
func (s *rainSim) mmh(t time.Time) float64 {
	if s.mode == "dry" {
		return 0
	}
	m := float64(int(t.Unix()/60) % 180) // minute of the 3-hour cycle
	switch {
	case m >= 30 && m < 65:
		return 4 * math.Sin(math.Pi*(m-30)/35)
	case m >= 125 && m < 145:
		return 0.6
	}
	return 0
}

// value is Buienradar's radar value of an intensity: mm/h = 10^((v-109)/32).
func value(mmh float64) int {
	if mmh < 0.01 {
		return 0
	}
	return max(0, min(255, int(math.Round(32*math.Log10(mmh)+109))))
}

func (s *rainSim) handler(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lat, err1 := strconv.ParseFloat(q.Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(q.Get("lon"), 64)
	if err1 != nil || err2 != nil || lat == 0 || lon == 0 {
		http.Error(rw, "lat and lon required", http.StatusBadRequest)
		return
	}
	if s.mode == "down" {
		http.Error(rw, "unavailable", http.StatusServiceUnavailable)
		return
	}
	start := time.Now().Truncate(5 * time.Minute)
	var b strings.Builder
	for i := range 24 {
		t := start.Add(time.Duration(i) * 5 * time.Minute)
		fmt.Fprintf(&b, "%03d|%s\r\n", value(s.mmh(t)), t.In(amsterdam()).Format("15:04"))
	}
	rw.Header().Set("Content-Type", "text/plain")
	rw.Write([]byte(b.String()))
}

// pdokHandler fakes the PDOK Locatieserver's free search for an address
// (fq=postcode:1234AB, fq=huisnummer:N): a made-up point in the
// Netherlands that depends on the postcode only; postcode 9999ZZ does not
// exist.
func pdokHandler(rw http.ResponseWriter, r *http.Request) {
	pc, nr := "", ""
	for _, f := range r.URL.Query()["fq"] {
		if v, ok := strings.CutPrefix(f, "postcode:"); ok {
			pc = v
		}
		if v, ok := strings.CutPrefix(f, "huisnummer:"); ok {
			nr = v
		}
	}
	docs := []any{}
	if len(pc) == 6 && nr != "" && pc != "9999ZZ" {
		n, _ := strconv.Atoi(pc[:4])
		lat := 51.4 + float64(n%1000)/1000*1.6
		lon := 4.2 + float64(n/1000%10)/10*2.4
		docs = append(docs, map[string]any{"centroide_ll": fmt.Sprintf("POINT(%.8f %.8f)", lon, lat)})
	}
	writeJSON(rw, http.StatusOK, map[string]any{"response": map[string]any{"numFound": len(docs), "start": 0, "docs": docs}})
}
